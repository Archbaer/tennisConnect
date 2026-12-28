package profile

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"tennisconnect/internal/httpapi"
	"tennisconnect/internal/textguard"
)

type availabilityInput struct {
	Weekday int    `json:"weekday"`
	Start   string `json:"start"`
	End     string `json:"end"`
}

type racquetSelection struct {
	RacquetID string `json:"racquet_id"`
	Preferred bool   `json:"preferred"`
}

type racquetSummary struct {
	ID        string `json:"id"`
	Brand     string `json:"brand"`
	Model     string `json:"model"`
	IconURL   string `json:"icon_url"`
	Preferred bool   `json:"preferred"`
}

type profileResponse struct {
	profileInput
	AvatarURL   string           `json:"avatar_url"`
	AvatarLabel string           `json:"avatar_label"`
	Racquets    []racquetSummary `json:"racquets"`
}

type AvatarOption struct {
	ID    string `json:"id"`
	URL   string `json:"url"`
	Label string `json:"label"`
}

type RacquetOption struct {
	ID      string `json:"id"`
	Brand   string `json:"brand"`
	Model   string `json:"model"`
	IconURL string `json:"icon_url"`
}

type profileInput struct {
	AvatarID         string              `json:"avatar_id"`
	Racquets         []racquetSelection  `json:"racquets"`
	DisplayName      string              `json:"display_name"`
	Gender           string              `json:"gender"`
	SkillLevel       string              `json:"skill_level"`
	Ranking          *string             `json:"ranking"`
	Bio              string              `json:"bio"`
	GenderPreference string              `json:"gender_preference"`
	MinAge           int                 `json:"min_age"`
	MaxAge           int                 `json:"max_age"`
	SkillTolerance   int                 `json:"skill_tolerance"`
	Availability     []availabilityInput `json:"availability"`
	// InstagramHandle is optional and disclosed only inside a match. It is
	// stored bare and lower case; a leading "@" is accepted and stripped.
	InstagramHandle *string `json:"instagram_handle"`
	// PlayStyle preferences are optional enums shown as discovery chips.
	Competitiveness *string `json:"competitiveness"`
	Format          *string `json:"format"`
	// ChatEnabled is opt-in (default off); enabling additionally requires
	// the chat consent receipt and a device identity (internal/chat).
	ChatEnabled bool `json:"chat_enabled"`
	// Age is server-computed from users.birth_date; a client value is ignored.
	Age int `json:"age,omitempty"`
}

func validCatalogueID(value string) bool {
	if len(value) < 1 || len(value) > 80 || value[0] == '-' || value[len(value)-1] == '-' {
		return false
	}
	previousHyphen := false
	for _, character := range value {
		if character == '-' {
			if previousHyphen {
				return false
			}
			previousHyphen = true
			continue
		}
		previousHyphen = false
		if (character < 'a' || character > 'z') && (character < '0' || character > '9') {
			return false
		}
	}
	return true
}

func validateProfile(input profileInput) (profileInput, error) {
	if !validCatalogueID(input.AvatarID) {
		return input, errors.New("invalid avatar")
	}
	if len(input.Racquets) > 3 {
		return input, errors.New("too many racquets")
	}
	seenRacquets := make(map[string]struct{}, len(input.Racquets))
	preferred := 0
	for _, selection := range input.Racquets {
		if !validCatalogueID(selection.RacquetID) {
			return input, errors.New("invalid racquet")
		}
		if _, duplicate := seenRacquets[selection.RacquetID]; duplicate {
			return input, errors.New("duplicate racquet")
		}
		seenRacquets[selection.RacquetID] = struct{}{}
		if selection.Preferred {
			preferred++
		}
	}
	if preferred > 1 {
		return input, errors.New("multiple preferred racquets")
	}
	rawDisplayName := input.DisplayName
	if !validDisplayName(rawDisplayName) {
		return input, errors.New("invalid display name")
	}
	input.DisplayName = strings.TrimSpace(rawDisplayName)
	input.Bio = strings.TrimSpace(input.Bio)
	if input.Ranking != nil {
		ranking := strings.TrimSpace(*input.Ranking)
		if ranking == "" {
			input.Ranking = nil
		} else {
			input.Ranking = &ranking
		}
	}

	if input.Gender != "woman" && input.Gender != "man" {
		return input, errors.New("invalid gender")
	}
	switch input.SkillLevel {
	case "beginner", "improver", "intermediate", "advanced":
	default:
		return input, errors.New("invalid skill level")
	}
	if input.Ranking != nil && (utf8.RuneCountInString(*input.Ranking) > 50 || strings.ContainsRune(*input.Ranking, '\x00')) {
		return input, errors.New("invalid ranking")
	}
	if utf8.RuneCountInString(input.Bio) > 200 || strings.ContainsRune(input.Bio, '\x00') {
		return input, errors.New("invalid bio")
	}
	if reason, found := textguard.Check(input.DisplayName); found {
		return input, errors.New("display name: " + contactMessage(reason))
	}
	if reason, found := textguard.Check(input.Bio); found {
		return input, errors.New("bio: " + contactMessage(reason))
	}
	if input.GenderPreference != "women" && input.GenderPreference != "men" && input.GenderPreference != "all" {
		return input, errors.New("invalid gender preference")
	}
	if input.MinAge < 18 || input.MaxAge > 120 || input.MinAge > input.MaxAge {
		return input, errors.New("invalid age range")
	}
	if input.SkillTolerance < 0 || input.SkillTolerance > 1 {
		return input, errors.New("invalid skill tolerance")
	}
	if input.Competitiveness != nil {
		value := strings.TrimSpace(*input.Competitiveness)
		if value == "" {
			input.Competitiveness = nil
		} else if value != "social" && value != "competitive" {
			return input, errors.New("invalid competitiveness")
		} else {
			input.Competitiveness = &value
		}
	}
	if input.Format != nil {
		value := strings.TrimSpace(*input.Format)
		if value == "" {
			input.Format = nil
		} else if value != "singles" && value != "doubles" && value != "both" {
			return input, errors.New("invalid format")
		} else {
			input.Format = &value
		}
	}
	if input.InstagramHandle != nil {
		handle := strings.ToLower(strings.TrimSpace(*input.InstagramHandle))
		handle = strings.TrimPrefix(handle, "@")
		if handle == "" {
			input.InstagramHandle = nil
		} else if !validInstagramHandle(handle) {
			return input, errors.New("invalid instagram handle")
		} else {
			input.InstagramHandle = &handle
		}
	}
	if len(input.Availability) == 0 || len(input.Availability) > 20 {
		return input, errors.New("invalid availability count")
	}

	seen := make(map[availabilityInput]struct{}, len(input.Availability))
	for _, slot := range input.Availability {
		if slot.Weekday < 1 || slot.Weekday > 7 {
			return input, errors.New("invalid weekday")
		}
		start, err := time.Parse("15:04", slot.Start)
		if err != nil {
			return input, errors.New("invalid start time")
		}
		end, err := time.Parse("15:04", slot.End)
		if err != nil {
			return input, errors.New("invalid end time")
		}
		if !start.Before(end) {
			return input, errors.New("availability must stay within one day")
		}
		if _, exists := seen[slot]; exists {
			return input, errors.New("duplicate availability")
		}
		seen[slot] = struct{}{}
	}
	return input, nil
}

// ageFromBirthDate returns completed years, clamped to the contractual 18..120.
func ageFromBirthDate(birthDate, now time.Time) int {
	age := now.Year() - birthDate.Year()
	if now.Month() < birthDate.Month() || (now.Month() == birthDate.Month() && now.Day() < birthDate.Day()) {
		age--
	}
	// Accounts are adults by registration; never clamp a real age upward.
	if age > 120 {
		return 120
	}
	return age
}

type Service struct {
	DB         *sql.DB
	AppBaseURL string
}

// validDisplayName enforces a first-name grammar: Unicode letters and marks,
// an apostrophe or hyphen between letters, and at most one internal space.
func validDisplayName(name string) bool {
	runes := []rune(name)
	if len(runes) < 1 || len(runes) > 50 {
		return false
	}
	letters := 0
	spaces := 0
	separator := true
	for _, r := range runes {
		if r == '\u115F' || r == '\u1160' || r == '\u3164' || r == '\uFFA0' {
			return false
		}
		switch {
		case unicode.IsLetter(r):
			letters++
			separator = false
		case unicode.IsMark(r):
			if letters == 0 || separator {
				return false
			}
		case r == '\'' || r == '\u2019' || r == '-':
			if separator {
				return false
			}
			separator = true
		case r == ' ':
			if separator || spaces == 1 {
				return false
			}
			spaces++
			separator = true
		default:
			return false
		}
	}
	return letters > 0 && !separator
}

// contactMessage maps the detected reason to a generic client message. The
// matched value is never included.
func contactMessage(reason textguard.ContactReason) string {
	if reason == textguard.ReasonURL || reason == textguard.ReasonDomain {
		return "links are not allowed; name the club instead"
	}
	return "contact details are not allowed"
}

// validInstagramHandle enforces the stored form: 1-30 of a-z, 0-9, dot and
// underscore, with no leading or trailing dot and no consecutive dots.
func validInstagramHandle(handle string) bool {
	if len(handle) < 1 || len(handle) > 30 {
		return false
	}
	if handle[0] == '.' || handle[len(handle)-1] == '.' || strings.Contains(handle, "..") {
		return false
	}
	for _, char := range handle {
		if (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '.' && char != '_' {
			return false
		}
	}
	return true
}

func (s *Service) Put(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	if !httpapi.OriginAllowed(r, s.AppBaseURL) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	var input profileInput
	if !httpapi.DecodeJSON(w, r, &input) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid request")
		return
	}
	input, err := validateProfile(input)
	if err != nil {
		httpapi.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	defer tx.Rollback()
	var birthDate time.Time
	if err := tx.QueryRowContext(ctx, "SELECT birth_date FROM users WHERE id = $1", userID).Scan(&birthDate); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	input.Age = ageFromBirthDate(birthDate, time.Now().UTC())
	var avatarURL, avatarLabel string
	err = tx.QueryRowContext(ctx, "SELECT asset_path, label FROM avatars WHERE id = $1", input.AvatarID).Scan(&avatarURL, &avatarLabel)
	if errors.Is(err, sql.ErrNoRows) {
		httpapi.WriteError(w, http.StatusBadRequest, "invalid avatar")
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	racquetSummaries := make([]racquetSummary, 0, len(input.Racquets))
	for _, selection := range input.Racquets {
		var summary racquetSummary
		summary.Preferred = selection.Preferred
		err = tx.QueryRowContext(ctx, `
			SELECT id, brand, model, icon_path FROM racquets WHERE id = $1`, selection.RacquetID).
			Scan(&summary.ID, &summary.Brand, &summary.Model, &summary.IconURL)
		if errors.Is(err, sql.ErrNoRows) {
			httpapi.WriteError(w, http.StatusBadRequest, "invalid racquet")
			return
		}
		if err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		racquetSummaries = append(racquetSummaries, summary)
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO profiles (
			user_id, avatar_id, display_name, gender, skill_level, ranking, bio,
			gender_preference, min_age, max_age, skill_tolerance, instagram_handle,
			competitiveness, format, chat_enabled
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (user_id) DO UPDATE SET
			avatar_id = EXCLUDED.avatar_id,
			display_name = EXCLUDED.display_name,
			gender = EXCLUDED.gender,
			skill_level = EXCLUDED.skill_level,
			ranking = EXCLUDED.ranking,
			bio = EXCLUDED.bio,
			gender_preference = EXCLUDED.gender_preference,
			min_age = EXCLUDED.min_age,
			max_age = EXCLUDED.max_age,
			skill_tolerance = EXCLUDED.skill_tolerance,
			instagram_handle = EXCLUDED.instagram_handle,
			competitiveness = EXCLUDED.competitiveness,
			format = EXCLUDED.format,
			chat_enabled = EXCLUDED.chat_enabled,
			updated_at = now()`, userID, input.AvatarID, input.DisplayName, input.Gender, input.SkillLevel, input.Ranking, input.Bio,
		input.GenderPreference, input.MinAge, input.MaxAge, input.SkillTolerance, input.InstagramHandle,
		input.Competitiveness, input.Format, input.ChatEnabled)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM availability WHERE profile_id = $1", userID); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	values := make([]string, 0, len(input.Availability))
	args := make([]any, 0, 4*len(input.Availability))
	for i, slot := range input.Availability {
		values = append(values, fmt.Sprintf("($%d,$%d,$%d,$%d)", 4*i+1, 4*i+2, 4*i+3, 4*i+4))
		args = append(args, userID, slot.Weekday, slot.Start, slot.End)
	}
	if _, err = tx.ExecContext(ctx, `
		INSERT INTO availability (profile_id, weekday, start_time, end_time)
		VALUES `+strings.Join(values, ","), args...); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM profile_racquets WHERE profile_id = $1", userID); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	for index, selection := range input.Racquets {
		if _, err = tx.ExecContext(ctx, `
			INSERT INTO profile_racquets (profile_id, racquet_id, preferred, display_order)
			VALUES ($1, $2, $3, $4)`, userID, selection.RacquetID, selection.Preferred, index+1); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, profileResponse{
		profileInput: input,
		AvatarURL:    avatarURL,
		AvatarLabel:  avatarLabel,
		Racquets:     racquetSummaries,
	})
}

func (s *Service) Get(w http.ResponseWriter, r *http.Request, userID string) {
	httpapi.PreventCaching(w)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	defer tx.Rollback()
	var input profileInput
	var ranking sql.NullString
	var instagram sql.NullString
	var competitiveness, format sql.NullString
	var avatarURL, avatarLabel string
	err = tx.QueryRowContext(ctx, `
		SELECT p.avatar_id, a.asset_path, a.label,
			p.display_name, p.gender, p.skill_level, p.ranking, p.bio,
			p.gender_preference, p.min_age, p.max_age, p.skill_tolerance, p.instagram_handle,
			p.competitiveness, p.format, p.chat_enabled
		FROM profiles p JOIN avatars a ON a.id = p.avatar_id
		WHERE p.user_id = $1`, userID).Scan(
		&input.AvatarID, &avatarURL, &avatarLabel,
		&input.DisplayName, &input.Gender, &input.SkillLevel, &ranking, &input.Bio,
		&input.GenderPreference, &input.MinAge, &input.MaxAge, &input.SkillTolerance, &instagram,
		&competitiveness, &format, &input.ChatEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		httpapi.WriteError(w, http.StatusNotFound, "profile not found")
		return
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if ranking.Valid {
		input.Ranking = &ranking.String
	}
	if instagram.Valid {
		input.InstagramHandle = &instagram.String
	}
	if competitiveness.Valid {
		input.Competitiveness = &competitiveness.String
	}
	if format.Valid {
		input.Format = &format.String
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT weekday, start_time, end_time FROM availability
		WHERE profile_id = $1 ORDER BY weekday, start_time, end_time`, userID)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var slot availabilityInput
		var start, end string
		if err := rows.Scan(&slot.Weekday, &start, &end); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		startTime, err := time.Parse("15:04:05", start)
		if err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		endTime, err := time.Parse("15:04:05", end)
		if err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		slot.Start = startTime.Format("15:04")
		slot.End = endTime.Format("15:04")
		input.Availability = append(input.Availability, slot)
	}
	if err := rows.Err(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if err := rows.Close(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	racquetRows, err := tx.QueryContext(ctx, `
		SELECT r.id, r.brand, r.model, r.icon_path, pr.preferred
		FROM profile_racquets pr JOIN racquets r ON r.id = pr.racquet_id
		WHERE pr.profile_id = $1 ORDER BY pr.display_order`, userID)
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	racquets := make([]racquetSummary, 0)
	for racquetRows.Next() {
		var summary racquetSummary
		if err := racquetRows.Scan(&summary.ID, &summary.Brand, &summary.Model, &summary.IconURL, &summary.Preferred); err != nil {
			_ = racquetRows.Close()
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		racquets = append(racquets, summary)
	}
	if err := racquetRows.Close(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	if err := racquetRows.Err(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	var birthDate time.Time
	if err := tx.QueryRowContext(ctx, "SELECT birth_date FROM users WHERE id = $1", userID).Scan(&birthDate); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	input.Age = ageFromBirthDate(birthDate, time.Now().UTC())
	if err := tx.Commit(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, profileResponse{
		profileInput: input,
		AvatarURL:    avatarURL,
		AvatarLabel:  avatarLabel,
		Racquets:     racquets,
	})
}

// Avatars serves the authenticated preset portrait catalogue.
func (s *Service) Avatars(w http.ResponseWriter, r *http.Request, _ string) {
	httpapi.PreventCaching(w)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := s.DB.QueryContext(ctx, "SELECT id, asset_path, label FROM avatars ORDER BY display_order")
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	defer rows.Close()
	avatars := make([]AvatarOption, 0)
	for rows.Next() {
		var option AvatarOption
		if err := rows.Scan(&option.ID, &option.URL, &option.Label); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		avatars = append(avatars, option)
	}
	if err := rows.Err(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"avatars": avatars})
}

// Racquets serves the authenticated curated racquet catalogue.
func (s *Service) Racquets(w http.ResponseWriter, r *http.Request, _ string) {
	httpapi.PreventCaching(w)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := s.DB.QueryContext(ctx, "SELECT id, brand, model, icon_path FROM racquets ORDER BY display_order")
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	defer rows.Close()
	racquets := make([]RacquetOption, 0)
	for rows.Next() {
		var option RacquetOption
		if err := rows.Scan(&option.ID, &option.Brand, &option.Model, &option.IconURL); err != nil {
			httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
			return
		}
		racquets = append(racquets, option)
	}
	if err := rows.Err(); err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, map[string]any{"racquets": racquets})
}
