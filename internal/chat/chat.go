// Package chat implements opt-in end-to-end encrypted 1:1 chat between
// matched players. The server is a blind relay: it stores ciphertext
// envelopes, public identity keys and franking signatures only. Private
// keys never leave the user's device; consent receipts and the chat
// state machine are enforced server-side.
package chat

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tennisconnect/internal/auth"
	"tennisconnect/internal/httpapi"
	"tennisconnect/internal/observability"
)

const (
	requestBudget   = 5 * time.Second
	ConsentVersion  = "chat-v1"
	maxCiphertext   = 16384
	maxWrappedKey   = 4096
	envelopeTTLDays = 7
	frankingTTLDays = 90
)

// Service serves identity, consent, chat state transitions and the
// ciphertext relay.
type Service struct {
	DB                 *sql.DB
	AppBaseURL         string
	EmailEncryptionKey []byte
	// NotifyChatRequest mails the other member about a pending request.
	// Optional; failures never fail the request itself.
	NotifyChatRequest func(ctx context.Context, recipientEmail string) error
	// NotifyPush optionally sends a Web Push notification to the user.
	NotifyPush func(ctx context.Context, userID string)
}

type identityInput struct {
	EncryptionPublicKey string `json:"encryption_public_key"`
	SigningPublicKey    string `json:"signing_public_key"`
}

type identityResponse struct {
	UserID              string `json:"user_id"`
	EncryptionPublicKey string `json:"encryption_public_key"`
	SigningPublicKey    string `json:"signing_public_key"`
	Fingerprint         string `json:"fingerprint"`
}

func decodeB64(value string) ([]byte, error) {
	if decoded, err := base64.RawURLEncoding.DecodeString(value); err == nil {
		return decoded, nil
	}
	return base64.URLEncoding.DecodeString(value)
}

func validUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i, char := range value {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if char != '-' {
				return false
			}
		case char >= '0' && char <= '9', char >= 'a' && char <= 'f', char >= 'A' && char <= 'F':
		default:
			return false
		}
	}
	return true
}

func fingerprint(encryptionPub, signingPub []byte) string {
	hash := sha256.New()
	hash.Write(encryptionPub)
	hash.Write(signingPub)
	return hex.EncodeToString(hash.Sum(nil))
}

// PublishIdentity registers or rotates the caller's device identity.
// Requires chat enabled and a current consent receipt.
func (s *Service) PublishIdentity(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	var input identityInput
	if !httpapi.DecodeJSON(w, r, &input) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	encPub, err := decodeB64(input.EncryptionPublicKey)
	signPub, errSign := decodeB64(input.SigningPublicKey)
	if err != nil || errSign != nil || len(encPub) != 32 || len(signPub) != ed25519.PublicKeySize {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid public keys")
		return
	}
	print := fingerprint(encPub, signPub)
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	var ready bool
	err = s.DB.QueryRowContext(ctx, `
		SELECT p.chat_enabled AND EXISTS (
			SELECT 1 FROM chat_consents c WHERE c.user_id = p.user_id AND c.version = $2)
		FROM profiles p WHERE p.user_id = $1`, userID, ConsentVersion).Scan(&ready)
	if err != nil || !ready {
		httpapi.WriteError(w, http.StatusConflict, "chat setup incomplete")
		return
	}
	var revoked bool
	if err := s.DB.QueryRowContext(ctx,
		"SELECT EXISTS (SELECT 1 FROM revoked_identity_fingerprints WHERE fingerprint = $1)", print).Scan(&revoked); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if revoked {
		httpapi.WriteError(w, http.StatusForbidden, "chat setup incomplete")
		return
	}
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO identity_keys (user_id, encryption_public_key, signing_public_key, fingerprint)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id) DO UPDATE SET
			encryption_public_key = EXCLUDED.encryption_public_key,
			signing_public_key = EXCLUDED.signing_public_key,
			fingerprint = EXCLUDED.fingerprint,
			updated_at = now()`,
		userID, input.EncryptionPublicKey, input.SigningPublicKey, print)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	slog.Info("chat.identity_published", "event", "chat.identity_published",
		"actor_ref", observability.ActorRef(userID))
	httpapi.WriteJSON(w, http.StatusOK, identityResponse{
		UserID:              userID,
		EncryptionPublicKey: input.EncryptionPublicKey,
		SigningPublicKey:    input.SigningPublicKey,
		Fingerprint:         print,
	})
}

// OwnIdentity serves GET /api/v1/chat/identity/me: the caller's own
// user id + fingerprint (404 shape {"exists":false} semantics via
// fingerprint empty) so the client can detect an existing setup.
func (s *Service) OwnIdentity(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	var encPub, signPub, print sql.NullString
	_ = s.DB.QueryRowContext(ctx,
		"SELECT encryption_public_key, signing_public_key, fingerprint FROM identity_keys WHERE user_id = $1",
		userID).Scan(&encPub, &signPub, &print)
	response := map[string]any{
		"user_id": userID,
		"exists":  print.Valid,
	}
	if print.Valid {
		response["encryption_public_key"] = encPub.String
		response["signing_public_key"] = signPub.String
		response["fingerprint"] = print.String
	}
	httpapi.WriteJSON(w, http.StatusOK, response)
}

// GetIdentity serves GET /api/v1/chat/identity/{userId}. Only users who
// share a match may fetch each other's public keys.
func (s *Service) GetIdentity(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	targetID := strings.ToLower(r.PathValue("userId"))
	if !validUUID(targetID) {
		httpapi.WriteError(w, http.StatusNotFound, "player not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	var encPub, signPub, print string
	err := s.DB.QueryRowContext(ctx, `
		SELECT i.encryption_public_key, i.signing_public_key, i.fingerprint
		FROM identity_keys i
		WHERE i.user_id = $1 AND EXISTS (
			SELECT 1 FROM matches m
			WHERE (m.user_low = $2 AND m.user_high = $1) OR (m.user_low = $1 AND m.user_high = $2))`,
		targetID, userID).Scan(&encPub, &signPub, &print)
	if errors.Is(err, sql.ErrNoRows) {
		httpapi.WriteError(w, http.StatusNotFound, "player not found")
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, identityResponse{
		UserID:              targetID,
		EncryptionPublicKey: encPub,
		SigningPublicKey:    signPub,
		Fingerprint:         print,
	})
}

// Consent records agreement to the current chat document version.
func (s *Service) Consent(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	var input struct {
		Version string `json:"version"`
	}
	if !httpapi.DecodeJSON(w, r, &input) || input.Version != ConsentVersion {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO chat_consents (user_id, version) VALUES ($1, $2)
		ON CONFLICT (user_id, version) DO NOTHING`, userID, input.Version)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]string{"version": input.Version})
}

type recoveryInput struct {
	WrappedKey string `json:"wrapped_key_b64"`
	Salt       string `json:"salt_b64"`
}

// PutRecovery stores (or replaces) the caller's recovery-wrapped identity
// blob. The server cannot unwrap it: the recovery code never leaves the user.
func (s *Service) PutRecovery(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	var input recoveryInput
	if !httpapi.DecodeJSON(w, r, &input) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	wrapped, err := decodeB64(input.WrappedKey)
	salt, errSalt := decodeB64(input.Salt)
	if err != nil || errSalt != nil || len(wrapped) < 16 || len(wrapped) > maxWrappedKey || len(salt) != 16 {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid recovery blob")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO chat_recovery (user_id, wrapped_key, salt) VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE SET
			wrapped_key = EXCLUDED.wrapped_key, salt = EXCLUDED.salt, updated_at = now()`,
		userID, wrapped, salt)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetRecovery returns the caller's own recovery blob for device recovery.
func (s *Service) GetRecovery(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	var wrapped, salt []byte
	err := s.DB.QueryRowContext(ctx,
		"SELECT wrapped_key, salt FROM chat_recovery WHERE user_id = $1", userID).Scan(&wrapped, &salt)
	if errors.Is(err, sql.ErrNoRows) {
		httpapi.WriteError(w, http.StatusNotFound, "no recovery data")
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]string{
		"wrapped_key_b64": base64.RawURLEncoding.EncodeToString(wrapped),
		"salt_b64":        base64.RawURLEncoding.EncodeToString(salt),
	})
}

type matchChatRow struct {
	low, high   string
	state       string
	requestedBy sql.NullString
	otherLive   bool
	otherID     string
	blocked     bool
}

// loadMatchChat locks the match row and computes the shared predicates.
// Caller must be a member (checked by the query).
func loadMatchChat(ctx context.Context, tx *sql.Tx, matchID, userID string, lock bool) (matchChatRow, bool, error) {
	lockClause := ""
	if lock {
		lockClause = " FOR UPDATE OF m"
	}
	var row matchChatRow
	err := tx.QueryRowContext(ctx, `
		SELECT m.user_low, m.user_high, m.chat_state, m.chat_requested_by,
			u.id IS NOT NULL AND u.deleted_at IS NULL AND u.banned_at IS NULL,
			(SELECT EXISTS (SELECT 1 FROM blocks b
				WHERE (b.blocker_id = m.user_low AND b.blocked_id = m.user_high)
				   OR (b.blocker_id = m.user_high AND b.blocked_id = m.user_low)))
		FROM matches m
		JOIN users u ON u.id = CASE WHEN m.user_low = $2 THEN m.user_high ELSE m.user_low END
		WHERE m.id = $1 AND (m.user_low = $2 OR m.user_high = $2)`+lockClause, matchID, userID).
		Scan(&row.low, &row.high, &row.state, &row.requestedBy, &row.otherLive, &row.blocked)
	if errors.Is(err, sql.ErrNoRows) {
		return row, false, nil
	}
	if err != nil {
		return row, false, err
	}
	if row.low == userID {
		row.otherID = row.high
	} else {
		row.otherID = row.low
	}
	return row, true, nil
}

// chatReady reports whether userID has chat enabled, a current consent
// receipt, and a published identity.
func chatReady(ctx context.Context, tx *sql.Tx, userID string) (bool, error) {
	var ready bool
	err := tx.QueryRowContext(ctx, `
		SELECT p.chat_enabled
			AND EXISTS (SELECT 1 FROM chat_consents c WHERE c.user_id = $1 AND c.version = $2)
			AND EXISTS (SELECT 1 FROM identity_keys i WHERE i.user_id = $1)
		FROM profiles p WHERE p.user_id = $1`, userID, ConsentVersion).Scan(&ready)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return ready, err
}

// Request serves POST /api/v1/matches/{id}/chat/request.
func (s *Service) Request(w http.ResponseWriter, r *http.Request, userID string) {
	s.transition(w, r, userID, "request")
}

// Accept serves POST /api/v1/matches/{id}/chat/accept.
func (s *Service) Accept(w http.ResponseWriter, r *http.Request, userID string) {
	s.transition(w, r, userID, "accept")
}

// Decline serves POST /api/v1/matches/{id}/chat/decline.
func (s *Service) Decline(w http.ResponseWriter, r *http.Request, userID string) {
	s.transition(w, r, userID, "decline")
}

func (s *Service) transition(w http.ResponseWriter, r *http.Request, userID, action string) {
	httpapi.PreventCaching(w)
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	matchID := r.PathValue("id")
	if !validUUID(matchID) {
		httpapi.WriteError(w, http.StatusNotFound, "match not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	defer tx.Rollback()
	row, found, err := loadMatchChat(ctx, tx, matchID, userID, true)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if !found || !row.otherLive || row.blocked {
		httpapi.WriteError(w, http.StatusNotFound, "match not found")
		return
	}
	notifyOther := ""
	switch action {
	case "request":
		if row.state != "none" {
			httpapi.WriteError(w, http.StatusConflict, "chat request not available")
			return
		}
		ready, err := chatReady(ctx, tx, userID)
		if err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		if !ready {
			httpapi.WriteError(w, http.StatusConflict, "finish chat setup first")
			return
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE matches SET chat_state = 'requested', chat_requested_by = $2, chat_requested_at = now()
			WHERE id = $1`, matchID, userID); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		notifyOther = row.otherID
	case "accept", "decline":
		if row.state != "requested" || !row.requestedBy.Valid || row.requestedBy.String == userID {
			httpapi.WriteError(w, http.StatusConflict, "no pending chat request")
			return
		}
		ready, err := chatReady(ctx, tx, userID)
		if err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		if action == "accept" && !ready {
			httpapi.WriteError(w, http.StatusConflict, "finish chat setup first")
			return
		}
		newState := "active"
		if action == "decline" {
			newState = "declined"
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE matches SET chat_state = $2 WHERE id = $1", matchID, newState); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	slog.Info("chat.transition", "event", "chat.transition", "action", action,
		"actor_ref", observability.ActorRef(userID), "match_ref", observability.ActorRef(matchID))
	if notifyOther != "" {
		s.notify(ctx, notifyOther)
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]string{"status": action})
}

func (s *Service) notify(ctx context.Context, userID string) {
	if s.NotifyPush != nil {
		s.NotifyPush(ctx, userID)
	}
	if s.NotifyChatRequest == nil {
		return
	}
	var encrypted []byte
	if err := s.DB.QueryRowContext(ctx,
		"SELECT email_encrypted FROM users WHERE id = $1", userID).Scan(&encrypted); err != nil {
		return
	}
	email, err := auth.DecryptEmail(encrypted, s.EmailEncryptionKey)
	if err != nil {
		slog.Warn("chat.notify_failed", "event", "chat.notify_failed", "error_kind", "decrypt_failed")
		return
	}
	if err := s.NotifyChatRequest(ctx, email); err != nil {
		slog.Warn("chat.notify_failed", "event", "chat.notify_failed", "error_kind", "provider_failed")
	}
}

type envelopeInput struct {
	MatchID    string `json:"match_id"`
	Seq        int64  `json:"seq"`
	ClientTS   string `json:"client_ts"`
	Ciphertext string `json:"ciphertext_b64"`
	Nonce      string `json:"nonce_b64"`
	FrankSig   string `json:"frank_sig_b64"`
	// Ratchet header (optional during rollout from v1).
	HeaderDHpub string `json:"header_dh_pub"`
	HeaderPN    *int   `json:"header_pn"`
	HeaderOPKID *int64 `json:"header_opk_id"`
	HeaderN     *int   `json:"header_n"`
	EphPub      string `json:"eph_pub"`
}

func frankMessage(matchID, senderID string, seq int64, clientTS string, ciphertextHash []byte) []byte {
	payload := append([]byte{}, ciphertextHash...)
	payload = append(payload, '|')
	payload = append(payload, matchID...)
	payload = append(payload, '|')
	payload = append(payload, senderID...)
	payload = append(payload, '|')
	payload = append(payload, strconv.FormatInt(seq, 10)...)
	payload = append(payload, '|')
	payload = append(payload, clientTS...)
	return payload
}

// frankMessageV2 binds the ratchet header into the signed payload.
func frankMessageV2(matchID, senderID string, seq int64, clientTS string, ciphertextHash []byte, dhPub string, pn int) []byte {
	payload := frankMessage(matchID, senderID, seq, clientTS, ciphertextHash)
	payload = append(payload, '|')
	payload = append(payload, dhPub...)
	payload = append(payload, '|')
	payload = append(payload, strconv.Itoa(pn)...)
	return payload
}

// Send serves POST /api/v1/chat/messages. The server verifies membership,
// state, size and the franking signature; content stays opaque.
func (s *Service) Send(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	var input envelopeInput
	if !httpapi.DecodeJSONLimit(w, r, &input, 64*1024) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if !validUUID(input.MatchID) || input.Seq < 0 || input.Seq > 1000000 {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	clientTS, err := time.Parse(time.RFC3339Nano, input.ClientTS)
	if err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	ciphertext, err := decodeB64(input.Ciphertext)
	nonce, errNonce := decodeB64(input.Nonce)
	sig, errSig := decodeB64(input.FrankSig)
	if err != nil || errNonce != nil || errSig != nil ||
		len(ciphertext) < 1 || len(ciphertext) > maxCiphertext ||
		len(nonce) != 12 || len(sig) != ed25519.SignatureSize {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid envelope")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	defer tx.Rollback()
	row, found, err := loadMatchChat(ctx, tx, input.MatchID, userID, true)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if !found || row.state != "active" || !row.otherLive || row.blocked {
		httpapi.WriteError(w, http.StatusConflict, "chat is not active")
		return
	}
	var signPubText string
	err = tx.QueryRowContext(ctx,
		"SELECT signing_public_key FROM identity_keys WHERE user_id = $1", userID).Scan(&signPubText)
	if err != nil {
		httpapi.WriteError(w, http.StatusConflict, "chat is not active")
		return
	}
	signPub, err := decodeB64(signPubText)
	if err != nil || len(signPub) != ed25519.PublicKeySize {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	hash := sha256.Sum256(ciphertext)
	hasHeader := input.HeaderDHpub != ""
	// Canonicalize exactly as stored/relayed so receipts verify later (#56):
	// match id lowercased, timestamp as UTC RFC3339Nano.
	canonMatchID := strings.ToLower(input.MatchID)
	canonTS := clientTS.UTC().Format(time.RFC3339Nano)
	verifyPayload := frankMessage(canonMatchID, userID, input.Seq, canonTS, hash[:])
	if hasHeader {
		pn := 0
		if input.HeaderPN != nil {
			pn = *input.HeaderPN
		}
		if pn < 0 || pn > 100000 || (input.HeaderN != nil && (*input.HeaderN < 0 || *input.HeaderN > 100000)) {
			httpapi.WriteError(w, http.StatusBadRequest, "invalid envelope")
			return
		}
		verifyPayload = frankMessageV2(canonMatchID, userID, input.Seq, canonTS, hash[:], input.HeaderDHpub, pn)
	}
	if !ed25519.Verify(ed25519.PublicKey(signPub), verifyPayload, sig) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid envelope signature")
		return
	}
	var id string
	var headerDH any
	var headerPN any
	var headerOPK any
	var ephPub any
	var headerN any
	if input.HeaderN != nil {
		headerN = *input.HeaderN
	}
	if input.EphPub != "" {
		ephPub = input.EphPub
	}
	if hasHeader {
		headerDH = input.HeaderDHpub
		pn := 0
		if input.HeaderPN != nil {
			pn = *input.HeaderPN
		}
		headerPN = pn
		if input.HeaderOPKID != nil {
			headerOPK = *input.HeaderOPKID
		}
	}
	err = tx.QueryRowContext(ctx, `
		INSERT INTO chat_envelopes (match_id, sender_id, recipient_id, seq, client_ts, ciphertext, nonce, frank_sig, ciphertext_hash, header_dh_pub, header_pn, header_opk_id, eph_pub, header_n)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14) RETURNING id`,
		input.MatchID, userID, row.otherID, input.Seq, clientTS, ciphertext, nonce, sig, hash[:], headerDH, headerPN, headerOPK, ephPub, headerN).Scan(&id)
	if err != nil {
		if strings.Contains(err.Error(), "unique") || strings.Contains(err.Error(), "duplicate") {
			httpapi.WriteError(w, http.StatusConflict, "message already sent")
			return
		}
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO chat_franking (match_id, sender_id, recipient_id, seq, client_ts, ciphertext_hash, frank_sig)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (match_id, sender_id, seq) DO UPDATE SET
			ciphertext_hash = EXCLUDED.ciphertext_hash,
			frank_sig = EXCLUDED.frank_sig,
			client_ts = EXCLUDED.client_ts,
			recipient_id = EXCLUDED.recipient_id`,
		input.MatchID, userID, row.otherID, input.Seq, clientTS, hash[:], sig); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if err := tx.Commit(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, map[string]string{"id": id})
}

type envelopeItem struct {
	ID          string `json:"id"`
	MatchID     string `json:"match_id"`
	SenderID    string `json:"sender_id"`
	Seq         int64  `json:"seq"`
	ClientTS    string `json:"client_ts"`
	Ciphertext  string `json:"ciphertext_b64"`
	Nonce       string `json:"nonce_b64"`
	FrankSig    string `json:"frank_sig_b64"`
	CreatedAt   string `json:"created_at"`
	HeaderDHPub string `json:"header_dh_pub,omitempty"`
	HeaderPN    *int   `json:"header_pn,omitempty"`
	HeaderOPKID *int64 `json:"header_opk_id,omitempty"`
	HeaderN     *int   `json:"header_n,omitempty"`
	EphPub      string `json:"eph_pub,omitempty"`
}

// List serves GET /api/v1/chat/messages?match_id=. Returns undelivered
// envelopes for the caller (deletion happens on ack, not on read).
func (s *Service) List(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	matchID := r.URL.Query().Get("match_id")
	if !validUUID(matchID) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	defer tx.Rollback()
	row, found, err := loadMatchChat(ctx, tx, matchID, userID, false)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if !found || row.state != "active" {
		httpapi.WriteError(w, http.StatusConflict, "chat is not active")
		return
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT id, match_id, sender_id, seq, client_ts, ciphertext, nonce, frank_sig, created_at, header_dh_pub, header_pn, header_opk_id, eph_pub, header_n
		FROM chat_envelopes WHERE match_id = $1 AND recipient_id = $2
		ORDER BY created_at, id`, matchID, userID)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	defer rows.Close()
	items := []envelopeItem{}
	for rows.Next() {
		var item envelopeItem
		var ct, nonce, sig []byte
		var clientTS, created time.Time
		var headerDH sql.NullString
		var headerPN sql.NullInt64
		var headerOPK sql.NullInt64
		var ephPub sql.NullString
		var headerN sql.NullInt64
		if err := rows.Scan(&item.ID, &item.MatchID, &item.SenderID, &item.Seq,
			&clientTS, &ct, &nonce, &sig, &created, &headerDH, &headerPN, &headerOPK, &ephPub, &headerN); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		if headerDH.Valid {
			item.HeaderDHPub = headerDH.String
		}
		if headerPN.Valid {
			pn := int(headerPN.Int64)
			item.HeaderPN = &pn
		}
		if headerOPK.Valid {
			opk := headerOPK.Int64
			item.HeaderOPKID = &opk
		}
		if ephPub.Valid {
			item.EphPub = ephPub.String
		}
		if headerN.Valid {
			n := int(headerN.Int64)
			item.HeaderN = &n
		}
		item.ClientTS = clientTS.UTC().Format(time.RFC3339Nano)
		item.CreatedAt = created.UTC().Format(time.RFC3339Nano)
		item.Ciphertext = base64.RawURLEncoding.EncodeToString(ct)
		item.Nonce = base64.RawURLEncoding.EncodeToString(nonce)
		item.FrankSig = base64.RawURLEncoding.EncodeToString(sig)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string][]envelopeItem{"messages": items})
}

// Ack serves POST /api/v1/chat/messages/ack {ids:[...]}: deletes the
// caller's delivered envelopes.
func (s *Service) Ack(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	var input struct {
		IDs []string `json:"ids"`
	}
	if !httpapi.DecodeJSON(w, r, &input) || len(input.IDs) > 100 {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	for _, id := range input.IDs {
		if !validUUID(id) {
			httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	if len(input.IDs) > 0 {
		if _, err := s.DB.ExecContext(ctx,
			"DELETE FROM chat_envelopes WHERE id = ANY($1::uuid[]) AND recipient_id = $2",
			input.IDs, userID); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// CleanupExpired purges undelivered envelopes after 7 days and franking
// receipts after 90 days.
func (s *Service) CleanupExpired(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx,
		"DELETE FROM chat_envelopes WHERE created_at < now() - make_interval(days => $1)", envelopeTTLDays); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx,
		"DELETE FROM chat_franking WHERE created_at < now() - make_interval(days => $1)", frankingTTLDays)
	return err
}

// ---- prekey bundles (#52) ----

const maxOneTimePrekeys = 100

type bundleInput struct {
	SignedPrekey struct {
		PublicKey string `json:"public_key"`
		Signature string `json:"signature"`
	} `json:"signed_prekey"`
	OneTimePrekeys []string `json:"one_time_prekeys"`
}

type bundleResponse struct {
	UserID                string `json:"user_id"`
	EncryptionPublicKey   string `json:"encryption_public_key"`
	SignedPrekeyPublicKey string `json:"signed_prekey_public_key,omitempty"`
	SignedPrekeySignature string `json:"signed_prekey_signature,omitempty"`
	OneTimePrekey         *struct {
		ID        int64  `json:"id"`
		PublicKey string `json:"public_key"`
	} `json:"one_time_prekey,omitempty"`
	Reduced bool `json:"reduced"`
	// OwnNextSeq is the caller's next envelope seq for this match (derived
	// from envelopes + franking receipts), so a recovered device does not
	// restart seq at 0 and collide with already-acked messages (#94).
	OwnNextSeq int64 `json:"own_next_seq"`
}

// PutBundle stores/replaces the caller's signed prekey and tops up
// one-time prekeys (unconsumed inventory capped at 100).
func (s *Service) PutBundle(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	var input bundleInput
	if !httpapi.DecodeJSONLimit(w, r, &input, 64*1024) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	spk, err := decodeB64(input.SignedPrekey.PublicKey)
	sig, errSig := decodeB64(input.SignedPrekey.Signature)
	if err != nil || errSig != nil || len(spk) != 32 || len(sig) != ed25519.SignatureSize {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid signed prekey")
		return
	}
	if len(input.OneTimePrekeys) > maxOneTimePrekeys {
		httpapi.WriteError(w, http.StatusBadRequest, "too many one-time prekeys")
		return
	}
	decoded := make([]string, 0, len(input.OneTimePrekeys))
	for _, value := range input.OneTimePrekeys {
		raw, err := decodeB64(value)
		if err != nil || len(raw) != 32 {
			httpapi.WriteError(w, http.StatusBadRequest, "invalid one-time prekey")
			return
		}
		decoded = append(decoded, value)
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO chat_signed_prekeys (user_id, public_key, signature, key_id)
		VALUES ($1, $2, $3, 1)
		ON CONFLICT (user_id) DO UPDATE SET
			public_key = EXCLUDED.public_key, signature = EXCLUDED.signature,
			key_id = chat_signed_prekeys.key_id + 1, updated_at = now()`,
		userID, input.SignedPrekey.PublicKey, input.SignedPrekey.Signature); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	var unconsumed int
	if err := tx.QueryRowContext(ctx,
		"SELECT count(*) FROM chat_one_time_prekeys WHERE user_id = $1 AND consumed_at IS NULL", userID).Scan(&unconsumed); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	room := maxOneTimePrekeys - unconsumed
	insertedIDs := []int64{}
	for i, value := range decoded {
		if i >= room {
			break
		}
		var id int64
		if err := tx.QueryRowContext(ctx,
			"INSERT INTO chat_one_time_prekeys (user_id, public_key) VALUES ($1, $2) RETURNING id", userID, value).Scan(&id); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		insertedIDs = append(insertedIDs, id)
	}
	if err := tx.Commit(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"one_time_prekey_ids": insertedIDs})
}

// GetBundle serves GET /api/v1/chat/bundle/{userId}: matched-pair gated.
// Atomically consumes one one-time prekey; reduced=true when none remain.
func (s *Service) GetBundle(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	targetID := strings.ToLower(r.PathValue("userId"))
	if !validUUID(targetID) {
		httpapi.WriteError(w, http.StatusNotFound, "player not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	// Rate-limit bundle fetches per (caller,target) pair so a matched
	// adversary cannot drain the victim's one-time prekeys (#58): at most
	// 20 consumptions per hour; beyond that the bundle is reduced-only
	// (no further OPK is consumed) instead of failing establishment.
	consumeAllowed := s.allowBundleFetch(ctx, userID, targetID)
	_ = consumeAllowed
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	defer tx.Rollback()
	var encPub string
	err = tx.QueryRowContext(ctx, `
		SELECT i.encryption_public_key FROM identity_keys i
		WHERE i.user_id = $1 AND EXISTS (
			SELECT 1 FROM matches m
			WHERE (m.user_low = $2 AND m.user_high = $1) OR (m.user_low = $1 AND m.user_high = $2))`,
		targetID, userID).Scan(&encPub)
	if errors.Is(err, sql.ErrNoRows) {
		httpapi.WriteError(w, http.StatusNotFound, "player not found")
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	var spkPub, spkSig sql.NullString
	_ = tx.QueryRowContext(ctx,
		"SELECT public_key, signature FROM chat_signed_prekeys WHERE user_id = $1", targetID).Scan(&spkPub, &spkSig)
	var opkID sql.NullInt64
	var opkPub sql.NullString
	if consumeAllowed {
		err = tx.QueryRowContext(ctx, `
			UPDATE chat_one_time_prekeys SET consumed_at = now()
			WHERE id = (SELECT id FROM chat_one_time_prekeys
				WHERE user_id = $1 AND consumed_at IS NULL ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED)
			RETURNING id, public_key`, targetID).Scan(&opkID, &opkPub)
	} else {
		err = sql.ErrNoRows
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	var ownNextSeq int64
	_ = tx.QueryRowContext(ctx, `
		SELECT COALESCE(max(seq), -1) + 1 FROM (
			SELECT seq FROM chat_envelopes
			WHERE sender_id = $1 AND match_id = (SELECT id FROM matches WHERE (user_low = $2 AND user_high = $1) OR (user_low = $1 AND user_high = $2))
			UNION ALL
			SELECT seq FROM chat_franking
			WHERE sender_id = $1 AND match_id = (SELECT id FROM matches WHERE (user_low = $2 AND user_high = $1) OR (user_low = $1 AND user_high = $2))
		) seen`, userID, targetID).Scan(&ownNextSeq)
	if err := tx.Commit(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	response := bundleResponse{UserID: targetID, EncryptionPublicKey: encPub, Reduced: true, OwnNextSeq: ownNextSeq}
	if spkPub.Valid {
		response.SignedPrekeyPublicKey = spkPub.String
		response.SignedPrekeySignature = spkSig.String
	}
	if opkID.Valid {
		response.OneTimePrekey = &struct {
			ID        int64  `json:"id"`
			PublicKey string `json:"public_key"`
		}{ID: opkID.Int64, PublicKey: opkPub.String}
		response.Reduced = false
	}
	httpapi.WriteJSON(w, http.StatusOK, response)
}

// allowBundleFetch counts bundle fetches per (caller,target) pair in the
// shared auth rate-limit table (HMACed keys, hourly window). 20/hour is
// far above legitimate establishment+replenish use and caps drain speed.
func (s *Service) allowBundleFetch(ctx context.Context, callerID, targetID string) bool {
	windowStart := time.Now().UTC().Truncate(time.Hour)
	key := sha256.Sum256([]byte("chat-bundle|" + callerID + "|" + targetID))
	var attempts int
	err := s.DB.QueryRowContext(ctx, `
		INSERT INTO auth_rate_limits (key_hash, window_start, attempts)
		VALUES ($1, $2, 1)
		ON CONFLICT (key_hash, window_start)
		DO UPDATE SET attempts = auth_rate_limits.attempts + 1
		RETURNING attempts`, key[:], windowStart).Scan(&attempts)
	if err != nil {
		return false
	}
	return attempts <= 20
}
