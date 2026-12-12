package proxy

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func startEchoServer(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				io.Copy(conn, conn)
			}()
		}
	}()
	return listener.Addr().String()
}

type harness struct {
	proxyAddr string
	usage     *Usage
	dialed    chan string
}

func startProxy(t *testing.T) harness {
	t.Helper()
	return startProxyWith(t, func(*Handler) {})
}

func startProxyWith(t *testing.T, configure func(*Handler)) harness {
	t.Helper()
	echoAddr := startEchoServer(t)
	dialed := make(chan string, 8)
	usage := NewUsage()
	handler := &Handler{
		Secret: testSecret,
		Allow:  NewAllowlist([]string{"allowed.test"}),
		Usage:  usage,
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialed <- addr
			return net.Dial("tcp", echoAddr)
		},
	}
	configure(handler)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return harness{proxyAddr: server.Listener.Addr().String(), usage: usage, dialed: dialed}
}

func validAuthHeader(userID string) string {
	cred := Issue(testSecret, userID, "member", time.Now().Add(time.Minute))
	token := base64.StdEncoding.EncodeToString([]byte(cred.Username + ":" + cred.Password))
	return "Proxy-Authorization: Basic " + token + "\r\n"
}

func sendRequest(t *testing.T, proxyAddr, requestLine, extraHeaders string) (net.Conn, *http.Response) {
	t.Helper()
	conn, err := net.Dial("tcp", proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(conn, "%s\r\nHost: allowed.test\r\n%s\r\n", requestLine, extraHeaders)
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	return conn, response
}

func TestConnectWithoutCredentialsAsksForProxyAuth(t *testing.T) {
	h := startProxy(t)

	_, response := sendRequest(t, h.proxyAddr, "CONNECT www.allowed.test:443 HTTP/1.1", "")

	if response.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("status %d, want 407", response.StatusCode)
	}
	if response.Header.Get("Proxy-Authenticate") == "" {
		t.Fatal("missing Proxy-Authenticate header")
	}
}

func TestConnectWithBadCredentialsIsRefused(t *testing.T) {
	h := startProxy(t)
	token := base64.StdEncoding.EncodeToString([]byte("u1.member.9999999999:wrong"))

	_, response := sendRequest(t, h.proxyAddr, "CONNECT www.allowed.test:443 HTTP/1.1",
		"Proxy-Authorization: Basic "+token+"\r\n")

	if response.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("status %d, want 407", response.StatusCode)
	}
}

func TestConnectToHostOutsideAllowlistIsForbiddenAndNeverDialed(t *testing.T) {
	h := startProxy(t)

	_, response := sendRequest(t, h.proxyAddr, "CONNECT example.com:443 HTTP/1.1", validAuthHeader("u1"))

	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("status %d, want 403", response.StatusCode)
	}
	if len(h.dialed) != 0 {
		t.Fatal("proxy dialed a host outside the allowlist")
	}
}

func TestConnectToPortOtherThan443IsForbidden(t *testing.T) {
	h := startProxy(t)

	_, response := sendRequest(t, h.proxyAddr, "CONNECT www.allowed.test:22 HTTP/1.1", validAuthHeader("u1"))

	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("status %d, want 403", response.StatusCode)
	}
}

func TestPlainHTTPRequestIsRejected(t *testing.T) {
	h := startProxy(t)

	_, response := sendRequest(t, h.proxyAddr, "GET http://www.allowed.test/ HTTP/1.1", validAuthHeader("u1"))

	if response.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status %d, want 405", response.StatusCode)
	}
}

func TestAllowedConnectTunnelsBytesAndCountsUsage(t *testing.T) {
	h := startProxy(t)

	conn, response := sendRequest(t, h.proxyAddr, "CONNECT www.allowed.test:443 HTTP/1.1", validAuthHeader("u1"))
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200", response.StatusCode)
	}
	if addr := <-h.dialed; addr != "www.allowed.test:443" {
		t.Fatalf("dialed %q", addr)
	}

	payload := []byte("hello through the tunnel")
	if _, err := conn.Write(payload); err != nil {
		t.Fatal(err)
	}
	echoed := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, echoed); err != nil {
		t.Fatal(err)
	}
	if string(echoed) != string(payload) {
		t.Fatalf("echoed %q", echoed)
	}

	want := int64(2 * len(payload))
	deadline := time.Now().Add(2 * time.Second)
	for h.usage.Snapshot()["u1"] != want && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := h.usage.Snapshot()["u1"]; got != want {
		t.Fatalf("usage for u1 = %d, want %d", got, want)
	}
}

func TestUsageDrainReturnsCountsAndResetsThem(t *testing.T) {
	usage := NewUsage()
	usage.Add("u1", 10)
	usage.Add("u1", 5)
	usage.Add("u2", 7)

	drained := usage.Drain()

	if drained["u1"] != 15 || drained["u2"] != 7 {
		t.Fatalf("drained %v", drained)
	}
	if len(usage.Snapshot()) != 0 {
		t.Fatal("usage not reset after Drain")
	}
}
