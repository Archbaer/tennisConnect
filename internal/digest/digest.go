// Package digest implements the opt-in weekly email digest (spec 009):
// counts only — new matches, pending chat requests, received envelopes.
// Message content never leaves the server (E2E chat stays blind).
package digest

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"strings"
	"time"
	_ "time/tzdata" // distroless image has no system tzdata

	"tennisconnect/internal/auth"
	"tennisconnect/internal/httpapi"
)

const requestBudget = 10 * time.Second

var london, _ = time.LoadLocation("Europe/London")

// Service serves email-preference endpoints and the digest run.
type Service struct {
	DB                 *sql.DB
	AppBaseURL         string
	EmailEncryptionKey []byte
	EmailHMACKey       []byte
	// Send delivers one digest email; nil means log-only.
	Send func(ctx context.Context, recipient, subject, body string) error
	// Now is injectable for tests; nil means time.Now.
	Now func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

type preferencesResponse struct {
	DigestEnabled bool `json:"digest_enabled"`
}

// GetPreferences serves GET /api/v1/account/email-preferences.
func (s *Service) GetPreferences(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	enabled, err := s.enabled(ctx, userID)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, preferencesResponse{DigestEnabled: enabled})
}

// PutPreferences serves PUT /api/v1/account/email-preferences.
func (s *Service) PutPreferences(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	var input preferencesResponse
	if !httpapi.DecodeJSONLimit(w, r, &input, 4*1024) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	if _, err := s.DB.ExecContext(ctx, `
		INSERT INTO email_preferences (user_id, digest_enabled)
		VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET digest_enabled = EXCLUDED.digest_enabled, updated_at = now()`,
		userID, input.DigestEnabled); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, preferencesResponse{DigestEnabled: input.DigestEnabled})
}

func (s *Service) enabled(ctx context.Context, userID string) (bool, error) {
	var enabled bool
	err := s.DB.QueryRowContext(ctx,
		"SELECT digest_enabled FROM email_preferences WHERE user_id = $1", userID).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return enabled, err
}

func (s *Service) unsubscribeToken(userID string) string {
	mac := hmac.New(sha256.New, s.EmailHMACKey)
	mac.Write([]byte("digest-unsubscribe-v1\n" + userID))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// ConfirmUnsubscribe serves GET /api/v1/account/email-unsubscribe?u=&token=
// It NEVER mutates state (#85): link prefetchers/scanners following the
// emailed URL must not silently unsubscribe anyone. It renders a
// confirmation form whose POST performs the unsubscribe.
func (s *Service) ConfirmUnsubscribe(w http.ResponseWriter, r *http.Request) {
	httpapi.PreventCaching(w)
	userID := r.URL.Query().Get("u")
	token := r.URL.Query().Get("token")
	if userID == "" || !hmac.Equal([]byte(token), []byte(s.unsubscribeToken(userID))) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; form-action 'self'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	_, _ = fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Unsubscribe</title></head><body>
<h1>Tennis Connect weekly digest</h1>
<p>Confirm: stop receiving the weekly digest email?</p>
<form method="post" action="/api/v1/account/email-unsubscribe">
<input type="hidden" name="u" value="%s">
<input type="hidden" name="token" value="%s">
<button type="submit">Unsubscribe</button>
</form></body></html>`, html.EscapeString(userID), html.EscapeString(token))
}

// Unsubscribe serves POST /api/v1/account/email-unsubscribe (form fields
// u, token). This is the state-changing step, reached only by an explicit
// submit from the confirmation page.
func (s *Service) Unsubscribe(w http.ResponseWriter, r *http.Request) {
	httpapi.PreventCaching(w)
	if err := r.ParseForm(); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	userID := r.PostForm.Get("u")
	token := r.PostForm.Get("token")
	if userID == "" || !hmac.Equal([]byte(token), []byte(s.unsubscribeToken(userID))) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	if _, err := s.DB.ExecContext(ctx, `
		INSERT INTO email_preferences (user_id, digest_enabled)
		VALUES ($1, false)
		ON CONFLICT (user_id) DO UPDATE SET digest_enabled = false, updated_at = now()`,
		userID); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("You have been unsubscribed from the Tennis Connect weekly digest.\n"))
}

type dueUser struct {
	userID     string
	encrypted  []byte
	lastDigest sql.NullTime
}

// RunDue sends digests when called inside the Monday 09:00 London window.
// The hourly app ticker calls it; out-of-window calls are no-ops.
func (s *Service) RunDue(ctx context.Context) error {
	nowUTC := s.now().UTC()
	local := nowUTC.In(london)
	if local.Weekday() != time.Monday || local.Hour() != 9 {
		return nil
	}
	sinceBound := nowUTC.Add(-6 * 24 * time.Hour)
	rows, err := s.DB.QueryContext(ctx, `
		SELECT p.user_id, u.email_encrypted, p.last_digest_at
		FROM email_preferences p
		JOIN users u ON u.id = p.user_id
		WHERE p.digest_enabled
			AND u.deleted_at IS NULL AND u.banned_at IS NULL
			AND (p.last_digest_at IS NULL OR p.last_digest_at < $1)
		ORDER BY p.user_id`, sinceBound)
	if err != nil {
		return err
	}
	var due []dueUser
	for rows.Next() {
		var u dueUser
		if err := rows.Scan(&u.userID, &u.encrypted, &u.lastDigest); err != nil {
			_ = rows.Close()
			return err
		}
		due = append(due, u)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}

	for _, u := range due {
		if err := s.processOne(ctx, u, nowUTC); err != nil {
			slog.Warn("digest user failed", "event", "digest.failed")
		}
	}
	return nil
}

func (s *Service) processOne(ctx context.Context, u dueUser, nowUTC time.Time) error {
	// Claim this week first (CAS on last_digest_at) so concurrent or
	// repeated ticker fires cannot double-send.
	res, err := s.DB.ExecContext(ctx, `
		UPDATE email_preferences
		SET last_digest_at = $1, updated_at = now()
		WHERE user_id = $2 AND last_digest_at IS NOT DISTINCT FROM $3`,
		nowUTC, u.userID, u.lastDigest)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	since := nowUTC.Add(-7 * 24 * time.Hour)
	if u.lastDigest.Valid {
		since = u.lastDigest.Time
	}
	var matches, pending, messages int
	queries := []struct {
		dest *int
		sql  string
	}{
		{&matches, "SELECT count(*) FROM matches WHERE (user_low = $1 OR user_high = $1) AND matched_at >= $2"},
		{&pending, "SELECT count(*) FROM matches WHERE chat_state = 'requested' AND chat_requested_by IS NOT NULL AND chat_requested_by <> $1 AND (user_low = $1 OR user_high = $1) AND matched_at <= $2"},
		{&messages, "SELECT count(*) FROM chat_envelopes WHERE recipient_id = $1 AND sender_id <> $1 AND created_at >= $2"},
	}
	for _, q := range queries {
		if err := s.DB.QueryRowContext(ctx, q.sql, u.userID, since).Scan(q.dest); err != nil {
			return err
		}
	}
	if matches == 0 && pending == 0 && messages == 0 {
		return nil // quiet week: claim recorded, no email
	}
	recipient, err := auth.DecryptEmail(u.encrypted, s.EmailEncryptionKey)
	if err != nil {
		return fmt.Errorf("decrypt recipient: %w", err)
	}
	var lines []string
	if matches > 0 {
		lines = append(lines, fmt.Sprintf("New matches this week: %d", matches))
	}
	if pending > 0 {
		lines = append(lines, fmt.Sprintf("Chat requests waiting for your reply: %d", pending))
	}
	if messages > 0 {
		lines = append(lines, fmt.Sprintf("New chat messages received: %d", messages))
	}
	unsub := s.AppBaseURL + "/api/v1/account/email-unsubscribe?u=" + u.userID +
		"&token=" + s.unsubscribeToken(u.userID)
	body := "Your Tennis Connect weekly digest:\n\n" + strings.Join(lines, "\n") +
		"\n\nOpen Tennis Connect to catch up.\nUnsubscribe: " + unsub + "\n"
	if s.Send != nil {
		return s.Send(ctx, recipient, "Your Tennis Connect weekly digest", body)
	}
	slog.Info("digest logged not sent (no mailer configured)", "event", "digest.logged")
	return nil
}
