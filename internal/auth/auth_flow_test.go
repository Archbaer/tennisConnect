package auth

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"tennisconnect/internal/testutil"
)

func requestMagicToken(t *testing.T, auth *Service, emails *[]capturedEmail, email string) string {
	t.Helper()
	body := fmt.Sprintf(`{"email":%q}`, email)
	if response := linkRequest(auth, body); response.Code != http.StatusOK {
		t.Fatalf("request link status = %d, body = %s", response.Code, response.Body.String())
	}
	return tokenFromLink(t, (*emails)[len(*emails)-1].link)
}

func insertTestUser(t *testing.T, auth *Service, email string) string {
	t.Helper()
	encrypted, err := encryptEmail(email, auth.EmailEncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	err = testutil.DB.QueryRow(`
		INSERT INTO users (email_encrypted, email_lookup_hmac, birth_date, email_verified_at)
		VALUES ($1, $2, $3, now()) RETURNING id`, encrypted, auth.lookupHMAC(email), time.Date(1990, time.January, 1, 0, 0, 0, 0, time.UTC)).Scan(&id)
	if err != nil {
		t.Fatalf("insert test user: %v", err)
	}
	return id
}

func authFormRequest(handler http.HandlerFunc, path string, values url.Values) *httptest.ResponseRecorder {
	return authFormRequestCookies(handler, path, values)
}

func authFormRequestCookies(handler http.HandlerFunc, path string, values url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.RemoteAddr = "192.0.2.10:1234"
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	handler(response, request)
	return response
}

// linkBindingCookie simulates the same-browser flow: RequestLink sets
// this cookie in the browser that requested the token, and the verify
// helpers present it. Tests for the unbound case call authFormRequest
// directly without it.
func linkBindingCookie(token string) *http.Cookie {
	return &http.Cookie{Name: linkCookieName, Value: linkBindingValue(token)}
}

func linkBindingCookieSecure(token string, secure bool) *http.Cookie {
	return &http.Cookie{Name: linkCookieNameFor(secure), Value: linkBindingValue(token)}
}

func verifyTokenRequest(auth *Service, token string) *httptest.ResponseRecorder {
	return authFormRequestCookies(auth.VerifyLink, "/api/v1/auth/verify", url.Values{"token": {token}}, linkBindingCookieSecure(token, auth.CookieSecure))
}

func registerRequest(auth *Service, token, birthDate string) *httptest.ResponseRecorder {
	return authFormRequestCookies(auth.Register, "/api/v1/auth/register", url.Values{"token": {token}, "birth_date": {birthDate}}, linkBindingCookieSecure(token, auth.CookieSecure))
}

func countAuthRows(t *testing.T, table string) int {
	t.Helper()
	if table != "users" && table != "sessions" && table != "login_tokens" {
		t.Fatalf("invalid test table %q", table)
	}
	var count int
	if err := testutil.DB.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func responseCookie(t *testing.T, response *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func responseSessionCookie(t *testing.T, response *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == sessionCookieName || cookie.Name == "__Host-"+sessionCookieName {
			return cookie
		}
	}
	t.Fatal("response has no session cookie")
	return nil
}

func TestConfirmLinkDoesNotConsumeToken(t *testing.T) {
	auth, emails := newTestAuth(t)
	token := requestMagicToken(t, auth, emails, "player@example.com")
	request := httptest.NewRequest(http.MethodGet, "/auth/verify?token="+url.QueryEscape(token), nil)
	response := httptest.NewRecorder()
	auth.ConfirmLink(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if !strings.Contains(response.Body.String(), `name="token" value="`+token+`"`) {
		t.Fatal("confirmation form does not contain token")
	}
	if response.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("confirmation page lacks no-referrer protection")
	}
	if !strings.Contains(response.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatal("confirmation page lacks restrictive CSP")
	}
	if !strings.Contains(response.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatal("confirmation page can be framed (clickjacking)")
	}
	if response.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal("confirmation page lacks X-Frame-Options")
	}
	if got := countAuthRows(t, "login_tokens"); got != 1 {
		t.Fatalf("GET consumed login token; rows = %d", got)
	}
}

func TestVerifyExistingUserCreatesSessionAndRejectsReplay(t *testing.T) {
	auth, emails := newTestAuth(t)
	userID := insertTestUser(t, auth, "player@example.com")
	token := requestMagicToken(t, auth, emails, "player@example.com")
	response := verifyTokenRequest(auth, token)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	cookie := responseSessionCookie(t, response)
	if !cookie.HttpOnly || cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" {
		t.Fatalf("unsafe cookie attributes: %#v", cookie)
	}
	if cookie.MaxAge != 14*24*60*60 {
		t.Fatalf("cookie MaxAge = %d, want 14 days", cookie.MaxAge)
	}
	hash := sha256.Sum256([]byte(cookie.Value))
	var storedUser string
	if err := testutil.DB.QueryRow("SELECT user_id FROM sessions WHERE token_hash = $1", hash[:]).Scan(&storedUser); err != nil {
		t.Fatalf("find session: %v", err)
	}
	if storedUser != userID {
		t.Fatal("session belongs to wrong user")
	}
	if got := countAuthRows(t, "login_tokens"); got != 0 {
		t.Fatal("used login token remains stored")
	}

	replay := verifyTokenRequest(auth, token)
	if replay.Code != http.StatusUnauthorized {
		t.Fatalf("replay status = %d, want 401", replay.Code)
	}
	if got := countAuthRows(t, "sessions"); got != 1 {
		t.Fatalf("replay changed session count to %d", got)
	}
}

func TestVerifyNewEmailRequestsBirthDate(t *testing.T) {
	auth, emails := newTestAuth(t)
	token := requestMagicToken(t, auth, emails, "new@example.com")
	response := verifyTokenRequest(auth, token)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if !strings.Contains(response.Body.String(), `name="birth_date"`) {
		t.Fatal("response does not request date of birth")
	}
	if got := countAuthRows(t, "login_tokens"); got != 1 {
		t.Fatal("registration token was consumed before DOB validation")
	}
	if got := countAuthRows(t, "users"); got != 0 {
		t.Fatal("user created before DOB validation")
	}
}

func TestRegisterRejectsUnderageWithoutConsumingToken(t *testing.T) {
	auth, emails := newTestAuth(t)
	token := requestMagicToken(t, auth, emails, "new@example.com")
	underage := time.Now().AddDate(-17, 0, 0).Format("2006-01-02")
	response := registerRequest(auth, token, underage)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.Code)
	}
	if got := countAuthRows(t, "login_tokens"); got != 1 {
		t.Fatal("underage attempt consumed token")
	}
	if got := countAuthRows(t, "users"); got != 0 {
		t.Fatal("underage user created")
	}
}

func TestRegisterAdultCreatesUserAndSession(t *testing.T) {
	auth, emails := newTestAuth(t)
	token := requestMagicToken(t, auth, emails, "new@example.com")
	adult := time.Now().AddDate(-18, 0, 0).Format("2006-01-02")
	response := registerRequest(auth, token, adult)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	responseSessionCookie(t, response)
	if got := countAuthRows(t, "users"); got != 1 {
		t.Fatalf("users = %d, want 1", got)
	}
	if got := countAuthRows(t, "sessions"); got != 1 {
		t.Fatalf("sessions = %d, want 1", got)
	}
	if got := countAuthRows(t, "login_tokens"); got != 0 {
		t.Fatal("registration token remains stored")
	}
	if replay := registerRequest(auth, token, adult); replay.Code != http.StatusUnauthorized {
		t.Fatalf("registration replay status = %d, want 401", replay.Code)
	}
}

func TestVerifyRejectsExpiredToken(t *testing.T) {
	auth, emails := newTestAuth(t)
	insertTestUser(t, auth, "player@example.com")
	token := requestMagicToken(t, auth, emails, "player@example.com")
	if _, err := testutil.DB.Exec("UPDATE login_tokens SET expires_at = now() - interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	response := verifyTokenRequest(auth, token)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", response.Code)
	}
	if got := countAuthRows(t, "sessions"); got != 0 {
		t.Fatal("expired token created session")
	}
}

func TestVerifyIssuesRecoverySessionForDeletedUser(t *testing.T) {
	auth, emails := newTestAuth(t)
	userID := insertTestUser(t, auth, "player@example.com")
	if _, err := testutil.DB.Exec("UPDATE users SET deleted_at = now() - interval '1 day' WHERE id = $1", userID); err != nil {
		t.Fatal(err)
	}
	token := requestMagicToken(t, auth, emails, "player@example.com")
	response := verifyTokenRequest(auth, token)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), `"recovery":true`) {
		t.Fatalf("missing recovery marker: %s", response.Body.String())
	}
	if cookie := responseCookie(t, response, recoveryCookieNameFor(auth.CookieSecure)); cookie == nil {
		t.Fatal("response has no recovery cookie")
	}
	if cookie := responseCookie(t, response, "tennisconnect_session"); cookie != nil {
		t.Fatal("deleted account received a normal session")
	}
	var deletedAt sql.NullTime
	if err := testutil.DB.QueryRow("SELECT deleted_at FROM users WHERE id = $1", userID).Scan(&deletedAt); err != nil {
		t.Fatal(err)
	}
	if !deletedAt.Valid {
		t.Fatal("signing in restored the account without consent")
	}
	if got := countAuthRows(t, "sessions"); got != 0 {
		t.Fatalf("sessions = %d, want 0", got)
	}
}

func TestVerifyRejectsDeletedUserAfterRecoveryWindow(t *testing.T) {
	auth, emails := newTestAuth(t)
	userID := insertTestUser(t, auth, "player@example.com")
	if _, err := testutil.DB.Exec("UPDATE users SET deleted_at = now() - interval '31 days' WHERE id = $1", userID); err != nil {
		t.Fatal(err)
	}
	token := requestMagicToken(t, auth, emails, "player@example.com")
	response := verifyTokenRequest(auth, token)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", response.Code)
	}
	if got := countAuthRows(t, "sessions"); got != 0 {
		t.Fatal("expired deletion created session")
	}
}

func TestConcurrentVerificationCreatesOneSession(t *testing.T) {
	auth, emails := newTestAuth(t)
	insertTestUser(t, auth, "player@example.com")
	token := requestMagicToken(t, auth, emails, "player@example.com")
	responses := make([]*httptest.ResponseRecorder, 2)
	var wait sync.WaitGroup
	for i := range responses {
		wait.Add(1)
		go func() {
			defer wait.Done()
			responses[i] = verifyTokenRequest(auth, token)
		}()
	}
	wait.Wait()
	var success, rejected int
	for _, response := range responses {
		switch response.Code {
		case http.StatusOK:
			success++
		case http.StatusUnauthorized:
			rejected++
		}
	}
	if success != 1 || rejected != 1 {
		t.Fatalf("success = %d, rejected = %d, want one each", success, rejected)
	}
	if got := countAuthRows(t, "sessions"); got != 1 {
		t.Fatalf("sessions = %d, want 1", got)
	}
}

func TestSignOutDeletesSessionAndClearsCookie(t *testing.T) {
	auth, emails := newTestAuth(t)
	insertTestUser(t, auth, "player@example.com")
	token := requestMagicToken(t, auth, emails, "player@example.com")
	cookie := responseSessionCookie(t, verifyTokenRequest(auth, token))
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/sign-out", nil)
	request.AddCookie(cookie)
	response := httptest.NewRecorder()
	auth.SignOut(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if got := countAuthRows(t, "sessions"); got != 0 {
		t.Fatal("sign-out did not delete server session")
	}
	cleared := responseSessionCookie(t, response)
	if cleared.MaxAge >= 0 || cleared.Value != "" {
		t.Fatalf("session cookie not cleared: %#v", cleared)
	}
}

func TestRegisterRejectsMalformedBirthDate(t *testing.T) {
	auth, emails := newTestAuth(t)
	token := requestMagicToken(t, auth, emails, "new@example.com")
	response := registerRequest(auth, token, "27/10/2000")
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.Code)
	}
	if got := countAuthRows(t, "users"); got != 0 {
		t.Fatal("malformed DOB created user")
	}
}

func TestVerifyLinkRedirectsBrowserForm(t *testing.T) {
	auth, emails := newTestAuth(t)
	insertTestUser(t, auth, "player@example.com")
	token := requestMagicToken(t, auth, emails, "player@example.com")
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/verify", strings.NewReader(url.Values{"token": {token}}.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "text/html,application/xhtml+xml")
	request.AddCookie(linkBindingCookie(token))
	request.RemoteAddr = "192.0.2.10:1234"
	response := httptest.NewRecorder()
	auth.VerifyLink(response, request)
	if response.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", response.Code)
	}
	if location := response.Header().Get("Location"); location != auth.AppBaseURL+"/discover" {
		t.Fatalf("location = %q", location)
	}
	if cookie := responseSessionCookie(t, response); cookie.Value == "" {
		t.Fatal("redirect did not set a session cookie")
	}
}

func TestRegistrationUsesEmailHMACConstraint(t *testing.T) {
	auth, emails := newTestAuth(t)
	insertTestUser(t, auth, "player@example.com")
	token := requestMagicToken(t, auth, emails, "player@example.com")
	response := registerRequest(auth, token, time.Now().AddDate(-20, 0, 0).Format("2006-01-02"))
	if response.Code != http.StatusOK {
		t.Fatalf("existing account registration status = %d", response.Code)
	}
	if got := countAuthRows(t, "users"); got != 1 {
		t.Fatalf("duplicate user created; users = %d", got)
	}
}

func TestVerifyRejectsUnknownToken(t *testing.T) {
	auth, _ := newTestAuth(t)
	response := verifyTokenRequest(auth, strings.Repeat("a", 43))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", response.Code)
	}
}

func TestVerifyLinkRejectsUnboundBrowser(t *testing.T) {
	auth, emails := newTestAuth(t)
	insertTestUser(t, auth, "player@example.com")
	token := requestMagicToken(t, auth, emails, "player@example.com")

	unbound := authFormRequest(auth.VerifyLink, "/api/v1/auth/verify", url.Values{"token": {token}})
	if unbound.Code != http.StatusUnauthorized {
		t.Fatalf("unbound verify status = %d, want 401", unbound.Code)
	}
	if got := countAuthRows(t, "login_tokens"); got != 1 {
		t.Fatalf("unbound verify consumed the token; rows = %d", got)
	}

	if bound := verifyTokenRequest(auth, token); bound.Code != http.StatusOK {
		t.Fatalf("bound verify after rejection status = %d, want 200", bound.Code)
	}

	// Registration is bound the same way.
	newToken := requestMagicToken(t, auth, emails, "new@example.com")
	unboundRegister := authFormRequest(auth.Register, "/api/v1/auth/register",
		url.Values{"token": {newToken}, "birth_date": {"1990-01-01"}})
	if unboundRegister.Code != http.StatusUnauthorized {
		t.Fatalf("unbound register status = %d, want 401", unboundRegister.Code)
	}
}
