package proxy

import (
	"reflect"
	"testing"
)

func TestParseNodesReadsACommaSeparatedListOfAddresses(t *testing.T) {
	nodes, err := ParseNodes("https://sh1.example.net:443, http://127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}

	want := []Node{
		{Scheme: "https", Host: "sh1.example.net", Port: 443},
		{Scheme: "http", Host: "127.0.0.1", Port: 8080},
	}
	if !reflect.DeepEqual(nodes, want) {
		t.Fatalf("nodes %+v, want %+v", nodes, want)
	}
}

func TestParseNodesFillsInTheUsualPort(t *testing.T) {
	nodes, err := ParseNodes("https://sh1.example.net,http://gz1.example.net")
	if err != nil {
		t.Fatal(err)
	}

	if nodes[0].Port != 443 || nodes[1].Port != 80 {
		t.Fatalf("ports %d and %d, want 443 and 80", nodes[0].Port, nodes[1].Port)
	}
}

func TestParseNodesRefusesWhatAClientCouldNotUse(t *testing.T) {
	for _, list := range []string{
		"",
		"sh1.example.net:443",
		"socks5://sh1.example.net:1080",
		"https://sh1.example.net:443/path",
		"https://:443",
		"https://sh1.example.net:443,https://sh1.example.net:443",
		"https://sh1.example.net:443,https://sh1.example.net:8443",
	} {
		if nodes, err := ParseNodes(list); err == nil {
			t.Errorf("ParseNodes(%q) = %+v, want an error", list, nodes)
		}
	}
}
