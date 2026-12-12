package sessions

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tennisconnect/internal/testutil"
)

func insertUser(t *testing.T) string {
	t.Helper()
	hmac := make([]byte, 32)
	if _, err := rand.Read(hmac); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := testutil.DB.QueryRow(`
		INSERT INTO users (email_encrypted, email_lookup_hmac, birth_date, last_active_at)
		VALUES ('\x01', $1, '1990-01-01', now()) RETURNING id`, hmac).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func insertMatch(t *testing.T, a, b string) string {
	t.Helper()
	low, high := a, b
	if high < low {
		low, high = high, low
	}
	var id string
	if err := testutil.DB.QueryRow(`INSERT INTO matches (user_low, user_high) VALUES ($1, $2) RETURNING id`, low, high).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func newSvc() *Service {
	return &Service{DB: testutil.DB, AppBaseURL: "https://example.com"}
}

func proposeReq(matchID, startsAt string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
		`{"starts_at":"`+startsAt+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://example.com")
	req.SetPathValue("id", matchID)
	return req
}

func TestProposeAcceptCalendarFlow(t *testing.T) {
	testutil.ResetTables(t)
	svc := newSvc()
	alice := insertUser(t)
	bob := insertUser(t)
	matchID := insertMatch(t, alice, bob)
	starts := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)

	rec := httptest.NewRecorder()
	svc.Propose(rec, proposeReq(matchID, starts), alice)
	if rec.Code != http.StatusCreated {
		t.Fatalf("propose = %d %s", rec.Code, rec.Body.String())
	}
	var created sessionRow
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Status != "proposed" || created.OtherID != bob {
		t.Fatalf("created = %+v", created)
	}

	// Duplicate live session at same time -> 409.
	rec = httptest.NewRecorder()
	svc.Propose(rec, proposeReq(matchID, starts), bob)
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate = %d %s", rec.Code, rec.Body.String())
	}

	// Proposer cannot accept own proposal.
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("Origin", "https://example.com")
	req.SetPathValue("id", created.ID)
	rec = httptest.NewRecorder()
	svc.Accept(rec, req, alice)
	if rec.Code != http.StatusConflict {
		t.Fatalf("proposer accept = %d", rec.Code)
	}

	// Other party accepts.
	req2 := httptest.NewRequest(http.MethodPost, "/", nil)
	req2.Header.Set("Origin", "https://example.com")
	req2.SetPathValue("id", created.ID)
	rec = httptest.NewRecorder()
	svc.Accept(rec, req2, bob)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("accept = %d %s", rec.Code, rec.Body.String())
	}

	// Calendar export for a party.
	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.SetPathValue("id", created.ID)
	rec = httptest.NewRecorder()
	svc.Calendar(rec, req3, alice)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "BEGIN:VEVENT") ||
		!strings.Contains(rec.Body.String(), "SUMMARY:Tennis session") {
		t.Fatalf("ics = %d %q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "\r\n") {
		t.Fatal("ics must use CRLF")
	}

	// Non-party gets 404 everywhere.
	stranger := insertUser(t)
	rec = httptest.NewRecorder()
	svc.Calendar(rec, req3, stranger)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("stranger calendar = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	svc.Propose(rec, proposeReq(matchID, starts), stranger)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("stranger propose = %d", rec.Code)
	}
}

func TestProposeValidationAndBlock(t *testing.T) {
	testutil.ResetTables(t)
	svc := newSvc()
	alice := insertUser(t)
	bob := insertUser(t)
	matchID := insertMatch(t, alice, bob)

	// Past time -> 400.
	rec := httptest.NewRecorder()
	svc.Propose(rec, proposeReq(matchID, time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)), alice)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("past = %d", rec.Code)
	}

	// Blocked pair -> 404.
	if _, err := testutil.DB.Exec(`INSERT INTO blocks (blocker_id, blocked_id) VALUES ($1, $2)`, alice, bob); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	svc.Propose(rec, proposeReq(matchID, time.Now().Add(48*time.Hour).UTC().Format(time.RFC3339)), alice)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("blocked propose = %d", rec.Code)
	}
}

func TestDeclineAndCancel(t *testing.T) {
	testutil.ResetTables(t)
	svc := newSvc()
	alice := insertUser(t)
	bob := insertUser(t)
	matchID := insertMatch(t, alice, bob)
	starts := time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339)

	rec := httptest.NewRecorder()
	svc.Propose(rec, proposeReq(matchID, starts), alice)
	var created sessionRow
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	post := func(id, who string, h func(http.ResponseWriter, *http.Request, string)) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.Header.Set("Origin", "https://example.com")
		req.SetPathValue("id", id)
		r := httptest.NewRecorder()
		h(r, req, who)
		return r
	}
	if r := post(created.ID, bob, svc.Decline); r.Code != http.StatusNoContent {
		t.Fatalf("decline = %d", r.Code)
	}
	// Declined is terminal.
	if r := post(created.ID, bob, svc.Accept); r.Code != http.StatusConflict {
		t.Fatalf("accept after decline = %d", r.Code)
	}
	// After decline the slot is free again.
	rec = httptest.NewRecorder()
	svc.Propose(rec, proposeReq(matchID, starts), alice)
	if rec.Code != http.StatusCreated {
		t.Fatalf("repropose after decline = %d %s", rec.Code, rec.Body.String())
	}
}

func insertPastSession(t *testing.T, matchID, proposer string) string {
	t.Helper()
	var id string
	if err := testutil.DB.QueryRow(`
		INSERT INTO play_sessions (match_id, proposer_id, starts_at, status)
		VALUES ($1, $2, now() - interval '2 days', 'accepted') RETURNING id`,
		matchID, proposer).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func reportReq(sessionID, outcome string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"outcome":"`+outcome+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://example.com")
	req.SetPathValue("id", sessionID)
	return req
}

func TestOutcomesConfirmedCounts(t *testing.T) {
	testutil.ResetTables(t)
	svc := newSvc()
	alice := insertUser(t)
	bob := insertUser(t)
	matchID := insertMatch(t, alice, bob)

	// Both played -> played count 1 for both.
	s1 := insertPastSession(t, matchID, alice)
	for _, who := range []string{alice, bob} {
		rec := httptest.NewRecorder()
		svc.ReportOutcome(rec, reportReq(s1, "played"), who)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("report played = %d %s", rec.Code, rec.Body.String())
		}
	}
	// Bob no-shows, Alice confirms, Bob admits -> no-show 1 for Bob only.
	s2 := insertPastSession(t, matchID, alice)
	rec := httptest.NewRecorder()
	svc.ReportOutcome(rec, reportReq(s2, "partner_no_show"), alice)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("report no-show = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	svc.ReportOutcome(rec, reportReq(s2, "i_cancelled"), bob)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("report i_cancelled = %d", rec.Code)
	}
	// Dispute: Alice says partner_no_show, Bob says played -> counts nothing.
	s3 := insertPastSession(t, matchID, alice)
	rec = httptest.NewRecorder()
	svc.ReportOutcome(rec, reportReq(s3, "partner_no_show"), alice)
	rec = httptest.NewRecorder()
	svc.ReportOutcome(rec, reportReq(s3, "played"), bob)

	playedA, noShowsA, err := ReliabilityCounts(context.Background(), testutil.DB, alice)
	if err != nil {
		t.Fatal(err)
	}
	playedB, noShowsB, err := ReliabilityCounts(context.Background(), testutil.DB, bob)
	if err != nil {
		t.Fatal(err)
	}
	if playedA != 1 || noShowsA != 0 {
		t.Fatalf("alice played=%d noShows=%d, want 1/0", playedA, noShowsA)
	}
	if playedB != 1 || noShowsB != 1 {
		t.Fatalf("bob played=%d noShows=%d, want 1/1", playedB, noShowsB)
	}
}

func TestOutcomeValidationAndList(t *testing.T) {
	testutil.ResetTables(t)
	svc := newSvc()
	alice := insertUser(t)
	bob := insertUser(t)
	matchID := insertMatch(t, alice, bob)

	// Future session cannot be reported yet.
	rec := httptest.NewRecorder()
	svc.Propose(rec, proposeReq(matchID, time.Now().Add(48*time.Hour).UTC().Format(time.RFC3339)), alice)
	var created sessionRow
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	svc.ReportOutcome(rec, reportReq(created.ID, "played"), alice)
	if rec.Code != http.StatusConflict {
		t.Fatalf("future outcome = %d", rec.Code)
	}
	// Invalid outcome value.
	rec = httptest.NewRecorder()
	svc.ReportOutcome(rec, reportReq(created.ID, "bogus"), alice)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bogus outcome = %d", rec.Code)
	}
	// Past session: report + list shows my_outcome only to reporter.
	sPast := insertPastSession(t, matchID, alice)
	rec = httptest.NewRecorder()
	svc.ReportOutcome(rec, reportReq(sPast, "played"), alice)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("past report = %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.SetPathValue("id", matchID)
	rec = httptest.NewRecorder()
	svc.ListForMatch(rec, req, alice)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"my_outcome":"played"`) {
		t.Fatalf("list alice = %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	svc.ListForMatch(rec, req, bob)
	if strings.Contains(rec.Body.String(), `"my_outcome":"played"`) {
		t.Fatalf("bob must not see alice's outcome: %s", rec.Body.String())
	}
}

func TestProposeRateLimit(t *testing.T) {
	testutil.ResetTables(t)
	svc := newSvc()
	alice := insertUser(t)
	bob := insertUser(t)
	matchID := insertMatch(t, alice, bob)
	for i := 0; i < 20; i++ {
		if _, err := testutil.DB.Exec(`
			INSERT INTO play_sessions (match_id, proposer_id, starts_at)
			VALUES ($1, $2, now() + interval '3 days' + make_interval(hours => $3))`,
			matchID, alice, i); err != nil {
			t.Fatal(err)
		}
	}
	rec := httptest.NewRecorder()
	svc.Propose(rec, proposeReq(matchID, time.Now().Add(96*time.Hour).UTC().Format(time.RFC3339)), alice)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("21st proposal = %d, want 429: %s", rec.Code, rec.Body.String())
	}
}
