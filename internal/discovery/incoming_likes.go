package discovery

import (
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"tennisconnect/internal/httpapi"
	"tennisconnect/internal/sessions"
)

type incomingCursor struct {
	miles  int
	userID string
}

type incomingPageResponse struct {
	Cards        []cardResponse `json:"cards"`
	NextCursor   *string        `json:"next_cursor"`
	PendingCount int            `json:"pending_count"`
}

func parseIncomingCursor(raw string) (*incomingCursor, bool) {
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, false
	}
	parts := strings.Split(string(decoded), ":")
	if len(parts) != 2 {
		return nil, false
	}
	miles, err := strconv.Atoi(parts[0])
	if err != nil || miles < 0 || !validUUID(parts[1]) {
		return nil, false
	}
	return &incomingCursor{miles: miles, userID: parts[1]}, true
}

func encodeIncomingCursor(miles int, userID string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d:%s", miles, userID)))
}

// IncomingLikes serves the authenticated Likes-you deck. Unlike Discover it
// returns active incoming likes regardless of distance, while still enforcing
// viewer eligibility, blocks, reports, matches, existing decisions and mutual
// profile preferences. Count and cards come from the same transaction snapshot.
func (s *Service) IncomingLikes(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	limit, ok := intParam(r.URL.Query().Get("limit"), defaultLimit)
	if !ok || limit < minLimit || limit > maxLimit {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	var cursor *incomingCursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		parsed, ok := parseIncomingCursor(raw)
		if !ok {
			httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
			return
		}
		cursor = parsed
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	defer tx.Rollback()
	if !s.viewerEligible(ctx, tx, w, userID) {
		return
	}
	var cursorMiles any
	var cursorUser any
	if cursor != nil {
		cursorMiles, cursorUser = cursor.miles, cursor.userID
	}
	const unboundedMiles = 1_000_000.0
	rows, err := tx.QueryContext(ctx, candidateQuery,
		userID, unboundedMiles, cursorMiles, cursorUser, limit+1, nil, 180.0, true)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	candidates, err := scanCandidates(rows)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	hasMore := len(candidates) > limit
	if hasMore {
		candidates = candidates[:limit]
	}
	var pendingCount int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM ("+candidateQuery+") eligible",
		userID, unboundedMiles, nil, nil, 1_000_000_000, nil, 180.0, true).Scan(&pendingCount); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	ids := make([]string, len(candidates))
	for index, candidate := range candidates {
		ids[index] = candidate.userID
	}
	availability, err := loadAvailability(ctx, tx, ids)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	viewerAvailability, err := loadAvailability(ctx, tx, []string{userID})
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	racquets, err := loadRacquets(ctx, tx, ids)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	reliability, err := sessions.ReliabilityCountsMany(ctx, tx, ids)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if err := tx.Commit(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	now := s.now()
	cards := make([]cardResponse, 0, len(candidates))
	for _, candidate := range candidates {
		shared, all := availabilityLabels(availability[candidate.userID], viewerAvailability[userID])
		summary := racquets[candidate.userID]
		if summary == nil {
			summary = []racquetSummary{}
		}
		counts := reliability[candidate.userID]
		cards = append(cards, cardResponse{Player: playerCard{
			PlayerID:           candidate.userID,
			DisplayName:        candidate.displayName,
			Age:                ageAt(candidate.birthDate, now.UTC()),
			Gender:             candidate.gender,
			SkillLevel:         candidate.skillLevel,
			Bio:                candidate.bio,
			PlaySummary:        playSummary(availability[candidate.userID]),
			AvatarID:           candidate.avatarID,
			AvatarURL:          candidate.avatarURL,
			AvatarLabel:        candidate.avatarLabel,
			Racquets:           summary,
			DistanceMiles:      candidate.displayMiles,
			SharedAvailability: shared,
			Availability:       all,
			NextAvailability:   nextMatchingWindow(availability[candidate.userID], viewerAvailability[userID], now),
			Competitiveness:    candidate.competitive.String,
			Format:             candidate.format.String,
			ReliabilityPlayed:  counts.Played,
			ReliabilityNoShows: counts.NoShows,
		}})
	}
	response := incomingPageResponse{Cards: cards, PendingCount: pendingCount}
	if hasMore {
		last := candidates[len(candidates)-1]
		next := encodeIncomingCursor(last.displayMiles, last.userID)
		response.NextCursor = &next
	}
	httpapi.WriteJSON(w, http.StatusOK, response)
}
