package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDecodeJSONLimitAdmitsMultiByteAppeal(t *testing.T) {
	// 2000 runes of a 3-byte character: valid appeal text, ~6 KB encoded.
	body := strings.Repeat("世", 2000)
	payload, err := json.Marshal(map[string]string{"body": body})
	if err != nil {
		t.Fatal(err)
	}
	if len(payload) <= 4096 {
		t.Fatalf("test payload = %d bytes, want over the shared cap", len(payload))
	}

	shared := func() (*httptest.ResponseRecorder, *http.Request) {
		return httptest.NewRecorder(), httptest.NewRequest("POST", "/api/v1/account/appeal",
			strings.NewReader(string(payload)))
	}
	recorder, request := shared()
	request.Header.Set("Content-Type", "application/json")
	var input struct {
		Body string `json:"body"`
	}
	if DecodeJSON(recorder, request, &input) {
		t.Fatal("shared 4096-byte cap accepted a ~6 KB body")
	}

	recorder, request = shared()
	request.Header.Set("Content-Type", "application/json")
	if !DecodeJSONLimit(recorder, request, &input, 16*1024) {
		t.Fatal("16 KB limit rejected a valid 2000-rune appeal")
	}
	if got := utf8.RuneCountInString(input.Body); got != 2000 {
		t.Fatalf("decoded runes = %d, want 2000", got)
	}
}
