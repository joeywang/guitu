package proxy

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ExitDialer opens each tunnel as one stream on a shared connection to an exit node. Its
// DialContext fits Handler.Dial, which turns a node into an entry node.
type ExitDialer struct {
	// OpenTimeout bounds reaching the exit: the connection and its handshake.
	OpenTimeout time.Duration
	// AnswerTimeout bounds the wait for the exit's answer to a tunnel, which includes the exit's
	// own dial to the site, so it is longer than SiteDialTimeout.
	AnswerTimeout time.Duration

	exit      string
	tlsConfig *tls.Config
	transport *http.Transport
	// answered runs between the exit's answer and stopping the answer timer; tests use it to lose that race.
	answered func()
}

func NewExitDialer(exit string, tlsConfig *tls.Config) *ExitDialer {
	protocols := new(http.Protocols)
	protocols.SetHTTP2(true)
	d := &ExitDialer{
		OpenTimeout:   10 * time.Second,
		AnswerTimeout: 2 * SiteDialTimeout,
		exit:          exit,
		tlsConfig:     tlsConfig,
	}
	d.transport = &http.Transport{
		DialTLSContext: d.dialTLS,
		Protocols:      protocols,
		// Pings notice a dead line between nodes, which TCP alone can take minutes to report.
		HTTP2: &http.HTTP2Config{SendPingTimeout: 15 * time.Second, PingTimeout: 10 * time.Second},
	}
	return d
}

// dialTLS bounds the connection and its handshake by OpenTimeout, because the transport runs a
// dial on a context of its own that cancelling the request does not end.
func (d *ExitDialer) dialTLS(ctx context.Context, network, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, d.OpenTimeout)
	defer cancel()
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	raw, err := new(net.Dialer).DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	config := d.tlsConfig.Clone()
	if config.ServerName == "" {
		config.ServerName = host
	}
	config.NextProtos = []string{"h2"}
	conn := tls.Client(raw, config)
	if err := conn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, err
	}
	return conn, nil
}

func (d *ExitDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	ctx, cancel := context.WithCancel(ctx)
	opening := time.AfterFunc(d.AnswerTimeout, cancel)
	toExit, fromEntry := io.Pipe()
	request := &http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Scheme: "https", Host: d.exit},
		Host:   addr,
		Header: http.Header{},
		Body:   toExit,
	}
	response, err := d.transport.RoundTrip(request.WithContext(ctx))
	if d.answered != nil {
		d.answered()
	}
	if !opening.Stop() && err == nil {
		response.Body.Close()
		cancel()
		return nil, fmt.Errorf("exit %s gave no answer within %v: %w", d.exit, d.AnswerTimeout, context.DeadlineExceeded)
	}
	if err != nil {
		cancel()
		return nil, fmt.Errorf("opening a stream to exit %s: %w", d.exit, err)
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		cancel()
		return nil, fmt.Errorf("%w: exit %s, destination %s, %s", ErrExitRefused, d.exit, addr, response.Status)
	}
	return &exitStream{fromExit: response.Body, toExit: fromEntry, cancel: cancel, exit: d.exit}, nil
}

// reachable reports whether the exit completes the handshake and answers at all; any status counts.
func (d *ExitDialer) reachable() bool {
	ctx, cancel := context.WithTimeout(context.Background(), d.OpenTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+d.exit+"/", nil)
	if err != nil {
		return false
	}
	response, err := d.transport.RoundTrip(request)
	if err != nil {
		return false
	}
	response.Body.Close()
	return true
}

// Close drops the shared connection once no stream is using it.
func (d *ExitDialer) Close() {
	d.transport.CloseIdleConnections()
}

// ParseExits reads the -exit list, comma separated host:port entries in order of preference.
func ParseExits(list string) ([]string, error) {
	var exits []string
	for _, entry := range strings.Split(list, ",") {
		exit := strings.TrimSpace(entry)
		host, port, err := net.SplitHostPort(exit)
		if err != nil || host == "" || port == "" {
			return nil, fmt.Errorf("exit %q in %q is not host:port", exit, list)
		}
		exits = append(exits, exit)
	}
	return exits, nil
}

// ErrExitRefused marks an answer from the exit itself, as opposed to an exit that could not be reached.
var ErrExitRefused = errors.New("exit refused the tunnel")

// ExitPool sends tunnels to one of several exits: it stays on the exit that last worked and
// moves down the list when that one cannot be reached.
type ExitPool struct {
	// RecheckEvery is how often exits ahead of the one in use are checked, so tunnels return to them.
	RecheckEvery time.Duration

	dialers []*ExitDialer

	mu        sync.Mutex
	preferred int
	checking  bool
	checkedAt time.Time
}

func NewExitPool(exits []string, tlsConfig *tls.Config) *ExitPool {
	pool := &ExitPool{RecheckEvery: time.Minute}
	for _, exit := range exits {
		pool.dialers = append(pool.dialers, NewExitDialer(exit, tlsConfig.Clone()))
	}
	return pool
}

func (p *ExitPool) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	p.mu.Lock()
	start := p.preferred
	p.mu.Unlock()
	p.recheckEarlierExits()

	var failures []error
	for offset := range p.dialers {
		index := (start + offset) % len(p.dialers)
		conn, err := p.dialers[index].DialContext(ctx, network, addr)
		if err == nil {
			p.mu.Lock()
			if index != p.preferred && offset > 0 {
				p.preferred = index
				p.checkedAt = time.Now()
			}
			p.mu.Unlock()
			return conn, nil
		}
		// Another exit holds the same rules, so it would give the same answer.
		if errors.Is(err, ErrExitRefused) || ctx.Err() != nil {
			return nil, err
		}
		failures = append(failures, err)
	}
	return nil, fmt.Errorf("no exit could be reached: %w", errors.Join(failures...))
}

// ExitHealth is what an entry node knows about one of its exits after a check.
type ExitHealth struct {
	Exit      string `json:"exit"`
	Reachable bool   `json:"reachable"`
	// InUse marks the exit new tunnels go to.
	InUse bool `json:"in_use"`
}

// Check asks every exit whether it answers and makes the first one that does the exit in use,
// so tunnels leave a dead exit, and return to an earlier one, without any of them failing first.
// When none answers the exit in use stays.
func (p *ExitPool) Check() []ExitHealth {
	health := make([]ExitHealth, len(p.dialers))
	var checks sync.WaitGroup
	for index, dialer := range p.dialers {
		checks.Go(func() {
			health[index] = ExitHealth{Exit: dialer.exit, Reachable: dialer.reachable()}
		})
	}
	checks.Wait()

	p.mu.Lock()
	defer p.mu.Unlock()
	for index, exit := range health {
		if exit.Reachable {
			p.preferred = index
			break
		}
	}
	p.checkedAt = time.Now()
	health[p.preferred].InUse = true
	return health
}

// recheckEarlierExits starts a check, off the path of any tunnel, while an exit other than the first is in use.
func (p *ExitPool) recheckEarlierExits() {
	p.mu.Lock()
	due := p.preferred > 0 && !p.checking && time.Since(p.checkedAt) >= p.RecheckEvery
	if due {
		p.checking = true
	}
	p.mu.Unlock()
	if !due {
		return
	}
	go func() {
		p.Check()
		p.mu.Lock()
		p.checking = false
		p.mu.Unlock()
	}()
}

func (p *ExitPool) Close() {
	for _, dialer := range p.dialers {
		dialer.Close()
	}
}

type exitStream struct {
	fromExit io.ReadCloser
	toExit   *io.PipeWriter
	cancel   context.CancelFunc
	exit     string
}

func (s *exitStream) Read(p []byte) (int, error)  { return s.fromExit.Read(p) }
func (s *exitStream) Write(p []byte) (int, error) { return s.toExit.Write(p) }

func (s *exitStream) CloseWrite() error { return s.toExit.Close() }

func (s *exitStream) Close() error {
	s.toExit.Close()
	s.cancel()
	return s.fromExit.Close()
}

type streamAddr string

func (a streamAddr) Network() string { return "guitu-tunnel" }
func (a streamAddr) String() string  { return string(a) }

func (s *exitStream) LocalAddr() net.Addr  { return streamAddr("entry") }
func (s *exitStream) RemoteAddr() net.Addr { return streamAddr(s.exit) }

func (s *exitStream) SetDeadline(time.Time) error      { return errors.ErrUnsupported }
func (s *exitStream) SetReadDeadline(time.Time) error  { return errors.ErrUnsupported }
func (s *exitStream) SetWriteDeadline(time.Time) error { return errors.ErrUnsupported }
