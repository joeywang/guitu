package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"guitu/proxy"
)

var stopTestSecret = []byte("stop-test-secret")

func listenEcho(t *testing.T) string {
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

func openTunnelThrough(t *testing.T, proxyAddr string, payload []byte) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	cred := proxy.Issue(stopTestSecret, "u1", "member", time.Now().Add(time.Minute))
	token := base64.StdEncoding.EncodeToString([]byte(cred.Username + ":" + cred.Password))
	fmt.Fprintf(conn, "CONNECT www.allowed.test:443 HTTP/1.1\r\nHost: www.allowed.test:443\r\nProxy-Authorization: Basic %s\r\n\r\n", token)
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200", response.StatusCode)
	}
	if _, err := conn.Write(payload); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(reader, make([]byte, len(payload))); err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestTheLastUsageReportNeverOverlapsAPeriodicOne(t *testing.T) {
	var running, overlaps, calls atomic.Int32
	flush := func(context.Context) error {
		if running.Add(1) > 1 {
			overlaps.Add(1)
		}
		calls.Add(1)
		time.Sleep(20 * time.Millisecond)
		running.Add(-1)
		return nil
	}
	reports := startUsageReports(flush, time.Millisecond)
	time.Sleep(30 * time.Millisecond)

	reports.last(context.Background())
	callsAtStop := calls.Load()
	time.Sleep(30 * time.Millisecond)

	if overlaps.Load() != 0 {
		t.Fatalf("%d reports ran alongside another", overlaps.Load())
	}
	if calls.Load() != callsAtStop {
		t.Fatal("a periodic report ran after the last one")
	}
	if callsAtStop < 2 {
		t.Fatalf("%d reports, want periodic ones and the last", callsAtStop)
	}
}

func TestStopGracefullyReportsTheUsageOfTunnelsItHadToCut(t *testing.T) {
	echoAddr := listenEcho(t)
	usage := proxy.NewUsage()
	handler := &proxy.Handler{
		Secret: stopTestSecret,
		Allow:  proxy.NewAllowlist([]string{"allowed.test"}),
		Usage:  usage,
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return net.Dial("tcp", echoAddr)
		},
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go server.Serve(listener)
	payload := []byte("counted before the stop")
	tunnel := openTunnelThrough(t, listener.Addr().String(), payload)

	var reported map[string]int64
	stopGracefully(server, handler, 100*time.Millisecond, func(context.Context) error {
		reported = usage.Drain()
		return nil
	})

	if got, want := reported["u1"], int64(2*len(payload)); got != want {
		t.Fatalf("last report carried %d bytes for u1, want %d", got, want)
	}
	tunnel.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	if _, err := io.ReadAll(tunnel); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("a tunnel is still open after the stop returned")
	}
	if conn, err := net.DialTimeout("tcp", listener.Addr().String(), time.Second); err == nil {
		conn.Close()
		t.Fatal("the node still accepts connections after stopping")
	}
}
