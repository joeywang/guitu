package proxy

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUsageMidnightBatchesKeepOriginalDays(t *testing.T) {
	now := time.Date(2027, 1, 9, 23, 59, 0, 0, time.UTC)
	usage := NewUsage()
	usage.now = func() time.Time { return now }
	usage.Add("u1", 42)
	now = now.Add(time.Minute)
	usage.Add("u1", 8)
	if usage.Snapshot()["u1"] != 50 {
		t.Fatal("snapshot must include both days")
	}
	path := filepath.Join(t.TempDir(), "pending.json")
	down, failed := startReportingAPI(t, 1)
	r := &Reporter{Usage: usage, URL: down}
	if err := r.Flush(context.Background()); err == nil {
		t.Fatal("expected refusal")
	}
	if err := r.Keep(path); err != nil {
		t.Fatal(err)
	}
	url, received := startReportingAPI(t, 0)
	next := &Reporter{Usage: NewUsage(), URL: url}
	if err := next.Restore(path); err != nil {
		t.Fatal(err)
	}
	if err := next.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	reports := *received
	if len(reports) != 2 || reports[0].Day != "2027-01-09" || reports[1].Day != "2027-01-10" || reports[0].Usage["u1"] != 42 || reports[1].Usage["u1"] != 8 || reports[0].Batch != (*failed)[0].Batch || reports[0].Batch == reports[1].Batch {
		t.Fatalf("wrong daily reports: %+v", reports)
	}
}

func TestUsageSurvivesSecondRestartBeforeAcknowledgment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pending.json")
	if err := os.WriteFile(path, []byte(`[{"batch":"legacy","usage":{"u1":7},"attempts":1}]`), 0600); err != nil {
		t.Fatal(err)
	}
	first := &Reporter{Usage: NewUsage()}
	if err := first.Restore(path); err != nil {
		t.Fatal(err)
	}
	// Simulate a second process exit without a graceful Keep.
	url, received := startReportingAPI(t, 0)
	next := &Reporter{Usage: NewUsage(), URL: url}
	if err := next.Restore(path); err != nil {
		t.Fatal(err)
	}
	if err := next.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(*received) != 1 || (*received)[0].Batch != "legacy" || (*received)[0].Usage["u1"] != 7 {
		t.Fatalf("restored: %+v", *received)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("checkpoint after ack: %v", err)
	}
}

func TestUsageKeptAtAStopIsSentAfterTheRestartUnderItsOwnIdentifiers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unsent-usage.json")
	downURL, refused := startReportingAPI(t, 100)
	before := NewUsage()
	before.Add("u1", 42)
	stopping := &Reporter{Usage: before, URL: downURL, Token: "node-token"}
	stopping.Flush(context.Background())
	before.Add("u1", 8)

	if err := stopping.Keep(path); err != nil {
		t.Fatal(err)
	}
	upURL, received := startReportingAPI(t, 0)
	restarted := &Reporter{Usage: NewUsage(), URL: upURL, Token: "node-token"}
	if err := restarted.Restore(path); err != nil {
		t.Fatal(err)
	}
	if err := restarted.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}

	reports := *received
	if len(reports) != 2 {
		t.Fatalf("%d reports after the restart, want the refused one and the unsent rest: %+v", len(reports), reports)
	}
	if reports[0].Batch != (*refused)[0].Batch || reports[0].Usage["u1"] != 42 {
		t.Fatalf("first report %+v, want the refused report %+v resent unchanged", reports[0], (*refused)[0])
	}
	if reports[1].Batch == reports[0].Batch || reports[1].Usage["u1"] != 8 {
		t.Fatalf("second report %+v, want the 8 bytes never sent, under a new identifier", reports[1])
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("kept usage file still there after it was restored: %v", err)
	}
}

func TestKeepingWithNothingUnsentRemovesTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unsent-usage.json")
	if err := os.WriteFile(path, []byte(`[]`), 0o600); err != nil {
		t.Fatal(err)
	}
	reporter := &Reporter{Usage: NewUsage(), URL: "http://127.0.0.1:1", Token: "node-token"}

	if err := reporter.Keep(path); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("file left behind with nothing to keep: %v", err)
	}
}

func TestRestoringWithNoFileIsNotAnError(t *testing.T) {
	reporter := &Reporter{Usage: NewUsage(), URL: "http://127.0.0.1:1", Token: "node-token"}

	if err := reporter.Restore(filepath.Join(t.TempDir(), "absent.json")); err != nil {
		t.Fatalf("Restore with no file = %v, want nil", err)
	}
}
