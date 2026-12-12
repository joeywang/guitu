package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

const resendEndpoint = "https://api.resend.com/emails"

// ResendMailer sends sign in codes through the Resend HTTP API.
type ResendMailer struct {
	APIKey string
	From   string
	// Endpoint overrides the Resend address; empty means the real one.
	Endpoint string
}

func (m ResendMailer) SendCode(to, code string) error {
	endpoint := m.Endpoint
	if endpoint == "" {
		endpoint = resendEndpoint
	}
	body, err := json.Marshal(map[string]any{
		"from":    m.From,
		"to":      []string{to},
		"subject": fmt.Sprintf("归途 Guitu 登录验证码 %s", code),
		"text":    fmt.Sprintf("你的登录验证码是 %s，10 分钟内有效。\nYour Guitu sign in code is %s. It expires in 10 minutes.\n", code, code),
	})
	if err != nil {
		return err
	}
	request, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+m.APIKey)
	request.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 10 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 {
		return fmt.Errorf("resend refused the mail: %s", response.Status)
	}
	return nil
}
