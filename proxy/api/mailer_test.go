package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResendMailerPostsTheCodeWithTheAPIKey(t *testing.T) {
	var auth string
	var message struct {
		From    string
		To      []string
		Subject string
		Text    string
	}
	resend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		json.NewDecoder(r.Body).Decode(&message)
		w.Write([]byte(`{"id":"msg_1"}`))
	}))
	defer resend.Close()
	mailer := ResendMailer{APIKey: "re_test", From: "Guitu <login@example.com>", Endpoint: resend.URL}

	if err := mailer.SendCode("ada@example.com", "123456"); err != nil {
		t.Fatal(err)
	}

	if auth != "Bearer re_test" {
		t.Fatalf("auth %q", auth)
	}
	if message.From != "Guitu <login@example.com>" || len(message.To) != 1 || message.To[0] != "ada@example.com" {
		t.Fatalf("message %+v", message)
	}
	if !strings.Contains(message.Subject, "123456") || !strings.Contains(message.Text, "123456") {
		t.Fatalf("code missing from %+v", message)
	}
}

func TestResendMailerReportsARefusal(t *testing.T) {
	resend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer resend.Close()
	mailer := ResendMailer{APIKey: "bad", From: "x@example.com", Endpoint: resend.URL}

	if err := mailer.SendCode("ada@example.com", "123456"); err == nil {
		t.Fatal("expected an error")
	}
}
