package main

import (
	"bufio"
	"golang.org/x/net/dns/dnsmessage"
	"io"
	"net"
	"net/http"
	"testing"
)

func TestDNS(t *testing.T) {
	h := newRouter("test")
	q := dnsmessage.Message{Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("media.example.test."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
	b, _ := q.Pack()
	var reply dnsmessage.Message
	if reply.Unpack(h.answer(b)) != nil || len(reply.Answers) != 1 {
		t.Fatal("missing A")
	}
	ip := reply.Answers[0].Body.(*dnsmessage.AResource).A
	if h.host(net.IP(ip[:]).String()) != "media.example.test" || h.host("127.0.0.1") != "" {
		t.Fatal("wrong mapping")
	}
	q.Questions[0].Type = dnsmessage.TypeAAAA
	b, _ = q.Pack()
	reply = dnsmessage.Message{}
	if reply.Unpack(h.answer(b)) != nil || len(reply.Answers) != 0 {
		t.Fatal("unexpected IPv6")
	}
	if h.answer(nil) != nil {
		t.Fatal("accepted malformed packet")
	}
}
func TestConnect(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go func() {
		r, e := http.ReadRequest(bufio.NewReader(b))
		if e != nil || r.Method != "CONNECT" || r.Host != "media.example.test:443" || r.Header.Get("Proxy-Authorization") != "Basic fixture" {
			t.Error("wrong request")
			b.Close()
			return
		}
		io.WriteString(b, "HTTP/1.1 200 OK\r\n\r\nhello")
	}()
	in, e := newRouter("fixture").connect(a, "media.example.test")
	if e != nil {
		t.Fatal(e)
	}
	buf := make([]byte, 5)
	if _, e = io.ReadFull(in, buf); e != nil || string(buf) != "hello" {
		t.Fatal("lost buffered bytes")
	}
}
