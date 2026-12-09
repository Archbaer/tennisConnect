package httpapi

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
)

// DecodeJSON accepts only a single strict JSON object with the exact media type.
func DecodeJSON(w http.ResponseWriter, r *http.Request, destination any) bool {
	return DecodeJSONLimit(w, r, destination, 4096)
}

// DecodeJSONLimit is DecodeJSON with an explicit body cap for the rare
// endpoint whose valid payload exceeds the shared 4096-byte default
// (a 2000-rune appeal is up to ~6 bytes per rune as JSON escapes).
func DecodeJSONLimit(w http.ResponseWriter, r *http.Request, destination any, maxBytes int64) bool {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return false
	}
	return decoder.Decode(&struct{}{}) == io.EOF
}

func WriteJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func WriteError(w http.ResponseWriter, status int, message string) {
	WriteJSON(w, status, map[string]string{"error": message})
}

func OriginAllowed(r *http.Request, expected string) bool {
	origin := r.Header.Get("Origin")
	return origin == "" || strings.EqualFold(origin, expected)
}

// OriginAllowedForm accepts a missing Origin for non-browser clients, or the
// exact app origin. It deliberately rejects the opaque "null" origin: a
// sandboxed page can drive a cross-site form POST, and a magic-link token in
// that POST would sign the victim into the attacker's account.
func OriginAllowedForm(r *http.Request, expected string) bool {
	origin := r.Header.Get("Origin")
	return origin == "" || strings.EqualFold(origin, expected)
}

func PreventCaching(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
}
