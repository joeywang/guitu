package proxy

import (
	"encoding/json"
	"errors"
	"os"
)

type Service struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Gate hosts check the visitor's location and always go through the node.
	Gate []string `json:"gate"`
	// Media hosts serve the content and go through the node only when RouteMedia is set.
	Media      []string `json:"media"`
	RouteMedia bool     `json:"route_media"`
	// Probe is nil for a service with no known way to test unlocking.
	Probe *Probe `json:"probe,omitempty"`
}

type Rules struct {
	Version  int       `json:"version"`
	Services []Service `json:"services"`
}

func LoadRules(path string) (Rules, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Rules{}, err
	}
	var rules Rules
	if err := json.Unmarshal(raw, &rules); err != nil {
		return Rules{}, err
	}
	if len(rules.Services) == 0 {
		return Rules{}, errors.New("rules file lists no services")
	}
	return rules, nil
}

func (r Rules) RoutedDomains() []string {
	var domains []string
	for _, service := range r.Services {
		domains = append(domains, service.Gate...)
		if service.RouteMedia {
			domains = append(domains, service.Media...)
		}
	}
	return domains
}
