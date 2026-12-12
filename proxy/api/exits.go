package api

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"guitu/proxy"
)

// ExitReportFreshFor is how long an entry node's report stands before it is shown as stale;
// three missed reports at one a minute.
const ExitReportFreshFor = 3 * time.Minute

type exitReport struct {
	exits      []proxy.ExitHealth
	reportedAt time.Time
}

func (s *Server) hasNodeToken(r *http.Request) bool {
	return subtle.ConstantTimeCompare([]byte(bearer(r)), []byte(s.NodeToken)) == 1
}

func (s *Server) reportExits(w http.ResponseWriter, r *http.Request) {
	if !s.hasNodeToken(r) {
		writeError(w, http.StatusUnauthorized, "bad_node_token")
		return
	}
	var body struct {
		Node  string
		Exits []proxy.ExitHealth
	}
	if json.NewDecoder(r.Body).Decode(&body) != nil || strings.TrimSpace(body.Node) == "" {
		writeError(w, http.StatusBadRequest, "invalid_body")
		return
	}
	s.exitReportsMu.Lock()
	defer s.exitReportsMu.Unlock()
	if s.exitReports == nil {
		s.exitReports = map[string]exitReport{}
	}
	s.exitReports[body.Node] = exitReport{exits: body.Exits, reportedAt: s.Now()}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) readExits(w http.ResponseWriter, r *http.Request) {
	if !s.hasNodeToken(r) {
		writeError(w, http.StatusUnauthorized, "bad_node_token")
		return
	}
	type nodeExits struct {
		Node       string             `json:"node"`
		ReportedAt int64              `json:"reported_at"`
		Stale      bool               `json:"stale"`
		Exits      []proxy.ExitHealth `json:"exits"`
	}
	now := s.Now()
	s.exitReportsMu.Lock()
	nodes := make([]nodeExits, 0, len(s.exitReports))
	for node, report := range s.exitReports {
		nodes = append(nodes, nodeExits{
			Node:       node,
			ReportedAt: report.reportedAt.Unix(),
			Stale:      now.Sub(report.reportedAt) > ExitReportFreshFor,
			Exits:      report.exits,
		})
	}
	s.exitReportsMu.Unlock()
	slices.SortFunc(nodes, func(a, b nodeExits) int { return strings.Compare(a.Node, b.Node) })
	writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes})
}
