package proxy

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

type keptBatch struct {
	Day      string           `json:"day,omitempty"`
	Batch    string           `json:"batch"`
	Usage    map[string]int64 `json:"usage"`
	Attempts int              `json:"attempts"`
	Reason   string           `json:"reason,omitempty"`
}

func removeCheckpoint(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Keep writes every report not yet acknowledged, and usage not yet reported, to path, so a node that
// stops while the API is unreachable sends them after it restarts; with nothing unsent it removes path.
func (r *Reporter) Keep(path string) error {
	if path != "" && path == r.failedPath {
		// Link without replacing any prior recovery file. Keep never edits in place.
		if err := os.Link(path, path+".recovery-"+rand.Text()); err != nil {
			return fmt.Errorf("cannot preserve failed checkpoint; refusing shutdown write: %w", err)
		}
		if err := syncParent(path); err != nil {
			return err
		}
		r.failedPath = ""
	}
	if path == r.restoredPath && path != "" {
		if err := r.checkOriginal(); err != nil {
			return err
		}
	}
	r.collect()
	if len(r.unconfirmed) == 0 && len(r.parked) == 0 {
		return removeCheckpoint(path)
	}
	kept := append([]keptBatch(nil), r.parked...)
	for _, batch := range r.unconfirmed {
		kept = append(kept, batch.kept())
	}
	if err := writeBatches(path, kept); err != nil {
		return err
	}
	if path == r.restoredPath {
		r.restoredPath = ""
	}
	return nil
}

func (b usageBatch) kept() keptBatch {
	return keptBatch{Day: b.day, Batch: b.id, Usage: b.usage, Attempts: b.attempts, Reason: b.reason}
}

func writeBatches(path string, kept []keptBatch) error {
	payload, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	partial, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(partial.Name())
	if _, err := partial.Write(payload); err != nil {
		partial.Close()
		return err
	}
	if err := partial.Sync(); err != nil {
		partial.Close()
		return err
	}
	if err := partial.Close(); err != nil {
		return err
	}
	if err := os.Rename(partial.Name(), path); err != nil {
		return err
	}
	return syncParent(path)
}

// Restore retains the checkpoint until Flush finishes the queue. A second crash may replay IDs.
func (r *Reporter) Restore(path string) error {
	r.checkpoint = path
	r.failedPath = path
	payload, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		r.failedPath = ""
		return nil
	}
	if err != nil {
		return err
	}
	var kept []keptBatch
	if err := json.Unmarshal(payload, &kept); err != nil {
		return err
	}
	if kept == nil {
		return errors.New("invalid null checkpoint")
	}
	for _, b := range kept {
		if b.Batch == "" || len(b.Usage) == 0 || b.Attempts < 0 {
			return errors.New("invalid checkpoint batch")
		}
	}
	r.failedPath = ""
	restored := make([]usageBatch, 0, len(kept)+len(r.unconfirmed))
	for _, batch := range kept {
		restored = append(restored, usageBatch{day: batch.Day, id: batch.Batch, usage: batch.Usage, attempts: batch.Attempts})
	}
	r.unconfirmed = append(restored, r.unconfirmed...)
	r.restoredPath = path
	r.restoredDigest = sha256.Sum256(payload)
	return nil
}

func syncParent(path string) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// One writer owns the checkpoint. Never retry stale cleanup on different contents.
func (r *Reporter) checkOriginal() error {
	b, err := os.ReadFile(r.restoredPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if sha256.Sum256(b) != r.restoredDigest {
		return errors.New("checkpoint changed since restore; refusing to replace or remove it")
	}
	return nil
}

func (r *Reporter) cleanup() error {
	if err := r.checkOriginal(); err != nil {
		return err
	}
	if err := removeCheckpoint(r.restoredPath); err != nil {
		return err
	}
	r.restoredPath = ""
	return nil
}
