package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/mail"
	"strings"
	"time"
)

const (
	CodeLifetime = 10 * time.Minute
	// CodeRequestInterval is the shortest gap between two codes sent to one address.
	CodeRequestInterval = time.Minute
	// CodeRequestsPerNetworkAddress is how many codes one caller address may request per window.
	CodeRequestsPerNetworkAddress = 5
	CodeNetworkAddressWindow      = 10 * time.Minute
	SessionLifetime               = 30 * 24 * time.Hour
	// WrongCodesPerEmail is how many wrong sign in codes one address may be tried with per window, however many codes are requested.
	WrongCodesPerEmail = 10
	WrongCodeWindow    = time.Hour
	// VerifyAttemptsPerNetworkAddress is how many sign in codes one caller address may try per CodeNetworkAddressWindow, right or wrong.
	VerifyAttemptsPerNetworkAddress = 20
)

func (s *Server) signInLimits() *signInLimits {
	s.limitsOnce.Do(func() { s.limits = newSignInLimits() })
	return s.limits
}

func (s *Server) sendCode(w http.ResponseWriter, r *http.Request) {
	var body struct{ Email string }
	if json.NewDecoder(r.Body).Decode(&body) != nil {
		writeError(w, http.StatusBadRequest, "invalid_body")
		return
	}
	email, ok := normalizeEmail(body.Email)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_email")
		return
	}
	if !s.signInLimits().allowCodeRequest(email, callerHost(r), s.Now()) {
		writeError(w, http.StatusTooManyRequests, "too_many_requests")
		return
	}
	code, err := randomCode()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	if err := s.Store.SaveLoginCode(email, hash(code), s.Now().Add(CodeLifetime)); err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	if err := s.Mailer.SendCode(email, code); err != nil {
		writeError(w, http.StatusBadGateway, "mail_failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) verifyCode(w http.ResponseWriter, r *http.Request) {
	var body struct{ Email, Code, Invite string }
	if json.NewDecoder(r.Body).Decode(&body) != nil {
		writeError(w, http.StatusBadRequest, "invalid_body")
		return
	}
	email, ok := normalizeEmail(body.Email)
	if !ok {
		writeError(w, http.StatusUnauthorized, "wrong_code")
		return
	}
	now := s.Now()
	limits := s.signInLimits()
	if !limits.allowVerify(callerHost(r), now) {
		writeError(w, http.StatusTooManyRequests, "too_many_requests")
		return
	}
	if limits.tooManyWrongCodes(email, now) {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts")
		return
	}
	matched, awaited, err := s.Store.ConsumeLoginCode(email, hash(strings.TrimSpace(body.Code)), now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	if !matched {
		if awaited {
			limits.noteWrongCode(email, now)
		}
		writeError(w, http.StatusUnauthorized, "wrong_code")
		return
	}
	user, created, err := s.Store.FindOrCreateUser(email, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	if inviterID, invited := s.inviterOf(body.Invite); created && invited {
		if err := s.Store.RecordReferral(inviterID, user.ID, now); err != nil {
			writeError(w, http.StatusInternalServerError, "internal")
			return
		}
	}
	token, err := randomToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	if err := s.Store.CreateSession(user.ID, hash(token), now.Add(SessionLifetime)); err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"session": token})
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request) {
	if token := bearer(r); token != "" {
		s.Store.DeleteSession(hash(token))
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) withUser(w http.ResponseWriter, r *http.Request, next func(http.ResponseWriter, User)) {
	token := bearer(r)
	if token == "" {
		writeError(w, http.StatusUnauthorized, "sign_in_required")
		return
	}
	user, found, err := s.Store.UserBySession(hash(token), s.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	if !found {
		writeError(w, http.StatusUnauthorized, "sign_in_required")
		return
	}
	next(w, user)
}

func normalizeEmail(raw string) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(raw))
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || !strings.Contains(email, ".") {
		return "", false
	}
	return email, true
}

func hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func randomCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func randomToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}
