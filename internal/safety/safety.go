// Package safety accepts player reports and serves the reviewer queue that
// dismisses reports or permanently bans the reported account.
package safety

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"tennisconnect/internal/auth"
	"tennisconnect/internal/evidence"
	"tennisconnect/internal/httpapi"
	"tennisconnect/internal/observability"
)

const (
	requestBudget      = 5 * time.Second
	reportLimit        = 5
	evidenceURLExpiry  = 5 * time.Minute
	maxEvidencePerHour = 5
)

var categories = map[string]struct{}{
	"fake_profile":         {},
	"inappropriate_photos": {},
	"harassment":           {},
	"contact_details":      {},
	"underage":             {},
	"other":                {},
	"chat_abuse":           {},
}

// evidenceStorage is the private object store for chat screenshots.
type evidenceStorage interface {
	Put(ctx context.Context, key string, data []byte) error
	Delete(ctx context.Context, key string) error
	PresignGet(ctx context.Context, key string, expires time.Duration) (string, error)
}

// Service serves report submission and reviewer decisions.
type Service struct {
	DB         *sql.DB
	AppBaseURL string
	HMACKey    []byte
	Storage    evidenceStorage
}

type reportInput struct {
	TargetID   string `json:"target_id"`
	Category   string `json:"category"`
	Details    string `json:"details"`
	EvidenceID string `json:"evidence_id"`
	// MatchID binds chat_abuse evidence to one match (required there).
	MatchID string `json:"match_id"`
}

type reportItem struct {
	ReportID    string     `json:"report_id"`
	TargetID    string     `json:"target_id"`
	DisplayName string     `json:"display_name"`
	Category    string     `json:"category"`
	Details     string     `json:"details"`
	Status      string     `json:"status"`
	CreatedAt   time.Time  `json:"created_at"`
	ReviewDueAt time.Time  `json:"review_due_at"`
	Overdue     bool       `json:"overdue"`
	ReviewedAt  *time.Time `json:"reviewed_at,omitempty"`
	EvidenceURL string     `json:"evidence_url,omitempty"`
}

type reportList struct {
	Reports []reportItem `json:"reports"`
}

// Report serves POST /api/v1/reports.
func (s *Service) Report(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	var input reportInput
	if !httpapi.DecodeJSON(w, r, &input) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	input.TargetID = strings.ToLower(input.TargetID)
	input.Category = strings.TrimSpace(input.Category)
	input.Details = strings.TrimSpace(input.Details)
	if !validUUID(input.TargetID) || input.TargetID == userID {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid target")
		return
	}
	if _, ok := categories[input.Category]; !ok {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid category")
		return
	}
	if utf8.RuneCountInString(input.Details) > 500 || strings.ContainsRune(input.Details, '\x00') {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid details")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	if !s.allowReport(ctx, w, userID) {
		return
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	defer tx.Rollback()

	var targetExists bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM users
			WHERE id = $1 AND deleted_at IS NULL AND banned_at IS NULL
		)`, input.TargetID).Scan(&targetExists); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if !targetExists {
		httpapi.WriteError(w, http.StatusNotFound, "player not found")
		return
	}
	var evidenceArg any
	if input.Category == "chat_abuse" {
		if !validUUID(input.EvidenceID) || !validUUID(input.MatchID) {
			httpapi.WriteError(w, http.StatusBadRequest, "evidence required")
			return
		}
		// Evidence is bound to one match and the other party of that match
		// is the only valid chat_abuse target (spec 011/#95): a screenshot
		// from another conversation can never substantiate this report.
		var otherParty string
		err := tx.QueryRowContext(ctx, `
			SELECT CASE WHEN user_low = $2 THEN user_high::text ELSE user_low::text END
			FROM matches WHERE id = $1 AND ($2 = user_low OR $2 = user_high)`,
			input.MatchID, userID).Scan(&otherParty)
		if err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, "evidence required")
			return
		}
		if otherParty != input.TargetID {
			httpapi.WriteError(w, http.StatusBadRequest, "evidence does not match this report")
			return
		}
		var evidenceKey string
		err = tx.QueryRowContext(ctx, `
			SELECT object_key FROM chat_evidence
			WHERE id = $1 AND uploader_id = $2 AND used_at IS NULL AND match_id = $3 FOR UPDATE`,
			input.EvidenceID, userID, input.MatchID).Scan(&evidenceKey)
		if errors.Is(err, sql.ErrNoRows) {
			httpapi.WriteError(w, http.StatusBadRequest, "evidence required")
			return
		}
		if err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE chat_evidence SET used_at = now() WHERE id = $1", input.EvidenceID); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		evidenceArg = evidenceKey
	}
	var reportID string
	err = tx.QueryRowContext(ctx, `
		INSERT INTO reports (reporter_id, target_id, category, details, evidence_key)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id`, userID, input.TargetID, input.Category, input.Details, evidenceArg).Scan(&reportID)
	if err != nil {
		if isUniqueViolation(err) {
			httpapi.WriteError(w, http.StatusConflict, "already reported")
			return
		}
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO report_events (report_id, actor_kind, actor_id, action)
		VALUES ($1, 'user', $2, 'submitted')`, reportID, userID); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if err := tx.Commit(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	// Category only: report details are never logged.
	slog.Info("safety.report_submitted", "event", "safety.report_submitted",
		"actor_ref", observability.ActorRef(userID),
		"target_ref", observability.ActorRef(input.TargetID),
		"category", input.Category)
	httpapi.WriteJSON(w, http.StatusCreated, map[string]string{"report_id": reportID, "status": "open"})
}

func (s *Service) allowReport(ctx context.Context, w http.ResponseWriter, userID string) bool {
	now := time.Now().UTC()
	windowStart := now.Truncate(time.Hour)
	var attempts int
	key := auth.EmailLookupHMAC("report-rate-limit\x00"+userID, s.HMACKey)
	err := s.DB.QueryRowContext(ctx, `
		INSERT INTO safety_rate_limits (key_hash, window_start, attempts)
		VALUES ($1, $2, 1)
		ON CONFLICT (key_hash, window_start)
		DO UPDATE SET attempts = safety_rate_limits.attempts + 1
		RETURNING attempts`, key, windowStart).Scan(&attempts)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return false
	}
	if attempts > reportLimit {
		retry := int(windowStart.Add(time.Hour).Sub(now).Seconds())
		if retry < 1 {
			retry = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		httpapi.WriteError(w, http.StatusTooManyRequests, "too many requests")
		return false
	}
	return true
}

// List serves GET /api/v1/reviewer/reports. Only reviewers reach it.
func (s *Service) List(w http.ResponseWriter, r *http.Request, reviewerID string) {
	httpapi.PreventCaching(w)
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "open"
	}
	if status != "open" && status != "upheld" && status != "dismissed" && status != "banned" && status != "all" {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid status")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	query := `
		SELECT r.id, r.target_id, p.display_name, r.category, r.details, r.status,
			r.created_at, r.review_due_at, r.reviewed_at, r.evidence_key
		FROM reports r
		JOIN profiles p ON p.user_id = r.target_id
		WHERE ($1 = 'all' OR r.status = $1)
		ORDER BY r.review_due_at, r.created_at, r.id
		LIMIT 100`
	rows, err := s.DB.QueryContext(ctx, query, status)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	defer rows.Close()
	items := make([]reportItem, 0)
	for rows.Next() {
		var item reportItem
		var reviewed sql.NullTime
		var evidenceKey sql.NullString
		if err := rows.Scan(&item.ReportID, &item.TargetID, &item.DisplayName, &item.Category,
			&item.Details, &item.Status, &item.CreatedAt, &item.ReviewDueAt, &reviewed, &evidenceKey); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		if reviewed.Valid {
			item.ReviewedAt = &reviewed.Time
		}
		if evidenceKey.Valid && s.Storage != nil {
			if url, err := s.Storage.PresignGet(ctx, evidenceKey.String, evidenceURLExpiry); err == nil {
				item.EvidenceURL = url
			}
		}
		item.Overdue = item.Status == "open" && item.ReviewDueAt.Before(time.Now())
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, reportList{Reports: items})
}

// Detail serves GET /api/v1/reviewer/reports/{id}.
func (s *Service) Detail(w http.ResponseWriter, r *http.Request, reviewerID string) {
	httpapi.PreventCaching(w)
	reportID := r.PathValue("id")
	if !validUUID(reportID) {
		httpapi.WriteError(w, http.StatusNotFound, "report not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	var item reportItem
	var reviewed sql.NullTime
	var evidenceKey sql.NullString
	err := s.DB.QueryRowContext(ctx, `
		SELECT r.id, r.target_id, p.display_name, r.category, r.details, r.status,
			r.created_at, r.review_due_at, r.reviewed_at, r.evidence_key
		FROM reports r
		JOIN profiles p ON p.user_id = r.target_id
		WHERE r.id = $1`, reportID).Scan(&item.ReportID, &item.TargetID, &item.DisplayName,
		&item.Category, &item.Details, &item.Status, &item.CreatedAt, &item.ReviewDueAt, &reviewed, &evidenceKey)
	if errors.Is(err, sql.ErrNoRows) {
		httpapi.WriteError(w, http.StatusNotFound, "report not found")
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if reviewed.Valid {
		item.ReviewedAt = &reviewed.Time
	}
	if evidenceKey.Valid && s.Storage != nil {
		if url, err := s.Storage.PresignGet(ctx, evidenceKey.String, evidenceURLExpiry); err == nil {
			item.EvidenceURL = url
		}
	}
	item.Overdue = item.Status == "open" && item.ReviewDueAt.Before(time.Now())
	httpapi.WriteJSON(w, http.StatusOK, item)
}

// Dismiss serves POST /api/v1/reviewer/reports/{id}/dismiss.
func (s *Service) Dismiss(w http.ResponseWriter, r *http.Request, reviewerID string) {
	s.decide(w, r, reviewerID, false)
}

// Ban serves POST /api/v1/reviewer/reports/{id}/ban.
func (s *Service) Ban(w http.ResponseWriter, r *http.Request, reviewerID string) {
	s.decide(w, r, reviewerID, true)
}

func (s *Service) decide(w http.ResponseWriter, r *http.Request, reviewerID string, ban bool) {
	httpapi.PreventCaching(w)
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	reportID := r.PathValue("id")
	if !validUUID(reportID) {
		httpapi.WriteError(w, http.StatusNotFound, "report not found")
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

	var targetID, category, status string
	err = tx.QueryRowContext(ctx, `
		SELECT target_id, category, status FROM reports WHERE id = $1 FOR UPDATE`,
		reportID).Scan(&targetID, &category, &status)
	if errors.Is(err, sql.ErrNoRows) {
		httpapi.WriteError(w, http.StatusNotFound, "report not found")
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if status != "open" {
		httpapi.WriteError(w, http.StatusConflict, "report already reviewed")
		return
	}
	newStatus := "dismissed"
	action := "dismissed"
	if ban {
		newStatus = "banned"
		action = "banned"
		if _, err := tx.ExecContext(ctx, `
			UPDATE users SET
				banned_at = COALESCE(banned_at, now()),
				ban_category = COALESCE(ban_category, $2),
				ban_report_id = COALESCE(ban_report_id, $1)
			WHERE id = $3`, reportID, category, targetID); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		if err := blockEmailForUser(ctx, tx, targetID); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = $1", targetID); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		if err := purgeChatForUser(ctx, tx, targetID); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		// Close live matches for both members, like a block. Reads already hide
		// banned targets, but deleting the rows keeps the closure explicit.
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM matches WHERE user_low = $1 OR user_high = $1`, targetID); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE reports SET status = $1, reviewer_id = $2, reviewed_at = now()
		WHERE id = $3`, newStatus, reviewerID, reportID); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO report_events (report_id, actor_kind, actor_id, action)
		VALUES ($1, 'reviewer', $2, $3)`, reportID, reviewerID, action); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if err := tx.Commit(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	event := "safety.report_dismissed"
	if ban {
		event = "safety.reviewer_banned"
	}
	slog.Info(event, "event", event, "actor_ref", observability.ActorRef(reviewerID),
		"target_ref", observability.ActorRef(targetID), "category", category)
	httpapi.WriteJSON(w, http.StatusOK, map[string]string{"status": newStatus})
}

// CleanupExpired removes old report rate-limit windows.
func (s *Service) CleanupExpired(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx,
		"DELETE FROM safety_rate_limits WHERE window_start < now() - interval '2 hours'")
	return err
}

func validUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i, ch := range value {
		switch i {
		case 8, 13, 18, 23:
			if ch != '-' {
				return false
			}
		default:
			if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
				return false
			}
		}
	}
	return true
}

func isUniqueViolation(err error) bool {
	var sqlState interface{ SQLState() string }
	return errors.As(err, &sqlState) && sqlState.SQLState() == "23505"
}

// purgeChatForUser revokes a deleted/banned user's chat identity and data:
// fingerprint blacklisted, keys and envelopes/franking removed. Email HMAC
// already blocks re-registration with the same address.
func purgeChatForUser(ctx context.Context, tx *sql.Tx, userID string) error {
	var fingerprint sql.NullString
	_ = tx.QueryRowContext(ctx,
		"SELECT fingerprint FROM identity_keys WHERE user_id = $1", userID).Scan(&fingerprint)
	if fingerprint.Valid {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO revoked_identity_fingerprints (fingerprint) VALUES ($1)
			ON CONFLICT (fingerprint) DO NOTHING`, fingerprint.String); err != nil {
			return err
		}
	}
	for _, query := range []string{
		"DELETE FROM identity_keys WHERE user_id = $1",
		"DELETE FROM chat_recovery WHERE user_id = $1",
		"DELETE FROM chat_envelopes WHERE sender_id = $1 OR recipient_id = $1",
		"DELETE FROM chat_franking WHERE sender_id = $1 OR recipient_id = $1",
	} {
		if _, err := tx.ExecContext(ctx, query, userID); err != nil {
			return err
		}
	}
	return nil
}

const maxEvidenceBytes = evidence.MaxEvidenceBytes

// UploadEvidence serves POST /api/v1/safety/chat-evidence (multipart
// "evidence" image). Screenshots are validated/re-encoded like photos and
// stored private; only the evidence id returns to the uploader.
func (s *Service) UploadEvidence(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	if s.Storage == nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "evidence storage unavailable")
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !strings.HasPrefix(mediaType, "multipart/form-data") {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid evidence")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxEvidenceBytes+1<<20)
	if err := r.ParseMultipartForm(maxEvidenceBytes + 1<<20); err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid evidence")
		return
	}
	file, _, err := r.FormFile("evidence")
	if err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid evidence")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxEvidenceBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxEvidenceBytes {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid evidence")
		return
	}
	validated, err := evidence.ValidateEvidenceImage(data, mediaType)
	if errors.Is(err, evidence.ErrImageBusy) {
		w.Header().Set("Retry-After", "1")
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if err != nil {
		// Declared type is the multipart part type, not the outer one:
		// retry with the sniffed type from the bytes themselves.
		detected := http.DetectContentType(data)
		validated, err = evidence.ValidateEvidenceImage(data, detected)
		if err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, "invalid evidence")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	matchID := strings.ToLower(r.FormValue("match_id"))
	if !validUUID(matchID) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid match")
		return
	}
	// Lock the uploader row so the hourly cap check and the insert are
	// atomic against concurrent uploads (#96); party/block checks bind the
	// evidence to this match from the start (#95).
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	defer tx.Rollback()
	var lockedID string
	if err := tx.QueryRowContext(ctx, "SELECT id FROM users WHERE id = $1 FOR UPDATE", userID).Scan(&lockedID); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	var isParty bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM matches m
			WHERE m.id = $1 AND ($2 = m.user_low OR $2 = m.user_high)
				AND NOT EXISTS (
					SELECT 1 FROM blocks b
					WHERE (b.blocker_id = $2 AND b.blocked_id = CASE WHEN m.user_low = $2 THEN m.user_high ELSE m.user_low END)
						OR (b.blocked_id = $2 AND b.blocker_id = CASE WHEN m.user_low = $2 THEN m.user_high ELSE m.user_low END)
				))`, matchID, userID).Scan(&isParty); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if !isParty {
		httpapi.WriteError(w, http.StatusNotFound, "match not found")
		return
	}
	var recent int
	if err := tx.QueryRowContext(ctx, `
		SELECT count(*) FROM chat_evidence
		WHERE uploader_id = $1 AND created_at > now() - interval '1 hour'`, userID).Scan(&recent); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if recent >= maxEvidencePerHour {
		httpapi.WriteError(w, http.StatusTooManyRequests, "too many uploads")
		return
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		httpapi.WriteError(w, http.StatusInternalServerError, "temporarily unavailable")
		return
	}
	objectKey := "evidence/" + hex.EncodeToString(random) + ".jpg"
	if err := s.Storage.Put(ctx, objectKey, validated); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	var evidenceID string
	err = tx.QueryRowContext(ctx, `
		INSERT INTO chat_evidence (uploader_id, object_key, match_id) VALUES ($1, $2, $3) RETURNING id::text`,
		userID, objectKey, matchID).Scan(&evidenceID)
	if err != nil {
		// Do not orphan the stored object when the row cannot be recorded.
		_ = s.Storage.Delete(ctx, objectKey)
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if err := tx.Commit(); err != nil {
		_ = s.Storage.Delete(ctx, objectKey)
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusCreated, map[string]string{"evidence_id": evidenceID})
}

// Uphold serves POST /api/v1/reviewer/reports/{id}/uphold. First proven
// report watchlists the user (visible to them); a second proven report
// deletes and blacklists the account.
func (s *Service) Uphold(w http.ResponseWriter, r *http.Request, reviewerID string) {
	httpapi.PreventCaching(w)
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	reportID := r.PathValue("id")
	if !validUUID(reportID) {
		httpapi.WriteError(w, http.StatusNotFound, "report not found")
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
	var targetID, category, status string
	var watchlistedAt sql.NullTime
	// Lock BOTH rows (#63): branching on watchlisted_at requires the users
	// row lock, otherwise concurrent upholds of different reports against
	// the same target both take strike-1.
	err = tx.QueryRowContext(ctx, `
		SELECT r.target_id, r.category, r.status, u.watchlisted_at
		FROM reports r JOIN users u ON u.id = r.target_id
		WHERE r.id = $1 FOR UPDATE OF r, u`, reportID).Scan(&targetID, &category, &status, &watchlistedAt)
	if errors.Is(err, sql.ErrNoRows) {
		httpapi.WriteError(w, http.StatusNotFound, "report not found")
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if status != "open" {
		httpapi.WriteError(w, http.StatusConflict, "report already reviewed")
		return
	}
	newStatus := "upheld"
	action := "upheld_strike1"
	if watchlistedAt.Valid {
		newStatus = "banned"
		action = "banned_strike2"
		if _, err := tx.ExecContext(ctx, `
			UPDATE users SET
				banned_at = COALESCE(banned_at, now()),
				deleted_at = COALESCE(deleted_at, now()),
				ban_category = COALESCE(ban_category, $2),
				ban_report_id = COALESCE(ban_report_id, $1)
			WHERE id = $3`, reportID, category, targetID); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		if err := blockEmailForUser(ctx, tx, targetID); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = $1", targetID); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		if err := purgeChatForUser(ctx, tx, targetID); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM matches WHERE user_low = $1 OR user_high = $1`, targetID); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
	} else {
		result, err := tx.ExecContext(ctx,
			"UPDATE users SET watchlisted_at = now() WHERE id = $1 AND watchlisted_at IS NULL",
			targetID)
		if err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		if affected, err := result.RowsAffected(); err != nil || affected != 1 {
			// A concurrent uphold already struck this target; treat as reviewed.
			httpapi.WriteError(w, http.StatusConflict, "report already reviewed")
			return
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE reports SET status = $1, reviewer_id = $2, reviewed_at = now()
		WHERE id = $3`, newStatus, reviewerID, reportID); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO report_events (report_id, actor_kind, actor_id, action)
		VALUES ($1, 'reviewer', $2, $3)`, reportID, reviewerID, action); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if err := tx.Commit(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	event := "safety.strike_upheld"
	if newStatus == "banned" {
		event = "safety.strike_banned"
	}
	slog.Info(event, "event", event, "actor_ref", observability.ActorRef(reviewerID),
		"target_ref", observability.ActorRef(targetID), "category", category)
	httpapi.WriteJSON(w, http.StatusOK, map[string]string{"status": newStatus})
}

// Notice serves GET /api/v1/account/safety-notice for the signed-in user:
// proven-strike state is visible to the account holder.
func (s *Service) Notice(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	var watchlisted bool
	var strikes int
	err := s.DB.QueryRowContext(ctx, `
		SELECT u.watchlisted_at IS NOT NULL,
			(SELECT count(*) FROM reports r WHERE r.target_id = u.id AND r.status = 'upheld')
		FROM users u WHERE u.id = $1`, userID).Scan(&watchlisted, &strikes)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{
		"watchlisted": watchlisted,
		"strikes":     strikes,
	})
}

// blockEmailForUser copies the user's lookup HMAC into the durable
// blocklist so the address stays blocked after the user row is purged (#64).
func blockEmailForUser(ctx context.Context, tx *sql.Tx, userID string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO blocked_emails (email_lookup_hmac)
		SELECT email_lookup_hmac FROM users WHERE id = $1
		ON CONFLICT (email_lookup_hmac) DO NOTHING`, userID)
	return err
}
