package digest

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"tennisconnect/internal/auth"
	"tennisconnect/internal/testutil"
)

var encKey = make([]byte, 32)
var hmacKey = make([]byte, 32)

func newService(send func(context.Context, string, string, string) error) *Service {
	return &Service{
		DB:                 testutil.DB,
		AppBaseURL:         "https://example.com",
		EmailEncryptionKey: encKey,
		EmailHMACKey:       hmacKey,
		Send:               send,
	}
}

func insertUser(t *testing.T, email string) string {
	t.Helper()
	enc, err := auth.EncryptEmail(email, encKey)
	if err != nil {
		t.Fatal(err)
	}
	hmac := make([]byte, 32)
	if _, err := rand.Read(hmac); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := testutil.DB.QueryRow(`
		INSERT INTO users (email_encrypted, email_lookup_hmac, birth_date, last_active_at)
		VALUES ($1, $2, '1990-01-01', now()) RETURNING id`,
		enc, hmac).Scan(&id); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	return id
}

func TestPreferencesDefaultOffAndRoundTrip(t *testing.T) {
	testutil.ResetTables(t)
	svc := newService(nil)
	userID := insertUser(t, "a@example.com")

	rec := httptest.NewRecorder()
	svc.GetPreferences(rec, httptest.NewRequest(http.MethodGet, "/", nil), userID)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"digest_enabled":false`) {
		t.Fatalf("default prefs = %d %s", rec.Code, rec.Body.String())
	}

	body := strings.NewReader(`{"digest_enabled":true}`)
	req := httptest.NewRequest(http.MethodPut, "/", body)
	req.Header.Set("Origin", "https://example.com")
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	svc.PutPreferences(rec, req, userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("put = %d %s", rec.Code, rec.Body.String())
	}
	var got preferencesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || !got.DigestEnabled {
		t.Fatalf("put response = %+v err=%v", got, err)
	}
}

func TestUnsubscribeTokenFlow(t *testing.T) {
	testutil.ResetTables(t)
	svc := newService(nil)
	userID := insertUser(t, "b@example.com")
	if _, err := testutil.DB.Exec(`INSERT INTO email_preferences (user_id, digest_enabled) VALUES ($1, true)`, userID); err != nil {
		t.Fatal(err)
	}
	token := svc.unsubscribeToken(userID)
	// GET confirmation page must NOT mutate state (#85).
	link := "/api/v1/account/email-unsubscribe?u=" + userID + "&token=" + token
	rec := httptest.NewRecorder()
	svc.ConfirmUnsubscribe(rec, httptest.NewRequest(http.MethodGet, link, nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `method="post"`) {
		t.Fatalf("confirm page = %d %q", rec.Code, rec.Body.String())
	}
	enabled, err := svc.enabled(context.Background(), userID)
	if err != nil || !enabled {
		t.Fatalf("GET mutated preference: enabled=%v err=%v", enabled, err)
	}
	// POST with the form performs the unsubscribe.
	form := url.Values{"u": {userID}, "token": {token}}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/account/email-unsubscribe", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	svc.Unsubscribe(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("unsubscribe POST = %d", rec.Code)
	}
	enabled, err = svc.enabled(context.Background(), userID)
	if err != nil || enabled {
		t.Fatalf("enabled after POST = %v err=%v", enabled, err)
	}
	// Tampered token rejected on both steps.
	rec = httptest.NewRecorder()
	svc.ConfirmUnsubscribe(rec, httptest.NewRequest(http.MethodGet, link+"x", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("tampered GET = %d, want 403", rec.Code)
	}
	badForm := url.Values{"u": {userID}, "token": {token + "x"}}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/account/email-unsubscribe", strings.NewReader(badForm.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	svc.Unsubscribe(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("tampered POST = %d, want 403", rec.Code)
	}
}

func TestRunDueMondayWindowSendsOnce(t *testing.T) {
	testutil.ResetTables(t)
	var sent []string
	svc := newService(func(_ context.Context, to, subject, body string) error {
		sent = append(sent, to+"|"+body)
		return nil
	})
	// Fixed clock: Monday 2026-12-14 09:30 Europe/London.
	londonNow := time.Date(2026, 12, 14, 9, 30, 0, 0, london)
	svc.Now = func() time.Time { return londonNow }

	me := insertUser(t, "me@example.com")
	other := insertUser(t, "other@example.com")
	low, high := me, other
	if high < low {
		low, high = high, low
	}
	if _, err := testutil.DB.Exec(`INSERT INTO matches (user_low, user_high) VALUES ($1, $2)`, low, high); err != nil {
		t.Fatal(err)
	}
	if _, err := testutil.DB.Exec(`INSERT INTO email_preferences (user_id, digest_enabled) VALUES ($1, true)`, me); err != nil {
		t.Fatal(err)
	}

	if err := svc.RunDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || !strings.Contains(sent[0], "New matches this week: 1") {
		t.Fatalf("sent = %v", sent)
	}
	if !strings.Contains(sent[0], "email-unsubscribe?u="+me) {
		t.Fatalf("no unsubscribe link in body: %s", sent[0])
	}
	// Second call in same window: claimed, no duplicate.
	if err := svc.RunDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 {
		t.Fatalf("duplicate send: %v", sent)
	}
	// Out of window (Tuesday): nothing.
	svc.Now = func() time.Time { return londonNow.Add(24 * time.Hour) }
	second := insertUser(t, "second@example.com")
	if _, err := testutil.DB.Exec(`INSERT INTO email_preferences (user_id, digest_enabled) VALUES ($1, true)`, second); err != nil {
		t.Fatal(err)
	}
	if err := svc.RunDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 {
		t.Fatalf("out-of-window sent: %v", sent)
	}
}
