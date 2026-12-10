package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

const resendEndpoint = "https://api.resend.com/emails"

type resendMailer struct {
	apiKey   string
	from     string
	endpoint string
	client   *http.Client
}

func newResendMailer(apiKey, from string) resendMailer {
	return resendMailer{
		apiKey:   apiKey,
		from:     from,
		endpoint: resendEndpoint,
		client:   &http.Client{Timeout: 5 * time.Second},
	}
}

// NewMailer returns a magic-link sender suitable for Service.SendMagicLink.
func NewMailer(apiKey, from string) func(context.Context, string, string) error {
	return newResendMailer(apiKey, from).sendMagicLink
}

// NewNotificationMailer returns a plain-text notification sender for
// account events such as chat requests.
func NewNotificationMailer(apiKey, from string) func(context.Context, string) error {
	mailer := newResendMailer(apiKey, from)
	return func(ctx context.Context, recipient string) error {
		return mailer.send(ctx, recipient, "You have a chat request on Tennis Connect",
			"Someone you matched with would like to chat in Tennis Connect instead of exchanging socials.\n\nOpen Tennis Connect to accept or decline. If you were not expecting this, you can ignore it.\n")
	}
}

func (m resendMailer) sendMagicLink(ctx context.Context, recipient, magicLink string) error {
	return m.send(ctx, recipient, "Your Tennis Connect sign-in link",
		"Continue signing in to Tennis Connect:\n\n"+magicLink+"\n\nThis link expires in 15 minutes and can be used once. If you did not request it, ignore this email.\n")
}

func (m resendMailer) send(ctx context.Context, recipient, subject, text string) error {
	payload := struct {
		From    string   `json:"from"`
		To      []string `json:"to"`
		Subject string   `json:"subject"`
		Text    string   `json:"text"`
	}{
		From:    m.from,
		To:      []string{recipient},
		Subject: subject,
		Text:    text,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return errors.New("could not create email")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, m.endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("could not create email request")
	}
	request.Header.Set("Authorization", "Bearer "+m.apiKey)
	request.Header.Set("Content-Type", "application/json")

	response, err := m.client.Do(request)
	if err != nil {
		return errors.New("email provider unavailable")
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return errors.New("email provider rejected request")
	}
	return nil
}
