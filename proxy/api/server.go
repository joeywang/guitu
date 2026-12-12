package api

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"guitu/proxy"
)

const maxBodyBytes = 1 << 20

type Mailer interface {
	SendCode(to, code string) error
}

type Server struct {
	Store *Store
	// Secret signs node credentials; every exit node holds the same value.
	Secret []byte
	// NodeToken authenticates usage reports from exit nodes.
	NodeToken string
	Rules     proxy.Rules
	Nodes     []proxy.Node
	Mailer    Mailer
	Now       func() time.Time
	// FreeDailyBytes is the daily allowance of a free account.
	FreeDailyBytes int64
	// Board holds probe results for the status endpoint; nil shows every probe as pending.
	Board *StatusBoard
	// Payments takes the money; nil means checkout is unavailable.
	Payments PaymentProvider
	// PublicURL is where a browser reaches this API, such as http://127.0.0.1:8787; invite links are built on it.
	PublicURL string
	// Ads shows the ad a user chooses to watch; nil means no ads are offered.
	Ads AdProvider
	// ReferralActivationBytes is how much an invited account must use through a node before the invite is rewarded.
	ReferralActivationBytes int64

	limitsOnce sync.Once
	limits     *signInLimits

	exitReportsMu sync.Mutex
	// exitReports holds each entry node's latest word on its exits, by node name; lost when the API restarts.
	exitReports map[string]exitReport
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	route := r.Method + " " + r.URL.Path
	if code, isInvitePage := strings.CutPrefix(route, "GET "+invitePagePrefix); isInvitePage {
		s.invitePage(w, code)
		return
	}
	switch route {
	case "GET /v1/rules":
		writeJSON(w, http.StatusOK, s.Rules)
	case "GET /v1/status":
		s.status(w)
	case "GET /status":
		s.statusPage(w)
	case "POST /v1/auth/code":
		s.sendCode(w, r)
	case "POST /v1/auth/verify":
		s.verifyCode(w, r)
	case "POST /v1/auth/signout":
		s.signOut(w, r)
	case "GET /v1/me":
		s.withUser(w, r, s.me)
	case "POST /v1/credentials":
		s.withUser(w, r, s.credentials)
	case "GET /v1/ads":
		s.withUser(w, r, s.ads)
	case "POST /v1/ads/start":
		s.withUser(w, r, s.startAd)
	case "POST /v1/ads/callback":
		s.adCallback(w, r)
	case "GET /fake-ad":
		s.fakeAd(w, r, false)
	case "POST /fake-ad/complete":
		s.fakeAd(w, r, true)
	case "GET /v1/reports":
		s.withUser(w, r, s.reportOffer)
	case "POST /v1/reports":
		s.withUser(w, r, func(w http.ResponseWriter, user User) { s.report(w, r, user) })
	case "GET /v1/referral":
		s.withUser(w, r, s.referral)
	case "GET /v1/earned":
		s.withUser(w, r, s.earned)
	case "POST /v1/nodes/usage":
		s.nodeUsage(w, r)
	case "POST /v1/nodes/exits":
		s.reportExits(w, r)
	case "GET /v1/nodes/exits":
		s.readExits(w, r)
	case "GET /v1/plans":
		s.plans(w)
	case "POST /v1/checkout":
		s.withUser(w, r, func(w http.ResponseWriter, user User) { s.checkout(w, r, user) })
	case "GET /v1/payments":
		s.withUser(w, r, s.payments)
	case "POST /v1/payments/refund":
		s.withUser(w, r, func(w http.ResponseWriter, user User) { s.refund(w, r, user) })
	case "POST /v1/payments/webhook":
		s.paymentWebhook(w, r)
	case "GET /fake-pay":
		s.fakePay(w, r, false)
	case "POST /fake-pay/confirm":
		s.fakePay(w, r, true)
	default:
		writeError(w, http.StatusNotFound, "not_found")
	}
}

func (s *Server) me(w http.ResponseWriter, user User) {
	now := s.Now()
	used, err := s.Store.UsageOn(user.ID, day(now))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	account := map[string]any{
		"user_id":          nodeUserID(user.ID),
		"email":            user.Email,
		"plan":             user.Plan(now),
		"used_today_bytes": used,
		"daily_cap_bytes":  s.FreeDailyBytes,
	}
	if user.Plan(now) == "member" {
		account["member_until"] = user.MemberUntil.Unix()
		account["daily_cap_bytes"] = nil
	}
	writeJSON(w, http.StatusOK, account)
}

func (s *Server) credentials(w http.ResponseWriter, user User) {
	now := s.Now()
	plan := user.Plan(now)
	if plan == "free" {
		used, err := s.Store.UsageOn(user.ID, day(now))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal")
			return
		}
		if used >= s.FreeDailyBytes {
			writeError(w, http.StatusTooManyRequests, "daily_cap_reached")
			return
		}
	}
	expiresAt := now.Add(proxy.CredentialLifetime)
	credential := proxy.Issue(s.Secret, nodeUserID(user.ID), plan, expiresAt)
	writeJSON(w, http.StatusOK, proxy.CredentialResponse{
		Username:  credential.Username,
		Password:  credential.Password,
		ExpiresAt: expiresAt.Unix(),
		Nodes:     s.reachableNodes(now),
	})
}

func (s *Server) nodeUsage(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(bearer(r)), []byte(s.NodeToken)) != 1 {
		writeError(w, http.StatusUnauthorized, "bad_node_token")
		return
	}
	var body struct {
		Batch string
		Day   string
		Usage map[string]int64
	}
	if json.NewDecoder(r.Body).Decode(&body) != nil {
		writeError(w, http.StatusBadRequest, "invalid_body")
		return
	}
	now := s.Now()
	// Older nodes did not send an observation date. Preserve their receipt-day behavior.
	usageDay := day(now)
	if body.Day != "" {
		if _, err := time.Parse(time.DateOnly, body.Day); err != nil || body.Day > usageDay {
			writeError(w, http.StatusBadRequest, "invalid_usage_day")
			return
		}
		usageDay = body.Day
	}
	bytesByUser := map[int64]int64{}
	for nodeUser, bytes := range body.Usage {
		id, err := strconv.ParseInt(strings.TrimPrefix(nodeUser, "u"), 10, 64)
		if err != nil || bytes <= 0 {
			continue
		}
		bytesByUser[id] = bytes
	}
	if err := s.Store.addUsageOn(body.Batch, bytesByUser, usageDay, now); err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	// The counts are saved by now, so a failure here must not make the node send the report again;
	// the invite is settled the next time that account's usage arrives.
	for id := range bytesByUser {
		if err := s.Store.SettleReferral(id, s.referralTerms(), now); err != nil {
			log.Printf("referral for user %d not settled: %v", id, err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func nodeUserID(id int64) string { return fmt.Sprintf("u%d", id) }

func day(t time.Time) string { return t.UTC().Format("2006-01-02") }
