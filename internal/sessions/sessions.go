// Package sessions implements booked games between matched players
// (spec 010): propose/accept/decline/cancel plus .ics export.
package sessions

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"tennisconnect/internal/httpapi"
)

const requestBudget = 10 * time.Second

// Service serves play-session endpoints.
type Service struct {
	DB         *sql.DB
	AppBaseURL string
	// Notify, when set, fires after a session event ("proposed",
	// "accepted") for the other party. Wired to Web Push in that slice.
	Notify func(ctx context.Context, userID, kind string)
}

type sessionRow struct {
	ID         string    `json:"id"`
	MatchID    string    `json:"match_id"`
	ProposerID string    `json:"proposer_id"`
	OtherID    string    `json:"other_id"`
	StartsAt   time.Time `json:"starts_at"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
	// MyOutcome is the viewer's own reported outcome, when any.
	MyOutcome *string `json:"my_outcome,omitempty"`
}

type sessionListResponse struct {
	Sessions []sessionRow `json:"sessions"`
}

// pairForMatch returns the two player IDs of a match the user belongs to.
// Blocked pairs and non-members are indistinguishable from missing (404).
type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Service) pairForMatch(ctx context.Context, q rowQuerier, matchID, userID string) (low, high string, ok bool, err error) {
	err = q.QueryRowContext(ctx, `
		SELECT m.user_low, m.user_high
		FROM matches m
		WHERE m.id = $1 AND ($2 = m.user_low OR $2 = m.user_high)
			AND NOT EXISTS (
				SELECT 1 FROM blocks b
				WHERE (b.blocker_id = $2 AND b.blocked_id = CASE WHEN m.user_low = $2 THEN m.user_high ELSE m.user_low END)
					OR (b.blocked_id = $2 AND b.blocker_id = CASE WHEN m.user_low = $2 THEN m.user_high ELSE m.user_low END)
			)`, matchID, userID).Scan(&low, &high)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	return low, high, err == nil, err
}

func validUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return false
			}
		case c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F':
		default:
			return false
		}
	}
	return true
}

// Propose serves POST /api/v1/matches/{id}/sessions.
func (s *Service) Propose(w http.ResponseWriter, r *http.Request, userID string) {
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
	var input struct {
		StartsAt string `json:"starts_at"`
	}
	if !httpapi.DecodeJSONLimit(w, r, &input, 4*1024) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	startsAt, err := time.Parse(time.RFC3339, input.StartsAt)
	if err != nil || !startsAt.After(time.Now().Add(15*time.Minute)) || startsAt.After(time.Now().Add(60*24*time.Hour)) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid session time")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	// Lock the proposer row so the hourly cap (#86) and insert are atomic;
	// without it a matched user could spam unlimited proposal pushes.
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
	low, high, ok, err := s.pairForMatch(ctx, tx, matchID, userID)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if !ok {
		httpapi.WriteError(w, http.StatusNotFound, "match not found")
		return
	}
	var recent int
	if err := tx.QueryRowContext(ctx, `
		SELECT count(*) FROM play_sessions
		WHERE proposer_id = $1 AND created_at > now() - interval '1 hour'`, userID).Scan(&recent); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if recent >= 20 {
		w.Header().Set("Retry-After", "3600")
		httpapi.WriteError(w, http.StatusTooManyRequests, "too many proposals")
		return
	}
	other := high
	if userID == high {
		other = low
	}
	var row sessionRow
	err = tx.QueryRowContext(ctx, `
		INSERT INTO play_sessions (match_id, proposer_id, starts_at)
		VALUES ($1, $2, $3)
		RETURNING id, match_id, proposer_id, starts_at, status, created_at`,
		matchID, userID, startsAt).Scan(&row.ID, &row.MatchID, &row.ProposerID, &row.StartsAt, &row.Status, &row.CreatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			httpapi.WriteError(w, http.StatusConflict, "session already proposed for that time")
			return
		}
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if err := tx.Commit(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	row.OtherID = other
	if s.Notify != nil {
		s.Notify(ctx, other, "session_proposed")
	}
	httpapi.WriteJSON(w, http.StatusCreated, row)
}

func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "duplicate key")
}

// ListForMatch serves GET /api/v1/matches/{id}/sessions.
func (s *Service) ListForMatch(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	matchID := r.PathValue("id")
	if !validUUID(matchID) {
		httpapi.WriteError(w, http.StatusNotFound, "match not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	low, high, ok, err := s.pairForMatch(ctx, s.DB, matchID, userID)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if !ok {
		httpapi.WriteError(w, http.StatusNotFound, "match not found")
		return
	}
	other := high
	if userID == high {
		other = low
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT ps.id, ps.match_id, ps.proposer_id, ps.starts_at, ps.status, ps.created_at, mo.outcome
		FROM play_sessions ps
		LEFT JOIN session_outcomes mo ON mo.session_id = ps.id AND mo.reporter_id = $2
		WHERE ps.match_id = $1 ORDER BY ps.starts_at`, matchID, userID)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	defer func() { _ = rows.Close() }()
	out := sessionListResponse{Sessions: []sessionRow{}}
	for rows.Next() {
		var row sessionRow
		var myOutcome sql.NullString
		if err := rows.Scan(&row.ID, &row.MatchID, &row.ProposerID, &row.StartsAt, &row.Status, &row.CreatedAt, &myOutcome); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		row.OtherID = other
		if myOutcome.Valid {
			row.MyOutcome = &myOutcome.String
		}
		out.Sessions = append(out.Sessions, row)
	}
	if err := rows.Err(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
}

// loadSession returns the session plus both party IDs and proposer.
func (s *Service) loadSession(ctx context.Context, sessionID string) (row sessionRow, low, high string, found bool, err error) {
	err = s.DB.QueryRowContext(ctx, `
		SELECT ps.id, ps.match_id, ps.proposer_id, ps.starts_at, ps.status, ps.created_at, m.user_low, m.user_high
		FROM play_sessions ps JOIN matches m ON m.id = ps.match_id
		WHERE ps.id = $1`, sessionID).Scan(
		&row.ID, &row.MatchID, &row.ProposerID, &row.StartsAt, &row.Status, &row.CreatedAt, &low, &high)
	if errors.Is(err, sql.ErrNoRows) {
		return row, "", "", false, nil
	}
	return row, low, high, err == nil, err
}

func isParty(userID, low, high string) bool { return userID == low || userID == high }

// transition is the shared accept/decline/cancel state machine.
func (s *Service) transition(w http.ResponseWriter, r *http.Request, userID, kind string) {
	httpapi.PreventCaching(w)
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	sessionID := r.PathValue("id")
	if !validUUID(sessionID) {
		httpapi.WriteError(w, http.StatusNotFound, "session not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	row, low, high, found, err := s.loadSession(ctx, sessionID)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if !found || !isParty(userID, low, high) {
		httpapi.WriteError(w, http.StatusNotFound, "session not found")
		return
	}
	isProposer := userID == row.ProposerID
	other := high
	if userID == high {
		other = low
	}
	var query string
	switch kind {
	case "accept":
		if isProposer {
			httpapi.WriteError(w, http.StatusConflict, "only the other player can accept")
			return
		}
		query = "UPDATE play_sessions SET status = 'accepted', updated_at = now() WHERE id = $1 AND status = 'proposed'"
	case "decline":
		if isProposer {
			httpapi.WriteError(w, http.StatusConflict, "only the other player can decline")
			return
		}
		query = "UPDATE play_sessions SET status = 'declined', updated_at = now() WHERE id = $1 AND status = 'proposed'"
	case "cancel":
		query = "UPDATE play_sessions SET status = 'cancelled', updated_at = now() WHERE id = $1 AND status IN ('proposed', 'accepted')"
	}
	res, err := s.DB.ExecContext(ctx, query, sessionID)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpapi.WriteError(w, http.StatusConflict, "session cannot be changed")
		return
	}
	if s.Notify != nil && kind != "cancel" {
		s.Notify(ctx, other, "session_"+kind)
	}
	w.WriteHeader(http.StatusNoContent)
}

// Accept serves POST /api/v1/sessions/{id}/accept.
func (s *Service) Accept(w http.ResponseWriter, r *http.Request, userID string) {
	s.transition(w, r, userID, "accept")
}

// Decline serves POST /api/v1/sessions/{id}/decline.
func (s *Service) Decline(w http.ResponseWriter, r *http.Request, userID string) {
	s.transition(w, r, userID, "decline")
}

// Cancel serves POST /api/v1/sessions/{id}/cancel.
func (s *Service) Cancel(w http.ResponseWriter, r *http.Request, userID string) {
	s.transition(w, r, userID, "cancel")
}

// Calendar serves GET /api/v1/sessions/{id}/calendar.ics.
func (s *Service) Calendar(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	sessionID := r.PathValue("id")
	if !validUUID(sessionID) {
		httpapi.WriteError(w, http.StatusNotFound, "session not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	row, low, high, found, err := s.loadSession(ctx, sessionID)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if !found || !isParty(userID, low, high) {
		httpapi.WriteError(w, http.StatusNotFound, "session not found")
		return
	}
	if row.Status != "proposed" && row.Status != "accepted" {
		httpapi.WriteError(w, http.StatusConflict, "session is not active")
		return
	}
	format := func(t time.Time) string { return t.UTC().Format("20060102T150405Z") }
	ics := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"PRODID:-//Tennis Connect//Sessions//EN",
		"BEGIN:VEVENT",
		fmt.Sprintf("UID:%s@tennisconnect", row.ID),
		"DTSTAMP:" + format(time.Now()),
		"DTSTART:" + format(row.StartsAt),
		"DTEND:" + format(row.StartsAt.Add(90*time.Minute)),
		"SUMMARY:Tennis session",
		"DESCRIPTION:Tennis session booked in Tennis Connect.",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n") + "\r\n"
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=\"tennis-session.ics\"")
	_, _ = w.Write([]byte(ics)) //nolint:gosec // G705 false positive: fully server-generated fixed text
}

// ReportOutcome serves POST /api/v1/sessions/{id}/outcome.
func (s *Service) ReportOutcome(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	sessionID := r.PathValue("id")
	if !validUUID(sessionID) {
		httpapi.WriteError(w, http.StatusNotFound, "session not found")
		return
	}
	var input struct {
		Outcome string `json:"outcome"`
	}
	if !httpapi.DecodeJSONLimit(w, r, &input, 4*1024) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	switch input.Outcome {
	case "played", "partner_no_show", "i_cancelled":
	default:
		httpapi.WriteError(w, http.StatusBadRequest, "invalid outcome")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	row, low, high, found, err := s.loadSession(ctx, sessionID)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if !found || !isParty(userID, low, high) {
		httpapi.WriteError(w, http.StatusNotFound, "session not found")
		return
	}
	if row.Status == "cancelled" || row.Status == "declined" {
		httpapi.WriteError(w, http.StatusConflict, "session cannot be reported")
		return
	}
	if row.StartsAt.After(time.Now()) {
		httpapi.WriteError(w, http.StatusConflict, "session has not happened yet")
		return
	}
	if _, err := s.DB.ExecContext(ctx, `
		INSERT INTO session_outcomes (session_id, reporter_id, outcome)
		VALUES ($1, $2, $3)
		ON CONFLICT (session_id, reporter_id)
		DO UPDATE SET outcome = EXCLUDED.outcome, reported_at = now()`,
		sessionID, userID, input.Outcome); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type ReliabilityCount struct {
	Played  int
	NoShows int
}

// ReliabilityCountsMany batches confirmed outcome counts for a set of users
// so discovery cards never issue one query per candidate.
func ReliabilityCountsMany(ctx context.Context, db interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}, userIDs []string) (map[string]ReliabilityCount, error) {
	counts := make(map[string]ReliabilityCount, len(userIDs))
	if len(userIDs) == 0 {
		return counts, nil
	}
	rows, err := db.QueryContext(ctx, `
		WITH requested AS (SELECT unnest($1::uuid[]) AS id),
		played AS (
			SELECT r.id, count(*) AS n
			FROM requested r
			JOIN matches m ON m.user_low = r.id OR m.user_high = r.id
			JOIN play_sessions ps ON ps.match_id = m.id
			WHERE EXISTS (SELECT 1 FROM session_outcomes o WHERE o.session_id = ps.id AND o.outcome = 'played' AND o.reporter_id = r.id)
				AND EXISTS (SELECT 1 FROM session_outcomes o WHERE o.session_id = ps.id AND o.outcome = 'played' AND o.reporter_id <> r.id)
			GROUP BY r.id
		),
		no_shows AS (
			SELECT r.id, count(*) AS n
			FROM requested r
			JOIN matches m ON m.user_low = r.id OR m.user_high = r.id
			JOIN play_sessions ps ON ps.match_id = m.id
			WHERE EXISTS (SELECT 1 FROM session_outcomes o WHERE o.session_id = ps.id AND o.outcome = 'partner_no_show'
					AND o.reporter_id = CASE WHEN m.user_low = r.id THEN m.user_high ELSE m.user_low END)
				AND EXISTS (SELECT 1 FROM session_outcomes o WHERE o.session_id = ps.id AND o.outcome = 'i_cancelled' AND o.reporter_id = r.id)
			GROUP BY r.id
		)
		SELECT r.id, coalesce(p.n, 0), coalesce(n.n, 0)
		FROM requested r
		LEFT JOIN played p ON p.id = r.id
		LEFT JOIN no_shows n ON n.id = r.id`, userIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var count ReliabilityCount
		if err := rows.Scan(&id, &count.Played, &count.NoShows); err != nil {
			return nil, err
		}
		counts[id] = count
	}
	return counts, rows.Err()
}

// ReliabilityCounts derives confirmed counts from session outcomes:
// played requires both parties to report "played"; a confirmed no-show
// against userID requires the other party's "partner_no_show" plus
// userID's own "i_cancelled" admission. Disputes count nothing.
func ReliabilityCounts(ctx context.Context, db interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, userID string) (played, noShows int, err error) {
	err = db.QueryRowContext(ctx, `
		SELECT
			(SELECT count(*) FROM play_sessions ps
				JOIN matches m ON m.id = ps.match_id
				WHERE (m.user_low = $1 OR m.user_high = $1)
					AND EXISTS (SELECT 1 FROM session_outcomes o WHERE o.session_id = ps.id AND o.outcome = 'played' AND o.reporter_id = $1)
					AND EXISTS (SELECT 1 FROM session_outcomes o WHERE o.session_id = ps.id AND o.outcome = 'played' AND o.reporter_id <> $1)),
			(SELECT count(*) FROM play_sessions ps
				JOIN matches m ON m.id = ps.match_id
				WHERE (m.user_low = $1 OR m.user_high = $1)
					AND EXISTS (SELECT 1 FROM session_outcomes o WHERE o.session_id = ps.id AND o.outcome = 'partner_no_show'
						AND o.reporter_id = CASE WHEN m.user_low = $1 THEN m.user_high ELSE m.user_low END)
					AND EXISTS (SELECT 1 FROM session_outcomes o WHERE o.session_id = ps.id AND o.outcome = 'i_cancelled' AND o.reporter_id = $1))`,
		userID).Scan(&played, &noShows)
	return played, noShows, err
}
