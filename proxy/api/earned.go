package api

import "net/http"

// EarnedListLimit is how many of an account's newest ledger entries the list of time earned shows.
const EarnedListLimit = 20

type EarnedEntry struct {
	Reason  string `json:"reason"`
	Seconds int64  `json:"seconds"`
	At      int64  `json:"at"`
}

func (s *Server) earned(w http.ResponseWriter, user User) {
	total, entries, err := s.Store.Earned(user.ID, EarnedListLimit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"total_seconds": total, "entries": entries})
}
