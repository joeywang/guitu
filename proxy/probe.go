package proxy

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"time"
)

const (
	ProbeUnlocked = "unlocked"
	ProbeBlocked  = "blocked"
	// ProbeUnknown means the site answered with something neither pattern recognises.
	ProbeUnknown = "unknown"
	ProbeError   = "error"

	// ProbeUserID is the node user that status probes run as; its bytes belong to no account.
	ProbeUserID = "probe"

	probeBodyLimit = 64 << 10
)

// Probe is a request whose answer shows whether a service treats the caller as being in mainland China.
type Probe struct {
	URL string `json:"url"`
	// Unlocked and Blocked are regular expressions tried in that order against the response body.
	Unlocked string `json:"unlocked"`
	Blocked  string `json:"blocked"`
}

type ProbeResult struct {
	Status string `json:"status"`
	Millis int64  `json:"millis"`
}

func (p Probe) Classify(body string) string {
	if matches(p.Unlocked, body) {
		return ProbeUnlocked
	}
	if matches(p.Blocked, body) {
		return ProbeBlocked
	}
	return ProbeUnknown
}

func matches(pattern, body string) bool {
	expression, err := regexp.Compile(pattern)
	return err == nil && pattern != "" && expression.MatchString(body)
}

func RunProbe(ctx context.Context, client *http.Client, probe Probe) ProbeResult {
	started := time.Now()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, probe.URL, nil)
	if err != nil {
		return ProbeResult{Status: ProbeError}
	}
	request.Header.Set("User-Agent", "Mozilla/5.0")
	response, err := client.Do(request)
	if err != nil {
		return ProbeResult{Status: ProbeError, Millis: time.Since(started).Milliseconds()}
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, probeBodyLimit))
	if err != nil {
		return ProbeResult{Status: ProbeError, Millis: time.Since(started).Milliseconds()}
	}
	return ProbeResult{Status: probe.Classify(string(body)), Millis: time.Since(started).Milliseconds()}
}

// ProbeClient returns an HTTP client that sends requests through one node. tlsConfig may be nil.
func ProbeClient(node Node, credential Credential, tlsConfig *tls.Config) *http.Client {
	proxyURL := &url.URL{
		Scheme: node.Scheme,
		Host:   fmt.Sprintf("%s:%d", node.Host, node.Port),
		User:   url.UserPassword(credential.Username, credential.Password),
	}
	return &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			Proxy:             http.ProxyURL(proxyURL),
			TLSClientConfig:   tlsConfig,
			DisableKeepAlives: true,
		},
	}
}
