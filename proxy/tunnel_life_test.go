package proxy

import (
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

func authHeaderExpiringAt(userID string, expiresAt time.Time) string {
	cred := Issue(testSecret, userID, "member", expiresAt)
	token := base64.StdEncoding.EncodeToString([]byte(cred.Username + ":" + cred.Password))
	return "Proxy-Authorization: Basic " + token + "\r\n"
}

func expectClosedByNode(t *testing.T, conn net.Conn, within time.Duration) {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(within))
	_, err := conn.Read(make([]byte, 1))
	if err == nil {
		t.Fatal("read data from a tunnel that should have been closed")
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("tunnel still open after %s", within)
	}
}

func TestTunnelEndsShortlyAfterItsCredentialExpiresAndFreesItsSlot(t *testing.T) {
	expiresAt := time.Now().Add(time.Hour).Truncate(time.Second)
	h := startProxyWith(t, func(handler *Handler) {
		handler.MaxTunnels = 1
		handler.ExpiryGrace = 50 * time.Millisecond
		handler.Now = func() time.Time { return expiresAt.Add(-100 * time.Millisecond) }
	})
	conn, response := sendRequest(t, h.proxyAddr, connectLine, authHeaderExpiringAt("u1", expiresAt))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200", response.StatusCode)
	}

	expectClosedByNode(t, conn, 2*time.Second)

	deadline := time.Now().Add(2 * time.Second)
	for {
		_, next := sendRequest(t, h.proxyAddr, connectLine, authHeaderExpiringAt("u2", expiresAt))
		if next.StatusCode == http.StatusOK {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("slot never freed, last status %d", next.StatusCode)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTunnelThatCarriesNothingIsClosedAfterTheIdleLimit(t *testing.T) {
	h := startProxyWith(t, func(handler *Handler) { handler.MaxIdle = 100 * time.Millisecond })
	conn, response := sendRequest(t, h.proxyAddr, connectLine, validAuthHeader("u1"))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200", response.StatusCode)
	}

	expectClosedByNode(t, conn, 2*time.Second)
}

func TestTunnelInUseOutlivesTheIdleLimit(t *testing.T) {
	idle := 300 * time.Millisecond
	h := startProxyWith(t, func(handler *Handler) { handler.MaxIdle = idle })
	conn, _ := sendRequest(t, h.proxyAddr, connectLine, validAuthHeader("u1"))

	payload := []byte("ping")
	echoed := make([]byte, len(payload))
	started := time.Now()
	for time.Since(started) < 3*idle {
		if _, err := conn.Write(payload); err != nil {
			t.Fatalf("write after %s: %v", time.Since(started), err)
		}
		if _, err := io.ReadFull(conn, echoed); err != nil {
			t.Fatalf("read after %s: %v", time.Since(started), err)
		}
		time.Sleep(idle / 6)
	}
}
