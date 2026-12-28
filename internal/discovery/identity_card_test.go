package discovery

import (
	"testing"
	"time"

	"tennisconnect/internal/testutil"
)

func TestNextMatchingWindowUsesLondonOverlapAndRealClock(t *testing.T) {
	owner := []slot{{weekday: 2, start: "18:00", end: "21:00"}}
	viewer := []slot{{weekday: 2, start: "19:00", end: "20:00"}}
	current := time.Date(2026, 12, 29, 19, 0, 0, 0, time.UTC)
	got := nextMatchingWindow(owner, viewer, current)
	if got == nil || got.Date != "2026-12-29" || got.Weekday != 2 || got.Start != "19:00" || got.End != "20:00" {
		t.Fatalf("active shared window = %+v, want current Tuesday 19:00-20:00", got)
	}

	after := time.Date(2026, 12, 29, 23, 30, 0, 0, time.UTC)
	got = nextMatchingWindow(owner, viewer, after)
	if got == nil || got.Date != "2027-01-05" || got.Weekday != 2 {
		t.Fatalf("past window = %+v, want next Tuesday 2027-01-05", got)
	}

	if got := nextMatchingWindow(owner, []slot{{weekday: 3, start: "18:00", end: "21:00"}}, current); got != nil {
		t.Fatalf("disjoint slots invented window %+v", got)
	}
}

func TestNextMatchingWindowAcrossLondonDstStart(t *testing.T) {
	// 00:30 UTC is Sunday midnight GMT; Europe/London has already moved to BST
	// by the 02:30 local slot later that morning.
	now := time.Date(2026, 3, 29, 0, 30, 0, 0, time.UTC)
	slots := []slot{{weekday: 7, start: "02:30", end: "04:00"}}
	got := nextMatchingWindow(slots, slots, now)
	if got == nil || got.Date != "2026-03-29" || got.Start != "02:30" || got.End != "04:00" || got.Weekday != 7 {
		t.Fatalf("DST boundary window = %+v", got)
	}
}

func TestDiscoveryCardReturnsStoredIdentityAndBatchedReliability(t *testing.T) {
	testutil.ResetTables(t)
	service := newDiscoveryService(t)
	viewerID := addViewer(t, defaultViewer("viewer"))

	played := defaultCandidate("played")
	playedID := addCandidate(t, played)
	mustExec(t, "UPDATE profiles SET avatar_id = 'portrait-06' WHERE user_id = $1", playedID)
	mustExec(t, `
		INSERT INTO profile_racquets (profile_id, racquet_id, preferred, display_order)
		VALUES ($1, 'yonex-vcore-100', true, 1)`, playedID)
	other := addViewer(t, defaultViewer("match-partner"))
	low, high := playedID, other
	if low > high {
		low, high = high, low
	}
	var matchID, sessionID string
	if err := testutil.DB.QueryRow("INSERT INTO matches (user_low, user_high) VALUES ($1, $2) RETURNING id", low, high).Scan(&matchID); err != nil {
		t.Fatal(err)
	}
	if err := testutil.DB.QueryRow(`
		INSERT INTO play_sessions (match_id, proposer_id, starts_at, status)
		VALUES ($1, $2, now() - interval '2 days', 'accepted') RETURNING id`, matchID, other).Scan(&sessionID); err != nil {
		t.Fatal(err)
	}
	mustExec(t, `INSERT INTO session_outcomes (session_id, reporter_id, outcome) VALUES ($1, $2, 'played'), ($1, $3, 'played')`, sessionID, playedID, other)

	noShow := defaultCandidate("no-show")
	noShowID := addCandidate(t, noShow)
	partner := addViewer(t, defaultViewer("no-show-partner"))
	low, high = noShowID, partner
	if low > high {
		low, high = high, low
	}
	if err := testutil.DB.QueryRow("INSERT INTO matches (user_low, user_high) VALUES ($1, $2) RETURNING id", low, high).Scan(&matchID); err != nil {
		t.Fatal(err)
	}
	if err := testutil.DB.QueryRow(`
		INSERT INTO play_sessions (match_id, proposer_id, starts_at, status)
		VALUES ($1, $2, now() - interval '1 day', 'accepted') RETURNING id`, matchID, partner).Scan(&sessionID); err != nil {
		t.Fatal(err)
	}
	mustExec(t, `INSERT INTO session_outcomes (session_id, reporter_id, outcome) VALUES ($1, $2, 'partner_no_show'), ($1, $3, 'i_cancelled')`, sessionID, partner, noShowID)

	response, page := fetchPage(t, service, viewerID, "?radius=10&limit=50")
	if response.Code != 200 {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	playedCard := cardByName(t, page, "played")
	if playedCard.Player.AvatarID != "portrait-06" || playedCard.Player.AvatarURL != "/avatars/portrait-06.svg" ||
		playedCard.Player.AvatarLabel != "Twilight court portrait" {
		t.Fatalf("avatar fields = %#v", playedCard.Player)
	}
	if len(playedCard.Player.Racquets) != 1 || playedCard.Player.Racquets[0].Brand != "Yonex" || !playedCard.Player.Racquets[0].Preferred {
		t.Fatalf("racquets = %+v", playedCard.Player.Racquets)
	}
	if playedCard.Player.ReliabilityPlayed != 1 || playedCard.Player.ReliabilityNoShows != 0 {
		t.Fatalf("played reliability = %d/%d, want 1/0", playedCard.Player.ReliabilityPlayed, playedCard.Player.ReliabilityNoShows)
	}
	noShowCard := cardByName(t, page, "no-show")
	if noShowCard.Player.ReliabilityPlayed != 0 || noShowCard.Player.ReliabilityNoShows != 1 {
		t.Fatalf("no-show reliability = %d/%d, want 0/1", noShowCard.Player.ReliabilityPlayed, noShowCard.Player.ReliabilityNoShows)
	}
}
