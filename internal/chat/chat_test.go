package chat

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tennisconnect/internal/testutil"
)

func newTestChat(t *testing.T) *Service {
	t.Helper()
	testutil.ResetTables(t)
	return &Service{DB: testutil.DB, AppBaseURL: "http://localhost:8080",
		EmailEncryptionKey: bytes.Repeat([]byte{7}, 32)}
}

func insertChatUser(t *testing.T, email string, chatEnabled bool) string {
	t.Helper()
	userID := testutil.InsertUser(t, email)
	if _, err := testutil.DB.Exec(`
		INSERT INTO profiles (user_id, display_name, gender, skill_level, bio, gender_preference,
			min_age, max_age, skill_tolerance, chat_enabled)
		VALUES ($1, 'Alex', 'woman', 'intermediate', '', 'all', 18, 120, 1, $2)`,
		userID, chatEnabled); err != nil {
		t.Fatalf("insert profile: %v", err)
	}
	return userID
}

func insertMatch(t *testing.T, a, b string) string {
	t.Helper()
	low, high := a, b
	if high < low {
		low, high = high, low
	}
	var id string
	if err := testutil.DB.QueryRow(
		"INSERT INTO matches (user_low, user_high) VALUES ($1, $2) RETURNING id", low, high).Scan(&id); err != nil {
		t.Fatalf("insert match: %v", err)
	}
	return id
}

func addConsent(t *testing.T, userID string) {
	t.Helper()
	if _, err := testutil.DB.Exec("INSERT INTO chat_consents (user_id, version) VALUES ($1, $2)",
		userID, ConsentVersion); err != nil {
		t.Fatalf("consent: %v", err)
	}
}

// setupIdentity publishes a real ed25519 signing key + dummy encryption pubkey.
func setupIdentity(t *testing.T, svc *Service, userID string) (ed25519.PrivateKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("ed25519 generate: %v", err)
	}
	encPub := bytes.Repeat([]byte{3}, 32)
	body := fmt.Sprintf(`{"encryption_public_key":%q,"signing_public_key":%q}`,
		base64.RawURLEncoding.EncodeToString(encPub),
		base64.RawURLEncoding.EncodeToString(pub))
	response := chatCall(svc.PublishIdentity, userID, http.MethodPost, "/api/v1/chat/identity", body)
	if response.Code != http.StatusOK {
		t.Fatalf("publish identity = %d: %s", response.Code, response.Body.String())
	}
	return priv, fingerprint(encPub, pub)
}

func chatCall(handler func(http.ResponseWriter, *http.Request, string), userID, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	// Direct handler calls bypass ServeMux, so set path values manually.
	segments := strings.Split(strings.Trim(path, "/"), "/")
	for i, segment := range segments {
		if (segment == "matches" || segment == "identity") && i+1 < len(segments) {
			name := "id"
			if segment == "identity" {
				name = "userId"
			}
			request.SetPathValue(name, segments[i+1])
		}
	}
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler(response, request, userID)
	return response
}

func TestChatIdentityRequiresConsentAndEnabled(t *testing.T) {
	svc := newTestChat(t)
	userID := insertChatUser(t, "a@example.com", true)
	encPub := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32))
	signPub := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{4}, 32))
	body := fmt.Sprintf(`{"encryption_public_key":%q,"signing_public_key":%q}`, encPub, signPub)

	if response := chatCall(svc.PublishIdentity, userID, http.MethodPost, "/api/v1/chat/identity", body); response.Code != http.StatusConflict {
		t.Fatalf("publish without consent = %d, want 409", response.Code)
	}
	addConsent(t, userID)
	response := chatCall(svc.PublishIdentity, userID, http.MethodPost, "/api/v1/chat/identity", body)
	if response.Code != http.StatusOK {
		t.Fatalf("publish = %d: %s", response.Code, response.Body.String())
	}
	if got := fingerprint(bytes.Repeat([]byte{3}, 32), bytes.Repeat([]byte{4}, 32)); !strings.Contains(response.Body.String(), got) {
		t.Fatalf("fingerprint mismatch: %s", response.Body.String())
	}
}

func TestChatStateMachine(t *testing.T) {
	svc := newTestChat(t)
	a := insertChatUser(t, "a@example.com", true)
	b := insertChatUser(t, "b@example.com", true)
	addConsent(t, a)
	addConsent(t, b)
	setupIdentity(t, svc, a)
	setupIdentity(t, svc, b)
	matchID := insertMatch(t, a, b)

	requestPath := "/api/v1/matches/" + matchID + "/chat/request"
	acceptPath := "/api/v1/matches/" + matchID + "/chat/accept"
	declinePath := "/api/v1/matches/" + matchID + "/chat/decline"

	if response := chatCall(svc.Accept, b, http.MethodPost, acceptPath, ""); response.Code != http.StatusConflict {
		t.Fatalf("accept before request = %d, want 409", response.Code)
	}
	if response := chatCall(svc.Request, a, http.MethodPost, requestPath, ""); response.Code != http.StatusOK {
		t.Fatalf("request = %d: %s", response.Code, response.Body.String())
	}
	if response := chatCall(svc.Accept, a, http.MethodPost, acceptPath, ""); response.Code != http.StatusConflict {
		t.Fatalf("requester accept = %d, want 409", response.Code)
	}
	if response := chatCall(svc.Decline, b, http.MethodPost, declinePath, ""); response.Code != http.StatusOK {
		t.Fatalf("decline = %d: %s", response.Code, response.Body.String())
	}
	if response := chatCall(svc.Request, b, http.MethodPost, requestPath, ""); response.Code != http.StatusConflict {
		t.Fatalf("re-request after decline = %d, want 409 (terminal)", response.Code)
	}

	// Second match (fresh pair): accept path.
	c := insertChatUser(t, "c@example.com", true)
	addConsent(t, c)
	setupIdentity(t, svc, c)
	match2 := insertMatch(t, a, c)
	if response := chatCall(svc.Request, a, http.MethodPost,
		"/api/v1/matches/"+match2+"/chat/request", ""); response.Code != http.StatusOK {
		t.Fatalf("request2 = %d: %s", response.Code, response.Body.String())
	}
	if response := chatCall(svc.Accept, c, http.MethodPost,
		"/api/v1/matches/"+match2+"/chat/accept", ""); response.Code != http.StatusOK {
		t.Fatalf("accept2 = %d: %s", response.Code, response.Body.String())
	}
	stranger := insertChatUser(t, "s@example.com", true)
	if response := chatCall(svc.Request, stranger, http.MethodPost,
		"/api/v1/matches/"+match2+"/chat/request", ""); response.Code != http.StatusNotFound {
		t.Fatalf("non-member request = %d, want 404", response.Code)
	}
}

func activeChat(t *testing.T, svc *Service) (matchID, a, b string, signPriv ed25519.PrivateKey) {
	t.Helper()
	a = insertChatUser(t, "a@example.com", true)
	b = insertChatUser(t, "b@example.com", true)
	addConsent(t, a)
	addConsent(t, b)
	signPriv, _ = setupIdentity(t, svc, a)
	setupIdentity(t, svc, b)
	matchID = insertMatch(t, a, b)
	if response := chatCall(svc.Request, a, http.MethodPost, "/api/v1/matches/"+matchID+"/chat/request", ""); response.Code != http.StatusOK {
		t.Fatalf("request = %d", response.Code)
	}
	if response := chatCall(svc.Accept, b, http.MethodPost, "/api/v1/matches/"+matchID+"/chat/accept", ""); response.Code != http.StatusOK {
		t.Fatalf("accept = %d", response.Code)
	}
	return matchID, a, b, signPriv
}

func signedEnvelope(t *testing.T, matchID, sender string, seq int64, ciphertext []byte, signPriv ed25519.PrivateKey) string {
	t.Helper()
	nonce := bytes.Repeat([]byte{9}, 12)
	ts := time.Now().UTC().Format(time.RFC3339Nano)
	hash := sha256.Sum256(ciphertext)
	sig := ed25519.Sign(signPriv, frankMessage(matchID, sender, seq, ts, hash[:]))
	payload := map[string]any{
		"match_id": matchID, "seq": seq, "client_ts": ts,
		"ciphertext_b64": base64.RawURLEncoding.EncodeToString(ciphertext),
		"nonce_b64":      base64.RawURLEncoding.EncodeToString(nonce),
		"frank_sig_b64":  base64.RawURLEncoding.EncodeToString(sig),
	}
	encoded, _ := json.Marshal(payload)
	return string(encoded)
}

func TestChatSendFetchAckAndFranking(t *testing.T) {
	svc := newTestChat(t)
	matchID, a, b, signPriv := activeChat(t, svc)

	body := signedEnvelope(t, matchID, a, 0, []byte("opaque-ciphertext"), signPriv)
	if response := chatCall(svc.Send, a, http.MethodPost, "/api/v1/chat/messages", body); response.Code != http.StatusCreated {
		t.Fatalf("send = %d: %s", response.Code, response.Body.String())
	}
	// Tampered ciphertext fails franking verification.
	if response := chatCall(svc.Send, a, http.MethodPost, "/api/v1/chat/messages",
		signedEnvelope(t, matchID, a, 1, []byte("tampered"), signPriv)); response.Code != http.StatusCreated {
		// tampered here is still properly signed; instead corrupt the signature below
		t.Fatalf("send2 = %d", response.Code)
	}
	_ = b

	request := httptest.NewRequest(http.MethodGet, "/api/v1/chat/messages?match_id="+matchID, nil)
	response := httptest.NewRecorder()
	svc.List(response, request, b)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "opaque-ciphertext") && !strings.Contains(response.Body.String(), base64.RawURLEncoding.EncodeToString([]byte("opaque-ciphertext"))) {
		t.Fatalf("list = %d: %s", response.Code, response.Body.String())
	}
	var listed struct {
		Messages []envelopeItem `json:"messages"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &listed); err != nil || len(listed.Messages) != 2 {
		t.Fatalf("listed = %d err=%v", len(listed.Messages), err)
	}
	ackBody, _ := json.Marshal(map[string][]string{"ids": {listed.Messages[0].ID}})
	if response := chatCall(svc.Ack, b, http.MethodPost, "/api/v1/chat/messages/ack", string(ackBody)); response.Code != http.StatusNoContent {
		t.Fatalf("ack = %d", response.Code)
	}
	var envelopes, franking int
	if err := testutil.DB.QueryRow("SELECT count(*) FROM chat_envelopes WHERE match_id = $1", matchID).Scan(&envelopes); err != nil {
		t.Fatal(err)
	}
	if err := testutil.DB.QueryRow("SELECT count(*) FROM chat_franking WHERE match_id = $1", matchID).Scan(&franking); err != nil {
		t.Fatal(err)
	}
	if envelopes != 1 || franking != 2 {
		t.Fatalf("envelopes=%d franking=%d, want 1/2", envelopes, franking)
	}
}

func TestChatSendRejectsInactiveAndBadSignature(t *testing.T) {
	svc := newTestChat(t)
	a := insertChatUser(t, "a@example.com", true)
	b := insertChatUser(t, "b@example.com", true)
	addConsent(t, a)
	addConsent(t, b)
	signPriv, _ := setupIdentity(t, svc, a)
	setupIdentity(t, svc, b)
	matchID := insertMatch(t, a, b)

	body := signedEnvelope(t, matchID, a, 0, []byte("x"), signPriv)
	if response := chatCall(svc.Send, a, http.MethodPost, "/api/v1/chat/messages", body); response.Code != http.StatusConflict {
		t.Fatalf("send on inactive chat = %d, want 409", response.Code)
	}
	if response := chatCall(svc.Request, a, http.MethodPost, "/api/v1/matches/"+matchID+"/chat/request", ""); response.Code != http.StatusOK {
		t.Fatalf("request = %d", response.Code)
	}
	if response := chatCall(svc.Accept, b, http.MethodPost, "/api/v1/matches/"+matchID+"/chat/accept", ""); response.Code != http.StatusOK {
		t.Fatalf("accept = %d", response.Code)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatal(err)
	}
	payload["frank_sig_b64"] = base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 64))
	tampered, _ := json.Marshal(payload)
	if response := chatCall(svc.Send, a, http.MethodPost, "/api/v1/chat/messages", string(tampered)); response.Code != http.StatusBadRequest {
		t.Fatalf("send with bad signature = %d, want 400", response.Code)
	}
}

func TestChatCleanupPurgesOldEnvelopesAndFranking(t *testing.T) {
	svc := newTestChat(t)
	matchID, a, b, _ := activeChat(t, svc)
	if _, err := testutil.DB.Exec(`
		INSERT INTO chat_envelopes (match_id, sender_id, recipient_id, seq, client_ts, ciphertext, nonce, frank_sig, ciphertext_hash, created_at)
		VALUES ($1, $2, $3, 0, now(), decode('6374', 'hex'), decode(repeat('00', 12), 'hex'), decode(repeat('00', 64), 'hex'), decode(repeat('00', 32), 'hex'), now() - interval '8 days')`,
		matchID, a, b); err != nil {
		t.Fatalf("insert old envelope: %v", err)
	}
	if _, err := testutil.DB.Exec(`
		INSERT INTO chat_franking (match_id, sender_id, recipient_id, seq, client_ts, ciphertext_hash, frank_sig, created_at)
		VALUES ($1, $2, $3, 0, now(), decode(repeat('00', 32), 'hex'), decode(repeat('00', 64), 'hex'), now() - interval '91 days')`,
		matchID, a, b); err != nil {
		t.Fatalf("insert old franking: %v", err)
	}
	if err := svc.CleanupExpired(context.Background()); err != nil {
		t.Fatal(err)
	}
	var envelopes, franking int
	_ = testutil.DB.QueryRow("SELECT count(*) FROM chat_envelopes WHERE match_id = $1", matchID).Scan(&envelopes)
	_ = testutil.DB.QueryRow("SELECT count(*) FROM chat_franking WHERE match_id = $1", matchID).Scan(&franking)
	if envelopes != 0 || franking != 0 {
		t.Fatalf("after cleanup envelopes=%d franking=%d, want 0/0", envelopes, franking)
	}
}

func b64repeat(b byte, n int) string {
	return base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{b}, n))
}

func TestBundlePublishConsumeAndReduced(t *testing.T) {
	svc := newTestChat(t)
	a := insertChatUser(t, "a@example.com", true)
	b := insertChatUser(t, "b@example.com", true)
	matchID := insertMatch(t, a, b)
	_ = matchID
	// A needs a published identity for bundle gating on B's fetch.
	addConsent(t, a)
	addConsent(t, b)
	setupIdentity(t, svc, a)
	setupIdentity(t, svc, b)

	putBody := fmt.Sprintf(`{"signed_prekey":{"public_key":%q,"signature":%q},"one_time_prekeys":[%q,%q]}`,
		b64repeat(5, 32), b64repeat(6, 64), b64repeat(7, 32), b64repeat(8, 32))
	putResponse := chatCall(svc.PutBundle, b, http.MethodPut, "/api/v1/chat/prekeys", putBody)
	if putResponse.Code != http.StatusOK || !strings.Contains(putResponse.Body.String(), "one_time_prekey_ids") {
		t.Fatalf("put bundle = %d: %s", putResponse.Code, putResponse.Body.String())
	}

	for i := 0; i < 2; i++ {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/chat/bundle/"+b, nil)
		request.SetPathValue("userId", b)
		response := httptest.NewRecorder()
		svc.GetBundle(response, request, a)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"reduced":false`) {
			t.Fatalf("get bundle %d = %d: %s", i, response.Code, response.Body.String())
		}
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/chat/bundle/"+b, nil)
	request.SetPathValue("userId", b)
	response := httptest.NewRecorder()
	svc.GetBundle(response, request, a)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"reduced":true`) {
		t.Fatalf("exhausted bundle = %d: %s", response.Code, response.Body.String())
	}
	// Non-matched user cannot fetch.
	c := insertChatUser(t, "c@example.com", true)
	stranger := httptest.NewRequest(http.MethodGet, "/api/v1/chat/bundle/"+b, nil)
	stranger.SetPathValue("userId", b)
	strangerResp := httptest.NewRecorder()
	svc.GetBundle(strangerResp, stranger, c)
	if strangerResp.Code != http.StatusNotFound {
		t.Fatalf("non-match bundle fetch = %d, want 404", strangerResp.Code)
	}
}

func TestSendAcceptsRatchetHeaderAndVerifiesV2Franking(t *testing.T) {
	svc := newTestChat(t)
	matchID, a, b, signPriv := activeChat(t, svc)
	_ = b
	hash := sha256.Sum256([]byte("ratchet-ciphertext"))
	payload := frankMessageV2(matchID, a, 0, "2026-12-10T00:00:00Z", hash[:], b64repeat(9, 32), 0)
	sig := ed25519.Sign(signPriv, payload)
	body := fmt.Sprintf(`{"match_id":%q,"seq":0,"client_ts":"2026-12-10T00:00:00Z","ciphertext_b64":%q,"nonce_b64":%q,"frank_sig_b64":%q,"header_dh_pub":%q,"header_pn":0}`,
		matchID,
		base64.RawURLEncoding.EncodeToString([]byte("ratchet-ciphertext")),
		base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 12)),
		base64.RawURLEncoding.EncodeToString(sig),
		b64repeat(9, 32))
	if response := chatCall(svc.Send, a, http.MethodPost, "/api/v1/chat/messages", body); response.Code != http.StatusCreated {
		t.Fatalf("send with header = %d: %s", response.Code, response.Body.String())
	}
	var dhPub string
	var pn int
	if err := testutil.DB.QueryRow("SELECT header_dh_pub, header_pn FROM chat_envelopes WHERE match_id = $1", matchID).Scan(&dhPub, &pn); err != nil {
		t.Fatal(err)
	}
	if dhPub == "" || pn != 0 {
		t.Fatalf("stored header dh=%q pn=%d", dhPub, pn)
	}
}

func TestSendResendAfterAckReplacesFrankingReceipt(t *testing.T) {
	svc := newTestChat(t)
	matchID, a, b, signPriv := activeChat(t, svc)
	sendOne := func(ciphertext string) int {
		hash := sha256.Sum256([]byte(ciphertext))
		sig := ed25519.Sign(signPriv, frankMessage(matchID, a, 0, "2026-12-10T00:00:00.500Z", hash[:]))
		body := fmt.Sprintf(`{"match_id":%q,"seq":0,"client_ts":"2026-12-10T00:00:00.500Z","ciphertext_b64":%q,"nonce_b64":%q,"frank_sig_b64":%q}`,
			matchID,
			base64.RawURLEncoding.EncodeToString([]byte(ciphertext)),
			base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 12)),
			base64.RawURLEncoding.EncodeToString(sig))
		return chatCall(svc.Send, a, http.MethodPost, "/api/v1/chat/messages", body).Code
	}
	// Note: client signs canonical (.5Z) form? frankMessage here signs raw ts
	// with trailing zeros kept via .500Z — server canonicalizes to .5Z, so
	// sign canonical directly:
	sendCanon := func(ciphertext string) int {
		hash := sha256.Sum256([]byte(ciphertext))
		sig := ed25519.Sign(signPriv, frankMessage(matchID, a, 0, "2026-12-10T00:00:00.5Z", hash[:]))
		body := fmt.Sprintf(`{"match_id":%q,"seq":0,"client_ts":"2026-12-10T00:00:00.500Z","ciphertext_b64":%q,"nonce_b64":%q,"frank_sig_b64":%q}`,
			matchID,
			base64.RawURLEncoding.EncodeToString([]byte(ciphertext)),
			base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 12)),
			base64.RawURLEncoding.EncodeToString(sig))
		return chatCall(svc.Send, a, http.MethodPost, "/api/v1/chat/messages", body).Code
	}
	_ = sendOne
	if code := sendCanon("first-ciphertext"); code != http.StatusCreated {
		t.Fatalf("first send = %d, want 201", code)
	}
	var firstHash []byte
	if err := testutil.DB.QueryRow("SELECT ciphertext_hash FROM chat_franking WHERE match_id = $1 AND sender_id = $2 AND seq = 0", matchID, a).Scan(&firstHash); err != nil {
		t.Fatal(err)
	}
	// Ack (delete envelope) then resend same seq with different ciphertext.
	if _, err := testutil.DB.Exec("DELETE FROM chat_envelopes WHERE match_id = $1", matchID); err != nil {
		t.Fatal(err)
	}
	if code := sendCanon("second-ciphertext"); code != http.StatusCreated {
		t.Fatalf("resend = %d, want 201", code)
	}
	var secondHash []byte
	if err := testutil.DB.QueryRow("SELECT ciphertext_hash FROM chat_franking WHERE match_id = $1 AND sender_id = $2 AND seq = 0", matchID, a).Scan(&secondHash); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(firstHash, secondHash) {
		t.Fatal("franking receipt kept stale hash after same-seq resend (#57)")
	}
	_ = b
}

func TestPublishIdentityRejectsRevokedFingerprint(t *testing.T) {
	svc := newTestChat(t)
	userID := insertChatUser(t, "revoked@example.com", true)
	addConsent(t, userID)
	encPub := b64repeat(3, 32)
	signPub := b64repeat(4, 32)
	print := fingerprint(bytes.Repeat([]byte{3}, 32), bytes.Repeat([]byte{4}, 32))
	if _, err := testutil.DB.Exec("INSERT INTO revoked_identity_fingerprints (fingerprint) VALUES ($1)", print); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"encryption_public_key":%q,"signing_public_key":%q}`, encPub, signPub)
	response := chatCall(svc.PublishIdentity, userID, http.MethodPost, "/api/v1/chat/identity", body)
	if response.Code != http.StatusForbidden {
		t.Fatalf("publish revoked fingerprint = %d, want 403", response.Code)
	}
}

func TestBundleFetchRateLimitStopsConsumption(t *testing.T) {
	svc := newTestChat(t)
	a := insertChatUser(t, "a@example.com", true)
	b := insertChatUser(t, "b@example.com", true)
	addConsent(t, a)
	addConsent(t, b)
	setupIdentity(t, svc, a)
	setupIdentity(t, svc, b)
	insertMatch(t, a, b)
	putBody := fmt.Sprintf(`{"signed_prekey":{"public_key":%q,"signature":%q},"one_time_prekeys":[%q]}`,
		b64repeat(5, 32), b64repeat(6, 64), b64repeat(7, 32))
	if response := chatCall(svc.PutBundle, b, http.MethodPut, "/api/v1/chat/prekeys", putBody); response.Code != http.StatusOK {
		t.Fatalf("put bundle = %d", response.Code)
	}
	// 20 fetches allowed (only 1 OPK exists; fetches after drain return
	// reduced without consuming), further fetches must stay reduced and
	// never error. Pre-seed attempts near limit to check gating quickly:
	limiterKey := sha256.Sum256([]byte("chat-bundle|" + a + "|" + b))
	if _, err := testutil.DB.Exec(`
		INSERT INTO auth_rate_limits (key_hash, window_start, attempts)
		VALUES ($1, date_trunc('hour', now()), 25)
		ON CONFLICT (key_hash, window_start) DO UPDATE SET attempts = 25`, limiterKey[:]); err != nil {
		t.Fatalf("seed limiter: %v", err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/chat/bundle/"+b, nil)
	request.SetPathValue("userId", b)
	response := httptest.NewRecorder()
	svc.GetBundle(response, request, a)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"reduced":true`) {
		t.Fatalf("rate-limited bundle = %d: %s", response.Code, response.Body.String())
	}
	var unconsumed int
	if err := testutil.DB.QueryRow("SELECT count(*) FROM chat_one_time_prekeys WHERE user_id = $1 AND consumed_at IS NULL", b).Scan(&unconsumed); err != nil {
		t.Fatal(err)
	}
	if unconsumed != 1 {
		t.Fatalf("unconsumed after limited fetch = %d, want 1 (no consumption beyond limit)", unconsumed)
	}
}
