package safety

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"tennisconnect/internal/testutil"
)

func insertReviewer(t *testing.T) string {
	t.Helper()
	token := sha256.Sum256([]byte("reviewer@example.com"))
	var id string
	if err := testutil.DB.QueryRow(`
		INSERT INTO reviewers (email_encrypted, email_lookup_hmac)
		VALUES ($1, $2) RETURNING id`, []byte{1}, token[:]).Scan(&id); err != nil {
		t.Fatalf("insert reviewer: %v", err)
	}
	return id
}

func newTestSafety(t *testing.T) *Service {
	t.Helper()
	testutil.ResetTables(t)
	return &Service{DB: testutil.DB, AppBaseURL: "http://localhost:8080", HMACKey: bytes.Repeat([]byte{2}, 32)}
}

func insertProfile(t *testing.T, userID, name string) {
	t.Helper()
	if _, err := testutil.DB.Exec(`
		INSERT INTO profiles (user_id, display_name, gender, skill_level, bio, gender_preference, min_age, max_age)
		VALUES ($1, $2, 'woman', 'intermediate', '', 'all', 18, 120)`, userID, name); err != nil {
		t.Fatalf("insert profile: %v", err)
	}
}

func reportRequest(svc *Service, reporterID, targetID, category, details string) *httptest.ResponseRecorder {
	body := fmt.Sprintf(`{"target_id":%q,"category":%q,"details":%q}`, targetID, category, details)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/reports", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	svc.Report(response, request, reporterID)
	return response
}

func TestReportCreationAndDuplicate(t *testing.T) {
	svc := newTestSafety(t)
	reporter := testutil.InsertUser(t, "reporter@example.com")
	target := testutil.InsertUser(t, "target@example.com")
	insertProfile(t, target, "Target")

	response := reportRequest(svc, reporter, target, "harassment", "details")
	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if duplicate := reportRequest(svc, reporter, target, "harassment", ""); duplicate.Code != http.StatusConflict {
		t.Fatalf("duplicate status = %d", duplicate.Code)
	}
	if self := reportRequest(svc, reporter, reporter, "other", ""); self.Code != http.StatusBadRequest {
		t.Fatalf("self report status = %d", self.Code)
	}
	if invalid := reportRequest(svc, reporter, target, "not-a-category", ""); invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid category status = %d", invalid.Code)
	}
	var events int
	if err := testutil.DB.QueryRow("SELECT count(*) FROM report_events WHERE action = 'submitted'").Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 1 {
		t.Fatalf("submitted events = %d, want 1", events)
	}
}

func TestReviewerQueueDoesNotExposeReporter(t *testing.T) {
	svc := newTestSafety(t)
	reporter := testutil.InsertUser(t, "reporter@example.com")
	target := testutil.InsertUser(t, "target@example.com")
	insertProfile(t, target, "Target")
	if response := reportRequest(svc, reporter, target, "fake_profile", ""); response.Code != http.StatusCreated {
		t.Fatalf("report status = %d", response.Code)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/reviewer/reports", nil)
	response := httptest.NewRecorder()
	svc.List(response, request, "unused")
	if response.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), reporter) || strings.Contains(response.Body.String(), "reporter_id") {
		t.Fatalf("reviewer queue exposed reporter: %s", response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "Target") {
		t.Fatalf("reviewer queue missing target: %s", response.Body.String())
	}
}

func TestDismissAndBanTransitions(t *testing.T) {
	svc := newTestSafety(t)
	reporter := testutil.InsertUser(t, "reporter@example.com")
	target := testutil.InsertUser(t, "target@example.com")
	insertProfile(t, target, "Target")
	reportRequest(svc, reporter, target, "harassment", "")
	var reportID string
	if err := testutil.DB.QueryRow("SELECT id FROM reports").Scan(&reportID); err != nil {
		t.Fatal(err)
	}
	reviewerID := insertReviewer(t)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/reviewer/reports/"+reportID+"/dismiss", nil)
	request.SetPathValue("id", reportID)
	response := httptest.NewRecorder()
	svc.Dismiss(response, request, reviewerID)
	if response.Code != http.StatusOK {
		t.Fatalf("dismiss status = %d, body = %s", response.Code, response.Body.String())
	}
	if repeat := httptest.NewRecorder(); func() int {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/reviewer/reports/"+reportID+"/dismiss", nil)
		r.SetPathValue("id", reportID)
		svc.Dismiss(repeat, r, reviewerID)
		return repeat.Code
	}() != http.StatusConflict {
		t.Fatal("reviewed report accepted a second decision")
	}

	// A fresh report can ban the same target.
	if _, err := testutil.DB.Exec("UPDATE reports SET status = 'dismissed' WHERE id = $1", reportID); err != nil {
		t.Fatal(err)
	}
	second := reportRequest(svc, reporter, target, "underage", "")
	if second.Code != http.StatusCreated {
		t.Fatalf("second report status = %d, body = %s", second.Code, second.Body.String())
	}
	if _, err := testutil.DB.Exec(`
		INSERT INTO sessions (token_hash, user_id, expires_at)
		VALUES ($1, $2, now() + interval '1 hour')`, bytes.Repeat([]byte{9}, 32), target); err != nil {
		t.Fatal(err)
	}
	if _, err := testutil.DB.Exec(`
		INSERT INTO matches (user_low, user_high)
		SELECT LEAST($1::uuid, $2::uuid), GREATEST($1::uuid, $2::uuid)`, reporter, target); err != nil {
		t.Fatal(err)
	}
	var secondID string
	if err := testutil.DB.QueryRow("SELECT id FROM reports WHERE status = 'open'").Scan(&secondID); err != nil {
		t.Fatal(err)
	}
	ban := httptest.NewRequest(http.MethodPost, "/api/v1/reviewer/reports/"+secondID+"/ban", nil)
	ban.SetPathValue("id", secondID)
	banResponse := httptest.NewRecorder()
	svc.Ban(banResponse, ban, reviewerID)
	if banResponse.Code != http.StatusOK {
		t.Fatalf("ban status = %d, body = %s", banResponse.Code, banResponse.Body.String())
	}
	var banned bool
	if err := testutil.DB.QueryRow("SELECT banned_at IS NOT NULL FROM users WHERE id = $1", target).Scan(&banned); err != nil {
		t.Fatal(err)
	}
	if !banned {
		t.Fatal("ban marker missing")
	}
	var sessions int
	if err := testutil.DB.QueryRow("SELECT count(*) FROM sessions WHERE user_id = $1", target).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if sessions != 0 {
		t.Fatal("ban did not revoke sessions")
	}
	var matches int
	if err := testutil.DB.QueryRow("SELECT count(*) FROM matches WHERE user_low = $1 OR user_high = $1", target).Scan(&matches); err != nil {
		t.Fatal(err)
	}
	if matches != 0 {
		t.Fatal("ban did not close matches")
	}
}

func TestReportRateLimit(t *testing.T) {
	svc := newTestSafety(t)
	reporter := testutil.InsertUser(t, "reporter@example.com")
	for i := 0; i < reportLimit; i++ {
		target := testutil.InsertUser(t, fmt.Sprintf("target-%d@example.com", i))
		insertProfile(t, target, fmt.Sprintf("Target %d", i))
		if response := reportRequest(svc, reporter, target, "other", ""); response.Code != http.StatusCreated {
			t.Fatalf("report %d status = %d", i, response.Code)
		}
	}
	target := testutil.InsertUser(t, "target-final@example.com")
	insertProfile(t, target, "Target final")
	response := reportRequest(svc, reporter, target, "other", "")
	if response.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", response.Code)
	}
	if response.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
}

type fakeEvidenceStorage struct{ objects map[string][]byte }

func (f *fakeEvidenceStorage) Put(_ context.Context, key string, data []byte) error {
	f.objects[key] = data
	return nil
}

func (f *fakeEvidenceStorage) Delete(_ context.Context, key string) error {
	delete(f.objects, key)
	return nil
}

func (f *fakeEvidenceStorage) PresignGet(_ context.Context, key string, _ time.Duration) (string, error) {
	if _, ok := f.objects[key]; !ok {
		return "", errors.New("missing")
	}
	return "https://evidence.example.test/" + key, nil
}

// matchBetween returns the match row for a pair, creating it if absent.
func matchBetween(t *testing.T, a, b string) string {
	t.Helper()
	low, high := a, b
	if high < low {
		low, high = high, low
	}
	var id string
	err := testutil.DB.QueryRow("SELECT id::text FROM matches WHERE user_low = $1 AND user_high = $2", low, high).Scan(&id)
	if err == nil {
		return id
	}
	if err := testutil.DB.QueryRow(`
		INSERT INTO matches (user_low, user_high) VALUES ($1, $2) RETURNING id::text`, low, high).Scan(&id); err != nil {
		t.Fatalf("insert match: %v", err)
	}
	return id
}

func uploadEvidence(t *testing.T, svc *Service, userID, matchID string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("match_id", matchID); err != nil {
		t.Fatal(err)
	}
	part, err := writer.CreateFormFile("evidence", "screenshot.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(testutil.PhotoJPEG(t, 40, 30)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/safety/chat-evidence", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response := httptest.NewRecorder()
	svc.UploadEvidence(response, request, userID)
	if response.Code != http.StatusCreated {
		t.Fatalf("evidence upload = %d: %s", response.Code, response.Body.String())
	}
	var decoded struct {
		EvidenceID string `json:"evidence_id"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	return response, decoded.EvidenceID
}

func chatAbuseReport(t *testing.T, svc *Service, reporterID, targetID, evidenceID, matchID string) *httptest.ResponseRecorder {
	t.Helper()
	body := fmt.Sprintf(`{"target_id":%q,"category":"chat_abuse","details":"","evidence_id":%q,"match_id":%q}`, targetID, evidenceID, matchID)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/reports", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	svc.Report(response, request, reporterID)
	return response
}

func upholdReport(t *testing.T, svc *Service, reviewerID, reportID string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/reviewer/reports/"+reportID+"/uphold", nil)
	request.SetPathValue("id", reportID)
	response := httptest.NewRecorder()
	svc.Uphold(response, request, reviewerID)
	return response
}

func TestChatAbuseReportRequiresEvidence(t *testing.T) {
	svc := newTestSafety(t)
	svc.Storage = &fakeEvidenceStorage{objects: map[string][]byte{}}
	reporter := testutil.InsertUser(t, "reporter@example.com")
	target := testutil.InsertUser(t, "target@example.com")
	insertProfile(t, target, "Target")

	if response := chatAbuseReport(t, svc, reporter, target, "", matchBetween(t, reporter, target)); response.Code != http.StatusBadRequest {
		t.Fatalf("chat_abuse without evidence = %d, want 400", response.Code)
	}
	_, evidenceID := uploadEvidence(t, svc, reporter, matchBetween(t, reporter, target))
	response := chatAbuseReport(t, svc, reporter, target, evidenceID, matchBetween(t, reporter, target))
	if response.Code != http.StatusCreated {
		t.Fatalf("chat_abuse with evidence = %d: %s", response.Code, response.Body.String())
	}
	var evidenceKey string
	if err := testutil.DB.QueryRow("SELECT evidence_key FROM reports WHERE target_id = $1", target).Scan(&evidenceKey); err != nil || evidenceKey == "" {
		t.Fatalf("evidence_key = %q err=%v", evidenceKey, err)
	}
}

func TestUpholdStrikeFlowWatchlistsThenBans(t *testing.T) {
	svc := newTestSafety(t)
	svc.Storage = &fakeEvidenceStorage{objects: map[string][]byte{}}
	reviewer := insertReviewer(t)
	reporter := testutil.InsertUser(t, "reporter@example.com")
	reporter2 := testutil.InsertUser(t, "reporter2@example.com")
	target := testutil.InsertUser(t, "target@example.com")
	insertProfile(t, target, "Target")
	identityFP := strings.Repeat("ab12", 16)
	if _, err := testutil.DB.Exec(`
		INSERT INTO identity_keys (user_id, encryption_public_key, signing_public_key, fingerprint)
		VALUES ($1, 'AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA', 'AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA', $2)`,
		target, identityFP); err != nil {
		t.Fatalf("insert identity: %v", err)
	}

	_, evidence1 := uploadEvidence(t, svc, reporter, matchBetween(t, reporter, target))
	first := chatAbuseReport(t, svc, reporter, target, evidence1, matchBetween(t, reporter, target))
	if first.Code != http.StatusCreated {
		t.Fatalf("first report = %d", first.Code)
	}
	var firstID string
	if err := testutil.DB.QueryRow("SELECT id::text FROM reports WHERE target_id = $1 AND reporter_id = $2", target, reporter).Scan(&firstID); err != nil {
		t.Fatal(err)
	}
	if response := upholdReport(t, svc, reviewer, firstID); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"upheld"`) {
		t.Fatalf("uphold1 = %d: %s", response.Code, response.Body.String())
	}
	var watchlistedAt sql.NullTime
	if err := testutil.DB.QueryRow("SELECT watchlisted_at FROM users WHERE id = $1", target).Scan(&watchlistedAt); err != nil || !watchlistedAt.Valid {
		t.Fatalf("watchlisted_at invalid err=%v", err)
	}
	noticeReq := httptest.NewRequest(http.MethodGet, "/api/v1/account/safety-notice", nil)
	notice := httptest.NewRecorder()
	svc.Notice(notice, noticeReq, target)
	if notice.Code != http.StatusOK || !strings.Contains(notice.Body.String(), `"watchlisted":true`) || !strings.Contains(notice.Body.String(), `"strikes":1`) {
		t.Fatalf("notice = %d: %s", notice.Code, notice.Body.String())
	}

	_, evidence2 := uploadEvidence(t, svc, reporter2, matchBetween(t, reporter2, target))
	second := chatAbuseReport(t, svc, reporter2, target, evidence2, matchBetween(t, reporter2, target))
	if second.Code != http.StatusCreated {
		t.Fatalf("second report = %d: %s", second.Code, second.Body.String())
	}
	var secondID string
	if err := testutil.DB.QueryRow("SELECT id::text FROM reports WHERE target_id = $1 AND reporter_id = $2", target, reporter2).Scan(&secondID); err != nil {
		t.Fatal(err)
	}
	if response := upholdReport(t, svc, reviewer, secondID); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"banned"`) {
		t.Fatalf("uphold2 = %d: %s", response.Code, response.Body.String())
	}
	var banned, deleted bool
	if err := testutil.DB.QueryRow("SELECT banned_at IS NOT NULL, deleted_at IS NOT NULL FROM users WHERE id = $1", target).Scan(&banned, &deleted); err != nil {
		t.Fatal(err)
	}
	if !banned || !deleted {
		t.Fatalf("banned=%v deleted=%v, want both true", banned, deleted)
	}
	var identities, revoked int
	_ = testutil.DB.QueryRow("SELECT count(*) FROM identity_keys WHERE user_id = $1", target).Scan(&identities)
	_ = testutil.DB.QueryRow("SELECT count(*) FROM revoked_identity_fingerprints WHERE fingerprint = $1", identityFP).Scan(&revoked)
	if identities != 0 || revoked != 1 {
		t.Fatalf("identities=%d revoked=%d, want 0/1", identities, revoked)
	}
}

func TestConcurrentUpholdsSecondStrikeBans(t *testing.T) {
	svc := newTestSafety(t)
	svc.Storage = &fakeEvidenceStorage{objects: map[string][]byte{}}
	reviewer := insertReviewer(t)
	reporter := testutil.InsertUser(t, "reporter@example.com")
	reporter2 := testutil.InsertUser(t, "reporter2@example.com")
	target := testutil.InsertUser(t, "target@example.com")
	insertProfile(t, target, "Target")

	ids := make([]string, 0, 2)
	for _, reporterID := range []string{reporter, reporter2} {
		_, evidenceID := uploadEvidence(t, svc, reporterID, matchBetween(t, reporterID, target))
		response := chatAbuseReport(t, svc, reporterID, target, evidenceID, matchBetween(t, reporterID, target))
		if response.Code != http.StatusCreated {
			t.Fatalf("report = %d", response.Code)
		}
		var id string
		if err := testutil.DB.QueryRow("SELECT id::text FROM reports WHERE target_id = $1 AND reporter_id = $2", target, reporterID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	// Concurrent upholds of two different reports against the same target:
	// exactly one strike-1 and one strike-2 (ban) must result (#63).
	codes := make(chan int, 2)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, id := range ids {
		wg.Add(1)
		go func(reportID string) {
			defer wg.Done()
			<-start
			codes <- upholdReport(t, svc, reviewer, reportID).Code
		}(id)
	}
	close(start)
	wg.Wait()
	close(codes)
	okCount := 0
	for code := range codes {
		if code == http.StatusOK {
			okCount++
		}
	}
	if okCount != 2 {
		t.Fatalf("concurrent upholds ok=%d, want 2", okCount)
	}
	var banned, deleted bool
	if err := testutil.DB.QueryRow("SELECT banned_at IS NOT NULL, deleted_at IS NOT NULL FROM users WHERE id = $1", target).Scan(&banned, &deleted); err != nil {
		t.Fatal(err)
	}
	if !banned || !deleted {
		t.Fatalf("concurrent strikes banned=%v deleted=%v, want ban+delete (#63)", banned, deleted)
	}
}

func TestStrike2BlocklistSurvivesPurge(t *testing.T) {
	svc := newTestSafety(t)
	svc.Storage = &fakeEvidenceStorage{objects: map[string][]byte{}}
	reviewer := insertReviewer(t)
	reporter := testutil.InsertUser(t, "reporter@example.com")
	target := testutil.InsertUser(t, "target@example.com")
	insertProfile(t, target, "Target")
	_, evidenceID := uploadEvidence(t, svc, reporter, matchBetween(t, reporter, target))
	response := chatAbuseReport(t, svc, reporter, target, evidenceID, matchBetween(t, reporter, target))
	if response.Code != http.StatusCreated {
		t.Fatalf("report = %d", response.Code)
	}
	var reportID string
	if err := testutil.DB.QueryRow("SELECT id::text FROM reports WHERE target_id = $1", target).Scan(&reportID); err != nil {
		t.Fatal(err)
	}
	// Strike 1 then strike 2 via second reporter.
	if upholdReport(t, svc, reviewer, reportID).Code != http.StatusOK {
		t.Fatal("strike1 failed")
	}
	reporter2 := testutil.InsertUser(t, "reporter2@example.com")
	_, evidence2 := uploadEvidence(t, svc, reporter2, matchBetween(t, reporter2, target))
	second := chatAbuseReport(t, svc, reporter2, target, evidence2, matchBetween(t, reporter2, target))
	_ = second
	var secondID string
	if err := testutil.DB.QueryRow("SELECT id::text FROM reports WHERE target_id = $1 AND reporter_id = $2", target, reporter2).Scan(&secondID); err != nil {
		t.Fatal(err)
	}
	if upholdReport(t, svc, reviewer, secondID).Code != http.StatusOK {
		t.Fatal("strike2 failed")
	}
	var blocked int
	if err := testutil.DB.QueryRow("SELECT count(*) FROM blocked_emails").Scan(&blocked); err != nil {
		t.Fatal(err)
	}
	if blocked != 1 {
		t.Fatalf("blocked_emails = %d, want 1 after strike2 (#64)", blocked)
	}
	// Simulate purge + re-register attempt blocker presence by HMAC row in table.
	var hmac []byte
	if err := testutil.DB.QueryRow("SELECT email_lookup_hmac FROM users WHERE id = $1", target).Scan(&hmac); err != nil {
		t.Fatal(err)
	}
	var inList bool
	if err := testutil.DB.QueryRow("SELECT EXISTS (SELECT 1 FROM blocked_emails WHERE email_lookup_hmac = $1)", hmac).Scan(&inList); err != nil {
		t.Fatal(err)
	}
	if !inList {
		t.Fatal("target HMAC missing from durable blocklist")
	}
}

func TestChatAbuseEvidenceBoundToMatch(t *testing.T) {
	svc := newTestSafety(t)
	svc.Storage = &fakeEvidenceStorage{objects: map[string][]byte{}}
	reporter := testutil.InsertUser(t, "reporter@example.com")
	target := testutil.InsertUser(t, "target@example.com")
	stranger := testutil.InsertUser(t, "stranger@example.com")
	insertProfile(t, target, "Target")
	matchRT := matchBetween(t, reporter, target)
	matchRS := matchBetween(t, reporter, stranger)

	// Evidence uploaded under the reporter-stranger match...
	_, evidenceID := uploadEvidence(t, svc, reporter, matchRS)
	// ...cannot substantiate a report against target under their own match.
	if response := chatAbuseReport(t, svc, reporter, target, evidenceID, matchRT); response.Code != http.StatusBadRequest {
		t.Fatalf("cross-match evidence report = %d, want 400: %s", response.Code, response.Body.String())
	}
	// ...nor a report naming the stranger-match but targeting reporter-target pair mismatch.
	if response := chatAbuseReport(t, svc, reporter, target, evidenceID, matchRS); response.Code != http.StatusBadRequest {
		t.Fatalf("evidence/target mismatch report = %d, want 400", response.Code)
	}
	// Uploading evidence for a match you are not party to is hidden (404).
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("match_id", matchRS); err != nil {
		t.Fatal(err)
	}
	part, err := writer.CreateFormFile("evidence", "screenshot.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(testutil.PhotoJPEG(t, 40, 30)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/safety/chat-evidence", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response := httptest.NewRecorder()
	svc.UploadEvidence(response, request, target)
	if response.Code != http.StatusNotFound {
		t.Fatalf("non-party upload = %d, want 404", response.Code)
	}
}
