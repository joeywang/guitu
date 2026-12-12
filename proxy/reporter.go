package proxy

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"time"
)

// Reporter sends the node's per user byte counts to the API.
type Reporter struct {
	Usage *Usage
	// URL is the API's node usage endpoint.
	URL    string
	Token  string
	Client *http.Client
	// MaxAttempts is how often one report is tried before it is given up; zero means DefaultReportAttempts.
	MaxAttempts int

	// unconfirmed are reports the API has not acknowledged, oldest first; any may have been saved, so each is resent as it was.
	unconfirmed  []usageBatch
	restoredPath string
}

type usageBatch struct {
	day      string
	id       string
	usage    map[string]int64
	attempts int
}

// DefaultReportAttempts allows about one hour at one attempt per minute.
const DefaultReportAttempts = 60

// Flush reports what has accumulated. A report that fails is kept and sent again unchanged, under
// the same identifier, before anything newer, so the API can tell a resend from new usage.
func (r *Reporter) Flush(ctx context.Context) error {
	if err := r.sendPending(ctx); err != nil {
		return err
	}
	if r.restoredPath != "" {
		if err := removeCheckpoint(r.restoredPath); err != nil {
			return err
		}
		r.restoredPath = ""
	}
	r.collect()
	return r.sendPending(ctx)
}

func (r *Reporter) sendPending(ctx context.Context) error {
	for len(r.unconfirmed) > 0 {
		if err := r.send(ctx, r.unconfirmed[0]); err != nil {
			return r.noteFailure(err)
		}
		r.unconfirmed = r.unconfirmed[1:]
	}
	return nil
}

func (r *Reporter) collect() {
	days := r.Usage.drainDays()
	dates := make([]time.Time, 0, len(days))
	for date := range days {
		dates = append(dates, date)
	}
	sort.Slice(dates, func(i, j int) bool { return dates[i].Before(dates[j]) })
	for _, date := range dates {
		var id [16]byte
		rand.Read(id[:]) // crypto/rand.Read always fills the buffer on supported Go versions.
		r.unconfirmed = append(r.unconfirmed, usageBatch{id: hex.EncodeToString(id[:]), day: date.Format(time.DateOnly), usage: days[date]})
	}
}

// noteFailure counts a failed attempt at the oldest unconfirmed report and gives the report up once it has
// had its attempts, so one report the API never accepts cannot hold back every later one.
func (r *Reporter) noteFailure(cause error) error {
	oldest := &r.unconfirmed[0]
	oldest.attempts++
	limit := r.MaxAttempts
	if limit == 0 {
		limit = DefaultReportAttempts
	}
	if oldest.attempts < limit {
		return cause
	}
	var lost int64
	for _, n := range oldest.usage {
		lost += n
	}
	r.unconfirmed = r.unconfirmed[1:]
	return fmt.Errorf("usage report given up after %d attempts, %d bytes not counted: %w", limit, lost, cause)
}

func (r *Reporter) send(ctx context.Context, batch usageBatch) error {
	report := map[string]any{"batch": batch.id, "usage": batch.usage}
	if batch.day != "" {
		report["day"] = batch.day
	}
	payload, err := json.Marshal(report)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, r.URL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+r.Token)
	request.Header.Set("Content-Type", "application/json")
	client := r.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 {
		return fmt.Errorf("usage report answered %d", response.StatusCode)
	}
	return nil
}
