package push

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	webpush "github.com/SherClockHolmes/webpush-go"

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

func testKeys() (string, string) {
	t := base64.RawURLEncoding.EncodeToString(make([]byte, 65))
	a := base64.RawURLEncoding.EncodeToString(make([]byte, 16))
	return t, a
}

func subscribeReq(endpoint string) *http.Request {
	p256dh, authKey := testKeys()
	req := httptest.NewRequest(http.MethodPost, "/",
		strings.NewReader(`{"endpoint":"`+endpoint+`","p256dh":"`+p256dh+`","auth":"`+authKey+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://example.com")
	return req
}

func newSvc() *Service {
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		panic(err)
	}
	return &Service{
		DB: testutil.DB, AppBaseURL: "https://example.com",
		PublicKey: pub, PrivateKey: priv,
	}
}

func TestSubscribeValidation(t *testing.T) {
	testutil.ResetTables(t)
	svc := newSvc()
	userID := insertUser(t)

	// Arbitrary https host refused (SSRF guard).
	rec := httptest.NewRecorder()
	svc.Subscribe(rec, subscribeReq("https://evil.example.com/push"), userID)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("evil endpoint = %d", rec.Code)
	}
	// Known push service host accepted.
	rec = httptest.NewRecorder()
	svc.Subscribe(rec, subscribeReq("https://fcm.googleapis.com/fcm/send/abc123"), userID)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("valid subscribe = %d %s", rec.Code, rec.Body.String())
	}
	// Re-subscribe same endpoint upserts (still one row).
	rec = httptest.NewRecorder()
	svc.Subscribe(rec, subscribeReq("https://fcm.googleapis.com/fcm/send/abc123"), userID)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("resubscribe = %d", rec.Code)
	}
	var count int
	if err := testutil.DB.QueryRow("SELECT count(*) FROM push_subscriptions WHERE user_id = $1", userID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("subscriptions = %d, want 1", count)
	}
}

func TestNotifyKindCleansDeadSubscriptions(t *testing.T) {
	testutil.ResetTables(t)
	svc := newSvc()
	userID := insertUser(t)
	var bodies [][]byte
	svc.SendFunc = func(_ context.Context, sub webpush.Subscription, payload []byte) (int, error) {
		bodies = append(bodies, payload)
		if strings.Contains(sub.Endpoint, "dead") {
			return http.StatusGone, nil
		}
		return http.StatusCreated, nil
	}
	for _, ep := range []string{
		"https://fcm.googleapis.com/fcm/send/dead1",
		"https://fcm.googleapis.com/fcm/send/live1",
	} {
		rec := httptest.NewRecorder()
		svc.Subscribe(rec, subscribeReq(ep), userID)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("subscribe %s = %d", ep, rec.Code)
		}
	}
	svc.NotifyKind(context.Background(), userID, "new_match")
	if len(bodies) != 2 {
		t.Fatalf("sends = %d, want 2", len(bodies))
	}
	if !strings.Contains(string(bodies[0]), "You matched with someone new.") {
		t.Fatalf("payload = %s", bodies[0])
	}
	var count int
	if err := testutil.DB.QueryRow("SELECT count(*) FROM push_subscriptions WHERE user_id = $1", userID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("remaining subscriptions = %d, want 1 (dead cleaned)", count)
	}
}

func TestPublicKeyAndUnconfigured(t *testing.T) {
	testutil.ResetTables(t)
	svc := newSvc()
	userID := insertUser(t)
	rec := httptest.NewRecorder()
	svc.PublicKeyHandler(rec, httptest.NewRequest(http.MethodGet, "/", nil), userID)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), svc.PublicKey) {
		t.Fatalf("public key = %d %s", rec.Code, rec.Body.String())
	}
	bare := &Service{DB: testutil.DB, AppBaseURL: "https://example.com"}
	rec = httptest.NewRecorder()
	bare.PublicKeyHandler(rec, httptest.NewRequest(http.MethodGet, "/", nil), userID)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured public key = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	bare.Subscribe(rec, subscribeReq("https://fcm.googleapis.com/fcm/send/x"), userID)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured subscribe = %d", rec.Code)
	}
}

func TestLoopbackEndpointGated(t *testing.T) {
	testutil.ResetTables(t)
	svc := newSvc() // AllowLoopback defaults false (production posture)
	userID := insertUser(t)
	rec := httptest.NewRecorder()
	svc.Subscribe(rec, subscribeReq("http://127.0.0.1:9999/push"), userID)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("loopback in prod posture = %d, want 400", rec.Code)
	}
	svc.AllowLoopback = true
	rec = httptest.NewRecorder()
	svc.Subscribe(rec, subscribeReq("http://127.0.0.1:9999/push"), userID)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("loopback in dev = %d, want 204", rec.Code)
	}
}
