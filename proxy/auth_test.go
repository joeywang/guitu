package proxy

import (
	"errors"
	"testing"
	"time"
)

var testSecret = []byte("test-secret")

func TestIssueThenVerifyReturnsUserAndPlan(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	cred := Issue(testSecret, "u1", "member", now.Add(15*time.Minute))

	identity, err := Verify(testSecret, cred.Username, cred.Password, now)

	if err != nil {
		t.Fatalf("Verify returned %v", err)
	}
	if identity.UserID != "u1" || identity.Plan != "member" {
		t.Fatalf("got %+v", identity)
	}
}

func TestVerifyRejectsExpiredCredential(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	cred := Issue(testSecret, "u1", "free", now.Add(-time.Second))

	_, err := Verify(testSecret, cred.Username, cred.Password, now)

	if !errors.Is(err, ErrExpired) {
		t.Fatalf("got %v, want ErrExpired", err)
	}
}

func TestVerifyRejectsWrongPassword(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	cred := Issue(testSecret, "u1", "free", now.Add(time.Minute))

	_, err := Verify(testSecret, cred.Username, "not-the-password", now)

	if !errors.Is(err, ErrBadSignature) {
		t.Fatalf("got %v, want ErrBadSignature", err)
	}
}

func TestVerifyRejectsCredentialSignedWithAnotherSecret(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	cred := Issue([]byte("other-secret"), "u1", "free", now.Add(time.Minute))

	_, err := Verify(testSecret, cred.Username, cred.Password, now)

	if !errors.Is(err, ErrBadSignature) {
		t.Fatalf("got %v, want ErrBadSignature", err)
	}
}

func TestVerifyRejectsTamperedExpiry(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	cred := Issue(testSecret, "u1", "free", now.Add(time.Minute))

	_, err := Verify(testSecret, "u1.free.9999999999", cred.Password, now)

	if !errors.Is(err, ErrBadSignature) {
		t.Fatalf("got %v, want ErrBadSignature", err)
	}
}

func TestVerifyRejectsMalformedUsername(t *testing.T) {
	for _, username := range []string{"", "u1", "u1.free", "u1.free.notanumber"} {
		_, err := Verify(testSecret, username, "x", time.Unix(1_800_000_000, 0))
		if !errors.Is(err, ErrMalformed) {
			t.Errorf("username %q: got %v, want ErrMalformed", username, err)
		}
	}
}
