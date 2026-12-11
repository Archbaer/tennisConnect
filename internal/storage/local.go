package storage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"

	"tennisconnect/internal/config"
	"tennisconnect/internal/httpapi"
	"tennisconnect/internal/photos"
	"tennisconnect/internal/saferead"
)

// Local stores photo objects on the local filesystem (single-host deploy).
// URLs are HMAC-signed and short-lived, preserving the old S3-presign
// semantics: object keys and filesystem paths never reach the client.
type Local struct {
	root    string
	signKey []byte
}

var errInvalidKey = errors.New("invalid storage key")

func encodeB64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func decodeB64(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }

// New returns a local store rooted at cfg.PhotoDir (default "data/photos").
func New(_ context.Context, cfg config.Config) (*Local, error) {
	root := cfg.PhotoDir
	if root == "" {
		root = filepath.Join("data", "photos")
	}
	root = filepath.Clean(root)
	if err := os.MkdirAll(root, 0o750); err != nil {
		return nil, errors.New("could not create photo storage directory")
	}
	sum := sha256.Sum256(append([]byte("photo-url-v1\x00"), cfg.EmailHMACKey...))
	return &Local{root: root, signKey: sum[:]}, nil
}

func (s *Local) resolve(key string) (string, error) {
	if key == "" || strings.Contains(key, "\\") || strings.HasPrefix(key, "/") {
		return "", errInvalidKey
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", errInvalidKey
		}
		for _, r := range seg {
			ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_'
			if !ok {
				return "", errInvalidKey
			}
		}
	}
	joined := filepath.Join(s.root, filepath.FromSlash(key))
	rel, err := filepath.Rel(s.root, joined)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errInvalidKey
	}
	return joined, nil
}

func (s *Local) Put(_ context.Context, key string, data []byte) error {
	path, err := s.resolve(key)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o640); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func (s *Local) Get(_ context.Context, key string) ([]byte, error) {
	path, err := s.resolve(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, photos.ErrObjectMissing
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := saferead.ReadBounded(f, photos.MaxPhotoBytes)
	if errors.Is(err, saferead.ErrTooLarge) {
		return nil, photos.ErrObjectTooLarge
	}
	return data, err
}

func (s *Local) Delete(_ context.Context, key string) error {
	path, err := s.resolve(key)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s *Local) sign(key string, expires int64) []byte {
	mac := hmac.New(sha256.New, s.signKey)
	mac.Write([]byte(key + "\n" + strconv.FormatInt(expires, 10)))
	return mac.Sum(nil)
}

func (s *Local) PresignGet(_ context.Context, key string, expires time.Duration) (string, error) {
	if _, err := s.resolve(key); err != nil {
		return "", err
	}
	exp := time.Now().Add(expires).Unix()
	sig := s.sign(key, exp)
	q := url.Values{
		"k": {key},
		"e": {strconv.FormatInt(exp, 10)},
		"s": {encodeB64(sig)},
	}
	return "/api/v1/photo-file?" + q.Encode(), nil
}

// ServeSigned serves one object when the HMAC signature is valid and the
// link has not expired. Registered at GET /api/v1/photo-file.
func (s *Local) ServeSigned(w http.ResponseWriter, r *http.Request) {
	httpapi.PreventCaching(w)
	q := r.URL.Query()
	key := q.Get("k")
	exp, err := strconv.ParseInt(q.Get("e"), 10, 64)
	if err != nil || time.Now().Unix() > exp {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	sig, err := decodeB64(q.Get("s"))
	if err != nil || !hmac.Equal(sig, s.sign(key, exp)) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden")
		return
	}
	data, err := s.Get(r.Context(), key)
	if errors.Is(err, photos.ErrObjectMissing) {
		// Lazy thumbnail generation for photos stored before thumbs existed.
		if gen, genErr := s.generateThumb(r.Context(), key); genErr == nil {
			data = gen
			err = nil
		} else {
			httpapi.WriteError(w, http.StatusNotFound, "photo not found")
			return
		}
	}
	if err != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, "temporarily unavailable")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data) //nolint:gosec // G705 false positive: bytes are a stored JPEG served as image/jpeg + nosniff
}

// generateThumb derives photos/{id}/thumb.jpg from its sanitized sibling
// on first request (pre-thumbnail photos) and stores it for reuse.
func (s *Local) generateThumb(ctx context.Context, key string) ([]byte, error) {
	const suffix = "/thumb.jpg"
	if !strings.HasSuffix(key, suffix) {
		return nil, photos.ErrObjectMissing
	}
	orig, err := s.Get(ctx, strings.TrimSuffix(key, suffix)+"/sanitized.jpg")
	if err != nil {
		return nil, err
	}
	src, _, err := image.Decode(bytes.NewReader(orig))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	if b.Dx() <= 320 {
		if err := s.Put(ctx, key, orig); err != nil {
			return nil, err
		}
		return orig, nil
	}
	th := b.Dy() * 320 / b.Dx()
	if th < 1 {
		th = 1
	}
	small := image.NewRGBA(image.Rect(0, 0, 320, th))
	draw.ApproxBiLinear.Scale(small, small.Bounds(), src, b, draw.Src, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, small, &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	if err := s.Put(ctx, key, buf.Bytes()); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
