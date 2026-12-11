package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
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
// With no API key it logs the link instead of sending (staging/local only;
// production must set RESEND_API_KEY — links in logs are credentials).
func NewMailer(apiKey, from string) func(context.Context, string, string) error {
	if apiKey == "" {
		slog.Warn("RESEND_API_KEY not set: magic links will be logged, not emailed")
		return func(_ context.Context, recipient, magicLink string) error {
			slog.Warn("magic_link_logged_not_sent", "recipient", recipient, "link", magicLink)
			return nil
		}
	}
	return newResendMailer(apiKey, from).sendMagicLink
}

// NewNotificationMailer returns a plain-text notification sender for
// account events such as chat requests.
func NewNotificationMailer(apiKey, from string) func(context.Context, string) error {
	if apiKey == "" {
		return func(_ context.Context, _ string) error { return nil }
	}
	mailer := newResendMailer(apiKey, from)
	return func(ctx context.Context, recipient string) error {
		return mailer.send(ctx, recipient, "You have a chat request on Tennis Connect",
			"Someone you matched with would like to chat in Tennis Connect instead of exchanging socials.\n\nOpen Tennis Connect to accept or decline. If you were not expecting this, you can ignore it.\n")
	}
}

// NewDigestMailer sends weekly digest mail with caller-supplied subject/body.
// With no API key it logs instead of sending (staging/local only).
func NewDigestMailer(apiKey, from string) func(context.Context, string, string, string) error {
	if apiKey == "" {
		return func(_ context.Context, recipient, subject, _ string) error {
			slog.Warn("digest_logged_not_sent", "recipient", recipient, "subject", subject)
			return nil
		}
	}
	mailer := newResendMailer(apiKey, from)
	return mailer.send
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
