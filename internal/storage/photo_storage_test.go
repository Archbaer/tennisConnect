package storage

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tennisconnect/internal/config"
)

func newTestLocal(t *testing.T) *Local {
	t.Helper()
	store, err := New(context.Background(), config.Config{
		PhotoDir:     t.TempDir(),
		EmailHMACKey: make([]byte, 32),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return store
}

func TestLocalRoundTripAndSignedURL(t *testing.T) {
	store := newTestLocal(t)
	ctx := context.Background()
	key := "photos/abc/sanitized.jpg"
	if err := store.Put(ctx, key, []byte("jpeg-bytes")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	data, err := store.Get(ctx, key)
	if err != nil || string(data) != "jpeg-bytes" {
		t.Fatalf("Get = %q, %v", data, err)
	}
	link, err := store.PresignGet(ctx, key, 5*time.Minute)
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if strings.Contains(link, t.TempDir()) {
		t.Fatalf("signed URL leaks filesystem path: %q", link)
	}
	rec := httptest.NewRecorder()
	store.ServeSigned(rec, httptest.NewRequest(http.MethodGet, link, nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "jpeg-bytes" {
		t.Fatalf("serve signed = %d %q", rec.Code, rec.Body.String())
	}
	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
}

func TestLocalRejectsTraversalTamperAndExpiry(t *testing.T) {
	store := newTestLocal(t)
	ctx := context.Background()
	for _, bad := range []string{"../escape", "photos/../../x", "/abs", `photos\win`, "photos//double"} {
		if err := store.Put(ctx, bad, []byte("x")); err == nil {
			t.Errorf("Put(%q) accepted", bad)
		}
	}
	if err := store.Put(ctx, "photos/ok.jpg", []byte("x")); err != nil {
		t.Fatal(err)
	}
	// Tampered signature.
	link, _ := store.PresignGet(ctx, "photos/ok.jpg", time.Minute)
	tampered := strings.Replace(link, "s=", "s=A", 1)
	rec := httptest.NewRecorder()
	store.ServeSigned(rec, httptest.NewRequest(http.MethodGet, tampered, nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("tampered signature = %d, want 403", rec.Code)
	}
	// Expired link.
	expired, _ := store.PresignGet(ctx, "photos/ok.jpg", -time.Hour)
	rec = httptest.NewRecorder()
	store.ServeSigned(rec, httptest.NewRequest(http.MethodGet, expired, nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expired link = %d, want 403", rec.Code)
	}
	// Key swapped under a valid signature for another key.
	other, _ := store.PresignGet(ctx, "photos/other.jpg", time.Minute)
	swapped := strings.Replace(other, "photos%2Fother.jpg", "photos%2Fok.jpg", 1)
	rec = httptest.NewRecorder()
	store.ServeSigned(rec, httptest.NewRequest(http.MethodGet, swapped, nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("swapped key = %d, want 403", rec.Code)
	}
}

func TestLocalDoesNotGenerateLegacyThumbnails(t *testing.T) {
	store := newTestLocal(t)
	ctx := context.Background()
	img := image.NewRGBA(image.Rect(0, 0, 800, 400))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "photos/legacy/sanitized.jpg", buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	link, _ := store.PresignGet(ctx, "photos/legacy/thumb.jpg", time.Minute)
	rec := httptest.NewRecorder()
	store.ServeSigned(rec, httptest.NewRequest(http.MethodGet, link, nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("legacy thumbnail request = %d, want 404", rec.Code)
	}
	if _, err := store.Get(ctx, "photos/legacy/thumb.jpg"); !errors.Is(err, ErrObjectMissing) {
		t.Fatalf("legacy thumbnail was generated: %v", err)
	}
}
