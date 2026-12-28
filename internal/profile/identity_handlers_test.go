package profile

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func decodeProfileResponse(t *testing.T, response *httptest.ResponseRecorder) profileResponse {
	t.Helper()
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var body profileResponse
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return body
}

func TestProfileSelectionsPersistWithAtomicReplacement(t *testing.T) {
	service, userID := newTestProfileService(t)
	input := validProfileInput()
	input.AvatarID = "portrait-04"
	input.Racquets = []racquetSelection{
		{RacquetID: "wilson-blade-98", Preferred: true},
		{RacquetID: "babolat-pure-aero"},
	}
	created := decodeProfileResponse(t, putProfileRequest(service, userID, input))
	if created.AvatarID != "portrait-04" || created.AvatarURL != "/avatars/portrait-04.svg" || created.AvatarLabel != "Grass court portrait" {
		t.Fatalf("avatar response = %#v", created)
	}
	if len(created.Racquets) != 2 || created.Racquets[0].ID != "wilson-blade-98" || !created.Racquets[0].Preferred || created.Racquets[1].IconURL != "/racquets/babolat-pure-aero.svg" {
		t.Fatalf("racquets response = %#v", created.Racquets)
	}
	got := decodeProfileResponse(t, getProfileRequest(service, userID))
	if !reflect.DeepEqual(got.Racquets, created.Racquets) || got.AvatarID != created.AvatarID {
		t.Fatalf("GET selections = %#v, want %#v", got, created)
	}
	updated := validProfileInput()
	updated.AvatarID = "portrait-02"
	updated.Racquets = []racquetSelection{{RacquetID: "yonex-ezone-98", Preferred: true}}
	got = decodeProfileResponse(t, putProfileRequest(service, userID, updated))
	if len(got.Racquets) != 1 || got.Racquets[0].Brand != "Yonex" || got.Racquets[0].Preferred != true {
		t.Fatalf("replacement racquets = %#v", got.Racquets)
	}
}

func TestInvalidCatalogueSelectionsPreserveEverythingAtomically(t *testing.T) {
	service, userID := newTestProfileService(t)
	input := validProfileInput()
	input.AvatarID = "portrait-03"
	input.Racquets = []racquetSelection{{RacquetID: "wilson-blade-98", Preferred: true}}
	decodeProfileResponse(t, putProfileRequest(service, userID, input))

	for name, mutate := range map[string]func(*profileInput){
		"unknown avatar":  func(p *profileInput) { p.AvatarID = "portrait-99" },
		"unknown racquet": func(p *profileInput) { p.Racquets = []racquetSelection{{RacquetID: "unknown"}} },
		"duplicate":       func(p *profileInput) { p.Racquets = []racquetSelection{{RacquetID: "other"}, {RacquetID: "other"}} },
		"multiple preferred": func(p *profileInput) {
			p.Racquets = []racquetSelection{{RacquetID: "other", Preferred: true}, {RacquetID: "wilson-blade-98", Preferred: true}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			invalid := validProfileInput()
			invalid.DisplayName = "Changed"
			invalid.AvatarID = "portrait-05"
			invalid.Availability = []availabilityInput{{Weekday: 5, Start: "07:00", End: "09:00"}}
			invalid.Racquets = []racquetSelection{{RacquetID: "other", Preferred: true}}
			mutate(&invalid)
			if response := putProfileRequest(service, userID, invalid); response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
			}
			got := decodeProfileResponse(t, getProfileRequest(service, userID))
			if got.DisplayName != "Alex" || got.AvatarID != "portrait-03" || len(got.Racquets) != 1 || got.Racquets[0].ID != "wilson-blade-98" || len(got.Availability) != 1 || got.Availability[0].Weekday != 2 {
				t.Fatalf("failed update partially changed profile: %#v", got)
			}
		})
	}
}

func TestAuthenticatedCataloguesReturnDeterministicSelections(t *testing.T) {
	service, userID := newTestProfileService(t)
	for _, test := range []struct {
		method string
		key    string
		count  int
		check  func(map[string]any) bool
	}{
		{method: "Get", key: "avatars", count: 8, check: func(body map[string]any) bool {
			list := body["avatars"].([]any)
			first := list[0].(map[string]any)
			return first["id"] == "portrait-01" && first["url"] == "/avatars/portrait-01.svg" && first["label"] != ""
		}},
		{method: "Get", key: "racquets", count: 7, check: func(body map[string]any) bool {
			list := body["racquets"].([]any)
			first := list[0].(map[string]any)
			return first["id"] == "wilson-blade-98" && first["brand"] == "Wilson" && first["model"] == "Blade 98" && first["icon_url"] == "/racquets/wilson-blade-98.svg"
		}},
	} {
		response := httptest.NewRecorder()
		if test.key == "avatars" {
			service.Avatars(response, httptest.NewRequest(http.MethodGet, "/api/v1/avatars", nil), userID)
		} else {
			service.Racquets(response, httptest.NewRequest(http.MethodGet, "/api/v1/racquets", nil), userID)
		}
		if response.Code != http.StatusOK {
			t.Fatalf("%s status = %d, body = %s", test.key, response.Code, response.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body[test.key].([]any)) != test.count || !test.check(body) {
			t.Fatalf("%s body = %s", test.key, response.Body.String())
		}
		if response.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s cache header = %q", test.key, response.Header().Get("Cache-Control"))
		}
	}
}
