// Package push implements Web Push subscriptions and delivery (spec 012).
// Payloads are generic only: no message content, names, or addresses.
package push

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"tennisconnect/internal/httpapi"
)

const requestBudget = 10 * time.Second

// Service serves push subscription endpoints and sends notifications.
type Service struct {
	DB         *sql.DB
	AppBaseURL string
	PublicKey  string
	PrivateKey string
	Subject    string // VAPID "sub" (mailto: or https URL); defaults to AppBaseURL
	// AllowLoopback permits http loopback endpoints (local dev only).
	// Wired from !CookieSecure: production (Secure) refuses them (#84 SSRF).
	AllowLoopback bool
	// SendFunc delivers one payload to one subscription and reports the
	// HTTP status. Nil uses the webpush library with VAPID options.
	SendFunc func(ctx context.Context, sub webpush.Subscription, payload []byte) (int, error)
}

// Configured reports whether VAPID keys are present.
func (s *Service) Configured() bool { return s.PublicKey != "" && s.PrivateKey != "" }

func (s *Service) defaultSend(ctx context.Context, sub webpush.Subscription, payload []byte) (int, error) {
	subject := s.Subject
	if subject == "" {
		subject = s.AppBaseURL
	}
	resp, err := webpush.SendNotificationWithContext(ctx, payload, &sub, &webpush.Options{
		VAPIDPublicKey:  s.PublicKey,
		VAPIDPrivateKey: s.PrivateKey,
		Subscriber:      subject,
		TTL:             24 * 60 * 60,
	})
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode, nil
}

type notificationPayload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
}

// NotifyKind sends a generic notification for a known event kind.
func (s *Service) NotifyKind(ctx context.Context, userID, kind string) {
	var title, body, urlPath string
	switch kind {
	case "chat_request":
		title, body, urlPath = "Tennis Connect", "Someone you matched with would like to chat.", "/matches"
	case "new_match":
		title, body, urlPath = "Tennis Connect", "You matched with someone new.", "/matches"
	case "session_proposed":
		title, body, urlPath = "Tennis Connect", "A session time was proposed to you.", "/matches"
	case "session_accepted":
		title, body, urlPath = "Tennis Connect", "Your session was accepted.", "/matches"
	case "session_declined":
		title, body, urlPath = "Tennis Connect", "A session proposal was declined.", "/matches"
	default:
		return
	}
	_ = s.Notify(ctx, userID, title, body, urlPath)
}

// Notify delivers one generic notification to every device of a user.
// Dead subscriptions (404/410) are deleted. Failures are logged, never
// returned: notification is best-effort beside the primary action.
func (s *Service) Notify(ctx context.Context, userID, title, body, urlPath string) error {
	if !s.Configured() {
		return nil
	}
	payload, err := json.Marshal(notificationPayload{Title: title, Body: body, URL: urlPath})
	if err != nil {
		return err
	}
	rows, err := s.DB.QueryContext(ctx,
		"SELECT endpoint, p256dh, auth FROM push_subscriptions WHERE user_id = $1", userID)
	if err != nil {
		return err
	}
	type storedSub struct {
		endpoint string
		sub      webpush.Subscription
	}
	var subs []storedSub
	for rows.Next() {
		var st storedSub
		if err := rows.Scan(&st.endpoint, &st.sub.Keys.P256dh, &st.sub.Keys.Auth); err != nil {
			_ = rows.Close()
			return err
		}
		st.sub.Endpoint = st.endpoint
		subs = append(subs, st)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	send := s.SendFunc
	if send == nil {
		send = s.defaultSend
	}
	for _, st := range subs {
		status, sendErr := send(ctx, st.sub, payload)
		if status == http.StatusNotFound || status == http.StatusGone {
			if _, delErr := s.DB.ExecContext(ctx,
				"DELETE FROM push_subscriptions WHERE endpoint = $1", st.endpoint); delErr != nil {
				slog.Warn("push subscription cleanup failed", "event", "push.cleanup_failed")
			}
			continue
		}
		if sendErr != nil {
			slog.Warn("push send failed", "event", "push.send_failed", "error_kind", "provider_failed")
		}
	}
	return nil
}

// PublicKeyHandler serves GET /api/v1/push/public-key.
func (s *Service) PublicKeyHandler(w http.ResponseWriter, r *http.Request, _ string) {
	httpapi.PreventCaching(w)
	if !s.Configured() {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "push unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]string{"public_key": s.PublicKey})
}

var pushHostSuffixes = []string{
	".googleapis.com", ".mozilla.com", ".apple.com",
	".microsoft.com", ".windows.com", ".push.services.mozilla.com",
}

// validEndpoint accepts https push-service URLs (or http loopback in dev
// when AllowLoopback is set).
// The server POSTs to this URL, so arbitrary hosts are refused (SSRF guard).
func (s *Service) validEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return false
	}
	if u.Scheme == "http" && s.AllowLoopback && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1") {
		return true
	}
	if u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, suffix := range pushHostSuffixes {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

type subscribeInput struct {
	Endpoint string `json:"endpoint"`
	P256DH   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

// Subscribe serves POST /api/v1/push/subscriptions.
func (s *Service) Subscribe(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	if !s.Configured() {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "push unavailable")
		return
	}
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	var input subscribeInput
	if !httpapi.DecodeJSONLimit(w, r, &input, 8*1024) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if !s.validEndpoint(input.Endpoint) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid endpoint")
		return
	}
	p256dh, err1 := base64.RawURLEncoding.DecodeString(input.P256DH)
	authKey, err2 := base64.RawURLEncoding.DecodeString(input.Auth)
	if err1 != nil || err2 != nil || len(p256dh) != 65 || len(authKey) != 16 {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid subscription keys")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	if _, err := s.DB.ExecContext(ctx, `
		INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (endpoint) DO UPDATE SET
			user_id = EXCLUDED.user_id, p256dh = EXCLUDED.p256dh,
			auth = EXCLUDED.auth, updated_at = now()`,
		userID, input.Endpoint, input.P256DH, input.Auth); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Unsubscribe serves DELETE /api/v1/push/subscriptions.
func (s *Service) Unsubscribe(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	var input struct {
		Endpoint string `json:"endpoint"`
	}
	if !httpapi.DecodeJSONLimit(w, r, &input, 4*1024) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	if _, err := s.DB.ExecContext(ctx,
		"DELETE FROM push_subscriptions WHERE endpoint = $1 AND user_id = $2",
		input.Endpoint, userID); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
