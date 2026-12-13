package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestReporterFailedRestore(t *testing.T) {
	for _, n := range []int64{0, 9} {
		path := filepath.Join(t.TempDir(), "pending")
		if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
			t.Fatal(err)
		}
		r := &Reporter{Usage: NewUsage()}
		if r.Restore(path) == nil {
			t.Fatal("expected restore error")
		}
		if n > 0 {
			r.Usage.Add("u1", n)
		}
		for range 2 {
			if err := r.Keep(path); err != nil {
				t.Fatal(err)
			}
		}
		files, err := filepath.Glob(path + ".recovery-*")
		if err != nil || len(files) != 1 {
			t.Fatalf("missing isolated original: %v %v", files, err)
		}
		if b, err := os.ReadFile(files[0]); err != nil || string(b) != "broken" {
			t.Fatalf("lost original: %q %v", b, err)
		}
		next := &Reporter{Usage: NewUsage()}
		if err := next.Restore(path); err != nil {
			t.Fatal(err)
		}
		if n > 0 && (len(next.unconfirmed) != 1 || next.unconfirmed[0].usage["u1"] != n) {
			t.Fatal("lost fresh usage")
		}
	}
}
func TestReporterCleanupRetry(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "store")
	path := filepath.Join(dir, "pending")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Mkdir(dir, 0700))
	must(os.WriteFile(path, []byte(`[{"batch":"old","usage":{"u1":7}}]`), 0600))
	url, got := startReportingAPI(t, 0)
	r := &Reporter{Usage: NewUsage(), URL: url}
	must(r.Restore(path))
	must(os.Rename(dir, dir+".old"))
	must(os.WriteFile(dir, nil, 0600))
	for _, n := range []int64{11, 13} {
		r.Usage.Add("u1", n)
		if r.Flush(context.Background()) == nil {
			t.Fatal("missing cleanup error")
		}
	}
	if len(*got) != 3 || (*got)[0].Batch != "old" || (*got)[1].Usage["u1"] != 11 || (*got)[2].Usage["u1"] != 13 || (*got)[1].Day == "" || (*got)[2].Batch == (*got)[1].Batch {
		t.Fatalf("delivery stalled or duplicated: %+v", *got)
	}
	must(os.Remove(dir))
	must(os.Rename(dir+".old", dir))
	must(r.Flush(context.Background()))
	if _, err := os.Stat(path); !os.IsNotExist(err) || len(*got) != 3 {
		t.Fatal("cleanup not retried or duplicate send")
	}
}
func TestReporterNeverDeletesReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pending")
	url, _ := startReportingAPI(t, 0)
	r := &Reporter{Usage: NewUsage(), URL: url}
	if err := os.WriteFile(path, []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := r.Restore(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	r.Flush(context.Background())
	r.Keep(path)
	if b, _ := os.ReadFile(path); string(b) != "replacement" {
		t.Fatal("removed replacement")
	}
}
func TestReporterIsolatesRejectedBatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pending")
	const data = `[{"day":"2026-01-02","batch":"A","usage":{"u1":17},"attempts":2},{"day":"2026-01-03","batch":"B","usage":{"u1":5}}]`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	var got []usageReport
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v usageReport
		json.NewDecoder(r.Body).Decode(&v)
		got = append(got, v)
		if v.Batch == "A" {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"invalid_usage_day"}`))
		}
	}))
	defer api.Close()
	r := &Reporter{Usage: NewUsage(), URL: api.URL, MaxAttempts: 3}
	if err := r.Restore(path); err != nil {
		t.Fatal(err)
	}
	if r.Flush(context.Background()) == nil {
		t.Fatal("no alert")
	}
	if err := r.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].Batch != "B" || got[1].Usage["u1"] != 5 {
		t.Fatalf("blocked: %+v", got)
	}
	files, _ := filepath.Glob(path + ".rejected-*")
	if len(files) != 1 {
		t.Fatalf("no durable rejection: %v", files)
	}
	b, err := os.ReadFile(files[0])
	var rows []struct {
		Reason   string `json:"reason"`
		Attempts int    `json:"attempts"`
	}
	if err != nil || json.Unmarshal(b, &rows) != nil || len(rows) != 1 || rows[0].Reason != "invalid_usage_day" || rows[0].Attempts != 3 {
		t.Fatalf("missing metadata: %s", b)
	}
	url, replayed := startReportingAPI(t, 0)
	next := &Reporter{Usage: NewUsage(), URL: url}
	if err := next.Restore(files[0]); err != nil {
		t.Fatal(err)
	}
	if err := next.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(*replayed) != 1 || (*replayed)[0].Batch != "A" || (*replayed)[0].Day != "2026-01-02" || (*replayed)[0].Usage["u1"]+got[1].Usage["u1"] != 22 {
		t.Fatalf("bad replay %+v", *replayed)
	}
}
func TestReporterExhaustionNeedsStorage(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "absent")
	path := filepath.Join(dir, "pending")
	url, got := startReportingAPI(t, 5)
	r := &Reporter{Usage: NewUsage(), URL: url, MaxAttempts: 2}
	if err := r.Restore(path); err != nil {
		t.Fatal(err)
	}
	r.Usage.Add("u1", 17)
	for range 2 {
		if r.Flush(context.Background()) == nil {
			t.Fatal("missing failure")
		}
	}
	if len(r.unconfirmed) != 1 {
		t.Fatal("forgot batch despite failed preservation")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if r.Flush(context.Background()) == nil {
		t.Fatal("missing exhaustion alert")
	}
	files, _ := filepath.Glob(path + ".rejected-*")
	if len(files) != 1 || len(r.unconfirmed) != 0 || (*got)[0].Batch != (*got)[1].Batch {
		t.Fatal("retry exhausted without durable recovery")
	}
}
func TestReporterRetriesServiceFailures(t *testing.T) {
	for _, status := range []int{400, 401, 408, 429, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var ids []string
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var v usageReport
				if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
					t.Error(err)
					return
				}
				ids = append(ids, v.Batch)
				if len(ids) == 1 {
					w.WriteHeader(status)
				}
			}))
			defer api.Close()
			r := &Reporter{Usage: NewUsage(), URL: api.URL}
			r.Usage.Add("u1", 4)
			if r.Flush(context.Background()) == nil {
				t.Fatal("missing failure")
			}
			r.Usage.Add("u1", 6)
			if err := r.Flush(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(ids) != 3 || ids[0] != ids[1] || ids[1] == ids[2] {
				t.Fatalf("retry IDs %v", ids)
			}
		})
	}
}
func TestReporterCannotIsolateDirectory(t *testing.T) {
	path := t.TempDir()
	r := &Reporter{Usage: NewUsage()}
	if r.Restore(path) == nil {
		t.Fatal("expected error")
	}
	if r.Keep(path) == nil {
		t.Fatal("expected isolation failure")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}
func TestReporterReviewSkew(t *testing.T) {
	var got []usageReport
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v usageReport
		if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
			t.Error(err)
			return
		}
		got = append(got, v)
		if len(got) == 1 {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"invalid_usage_day"}`))
		}
	}))
	defer api.Close()
	r := &Reporter{Usage: NewUsage(), URL: api.URL}
	if err := r.Restore(filepath.Join(t.TempDir(), "pending")); err != nil {
		t.Fatal(err)
	}
	r.Usage.Add("u1", 17)
	if r.Flush(t.Context()) == nil {
		t.Fatal("expected temporary rejection")
	}
	if err := r.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Batch != got[1].Batch || got[0].Day != got[1].Day || got[1].Usage["u1"] != 17 {
		t.Fatalf("missing unchanged retry: %+v", got)
	}
}
func TestReporterReviewSaturation(t *testing.T) {
	url, got := startReportingAPI(t, 100000)
	r := &Reporter{Usage: NewUsage(), URL: url, MaxAttempts: 1}
	for range DefaultReportAttempts + 1 {
		r.Usage.Add("u1", 1)
		if r.Flush(t.Context()) == nil {
			t.Fatal("expected outage")
		}
	}
	if len(r.parked) != DefaultReportAttempts {
		t.Fatalf("parked %d", len(r.parked))
	}
	healthy, accepted := startReportingAPI(t, 0)
	r.URL = healthy
	r.Usage.Add("u1", 7)
	for range DefaultReportAttempts + 3 {
		if err := r.Flush(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	ids := map[string]bool{}
	var total int64
	for _, v := range *accepted {
		if ids[v.Batch] {
			t.Fatal("duplicate")
		}
		ids[v.Batch] = true
		total += v.Usage["u1"]
	}
	if total != DefaultReportAttempts+1+7 || len(r.parked) != 0 {
		t.Fatalf("total %d, parked %d", total, len(r.parked))
	}
	for _, v := range *got {
		if !ids[v.Batch] {
			t.Fatal("lost original ID")
		}
	}
}
func TestReporterReviewStorageOutage(t *testing.T) {
	url, got := startReportingAPI(t, 1)
	r := &Reporter{Usage: NewUsage(), URL: url, MaxAttempts: 1}
	if err := r.Restore(filepath.Join(t.TempDir(), "missing", "pending")); err != nil {
		t.Fatal(err)
	}
	r.Usage.Add("u1", 17)
	if r.Flush(t.Context()) == nil {
		t.Fatal("missing preservation alert")
	}
	r.Usage.Add("u1", 5)
	if err := r.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	v := *got
	if len(v) != 3 || v[0].Batch != v[1].Batch || v[2].Batch == v[1].Batch || v[1].Usage["u1"] != 17 || v[2].Usage["u1"] != 5 {
		t.Fatalf("lost progress: %+v", v)
	}
}
