package proxy

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	// MaxAttempts is how often one report is tried before it is set aside; zero means DefaultReportAttempts.
	MaxAttempts int

	// unconfirmed are reports the API has not acknowledged, oldest first; any may have been saved, so each is resent as it was.
	unconfirmed    []usageBatch
	restoredPath   string
	restoredDigest [32]byte
	failedPath     string
	checkpoint     string
	deferReplay    bool
	parked         []keptBatch // Only when persistence was explicitly disabled.
}

type usageBatch struct {
	day      string
	id       string
	usage    map[string]int64
	attempts int
	reason   string
}

// DefaultReportAttempts allows about one hour at one attempt per minute.
const DefaultReportAttempts = 60

// Flush reports what has accumulated. A report that fails is kept and sent again unchanged, under
// the same identifier, before anything newer, so the API can tell a resend from new usage.
func (r *Reporter) Flush(ctx context.Context) error {
	// Give fresh reports the first opportunity after isolation. Never put a
	// parked ID back at the head of the live queue or grow the buffer unboundedly.
	replay := len(r.parked) > 0 && (!r.deferReplay || len(r.parked) >= DefaultReportAttempts)
	r.deferReplay = false
	err := r.flushLive(ctx)
	if !replay {
		return err
	}
	b := r.parked[0]
	r.parked = r.parked[1:]
	if retry := r.send(ctx, usageBatch{id: b.Batch, day: b.Day, usage: b.Usage}); retry != nil {
		b.Attempts++
		r.parked = append(r.parked, b)
		return errors.Join(err, fmt.Errorf("retrying isolated usage: %w", retry))
	}
	return err
}

func (r *Reporter) flushLive(ctx context.Context) error {
	if err := r.sendPending(ctx); err != nil {
		return err
	}
	var cleanup error
	if r.restoredPath != "" {
		cleanup = r.cleanup()
	}
	r.collect()
	return errors.Join(cleanup, r.sendPending(ctx))
}

func (r *Reporter) sendPending(ctx context.Context) error {
	for len(r.unconfirmed) > 0 {
		if r.unconfirmed[0].reason != "" {
			return r.setAside()
		}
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

var invalidDay = errors.New("invalid_usage_day")

// A valid day can be temporarily ahead of the API around UTC midnight.
func malformedDay(day string) bool {
	_, err := time.Parse(time.DateOnly, day)
	return day != "" && err != nil
}

func (r *Reporter) noteFailure(cause error) error {
	b := &r.unconfirmed[0]
	b.attempts++
	limit := r.MaxAttempts
	if limit <= 0 {
		limit = DefaultReportAttempts
	}
	switch {
	case errors.Is(cause, invalidDay) && (b.attempts >= limit || malformedDay(b.day)):
		b.reason = invalidDay.Error()
	case b.attempts >= limit:
		b.reason = "attempts_exhausted"
	default:
		return cause
	}
	return errors.Join(cause, r.setAside())
}

// Stop this flush even after isolation: at most one rejection per tick during an outage.
func (r *Reporter) setAside() error {
	b := r.unconfirmed[0].kept()
	location := "memory only (configure -unsent-usage for durability)"
	if r.checkpoint != "" {
		location = r.checkpoint + ".rejected-" + rand.Text()
		if err := writeBatches(location, []keptBatch{b}); err != nil {
			// A recovered API can acknowledge the same ID even if disk is still unavailable.
			r.unconfirmed[0].reason = ""
			return fmt.Errorf("cannot preserve rejected usage; queue retained: %w", err)
		}
	} else {
		if len(r.parked) >= DefaultReportAttempts {
			// Keep this batch retryable even if every parked report is still refused.
			r.unconfirmed[0].reason = ""
			return errors.New("usage recovery buffer full; queue retained; configure -unsent-usage")
		}
		r.parked = append(r.parked, b)
		r.deferReplay = true
	}
	r.unconfirmed = r.unconfirmed[1:]
	return fmt.Errorf("usage set aside after %d attempts (%s): %s", b.Attempts, b.Reason, location)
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
	if response.StatusCode == http.StatusBadRequest {
		var reply struct {
			Error string `json:"error"`
		}
		if json.NewDecoder(io.LimitReader(response.Body, 1024)).Decode(&reply) == nil && reply.Error == invalidDay.Error() {
			return invalidDay
		}
	}
	if response.StatusCode >= 300 {
		return fmt.Errorf("usage report answered %d", response.StatusCode)
	}
	return nil
}
