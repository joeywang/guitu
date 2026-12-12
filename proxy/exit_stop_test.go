package proxy

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

func stopInBackground(server *http.Server, wait time.Duration) <-chan error {
	result := make(chan error, 1)
	go func() { result <- StopServer(server, wait) }()
	return result
}

func TestStopServerLetsAnOpenExitStreamFinish(t *testing.T) {
	exit, server := startExitOn(t, nil, newTunnelCerts(t), startEchoServer(t), nil)
	stream, err := dialThroughExit(t, exit.entryDialer(t), "www.allowed.test:443")
	if err != nil {
		t.Fatal(err)
	}
	expectEcho(t, stream, "before the stop")

	stopped := stopInBackground(server.Config, 5*time.Second)
	select {
	case err := <-stopped:
		t.Fatalf("StopServer returned %v with a stream still open", err)
	case <-time.After(100 * time.Millisecond):
	}
	expectEcho(t, stream, "during the stop")
	stream.Close()

	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("StopServer = %v, want nil once the stream ended", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("StopServer did not return after the last stream ended")
	}
}

func TestStopServerCutsExitStreamsStillOpenAtTheDeadline(t *testing.T) {
	exit, server := startExitOn(t, nil, newTunnelCerts(t), startEchoServer(t), nil)
	stream, err := dialThroughExit(t, exit.entryDialer(t), "www.allowed.test:443")
	if err != nil {
		t.Fatal(err)
	}
	expectEcho(t, stream, "before the stop")

	err = StopServer(server.Config, 100*time.Millisecond)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("StopServer = %v, want the deadline error", err)
	}
	read := make(chan error, 1)
	go func() {
		_, err := stream.Read(make([]byte, 1))
		read <- err
	}()
	select {
	case err := <-read:
		if err == nil {
			t.Fatal("read data from a stream the stop should have cut")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stream still open after the stop's deadline")
	}
}
