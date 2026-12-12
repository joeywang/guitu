package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// ExitReporter tells the API which exits an entry node can reach.
type ExitReporter struct {
	// URL is the API's node exits endpoint.
	URL   string
	Token string
	// Node is the name this entry node reports under.
	Node   string
	Client *http.Client
}

func (r ExitReporter) Send(ctx context.Context, exits []ExitHealth) error {
	if exits == nil {
		exits = []ExitHealth{}
	}
	payload, err := json.Marshal(map[string]any{"node": r.Node, "exits": exits})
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
		return fmt.Errorf("exit report answered %d", response.StatusCode)
	}
	return nil
}
