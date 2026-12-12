package api

import (
	"encoding/json"
	"net/http"
	"time"

	"guitu/proxy"
)

const (
	// ReportReward is given for the one report a day an account may add to the public totals.
	ReportReward = 10 * time.Minute
	// ReportWindow is how far back the public totals of user reports look.
	ReportWindow    = 7 * 24 * time.Hour
	maxReportMillis = 60_000
)

// UserReport is one service's result from a user's own self test.
type UserReport struct {
	ServiceID string
	Status    string
	Millis    int64
}

// ReportTotals counts user reports for one service, on the direct connection and through a node.
type ReportTotals struct {
	ServiceID       string `json:"service_id"`
	Name            string `json:"name"`
	Direct          int64  `json:"direct"`
	DirectBlocked   int64  `json:"direct_blocked"`
	ViaNode         int64  `json:"via_node"`
	ViaNodeUnlocked int64  `json:"via_node_unlocked"`
}

var reportableStatuses = map[string]bool{
	proxy.ProbeUnlocked: true,
	proxy.ProbeBlocked:  true,
	proxy.ProbeUnknown:  true,
	proxy.ProbeError:    true,
}

func (s *Server) reportOffer(w http.ResponseWriter, user User) {
	reported, err := s.Store.ReportedOn(user.ID, day(s.Now()))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"available":      !reported,
		"reward_minutes": int(ReportReward / time.Minute),
	})
}

// usableReports keeps one result per known service with a real outcome and drops the rest.
func (s *Server) usableReports(results []struct {
	ID     string
	Status string
	Millis int64
}) []UserReport {
	known := map[string]bool{}
	for _, service := range s.Rules.Services {
		known[service.ID] = true
	}
	var usable []UserReport
	for _, result := range results {
		if !known[result.ID] || !reportableStatuses[result.Status] || result.Millis < 0 || result.Millis > maxReportMillis {
			continue
		}
		known[result.ID] = false
		usable = append(usable, UserReport{ServiceID: result.ID, Status: result.Status, Millis: result.Millis})
	}
	return usable
}

func (s *Server) report(w http.ResponseWriter, r *http.Request, user User) {
	var body struct {
		ViaNode bool `json:"via_node"`
		Results []struct {
			ID     string
			Status string
			Millis int64
		}
	}
	json.NewDecoder(r.Body).Decode(&body)
	reports := s.usableReports(body.Results)
	if len(reports) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_report")
		return
	}
	now := s.Now()
	stored, err := s.Store.SaveReport(user.ID, day(now), body.ViaNode, reports, ReportReward, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stored": stored, "reward_minutes": int(ReportReward / time.Minute)})
}

func (s *Server) reportTotals() ([]ReportTotals, error) {
	counted, err := s.Store.ReportTotals(s.Now().Add(-ReportWindow))
	if err != nil {
		return nil, err
	}
	totals := make([]ReportTotals, 0, len(s.Rules.Services))
	for _, service := range s.Rules.Services {
		entry := counted[service.ID]
		entry.ServiceID, entry.Name = service.ID, service.Name
		totals = append(totals, entry)
	}
	return totals, nil
}
