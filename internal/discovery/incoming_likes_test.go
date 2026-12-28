package discovery

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"tennisconnect/internal/testutil"
)

type incomingResponse struct {
	Cards        []card  `json:"cards"`
	NextCursor   *string `json:"next_cursor"`
	PendingCount int     `json:"pending_count"`
}

func fetchIncoming(t *testing.T, service *Service, viewerID, query string) (*httptest.ResponseRecorder, incomingResponse) {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/likes/incoming"+query, nil)
	response := httptest.NewRecorder()
	service.IncomingLikes(response, request, viewerID)
	var page incomingResponse
	if response.Code == http.StatusOK {
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
			t.Fatalf("decode incoming likes: %v (body %s)", err, response.Body.String())
		}
	}
	return response, page
}

func TestIncomingLikesQueueCountsEligibleLikesAndPaginates(t *testing.T) {
	testutil.ResetTables(t)
	service := newDiscoveryService(t)
	viewerID := addViewer(t, defaultViewer("viewer"))
	for index := range 21 {
		candidate := defaultCandidate(fmt.Sprintf("incoming-%02d", index))
		if index == 20 {
			candidate.homeMetres = 100 * mileMetres
		}
		candidateID := addCandidate(t, candidate)
		insertReaction(t, candidateID, viewerID, "like")
	}
	response, first := fetchIncoming(t, service, viewerID, "?limit=20")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if len(first.Cards) != 20 || first.NextCursor == nil || first.PendingCount != 21 {
		t.Fatalf("first page cards=%d cursor=%v count=%d, want 20/yes/21", len(first.Cards), first.NextCursor, first.PendingCount)
	}
	if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("headers = %v", response.Header())
	}
	_, second := fetchIncoming(t, service, viewerID, "?limit=20&cursor="+*first.NextCursor)
	if len(second.Cards) != 1 || second.NextCursor != nil || second.PendingCount != 21 {
		t.Fatalf("second page cards=%d cursor=%v count=%d, want 1/nil/21", len(second.Cards), second.NextCursor, second.PendingCount)
	}
	_, otherViewer := fetchIncoming(t, service, addViewer(t, defaultViewer("other-viewer")), "")
	if otherViewer.PendingCount != 0 || len(otherViewer.Cards) != 0 {
		t.Fatalf("other viewer saw incoming likes: %+v", otherViewer)
	}
}

func TestIncomingLikesAppliesSharedExclusionsAndStaleDecisions(t *testing.T) {
	testutil.ResetTables(t)
	service := newDiscoveryService(t)
	viewerID := addViewer(t, defaultViewer("viewer"))

	included := addCandidate(t, defaultCandidate("included"))
	insertReaction(t, included, viewerID, "like")
	alreadyReacted := addCandidate(t, defaultCandidate("already-reacted"))
	insertReaction(t, alreadyReacted, viewerID, "like")
	insertReaction(t, viewerID, alreadyReacted, "pass")
	blocked := addCandidate(t, defaultCandidate("blocked"))
	insertReaction(t, blocked, viewerID, "like")
	mustExec(t, "INSERT INTO blocks (blocker_id, blocked_id) VALUES ($1, $2)", viewerID, blocked)
	matched := addCandidate(t, defaultCandidate("matched"))
	insertReaction(t, matched, viewerID, "like")
	insertMatch(t, viewerID, matched)
	reported := addCandidate(t, defaultCandidate("reported"))
	insertReaction(t, reported, viewerID, "like")
	mustExec(t, "INSERT INTO reports (reporter_id, target_id, category) VALUES ($1, $2, 'harassment')", viewerID, reported)
	deleted := addCandidate(t, defaultCandidate("deleted-actor"))
	insertReaction(t, deleted, viewerID, "like")
	mustExec(t, "UPDATE users SET deleted_at = now() WHERE id = $1", deleted)
	banned := addCandidate(t, defaultCandidate("banned-actor"))
	insertReaction(t, banned, viewerID, "like")
	mustExec(t, "UPDATE users SET banned_at = now(), ban_category = 'harassment' WHERE id = $1", banned)
	outgoingOnly := addCandidate(t, defaultCandidate("outgoing-only"))
	insertReaction(t, viewerID, outgoingOnly, "like")

	response, page := fetchIncoming(t, service, viewerID, "?limit=50")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if len(page.Cards) != 1 || page.Cards[0].Player.PlayerID != included || page.PendingCount != 1 {
		t.Fatalf("incoming deck = %+v, want only included with count 1", page)
	}
	mustExec(t, "INSERT INTO reactions (actor_id, target_id, action) VALUES ($1, $2, 'pass')", viewerID, included)
	_, after := fetchIncoming(t, service, viewerID, "")
	if after.PendingCount != 0 || len(after.Cards) != 0 {
		t.Fatalf("resolved like remained pending: %+v", after)
	}
}

func TestIncomingLikesRejectsMalformedPagination(t *testing.T) {
	testutil.ResetTables(t)
	service := newDiscoveryService(t)
	viewerID := addViewer(t, defaultViewer("viewer"))
	for _, query := range []string{"?limit=10", "?limit=51", "?cursor=not-base64!"} {
		response, _ := fetchIncoming(t, service, viewerID, query)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("query %q status = %d, want 400", query, response.Code)
		}
	}
}
