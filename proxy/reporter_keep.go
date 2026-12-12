package proxy

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

type keptBatch struct {
	Day      string           `json:"day,omitempty"`
	Batch    string           `json:"batch"`
	Usage    map[string]int64 `json:"usage"`
	Attempts int              `json:"attempts"`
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
	r.collect()
	if len(r.unconfirmed) == 0 {
		return removeCheckpoint(path)
	}
	kept := make([]keptBatch, 0, len(r.unconfirmed))
	for _, batch := range r.unconfirmed {
		kept = append(kept, keptBatch{Day: batch.day, Batch: batch.id, Usage: batch.usage, Attempts: batch.attempts})
	}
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
	return os.Rename(partial.Name(), path)
}

// Restore retains the checkpoint until Flush finishes the queue. A second crash may replay IDs.
func (r *Reporter) Restore(path string) error {
	payload, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var kept []keptBatch
	if err := json.Unmarshal(payload, &kept); err != nil {
		return err
	}
	restored := make([]usageBatch, 0, len(kept)+len(r.unconfirmed))
	for _, batch := range kept {
		restored = append(restored, usageBatch{day: batch.Day, id: batch.Batch, usage: batch.Usage, attempts: batch.Attempts})
	}
	r.unconfirmed = append(restored, r.unconfirmed...)
	r.restoredPath = path
	return nil
}
