package proxy

import (
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const tunnelPort = "443"

type Handler struct {
	Secret []byte
	Allow  *Allowlist
	Usage  *Usage
	// Dial opens the upstream connection; nil means a plain TCP dial.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// Now is the clock used to check credential expiry; nil means time.Now.
	Now func() time.Time
	// MaxTunnels and MaxTunnelsPerUser cap open tunnels; zero means no cap.
	MaxTunnels        int
	MaxTunnelsPerUser int
	// RateBytesPerSecond is the speed limit by plan; a plan without an entry is not limited.
	RateBytesPerSecond map[string]int64
	// MaxIdle closes a tunnel that carries no bytes for this long; zero means never.
	MaxIdle time.Duration
	// ExpiryGrace closes a tunnel this long after its credential expires; zero means never.
	ExpiryGrace time.Duration

	slots       tunnelSlots
	tunnels     openTunnels
	throttlesMu sync.Mutex
	throttles   map[string]*Throttle
}

func (h *Handler) throttleFor(identity Identity) *Throttle {
	rate := h.RateBytesPerSecond[identity.Plan]
	if rate <= 0 {
		return nil
	}
	h.throttlesMu.Lock()
	defer h.throttlesMu.Unlock()
	if h.throttles == nil {
		h.throttles = map[string]*Throttle{}
	}
	key := identity.UserID + "." + identity.Plan
	if h.throttles[key] == nil {
		h.throttles[key] = NewThrottle(rate, time.Now, time.Sleep)
	}
	return h.throttles[key]
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect {
		http.Error(w, "only CONNECT is supported", http.StatusMethodNotAllowed)
		return
	}
	identity, ok := h.authenticate(r)
	if !ok {
		w.Header().Set("Proxy-Authenticate", `Basic realm="guitu"`)
		http.Error(w, "proxy authentication required", http.StatusProxyAuthRequired)
		return
	}
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil || port != tunnelPort || !h.Allow.Allowed(host) {
		http.Error(w, "destination not allowed", http.StatusForbidden)
		return
	}
	tunnel, admitted := h.tunnels.admit()
	if !admitted {
		http.Error(w, "node is shutting down", http.StatusServiceUnavailable)
		return
	}
	defer tunnel.done()
	switch h.slots.acquire(identity.UserID, h.MaxTunnels, h.MaxTunnelsPerUser) {
	case nodeFull:
		http.Error(w, "node is full", http.StatusServiceUnavailable)
		return
	case userFull:
		http.Error(w, "too many connections for this account", http.StatusTooManyRequests)
		return
	}
	defer h.slots.release(identity.UserID)

	upstream, err := h.dial(tunnel.dialContext(r.Context()), r.Host)
	if err != nil {
		http.Error(w, "upstream unreachable", http.StatusBadGateway)
		return
	}
	defer upstream.Close()

	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "tunneling unsupported", http.StatusInternalServerError)
		return
	}
	client, buffered, err := hijacker.Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	if _, err := client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		return
	}

	end := func() {
		client.Close()
		upstream.Close()
	}
	tunnel.onCut(end)
	if h.ExpiryGrace > 0 {
		expiry := time.AfterFunc(identity.ExpiresAt.Sub(h.now())+h.ExpiryGrace, end)
		defer expiry.Stop()
	}
	counter := userCounter{usage: h.Usage, userID: identity.UserID, throttle: h.throttleFor(identity)}
	if h.MaxIdle > 0 {
		idle := time.AfterFunc(h.MaxIdle, end)
		defer idle.Stop()
		counter.active = func() { idle.Reset(h.MaxIdle) }
	}
	done := make(chan struct{}, 2)
	go func() {
		io.Copy(countingWriter{upstream, counter}, buffered)
		closeWrite(upstream)
		done <- struct{}{}
	}()
	go func() {
		io.Copy(countingWriter{client, counter}, upstream)
		closeWrite(client)
		done <- struct{}{}
	}()
	<-done
	<-done
}

func (h *Handler) authenticate(r *http.Request) (Identity, bool) {
	scheme, token, found := strings.Cut(r.Header.Get("Proxy-Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Basic") {
		return Identity{}, false
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(token))
	if err != nil {
		return Identity{}, false
	}
	username, password, found := strings.Cut(string(decoded), ":")
	if !found {
		return Identity{}, false
	}
	identity, err := Verify(h.Secret, username, password, h.now())
	return identity, err == nil
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h *Handler) dial(ctx context.Context, addr string) (net.Conn, error) {
	if h.Dial != nil {
		return h.Dial(ctx, "tcp", addr)
	}
	dialer := net.Dialer{Timeout: 10 * time.Second}
	return dialer.DialContext(ctx, "tcp", addr)
}

type userCounter struct {
	usage    *Usage
	userID   string
	throttle *Throttle
	// active is called when bytes move; nil when the tunnel has no idle limit.
	active func()
}

type countingWriter struct {
	io.Writer
	counter userCounter
}

func (w countingWriter) Write(p []byte) (int, error) {
	if w.counter.throttle != nil {
		w.counter.throttle.Wait(len(p))
	}
	n, err := w.Writer.Write(p)
	if n > 0 {
		w.counter.usage.Add(w.counter.userID, int64(n))
		if w.counter.active != nil {
			w.counter.active()
		}
	}
	return n, err
}

func closeWrite(conn net.Conn) {
	if half, ok := conn.(interface{ CloseWrite() error }); ok {
		half.CloseWrite()
		return
	}
	conn.Close()
}
