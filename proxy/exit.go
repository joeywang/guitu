package proxy

import (
	"context"
	"io"
	"net"
	"net/http"
	"time"
)

// ExitHandler is the far end of the tunnel between nodes: it carries streams for entry nodes
// only, and knows nothing about users.
type ExitHandler struct {
	Allow *Allowlist
	// Dial opens the connection to the destination; nil means a plain TCP dial.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// DialTimeout bounds the dial to the destination; zero means SiteDialTimeout.
	DialTimeout time.Duration
}

// SiteDialTimeout is how long an exit tries to reach a site before it refuses the tunnel.
const SiteDialTimeout = 10 * time.Second

func (e *ExitHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect {
		http.Error(w, "only CONNECT is supported", http.StatusMethodNotAllowed)
		return
	}
	// A stream needs both directions at once, which only HTTP/2 gives a handler.
	if r.ProtoMajor < 2 {
		http.Error(w, "HTTP/2 is required", http.StatusHTTPVersionNotSupported)
		return
	}
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
		http.Error(w, "entry node certificate required", http.StatusForbidden)
		return
	}
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil || port != tunnelPort || !e.Allow.Allowed(host) {
		http.Error(w, "destination not allowed", http.StatusForbidden)
		return
	}
	destination, err := e.dial(r.Context(), r.Host)
	if err != nil {
		http.Error(w, "destination unreachable", http.StatusBadGateway)
		return
	}
	defer destination.Close()
	// The entry resetting the stream cancels the request; a quiet destination would otherwise hold it open.
	stopWatching := context.AfterFunc(r.Context(), func() { destination.Close() })
	defer stopWatching()

	flusher := http.NewResponseController(w)
	w.WriteHeader(http.StatusOK)
	if err := flusher.Flush(); err != nil {
		return
	}
	go func() {
		io.Copy(destination, r.Body)
		closeWrite(destination)
	}()
	io.Copy(flushingWriter{w, flusher}, destination)
}

func (e *ExitHandler) dial(ctx context.Context, addr string) (net.Conn, error) {
	timeout := e.DialTimeout
	if timeout == 0 {
		timeout = SiteDialTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if e.Dial != nil {
		return e.Dial(ctx, "tcp", addr)
	}
	return new(net.Dialer).DialContext(ctx, "tcp", addr)
}

type flushingWriter struct {
	io.Writer
	flusher *http.ResponseController
}

func (w flushingWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if err != nil {
		return n, err
	}
	return n, w.flusher.Flush()
}
