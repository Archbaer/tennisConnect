package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"tennisconnect/internal/httpapi"
	"tennisconnect/internal/observability"
)

// NormalizeEmail trims and validates an address, lower-casing only the domain.
func NormalizeEmail(raw string) (string, error) { return normalizeEmail(raw) }

func normalizeEmail(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > 254 {
		return "", errors.New("invalid email")
	}
	address, err := mail.ParseAddress(trimmed)
	if err != nil || address.Address != trimmed {
		return "", errors.New("invalid email")
	}
	separator := strings.LastIndex(address.Address, "@")
	if separator < 1 || separator == len(address.Address)-1 {
		return "", errors.New("invalid email")
	}
	// SMTP local parts can be case-sensitive; only the domain is case-insensitive.
	return address.Address[:separator] + "@" + strings.ToLower(address.Address[separator+1:]), nil
}

func isAdult(dob, now time.Time) bool {
	if dob.After(now) {
		return false
	}
	age := now.Year() - dob.Year()
	if now.Month() < dob.Month() || (now.Month() == dob.Month() && now.Day() < dob.Day()) {
		age--
	}
	return age >= 18
}

func newToken() (string, [32]byte, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", [32]byte{}, errors.New("could not generate token")
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	return token, sha256.Sum256([]byte(token)), nil
}

// EncryptEmail encrypts an address with the domain-separated e-mail key.
func EncryptEmail(email string, key []byte) ([]byte, error) { return encryptEmail(email, key) }

// DecryptEmail reverses EncryptEmail (AES-GCM, nonce-prefixed) for
// server-initiated mail to an existing account, e.g. chat notifications.
func DecryptEmail(encrypted, key []byte) (string, error) {
	if len(key) != 32 {
		return "", errors.New("email encryption key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", errors.New("could not configure email encryption")
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", errors.New("could not configure email encryption")
	}
	if len(encrypted) < gcm.NonceSize() {
		return "", errors.New("could not decrypt email")
	}
	plain, err := gcm.Open(nil, encrypted[:gcm.NonceSize()], encrypted[gcm.NonceSize():], []byte("email-v1"))
	if err != nil {
		return "", errors.New("could not decrypt email")
	}
	return string(plain), nil
}

func encryptEmail(email string, key []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, errors.New("email encryption key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errors.New("could not configure email encryption")
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, errors.New("could not configure email encryption")
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, errors.New("could not encrypt email")
	}
	ciphertext := append([]byte{}, nonce...)
	return gcm.Seal(ciphertext, nonce, []byte(email), []byte("email-v1")), nil
}

func clientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		forwarded := r.Header.Get("X-Forwarded-For")
		parts := strings.Split(forwarded, ",")
		// The trusted proxy appends the rightmost address; earlier values are client-controlled.
		if address, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1])); err == nil {
			return address.String()
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return ""
	}
	address, err := netip.ParseAddr(host)
	if err != nil {
		return ""
	}
	return address.String()
}

type Service struct {
	DB                 *sql.DB
	AppBaseURL         string
	EmailEncryptionKey []byte
	EmailHMACKey       []byte
	CookieSecure       bool
	TrustProxy         bool
	SendMagicLink      func(context.Context, string, string) error
}

// EmailLookupHMAC returns the stable lookup key for an address.
func EmailLookupHMAC(email string, key []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("email-lookup-v1\x00" + email))
	return mac.Sum(nil)
}

func (a *Service) lookupHMAC(email string) []byte { return EmailLookupHMAC(email, a.EmailHMACKey) }

// ClientIP returns the proxy-appended client address, or the socket address.
func ClientIP(r *http.Request, trustProxy bool) string { return clientIP(r, trustProxy) }

func (a *Service) rateLimitHMAC(kind, identifier string) []byte {
	mac := hmac.New(sha256.New, a.EmailHMACKey)
	mac.Write([]byte("auth-rate-limit-v1\x00" + kind + "\x00" + identifier))
	return mac.Sum(nil)
}

func (a *Service) allowAuthAttempt(ctx context.Context, kind, identifier string, limit int, now time.Time) (bool, int, error) {
	windowStart := now.UTC().Truncate(time.Hour)
	var attempts int
	err := a.DB.QueryRowContext(ctx, `
		INSERT INTO auth_rate_limits (key_hash, window_start, attempts)
		VALUES ($1, $2, 1)
		ON CONFLICT (key_hash, window_start)
		DO UPDATE SET attempts = auth_rate_limits.attempts + 1
		RETURNING attempts`, a.rateLimitHMAC(kind, identifier), windowStart).Scan(&attempts)
	if err != nil {
		return false, 0, err
	}
	retryAfter := int(windowStart.Add(time.Hour).Sub(now).Seconds())
	if retryAfter < 1 {
		retryAfter = 1
	}
	return attempts <= limit, retryAfter, nil
}

func (a *Service) limitIP(ctx context.Context, w http.ResponseWriter, r *http.Request) bool {
	ip := clientIP(r, a.TrustProxy)
	if ip == "" {
		ip = "unknown"
	}
	allowed, retryAfter, err := a.allowAuthAttempt(ctx, "ip", ip, 20, time.Now().UTC())
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return false
	}
	if !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		httpapi.WriteError(w, http.StatusTooManyRequests, "too many requests")
	}
	return allowed
}

// logAuthFailure records one fixed-schema event per rejected sign-in action.
// The reason is an enum; addresses, tokens and IPs never reach the log.
func logAuthFailure(reason string) {
	slog.Warn("auth.login_failed", "event", "auth.login_failed", "reason", reason)
}

// logAuthSuccess records a completed sign-in with a pseudonymous actor ref.
func logAuthSuccess(userID string) {
	slog.Info("auth.login_succeeded", "event", "auth.login_succeeded",
		"actor_ref", observability.ActorRef(userID))
}

func (a *Service) CleanupExpired(ctx context.Context) error {
	for _, query := range []string{
		"DELETE FROM login_tokens WHERE expires_at <= now()",
		"DELETE FROM sessions WHERE expires_at <= now()",
		"DELETE FROM auth_rate_limits WHERE window_start < now() - interval '2 hours'",
		"DELETE FROM recovery_sessions WHERE expires_at <= now()",
	} {
		if _, err := a.DB.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	return nil
}

func (a *Service) RequestLink(w http.ResponseWriter, r *http.Request) {
	if !a.validOrigin(r) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var input struct {
		Email string `json:"email"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	email, err := normalizeEmail(input.Email)
	if err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}

	if !a.limitIP(ctx, w, r) {
		logAuthFailure("rate_limited")
		return
	}
	now := time.Now().UTC()
	// A pending unexpired link bound to another browser must neither be
	// replaced nor burn the owner's email budget (#80): anyone who knows
	// the address could otherwise kill the victim's live link and lock
	// them out for the window by spending all 5 attempts from elsewhere.
	// The binding cookie holds hex(sha256(token)) == hex(token_hash).
	var existingHash []byte
	var existingExpiry time.Time
	qerr := a.DB.QueryRowContext(ctx,
		"SELECT token_hash, expires_at FROM login_tokens WHERE email_lookup_hmac = $1",
		a.lookupHMAC(email)).Scan(&existingHash, &existingExpiry)
	if qerr != nil && !errors.Is(qerr, sql.ErrNoRows) {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if qerr == nil && existingExpiry.After(now) {
		bound := false
		if cookie, cerr := r.Cookie(linkCookieNameFor(a.CookieSecure)); cerr == nil {
			bound = subtle.ConstantTimeCompare(
				[]byte(cookie.Value), []byte(hex.EncodeToString(existingHash))) == 1
		}
		if !bound {
			// Indistinguishable from success; the original link stays valid.
			slog.Info("auth.link_requested", "event", "auth.link_requested")
			httpapi.WriteJSON(w, http.StatusOK, map[string]string{"message": "check your email"})
			return
		}
	}
	allowed, retryAfter, err := a.allowAuthAttempt(ctx, "email", email, 5, now)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if !allowed {
		logAuthFailure("rate_limited")
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		httpapi.WriteError(w, http.StatusTooManyRequests, "too many requests")
		return
	}
	token, hash, err := newToken()
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "temporarily unavailable")
		return
	}
	encrypted, err := encryptEmail(email, a.EmailEncryptionKey)
	if err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "temporarily unavailable")
		return
	}
	_, err = a.DB.ExecContext(ctx, `
		INSERT INTO login_tokens (token_hash, email_encrypted, email_lookup_hmac, expires_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (email_lookup_hmac) DO UPDATE SET
			token_hash = EXCLUDED.token_hash,
			email_encrypted = EXCLUDED.email_encrypted,
			expires_at = EXCLUDED.expires_at,
			created_at = EXCLUDED.created_at`, hash[:], encrypted, a.lookupHMAC(email), now.Add(15*time.Minute))
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	setLinkCookie(w, token, a.CookieSecure)
	magicLink := a.AppBaseURL + "/auth/verify?token=" + url.QueryEscape(token)
	if err := a.SendMagicLink(ctx, email, magicLink); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "sign-in email unavailable")
		return
	}
	slog.Info("auth.link_requested", "event", "auth.link_requested")
	httpapi.WriteJSON(w, http.StatusOK, map[string]string{"message": "check your email"})
}

func (a *Service) validOrigin(r *http.Request) bool {
	return httpapi.OriginAllowed(r, a.AppBaseURL)
}

func (a *Service) validFormOrigin(r *http.Request) bool {
	return httpapi.OriginAllowedForm(r, a.AppBaseURL)
}
