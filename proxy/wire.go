package proxy

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const CredentialLifetime = 15 * time.Minute

type Node struct {
	Scheme string `json:"scheme"`
	Host   string `json:"host"`
	Port   int    `json:"port"`
}

// ParseNodes reads a comma separated list such as "https://sh1.example.net:443,http://127.0.0.1:8080".
func ParseNodes(list string) ([]Node, error) {
	var nodes []Node
	seen := map[string]bool{}
	for _, raw := range strings.Split(list, ",") {
		address, err := url.Parse(strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("node %q: %v", raw, err)
		}
		defaultPort := map[string]int{"http": 80, "https": 443}[address.Scheme]
		if defaultPort == 0 || address.Hostname() == "" || strings.Trim(address.Path, "/") != "" {
			return nil, fmt.Errorf("node %q: want http://host:port or https://host:port", raw)
		}
		node := Node{Scheme: address.Scheme, Host: address.Hostname(), Port: defaultPort}
		if address.Port() != "" {
			if node.Port, err = strconv.Atoi(address.Port()); err != nil {
				return nil, fmt.Errorf("node %q: bad port", raw)
			}
		}
		// Status and probe history identify a node by host name alone.
		if seen[node.Host] {
			return nil, fmt.Errorf("node %q: host %s is listed twice", raw, node.Host)
		}
		seen[node.Host] = true
		nodes = append(nodes, node)
	}
	return nodes, nil
}

// CredentialResponse is what the API returns to a client asking for node access.
type CredentialResponse struct {
	Username  string `json:"username"`
	Password  string `json:"password"`
	ExpiresAt int64  `json:"expires_at"`
	Nodes     []Node `json:"nodes"`
}
