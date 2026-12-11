package sessions

import (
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
