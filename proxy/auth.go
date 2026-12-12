// Package proxy is the Guitu exit node: an authenticated CONNECT proxy that
// only tunnels to an allowlist of domains and counts bytes per user.
package proxy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

var (
	ErrMalformed    = errors.New("malformed credential")
	ErrBadSignature = errors.New("bad credential signature")
	ErrExpired      = errors.New("credential expired")
)

type Credential struct {
	Username string
	Password string
}

type Identity struct {
	UserID    string
	Plan      string
	ExpiresAt time.Time
}

// Issue builds a credential a node can check with the shared secret alone.
// The user id and plan must not contain dots.
func Issue(secret []byte, userID, plan string, expiresAt time.Time) Credential {
	username := fmt.Sprintf("%s.%s.%d", userID, plan, expiresAt.Unix())
	return Credential{Username: username, Password: sign(secret, username)}
}

func Verify(secret []byte, username, password string, now time.Time) (Identity, error) {
	parts := strings.Split(username, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" {
		return Identity{}, ErrMalformed
	}
	expiry, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return Identity{}, ErrMalformed
	}
	if !hmac.Equal([]byte(sign(secret, username)), []byte(password)) {
		return Identity{}, ErrBadSignature
	}
	expiresAt := time.Unix(expiry, 0)
	if !now.Before(expiresAt) {
		return Identity{}, ErrExpired
	}
	return Identity{UserID: parts[0], Plan: parts[1], ExpiresAt: expiresAt}, nil
}

func sign(secret []byte, username string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(username))
	return hex.EncodeToString(mac.Sum(nil))
}
