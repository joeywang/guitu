package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

func startDrainableProxy(t *testing.T) (harness, *Handler) {
	t.Helper()
	var handler *Handler
	h := startProxyWith(t, func(configured *Handler) { handler = configured })
	go func() {
		for range h.dialed {
		}
	}()
	return h, handler
}

func openEchoingTunnel(t *testing.T, h harness, userID string, payload []byte) net.Conn {
	t.Helper()
	conn, response := sendRequest(t, h.proxyAddr, connectLine, validAuthHeader(userID))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200", response.StatusCode)
	}
	if _, err := conn.Write(payload); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, make([]byte, len(payload))); err != nil {
		t.Fatal(err)
	}
	return conn
}

func drainInBackground(handler *Handler, wait time.Duration) <-chan error {
	result := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		result <- handler.Drain(ctx)
	}()
	return result
}

func TestDrainWithNoTunnelsReturnsAtOnce(t *testing.T) {
	_, handler := startDrainableProxy(t)

	select {
	case err := <-drainInBackground(handler, 5*time.Second):
		if err != nil {
			t.Fatalf("Drain = %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Drain kept waiting with no tunnel open")
	}
}

func TestDrainWaitsForAnOpenTunnelToEndOnItsOwn(t *testing.T) {
	h, handler := startDrainableProxy(t)
	conn := openEchoingTunnel(t, h, "u1", []byte("hello"))

	drained := drainInBackground(handler, 5*time.Second)
	select {
	case err := <-drained:
		t.Fatalf("Drain returned %v with a tunnel still open", err)
	case <-time.After(100 * time.Millisecond):
	}
	conn.Close()

	select {
	case err := <-drained:
		if err != nil {
			t.Fatalf("Drain = %v, want nil once the tunnel ended", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Drain did not return after the last tunnel ended")
	}
}

func TestDrainCutsTunnelsStillOpenAtTheDeadlineAndCountsTheirBytes(t *testing.T) {
	h, handler := startDrainableProxy(t)
	payload := []byte("bytes before the cut")
	conn := openEchoingTunnel(t, h, "u1", payload)

	err := <-drainInBackground(handler, 100*time.Millisecond)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Drain = %v, want the deadline error", err)
	}
	if open := openSlots(handler); open != 0 {
		t.Fatalf("%d tunnels still running when Drain returned", open)
	}
	expectClosedByNode(t, conn, 2*time.Second)
	if got, want := h.usage.Snapshot()["u1"], int64(2*len(payload)); got != want {
		t.Fatalf("usage for u1 = %d when Drain returned, want %d", got, want)
	}
}

type slowClosingConn struct{ net.Conn }

func (c slowClosingConn) Close() error {
	time.Sleep(200 * time.Millisecond)
	return c.Conn.Close()
}

func TestDrainReturnsOnlyAfterCutTunnelsHaveFinished(t *testing.T) {
	h, handler := startDrainableProxy(t)
	echoAddr := startEchoServer(t)
	handler.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := net.Dial("tcp", echoAddr)
		return slowClosingConn{conn}, err
	}
	openEchoingTunnel(t, h, "u1", []byte("slow to close"))

	<-drainInBackground(handler, 50*time.Millisecond)

	if open := openSlots(handler); open != 0 {
		t.Fatalf("%d tunnels still finishing when Drain returned", open)
	}
}

func openSlots(handler *Handler) int {
	handler.slots.mu.Lock()
	defer handler.slots.mu.Unlock()
	return handler.slots.open
}

func TestDrainCutsATunnelStillDialingWithinItsDeadline(t *testing.T) {
	h, handler := startDrainableProxy(t)
	handler.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Second):
			return nil, errors.New("dial never answered")
		}
	}
	sendWithoutWaiting(t, h.proxyAddr, validAuthHeader("u1"))
	waitForOpenSlots(t, handler, 1)

	started := time.Now()
	err := <-drainInBackground(handler, 100*time.Millisecond)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Drain = %v, want the deadline error", err)
	}
	if took := time.Since(started); took > time.Second {
		t.Fatalf("Drain took %s with a dial in progress, want it bounded by its deadline", took)
	}
}

func TestATunnelWhoseDialIgnoresTheCutClosesOnceItConnects(t *testing.T) {
	h, handler := startDrainableProxy(t)
	echoAddr := startEchoServer(t)
	release := make(chan struct{})
	handler.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		<-release
		return net.Dial("tcp", echoAddr)
	}
	conn := sendWithoutWaiting(t, h.proxyAddr, validAuthHeader("u1"))
	waitForOpenSlots(t, handler, 1)
	drained := drainInBackground(handler, 50*time.Millisecond)
	time.Sleep(150 * time.Millisecond)

	close(release)

	select {
	case <-drained:
	case <-time.After(2 * time.Second):
		t.Fatal("Drain still waiting after the late dial connected")
	}
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadAll(conn); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("tunnel still open after its late dial connected")
	}
}

// sendWithoutWaiting sends a CONNECT and returns before any answer, for a dial the test holds open.
func sendWithoutWaiting(t *testing.T, proxyAddr, authHeader string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	fmt.Fprintf(conn, "%s\r\nHost: allowed.test\r\n%s\r\n", connectLine, authHeader)
	return conn
}

func waitForOpenSlots(t *testing.T, handler *Handler, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for openSlots(handler) != want {
		if time.Now().After(deadline) {
			t.Fatalf("%d tunnels open, want %d", openSlots(handler), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDrainingNodeRefusesNewTunnels(t *testing.T) {
	h, handler := startDrainableProxy(t)
	openEchoingTunnel(t, h, "u1", []byte("keeps the drain waiting"))
	drainInBackground(handler, 5*time.Second)

	deadline := time.Now().Add(2 * time.Second)
	for {
		probe, response := sendRequest(t, h.proxyAddr, connectLine, validAuthHeader("u2"))
		probe.Close()
		if response.StatusCode == http.StatusServiceUnavailable {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("status %d for a new tunnel while draining, want 503", response.StatusCode)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
