package proxy

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type tunnelCerts struct {
	caPath                    string
	exitCert, exitKey         string
	entryCert, entryKey       string
	strangerCert, strangerKey string
}

func writePEM(t *testing.T, path, blockType string, der []byte) {
	t.Helper()
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
}

type authority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newAuthority(t *testing.T, dir, name string) (authority, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name+".pem")
	writePEM(t, path, "CERTIFICATE", der)
	return authority{cert: cert, key: key}, path
}

func (a authority) issue(t *testing.T, dir, name string) (certPath, keyPath string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, a.cert, &key.PublicKey, a.key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPath = filepath.Join(dir, name+".pem")
	keyPath = filepath.Join(dir, name+".key")
	writePEM(t, certPath, "CERTIFICATE", der)
	writePEM(t, keyPath, "EC PRIVATE KEY", keyDER)
	return certPath, keyPath
}

func newTunnelCerts(t *testing.T) tunnelCerts {
	t.Helper()
	dir := t.TempDir()
	ours, caPath := newAuthority(t, dir, "guitu-ca")
	other, _ := newAuthority(t, dir, "other-ca")
	certs := tunnelCerts{caPath: caPath}
	certs.exitCert, certs.exitKey = ours.issue(t, dir, "exit")
	certs.entryCert, certs.entryKey = ours.issue(t, dir, "entry")
	certs.strangerCert, certs.strangerKey = other.issue(t, dir, "stranger")
	return certs
}

type exitHarness struct {
	addr        string
	certs       tunnelCerts
	dialed      chan string
	connections *atomic.Int32
}

// startExit runs an exit node whose destination dial lands on destinationAddr.
func startExit(t *testing.T, destinationAddr string, configureTLS func(*tls.Config)) exitHarness {
	t.Helper()
	exit, _ := startExitOn(t, nil, newTunnelCerts(t), destinationAddr, configureTLS)
	return exit
}

// startExitOn runs an exit node on listener, or on a fresh port when listener is nil.
func startExitOn(t *testing.T, listener net.Listener, certs tunnelCerts, destinationAddr string, configureTLS func(*tls.Config)) (exitHarness, *httptest.Server) {
	t.Helper()
	dialed := make(chan string, 16)
	handler := &ExitHandler{
		Allow: NewAllowlist([]string{"allowed.test"}),
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialed <- addr
			return net.Dial("tcp", destinationAddr)
		},
	}
	serverTLS, err := ExitServerTLS(certs.exitCert, certs.exitKey, certs.caPath)
	if err != nil {
		t.Fatal(err)
	}
	if configureTLS != nil {
		configureTLS(serverTLS)
	}
	connections := &atomic.Int32{}
	server := httptest.NewUnstartedServer(handler)
	server.EnableHTTP2 = true
	server.TLS = serverTLS
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	if listener != nil {
		server.Listener.Close()
		server.Listener = listener
	}
	server.StartTLS()
	t.Cleanup(server.Close)
	return exitHarness{addr: server.Listener.Addr().String(), certs: certs, dialed: dialed, connections: connections}, server
}

func (e exitHarness) entryTLS(t *testing.T) *tls.Config {
	t.Helper()
	clientTLS, err := EntryClientTLS(e.certs.entryCert, e.certs.entryKey, e.certs.caPath)
	if err != nil {
		t.Fatal(err)
	}
	return clientTLS
}

// serveExit runs handler as an exit node with the exit certificate from certs.
func serveExit(t *testing.T, certs tunnelCerts, handler *ExitHandler) (exitHarness, *httptest.Server) {
	t.Helper()
	handler.Allow = NewAllowlist([]string{"allowed.test"})
	serverTLS, err := ExitServerTLS(certs.exitCert, certs.exitKey, certs.caPath)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.EnableHTTP2 = true
	server.TLS = serverTLS
	server.StartTLS()
	t.Cleanup(server.Close)
	return exitHarness{addr: server.Listener.Addr().String(), certs: certs}, server
}

// startSlowSiteExit runs an exit whose dial to every site hangs until the exit gives up on it.
func startSlowSiteExit(t *testing.T, certs tunnelCerts, dialTimeout time.Duration) string {
	t.Helper()
	exit, _ := serveExit(t, certs, &ExitHandler{
		DialTimeout: dialTimeout,
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})
	return exit.addr
}

// startHangingUpExit accepts connections and drops each at once, counting them.
func startHangingUpExit(t *testing.T) (addr string, accepted *atomic.Int32) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	accepted = &atomic.Int32{}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			conn.Close()
		}
	}()
	return listener.Addr().String(), accepted
}

func TestTunnelOpensAgainAfterTheExitRestarts(t *testing.T) {
	echo := startEchoServer(t)
	certs := newTunnelCerts(t)
	first, server := startExitOn(t, nil, certs, echo, nil)
	dialer := first.entryDialer(t)
	before, err := dialThroughExit(t, dialer, "www.allowed.test:443")
	if err != nil {
		t.Fatal(err)
	}
	expectEcho(t, before, "before the restart")

	server.CloseClientConnections()
	server.Close()
	if _, err := before.Read(make([]byte, 1)); err == nil {
		t.Fatal("a tunnel survived its exit going away")
	}
	listener, err := net.Listen("tcp", first.addr)
	if err != nil {
		t.Fatal(err)
	}
	startExitOn(t, listener, certs, echo, nil)

	after, err := dialThroughExit(t, dialer, "www.allowed.test:443")

	if err != nil {
		t.Fatalf("no tunnel after the exit came back: %v", err)
	}
	expectEcho(t, after, "after the restart")
}

func TestEntryMovesToTheNextExitWhenTheFirstIsDown(t *testing.T) {
	down, _ := startHangingUpExit(t)
	live := startExit(t, startEchoServer(t), nil)
	pool := NewExitPool([]string{down, live.addr}, live.entryTLS(t))
	t.Cleanup(pool.Close)

	conn, err := pool.DialContext(context.Background(), "tcp", "www.allowed.test:443")

	if err != nil {
		t.Fatalf("no tunnel although the second exit is up: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	expectEcho(t, conn, "through the second exit")
}

func TestEntryStaysOnTheExitThatWorked(t *testing.T) {
	down, accepted := startHangingUpExit(t)
	live := startExit(t, startEchoServer(t), nil)
	pool := NewExitPool([]string{down, live.addr}, live.entryTLS(t))
	t.Cleanup(pool.Close)
	first, err := pool.DialContext(context.Background(), "tcp", "www.allowed.test:443")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { first.Close() })
	triedDown := accepted.Load()

	second, err := pool.DialContext(context.Background(), "tcp", "www.allowed.test:443")

	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { second.Close() })
	if accepted.Load() != triedDown {
		t.Fatal("the entry went back to the exit that had just failed")
	}
}

func TestEntryReturnsToTheFirstExitOnceItIsBack(t *testing.T) {
	echo := startEchoServer(t)
	second := startExit(t, echo, nil)
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	firstAddr := reserved.Addr().String()
	reserved.Close()
	pool := NewExitPool([]string{firstAddr, second.addr}, second.entryTLS(t))
	pool.RecheckEvery = 10 * time.Millisecond
	t.Cleanup(pool.Close)
	if _, err := dialThroughPool(t, pool); err != nil {
		t.Fatal(err)
	}
	<-second.dialed

	listener, err := net.Listen("tcp", firstAddr)
	if err != nil {
		t.Fatal(err)
	}
	first, _ := startExitOn(t, listener, second.certs, echo, nil)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := dialThroughPool(t, pool); err != nil {
			t.Fatal(err)
		}
		select {
		case <-first.dialed:
			return
		case <-second.dialed:
			time.Sleep(20 * time.Millisecond)
		}
	}
	t.Fatal("tunnels stayed on the second exit after the first came back")
}

func TestCheckingAnExitThatIsStillDownDelaysNoTunnel(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { silent.Close() })
	live := startExit(t, startEchoServer(t), nil)
	pool := NewExitPool([]string{silent.Addr().String(), live.addr}, live.entryTLS(t))
	pool.RecheckEvery = time.Millisecond
	for _, dialer := range pool.dialers {
		dialer.OpenTimeout = time.Second
	}
	t.Cleanup(pool.Close)
	if _, err := dialThroughPool(t, pool); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 5; i++ {
		time.Sleep(5 * time.Millisecond)
		started := time.Now()
		if _, err := dialThroughPool(t, pool); err != nil {
			t.Fatal(err)
		}
		if waited := time.Since(started); waited > 500*time.Millisecond {
			t.Fatalf("a tunnel waited %v on the exit that is down", waited)
		}
	}
}

func TestCheckSaysWhichExitsAnswerAndWhichIsInUse(t *testing.T) {
	down, _ := startHangingUpExit(t)
	live := startExit(t, startEchoServer(t), nil)
	pool := NewExitPool([]string{down, live.addr}, live.entryTLS(t))
	t.Cleanup(pool.Close)

	health := pool.Check()

	want := []ExitHealth{
		{Exit: down, Reachable: false, InUse: false},
		{Exit: live.addr, Reachable: true, InUse: true},
	}
	if !slices.Equal(health, want) {
		t.Fatalf("health %+v, want %+v", health, want)
	}
}

func TestCheckMovesOffADeadExitBeforeAnyTunnelFindsOut(t *testing.T) {
	echo := startEchoServer(t)
	first, firstServer := startExitOn(t, nil, newTunnelCerts(t), echo, nil)
	second, _ := startExitOn(t, nil, first.certs, echo, nil)
	pool := NewExitPool([]string{first.addr, second.addr}, first.entryTLS(t))
	t.Cleanup(pool.Close)
	if _, err := dialThroughPool(t, pool); err != nil {
		t.Fatal(err)
	}
	<-first.dialed
	firstServer.CloseClientConnections()
	firstServer.Close()

	health := pool.Check()

	if health[0].Reachable || health[0].InUse || !health[1].InUse {
		t.Fatalf("health after the first exit died: %+v", health)
	}
}

func TestCheckWithEveryExitDownKeepsTheExitInUse(t *testing.T) {
	downA, _ := startHangingUpExit(t)
	downB, _ := startHangingUpExit(t)
	live := startExit(t, startEchoServer(t), nil)
	pool := NewExitPool([]string{downA, downB}, live.entryTLS(t))
	t.Cleanup(pool.Close)

	health := pool.Check()

	want := []ExitHealth{{Exit: downA, InUse: true}, {Exit: downB}}
	if !slices.Equal(health, want) {
		t.Fatalf("health %+v, want %+v", health, want)
	}
}

func TestExitHealthIsReportedToTheAPIUnderTheNodeToken(t *testing.T) {
	var gotToken string
	var gotBody map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("Authorization")
		json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(api.Close)
	reporter := ExitReporter{URL: api.URL, Token: "node-token", Node: "uk1"}

	err := reporter.Send(context.Background(), []ExitHealth{{Exit: "cn1:8443", Reachable: true, InUse: true}})

	if err != nil {
		t.Fatal(err)
	}
	if gotToken != "Bearer node-token" {
		t.Fatalf("authorization %q", gotToken)
	}
	exits, _ := gotBody["exits"].([]any)
	if gotBody["node"] != "uk1" || len(exits) != 1 {
		t.Fatalf("body %v", gotBody)
	}
	exit, _ := exits[0].(map[string]any)
	if exit["exit"] != "cn1:8443" || exit["reachable"] != true || exit["in_use"] != true {
		t.Fatalf("exit %v", exit)
	}
}

func TestARefusedExitReportIsAnError(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(api.Close)
	reporter := ExitReporter{URL: api.URL, Token: "wrong", Node: "uk1"}

	if err := reporter.Send(context.Background(), nil); err == nil {
		t.Fatal("a refused report was taken as sent")
	}
}

func dialThroughPool(t *testing.T, pool *ExitPool) (net.Conn, error) {
	t.Helper()
	conn, err := pool.DialContext(context.Background(), "tcp", "www.allowed.test:443")
	if err == nil {
		t.Cleanup(func() { conn.Close() })
	}
	return conn, err
}

func TestARefusalFromOneExitIsNotTakenToTheNext(t *testing.T) {
	echo := startEchoServer(t)
	first := startExit(t, echo, nil)
	second, _ := startExitOn(t, nil, first.certs, echo, nil)
	pool := NewExitPool([]string{first.addr, second.addr}, first.entryTLS(t))
	t.Cleanup(pool.Close)

	_, err := pool.DialContext(context.Background(), "tcp", "example.com:443")

	if !errors.Is(err, ErrExitRefused) {
		t.Fatalf("error %v, want a refusal", err)
	}
	if got := second.connections.Load(); got != 0 {
		t.Fatalf("the refused tunnel was offered to the second exit (%d connections)", got)
	}
}

func TestEveryExitDownFailsTheDial(t *testing.T) {
	downA, _ := startHangingUpExit(t)
	downB, _ := startHangingUpExit(t)
	live := startExit(t, startEchoServer(t), nil)
	pool := NewExitPool([]string{downA, downB}, live.entryTLS(t))
	t.Cleanup(pool.Close)

	_, err := pool.DialContext(context.Background(), "tcp", "www.allowed.test:443")

	if err == nil {
		t.Fatal("a tunnel opened with every exit down")
	}
}

func (e exitHarness) entryDialer(t *testing.T) *ExitDialer {
	t.Helper()
	clientTLS, err := EntryClientTLS(e.certs.entryCert, e.certs.entryKey, e.certs.caPath)
	if err != nil {
		t.Fatal(err)
	}
	dialer := NewExitDialer(e.addr, clientTLS)
	t.Cleanup(dialer.Close)
	return dialer
}

func dialThroughExit(t *testing.T, dialer *ExitDialer, addr string) (net.Conn, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err == nil {
		t.Cleanup(func() { conn.Close() })
	}
	return conn, err
}

func expectEcho(t *testing.T, conn io.ReadWriter, payload string) {
	t.Helper()
	if _, err := conn.Write([]byte(payload)); err != nil {
		t.Fatal(err)
	}
	echoed := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, echoed); err != nil {
		t.Fatal(err)
	}
	if string(echoed) != payload {
		t.Fatalf("echoed %q, want %q", echoed, payload)
	}
}

func TestBrowserBytesCrossEntryAndExitAndComeBack(t *testing.T) {
	exit := startExit(t, startEchoServer(t), nil)
	dialer := exit.entryDialer(t)
	entry := startProxyWith(t, func(h *Handler) { h.Dial = dialer.DialContext })

	conn, response := sendRequest(t, entry.proxyAddr, "CONNECT www.allowed.test:443 HTTP/1.1", validAuthHeader("u1"))

	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200", response.StatusCode)
	}
	if addr := <-exit.dialed; addr != "www.allowed.test:443" {
		t.Fatalf("exit dialed %q", addr)
	}
	expectEcho(t, conn, "hello across two hops")
}

func TestManyTunnelsShareOneConnectionToTheExit(t *testing.T) {
	exit := startExit(t, startEchoServer(t), nil)
	dialer := exit.entryDialer(t)

	for i := 0; i < 5; i++ {
		conn, err := dialThroughExit(t, dialer, "www.allowed.test:443")
		if err != nil {
			t.Fatal(err)
		}
		expectEcho(t, conn, "stream")
	}

	if got := exit.connections.Load(); got != 1 {
		t.Fatalf("exit accepted %d connections for 5 tunnels, want 1", got)
	}
}

func TestExitRefusesAnEntryWithoutACertificate(t *testing.T) {
	exit := startExit(t, startEchoServer(t), nil)
	pool := x509.NewCertPool()
	caPEM, err := os.ReadFile(exit.certs.caPath)
	if err != nil {
		t.Fatal(err)
	}
	pool.AppendCertsFromPEM(caPEM)
	dialer := NewExitDialer(exit.addr, &tls.Config{RootCAs: pool})
	t.Cleanup(dialer.Close)

	_, err = dialThroughExit(t, dialer, "www.allowed.test:443")

	if err == nil {
		t.Fatal("a caller with no certificate opened a tunnel")
	}
	if len(exit.dialed) != 0 {
		t.Fatal("exit dialed for a caller with no certificate")
	}
}

func TestExitRefusesACertificateFromAnotherAuthority(t *testing.T) {
	exit := startExit(t, startEchoServer(t), nil)
	clientTLS, err := EntryClientTLS(exit.certs.strangerCert, exit.certs.strangerKey, exit.certs.caPath)
	if err != nil {
		t.Fatal(err)
	}
	dialer := NewExitDialer(exit.addr, clientTLS)
	t.Cleanup(dialer.Close)

	_, err = dialThroughExit(t, dialer, "www.allowed.test:443")

	if err == nil {
		t.Fatal("a certificate from another authority opened a tunnel")
	}
	if len(exit.dialed) != 0 {
		t.Fatal("exit dialed for a certificate from another authority")
	}
}

func TestExitHandlerRefusesWhenTheServerDidNotVerifyTheCaller(t *testing.T) {
	exit := startExit(t, startEchoServer(t), func(config *tls.Config) { config.ClientAuth = tls.NoClientCert })
	dialer := exit.entryDialer(t)

	_, err := dialThroughExit(t, dialer, "www.allowed.test:443")

	if err == nil {
		t.Fatal("exit carried a tunnel for a caller it never verified")
	}
	if len(exit.dialed) != 0 {
		t.Fatal("exit dialed for a caller it never verified")
	}
}

func TestExitRefusesAHostOutsideItsOwnAllowlist(t *testing.T) {
	exit := startExit(t, startEchoServer(t), nil)
	dialer := exit.entryDialer(t)

	_, err := dialThroughExit(t, dialer, "example.com:443")

	if err == nil {
		t.Fatal("exit opened a tunnel to a host outside its allowlist")
	}
	if len(exit.dialed) != 0 {
		t.Fatal("exit dialed a host outside its allowlist")
	}
}

func TestExitRefusesAPortOtherThan443(t *testing.T) {
	exit := startExit(t, startEchoServer(t), nil)
	dialer := exit.entryDialer(t)

	_, err := dialThroughExit(t, dialer, "www.allowed.test:22")

	if err == nil {
		t.Fatal("exit opened a tunnel to port 22")
	}
	if len(exit.dialed) != 0 {
		t.Fatal("exit dialed port 22")
	}
}

// startRecordingDestination accepts one connection, reads it to the end, reports how the read
// ended, then answers "done".
func startRecordingDestination(t *testing.T) (addr string, readEnded chan error) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	readEnded = make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, err = io.Copy(io.Discard, conn)
		readEnded <- err
		conn.Write([]byte("done"))
	}()
	return listener.Addr().String(), readEnded
}

func TestHalfCloseReachesTheDestinationAndItsAnswerStillComesBack(t *testing.T) {
	destination, readEnded := startRecordingDestination(t)
	exit := startExit(t, destination, nil)
	conn, err := dialThroughExit(t, exit.entryDialer(t), "www.allowed.test:443")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte("request")); err != nil {
		t.Fatal(err)
	}

	closeWrite(conn)

	select {
	case <-readEnded:
	case <-time.After(5 * time.Second):
		t.Fatal("the destination never saw the end of the request")
	}
	answer, err := io.ReadAll(conn)
	if err != nil {
		t.Fatal(err)
	}
	if string(answer) != "done" {
		t.Fatalf("answer %q, want %q", answer, "done")
	}
}

// closeRecordingConn reports a full Close and keeps CloseWrite, so a half close is not mistaken for one.
type closeRecordingConn struct {
	*net.TCPConn
	closed    chan struct{}
	closeOnce sync.Once
}

func (c *closeRecordingConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return c.TCPConn.Close()
}

// startSilentDestination accepts connections and holds them open without a byte or a close.
func startSilentDestination(t *testing.T) string {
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
			t.Cleanup(func() { conn.Close() })
			go io.Copy(io.Discard, conn)
		}
	}()
	return listener.Addr().String()
}

// openTunnelToSilentDestination opens a tunnel whose destination never sends or closes, and
// returns the exit's side of the destination connection.
func openTunnelToSilentDestination(t *testing.T) (net.Conn, *closeRecordingConn, *httptest.Server) {
	t.Helper()
	destination := startSilentDestination(t)
	toDestination := make(chan *closeRecordingConn, 1)
	exit, server := serveExit(t, newTunnelCerts(t), &ExitHandler{
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := net.Dial("tcp", destination)
			if err != nil {
				return nil, err
			}
			recording := &closeRecordingConn{TCPConn: conn.(*net.TCPConn), closed: make(chan struct{})}
			toDestination <- recording
			return recording, nil
		},
	})
	conn, err := dialThroughExit(t, exit.entryDialer(t), "www.allowed.test:443")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte("request")); err != nil {
		t.Fatal(err)
	}
	return conn, <-toDestination, server
}

func expectClosed(t *testing.T, destination *closeRecordingConn, after string) {
	t.Helper()
	select {
	case <-destination.closed:
	case <-time.After(5 * time.Second):
		t.Fatalf("the exit kept a silent destination open after %s", after)
	}
}

func TestExitDropsASilentDestinationWhenTheEntryEndsTheTunnel(t *testing.T) {
	conn, destination, _ := openTunnelToSilentDestination(t)

	conn.Close()

	expectClosed(t, destination, "the entry ended the tunnel")
}

func TestExitDropsASilentDestinationWhenTheConnectionBetweenNodesDies(t *testing.T) {
	_, destination, server := openTunnelToSilentDestination(t)

	server.CloseClientConnections()

	expectClosed(t, destination, "the connection between the nodes died")
}

func TestExitThatIsDownFailsTheDialQuickly(t *testing.T) {
	exit := startExit(t, startEchoServer(t), nil)
	clientTLS, err := EntryClientTLS(exit.certs.entryCert, exit.certs.entryKey, exit.certs.caPath)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	silent := listener.Addr().String()
	t.Cleanup(func() { listener.Close() })
	dialer := NewExitDialer(silent, clientTLS)
	dialer.OpenTimeout = 200 * time.Millisecond
	t.Cleanup(dialer.Close)

	started := time.Now()
	_, err = dialer.DialContext(context.Background(), "tcp", "www.allowed.test:443")

	if err == nil {
		t.Fatal("a dial to a silent exit succeeded")
	}
	if waited := time.Since(started); waited > 3*time.Second {
		t.Fatalf("dial took %v to give up", waited)
	}
}

func TestASlowSiteIsARefusalAndKeepsTheExitInUse(t *testing.T) {
	certs := newTunnelCerts(t)
	// Keep the site delay longer than the opening budget, but allow a real
	// localhost TLS handshake to finish even on a busy race-test runner.
	const openBudget = time.Second
	slow := startSlowSiteExit(t, certs, openBudget+500*time.Millisecond)
	second, _ := startExitOn(t, nil, certs, startEchoServer(t), nil)
	pool := NewExitPool([]string{slow, second.addr}, second.entryTLS(t))
	for _, dialer := range pool.dialers {
		dialer.OpenTimeout = openBudget
	}
	t.Cleanup(pool.Close)

	conn, err := pool.DialContext(context.Background(), "tcp", "www.allowed.test:443")

	if conn != nil {
		conn.Close()
	}
	if !errors.Is(err, ErrExitRefused) {
		t.Fatalf("a slow site was not reported as a refusal: %v", err)
	}
	select {
	case <-second.dialed:
		t.Fatal("the tunnel was tried again on the next exit")
	default:
	}
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if pool.preferred != 0 {
		t.Fatalf("tunnels moved to exit %d because of a slow site", pool.preferred)
	}
}

func TestAnExitThatNeverAnswersStillFailsOver(t *testing.T) {
	certs := newTunnelCerts(t)
	stuck := startSlowSiteExit(t, certs, time.Minute)
	second, _ := startExitOn(t, nil, certs, startEchoServer(t), nil)
	pool := NewExitPool([]string{stuck, second.addr}, second.entryTLS(t))
	// Only the silent exit needs a shortened deadline. Give the healthy
	// fallback its normal handshake budget under race instrumentation.
	pool.dialers[0].AnswerTimeout = 200 * time.Millisecond
	t.Cleanup(pool.Close)

	conn, err := pool.DialContext(context.Background(), "tcp", "www.allowed.test:443")

	if err != nil {
		t.Fatalf("no tunnel although the second exit is up: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	expectEcho(t, conn, "through the second exit")
}

func TestAnAnswerThatLosesTheRaceWithTheTimerIsATimeout(t *testing.T) {
	exit := startExit(t, startEchoServer(t), nil)
	dialer := exit.entryDialer(t)
	dialer.AnswerTimeout = 50 * time.Millisecond
	dialer.answered = func() { time.Sleep(200 * time.Millisecond) }

	conn, err := dialer.DialContext(context.Background(), "tcp", "www.allowed.test:443")

	if err == nil {
		conn.Close()
		t.Fatal("a tunnel was returned after its answer timer had already cancelled it")
	}
	if errors.Is(err, ErrExitRefused) {
		t.Fatalf("a timeout was reported as a refusal: %v", err)
	}
}

func TestParseExitsTrimsEachExit(t *testing.T) {
	exits, err := ParseExits(" a.example:8443, b.example:8443 ")

	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.example:8443", "b.example:8443"}; !slices.Equal(exits, want) {
		t.Fatalf("exits %q, want %q", exits, want)
	}
}

func TestParseExitsRefusesAListItCannotDial(t *testing.T) {
	for _, list := range []string{"", " ", "a.example:8443,", ",a.example:8443", "a.example:8443,,b.example:8443", "a.example", "a.example:"} {
		if exits, err := ParseExits(list); err == nil {
			t.Errorf("ParseExits(%q) = %q, want an error", list, exits)
		}
	}
}

func TestEntryClosesConnectionsToAnExitThatNeverFinishesTheHandshake(t *testing.T) {
	exit := startExit(t, startEchoServer(t), nil)
	clientTLS, err := EntryClientTLS(exit.certs.entryCert, exit.certs.entryKey, exit.certs.caPath)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	accepted := make(chan net.Conn, 16)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted <- conn
		}
	}()
	dialer := NewExitDialer(listener.Addr().String(), clientTLS)
	dialer.OpenTimeout = 100 * time.Millisecond
	t.Cleanup(dialer.Close)

	const attempts = 3
	for range attempts {
		if _, err := dialer.DialContext(context.Background(), "tcp", "www.allowed.test:443"); err == nil {
			t.Fatal("a dial to an exit that never finishes the handshake succeeded")
		}
		if dialer.reachable() {
			t.Fatal("an exit that never finishes the handshake was reported reachable")
		}
	}

	for i := range 2 * attempts {
		var conn net.Conn
		select {
		case conn = <-accepted:
		case <-time.After(2 * time.Second):
			t.Fatalf("only %d of %d connection attempts reached the exit", i, 2*attempts)
		}
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, err := io.Copy(io.Discard, conn)
		conn.Close()
		if errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("connection attempt %d is still open after the entry gave up", i+1)
		}
	}
}
