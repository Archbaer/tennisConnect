package matches

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"tennisconnect/internal/testutil"
)

func TestReactionOutcomesAreServerAuthoritative(t *testing.T) {
	setup := func(t *testing.T) (*Service, string, string) {
		t.Helper()
		testutil.ResetTables(t)
		service := newService(t)
		alex, priya := insertUser(t, "alex"), insertUser(t, "priya")
		insertProfile(t, alex, "Alex", "")
		insertProfile(t, priya, "Priya", "")
		return service, alex, priya
	}

	t.Run("ordinary like", func(t *testing.T) {
		service, alex, priya := setup(t)
		response, body := reactFrom(t, service, alex, priya, "like", "discover")
		if response.Code != http.StatusOK || body.Outcome != "liked" || body.MatchID != nil {
			t.Fatalf("ordinary like = %d %+v", response.Code, body)
		}
	})
	t.Run("match wins over source", func(t *testing.T) {
		service, alex, priya := setup(t)
		reactFrom(t, service, priya, alex, "like", "discover")
		response, body := reactFrom(t, service, alex, priya, "like", "likes")
		if response.Code != http.StatusOK || body.Outcome != "matched" || body.MatchID == nil {
			t.Fatalf("reciprocal like = %d %+v", response.Code, body)
		}
	})
	t.Run("ordinary pass", func(t *testing.T) {
		service, alex, priya := setup(t)
		response, body := reactFrom(t, service, alex, priya, "pass", "discover")
		if response.Code != http.StatusOK || body.Outcome != "passed" || body.MatchID != nil {
			t.Fatalf("ordinary pass = %d %+v", response.Code, body)
		}
	})
	t.Run("hidden incoming like pass", func(t *testing.T) {
		service, alex, priya := setup(t)
		reactFrom(t, service, priya, alex, "like", "discover")
		response, body := reactFrom(t, service, alex, priya, "pass", "discover")
		if response.Code != http.StatusOK || body.Outcome != "missed_like" {
			t.Fatalf("missed like = %d %+v", response.Code, body)
		}
	})
	t.Run("known incoming like pass", func(t *testing.T) {
		service, alex, priya := setup(t)
		reactFrom(t, service, priya, alex, "like", "discover")
		response, body := reactFrom(t, service, alex, priya, "pass", "likes")
		if response.Code != http.StatusOK || body.Outcome != "passed" {
			t.Fatalf("known pass = %d %+v", response.Code, body)
		}
	})
	t.Run("stale likes action", func(t *testing.T) {
		service, alex, priya := setup(t)
		response, body := reactFrom(t, service, alex, priya, "pass", "likes")
		if response.Code != http.StatusConflict || body.Outcome != "" {
			t.Fatalf("stale likes pass = %d %+v body=%s", response.Code, body, response.Body.String())
		}
		var count int
		if err := testutil.DB.QueryRow("SELECT count(*) FROM reactions").Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("stale action persisted %d reactions", count)
		}
	})
}

func TestReactionSourceValidation(t *testing.T) {
	testutil.ResetTables(t)
	service := newService(t)
	alex, priya := insertUser(t, "alex"), insertUser(t, "priya")
	insertProfile(t, alex, "Alex", "")
	insertProfile(t, priya, "Priya", "")
	for _, body := range []string{
		fmt.Sprintf(`{"target_id":%q,"action":"like"}`, priya),
		fmt.Sprintf(`{"target_id":%q,"action":"like","source":"unknown"}`, priya),
	} {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/reactions", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		service.CreateReaction(response, request, alex)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("body %s status = %d, want 400", body, response.Code)
		}
	}
}
