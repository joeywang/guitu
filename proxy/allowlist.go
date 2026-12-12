package proxy

import "strings"

type Allowlist struct {
	domains []string
}

func NewAllowlist(domains []string) *Allowlist {
	normalized := make([]string, 0, len(domains))
	for _, domain := range domains {
		domain = strings.ToLower(strings.TrimSpace(domain))
		if domain != "" {
			normalized = append(normalized, domain)
		}
	}
	return &Allowlist{domains: normalized}
}

// Allowed reports whether host is a listed domain or a subdomain of one.
func (a *Allowlist) Allowed(host string) bool {
	host = strings.ToLower(host)
	for _, domain := range a.domains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func (a *Allowlist) Domains() []string {
	return append([]string(nil), a.domains...)
}
