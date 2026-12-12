package main

import (
	"bufio"
	"context"
	"fmt"
	"github.com/xjasonlyu/tun2socks/v2/core"
	"github.com/xjasonlyu/tun2socks/v2/core/adapter"
	"github.com/xjasonlyu/tun2socks/v2/core/device/fdbased"
	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/sys/unix"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

func main() {}

// Per-session DNS mapping. Only the node resolves the actual destination.
type router struct {
	sync.Mutex
	auth      string
	addresses map[string][4]byte
	names     map[string]string
	ctx       context.Context
	cancel    context.CancelFunc
}

func newRouter(auth string) *router {
	ctx, cancel := context.WithCancel(context.Background())
	return &router{auth: auth, addresses: make(map[string][4]byte), names: make(map[string]string), ctx: ctx, cancel: cancel}
}
func (h *router) host(ip string) string { h.Lock(); defer h.Unlock(); return h.names[ip] }
func (h *router) answer(raw []byte) []byte {
	var m dnsmessage.Message
	if m.Unpack(raw) != nil || m.Response || len(m.Questions) != 1 {
		return nil
	}
	q := m.Questions[0]
	name := strings.TrimSuffix(strings.ToLower(q.Name.String()), ".")
	if name == "" || strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789.-") != "" || q.Class != dnsmessage.ClassINET {
		return nil
	}
	m.Response = true
	m.RecursionAvailable = true
	m.Answers = nil
	m.Authorities = nil
	m.Additionals = nil
	if q.Type == dnsmessage.TypeA {
		h.Lock()
		defer h.Unlock()
		ip, ok := h.addresses[name]
		if !ok {
			n := len(h.names) + 1
			if n > 65000 {
				return nil
			}
			ip = [4]byte{198, 18, byte(n >> 8), byte(n)}
			h.names[net.IP(ip[:]).String()] = name
			h.addresses[name] = ip
		}
		m.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class, Type: q.Type, TTL: 5}, Body: &dnsmessage.AResource{A: ip}}}
	}
	b, _ := m.Pack()
	return b
}
func (h *router) HandleUDP(c adapter.UDPConn) {
	go func() {
		defer c.Close()
		id := c.ID()
		if id.LocalPort != 53 || id.LocalAddress.String() != "10.79.0.2" {
			return
		}
		buf := make([]byte, 4096)
		for h.ctx.Err() == nil {
			c.SetReadDeadline(time.Now().Add(10 * time.Second))
			n, e := c.Read(buf)
			if e != nil {
				return
			}
			if b := h.answer(buf[:n]); b != nil {
				if _, e = c.Write(b); e != nil {
					return
				}
			}
		}
	}()
}
func (h *router) connect(c net.Conn, name string) (*bufio.Reader, error) {
	addr := name + ":443"
	if _, e := fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Authorization: Basic %s\r\n\r\n", addr, addr, h.auth); e != nil {
		return nil, e
	}
	in := bufio.NewReader(c)
	resp, e := http.ReadResponse(in, &http.Request{Method: "CONNECT"})
	if e != nil {
		return nil, e
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("node refused: %d", resp.StatusCode)
	}
	return in, nil
}
func (h *router) HandleTCP(c adapter.TCPConn) {
	go func() {
		defer c.Close()
		id := c.ID()
		name := h.host(id.LocalAddress.String())
		if id.LocalPort != 443 || name == "" {
			return
		}
		d := net.Dialer{Timeout: 8 * time.Second}
		up, e := d.DialContext(h.ctx, "tcp4", "127.0.0.1:28080")
		if e != nil {
			return
		}
		defer up.Close()
		release := context.AfterFunc(h.ctx, func() { up.Close(); c.Close() })
		defer release()
		up.SetDeadline(time.Now().Add(10 * time.Second))
		in, e := h.connect(up, name)
		if e != nil {
			return
		}
		up.SetDeadline(time.Time{})
		go func() { io.Copy(up, c); up.(*net.TCPConn).CloseWrite() }()
		io.Copy(c, in)
	}()
}

var shutdown func()
var lock sync.Mutex

func start(fd int, auth string) bool {
	lock.Lock()
	defer lock.Unlock()
	if shutdown != nil {
		unix.Close(fd)
		return false
	}
	dev, e := fdbased.Open(strconv.Itoa(fd), 1500, 0)
	if e != nil {
		unix.Close(fd)
		return false
	}
	h := newRouter(auth)
	s, e := core.CreateStack(&core.Config{LinkEndpoint: dev, TransportHandler: h})
	if e != nil {
		h.cancel()
		dev.Close()
		return false
	}
	shutdown = func() { h.cancel(); s.Close(); dev.Close() }
	return true
}
func stop() {
	lock.Lock()
	defer lock.Unlock()
	if shutdown != nil {
		shutdown()
		shutdown = nil
	}
}
