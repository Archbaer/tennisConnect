package photos

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"image/jpeg"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"tennisconnect/internal/moderation"
	"tennisconnect/internal/testutil"
)

type fakePhotoStorage struct {
	mu                 sync.Mutex
	objects            map[string][]byte
	deletedKeys        []string
	getCalls           int
	getHook            func(call int)
	getError           error
	putError           error
	deleteError        error
	presignGetError    error
	blockGet           bool
	presignedGetKeys   []string
	presignGetExpiries []time.Duration
}

func (f *fakePhotoStorage) PresignGet(_ context.Context, key string, expires time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.presignGetError != nil {
		return "", f.presignGetError
	}
	f.presignedGetKeys = append(f.presignedGetKeys, key)
	f.presignGetExpiries = append(f.presignGetExpiries, expires)
	return "https://storage.example.test/" + key + "?X-Amz-Signature=get-secret", nil
}

func (f *fakePhotoStorage) Get(ctx context.Context, key string) ([]byte, error) {
	f.mu.Lock()
	f.getCalls++
	call := f.getCalls
	hook := f.getHook
	block := f.blockGet
	f.mu.Unlock()
	if hook != nil {
		hook(call)
	}
	if block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getError != nil {
		return nil, f.getError
	}
	data, ok := f.objects[key]
	if !ok {
		return nil, ErrObjectMissing
	}
	return append([]byte(nil), data...), nil
}

func (f *fakePhotoStorage) Put(_ context.Context, key string, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.putError != nil {
		return f.putError
	}
	f.objects[key] = append([]byte(nil), data...)
	return nil
}

func (f *fakePhotoStorage) Delete(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteError != nil {
		return f.deleteError
	}
	f.deletedKeys = append(f.deletedKeys, key)
	delete(f.objects, key)
	return nil
}

func (f *fakePhotoStorage) objectCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.objects)
}

func newPhotoTestService(t *testing.T) (*Service, string, *fakePhotoStorage) {
	t.Helper()
	testutil.ResetTables(t)
	userID := testutil.InsertUser(t, "photographer@example.com")
	fake := &fakePhotoStorage{objects: make(map[string][]byte)}
	service := &Service{
		DB:         testutil.DB,
		AppBaseURL: "http://localhost:8080",
		Storage:    fake,
		Moderator:  moderatorFunc(approveModeration),
	}
	return service, userID, fake
}

func processPhotoRequest(service *Service, userID, photoID string) *httptest.ResponseRecorder {
	return processPhotoRequestContext(context.Background(), service, userID, photoID, "")
}

func processPhotoRequestContext(ctx context.Context, service *Service, userID, photoID, origin string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/photos/"+photoID+"/process", nil).WithContext(ctx)
	request.SetPathValue("id", photoID)
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	response := httptest.NewRecorder()
	service.Process(response, request, userID)
	return response
}

func getPhotoURLRequest(service *Service, userID, photoID string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/api/v1/photos/"+photoID+"/url", nil)
	request.SetPathValue("id", photoID)
	response := httptest.NewRecorder()
	service.URL(response, request, userID)
	return response
}

func getPhotoListRequest(service *Service, userID string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/api/v1/photos", nil)
	response := httptest.NewRecorder()
	service.List(response, request, userID)
	return response
}

func insertPhotoRow(t *testing.T, ownerID, key string, displayOrder int, status moderation.Status, age time.Duration) string {
	t.Helper()
	var photoID string
	err := testutil.DB.QueryRow(`
		INSERT INTO photos (owner_id, object_key, display_order, moderation_status, updated_at)
		VALUES ($1, $2, $3, $4, now() - make_interval(secs => $5))
		RETURNING id`, ownerID, key, displayOrder, string(status), age.Seconds()).Scan(&photoID)
	if err != nil {
		t.Fatalf("insert photo row: %v", err)
	}
	return photoID
}

func countPhotos(t *testing.T) int {
	t.Helper()
	var count int
	if err := testutil.DB.QueryRow("SELECT count(*) FROM photos").Scan(&count); err != nil {
		t.Fatalf("count photos: %v", err)
	}
	return count
}

func storedPhotoKey(t *testing.T, photoID string) string {
	t.Helper()
	var key string
	if err := testutil.DB.QueryRow("SELECT object_key FROM photos WHERE id = $1", photoID).Scan(&key); err != nil {
		t.Fatalf("read photo key: %v", err)
	}
	return key
}

func TestProcessMovesSanitizedObjectToNewKey(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const originalKey = "photos/original"
	fake.objects[originalKey] = testutil.PhotoJPEGWithEXIF(t)
	photoID := insertPhotoRow(t, userID, originalKey, 1, moderation.StatusPending, 0)

	response := processPhotoRequest(service, userID, photoID)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var body struct {
		PhotoID string `json:"photo_id"`
		Status  string `json:"status"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.PhotoID != photoID || body.Status != string(moderation.StatusApproved) {
		t.Fatalf("body = %#v", body)
	}

	key := storedPhotoKey(t, photoID)
	if key == originalKey {
		t.Fatal("process did not move the object to a new key")
	}
	if _, ok := fake.objects[originalKey]; ok {
		t.Fatal("process left the original object in place")
	}
	stored, ok := fake.objects[key]
	if !ok {
		t.Fatalf("sanitized object %q not stored", key)
	}
	if bytes.Contains(stored, []byte("Exif")) || bytes.Contains(stored, []byte("private-exif-marker")) {
		t.Fatal("sanitized object still contains EXIF")
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(stored))
	if err != nil {
		t.Fatalf("sanitized object is not JPEG: %v", err)
	}
	if config.Width > maxPhotoDimension || config.Height > maxPhotoDimension {
		t.Fatalf("sanitized object size = %dx%d", config.Width, config.Height)
	}
}

func TestProcessSecondCallAfterVerdictIs409(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const originalKey = "photos/original"
	fake.objects[originalKey] = testutil.PhotoJPEG(t, 40, 30)
	photoID := insertPhotoRow(t, userID, originalKey, 1, moderation.StatusPending, 0)

	if response := processPhotoRequest(service, userID, photoID); response.Code != http.StatusOK {
		t.Fatalf("first process status = %d, body = %s", response.Code, response.Body.String())
	}
	firstKey := storedPhotoKey(t, photoID)
	if response := processPhotoRequest(service, userID, photoID); response.Code != http.StatusConflict {
		t.Fatalf("second process status = %d, want 409", response.Code)
	}
	if secondKey := storedPhotoKey(t, photoID); secondKey != firstKey {
		t.Fatalf("second process changed the key: %q -> %q", firstKey, secondKey)
	}
	// main sanitized object + its thumbnail
	if fake.objectCount() != 2 {
		t.Fatalf("stored object count = %d, want 2 (object + thumb)", fake.objectCount())
	}
	var status moderation.Status
	if err := testutil.DB.QueryRow("SELECT moderation_status FROM photos WHERE id = $1", photoID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != moderation.StatusApproved {
		t.Fatalf("status after second process = %q, want approved", status)
	}
}

func TestProcessDeletesOversizedObjectAndRow(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const key = "photos/oversized"
	fake.objects[key] = testutil.PhotoJPEG(t, 10, 10)
	fake.getError = ErrObjectTooLarge
	photoID := insertPhotoRow(t, userID, key, 1, moderation.StatusPending, 0)

	response := processPhotoRequest(service, userID, photoID)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if count := countPhotos(t); count != 0 {
		t.Fatalf("photo count = %d, want 0", count)
	}
	if len(fake.deletedKeys) != 1 || fake.deletedKeys[0] != key {
		t.Fatalf("deleted keys = %v, want %q", fake.deletedKeys, key)
	}
	response = uploadBytesRequest(service, userID, "image/jpeg", testutil.PhotoJPEG(t, 40, 30))
	if response.Code != http.StatusCreated {
		t.Fatalf("slot was not freed, upload status = %d", response.Code)
	}
}

func TestProcessDeletesInvalidObjectAndRow(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const key = "photos/not-an-image"
	fake.objects[key] = []byte("not an image")
	photoID := insertPhotoRow(t, userID, key, 1, moderation.StatusPending, 0)
	if response := processPhotoRequest(service, userID, photoID); response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if count := countPhotos(t); count != 0 {
		t.Fatalf("photo count = %d, want 0", count)
	}

	gifKey := "photos/gif"
	fake.objects[gifKey] = []byte("GIF87a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff\x21\xf9\x04\x01\x00\x00\x00\x00\x2c\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02\x44\x01\x00\x3b")
	gifID := insertPhotoRow(t, userID, gifKey, 1, moderation.StatusPending, 0)
	if response := processPhotoRequest(service, userID, gifID); response.Code != http.StatusBadRequest {
		t.Fatalf("GIF status = %d, body = %s", response.Code, response.Body.String())
	}
	if count := countPhotos(t); count != 0 {
		t.Fatalf("photo count after GIF = %d, want 0", count)
	}
}

func TestProcessRejectsMissingObject(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const key = "photos/missing"
	photoID := insertPhotoRow(t, userID, key, 1, moderation.StatusPending, 0)
	response := processPhotoRequest(service, userID, photoID)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if count := countPhotos(t); count != 0 {
		t.Fatalf("photo count = %d, want 0", count)
	}
	if len(fake.deletedKeys) != 1 || fake.deletedKeys[0] != key {
		t.Fatalf("deleted keys = %v, want %q", fake.deletedKeys, key)
	}
}

func TestProcessRejectsForeignOwnerUnknownAndGarbageID(t *testing.T) {
	service, userID, _ := newPhotoTestService(t)
	const key = "photos/owned"
	fake := &fakePhotoStorage{objects: map[string][]byte{key: testutil.PhotoJPEG(t, 10, 10)}}
	service.Storage = fake
	photoID := insertPhotoRow(t, userID, key, 1, moderation.StatusPending, 0)

	otherID := testutil.InsertUser(t, "other@example.com")
	if response := processPhotoRequest(service, otherID, photoID); response.Code != http.StatusNotFound {
		t.Fatalf("foreign owner status = %d, want 404", response.Code)
	}
	const unknownID = "00000000-0000-4000-8000-000000000000"
	if response := processPhotoRequest(service, userID, unknownID); response.Code != http.StatusNotFound {
		t.Fatalf("unknown id status = %d, want 404", response.Code)
	}
	if response := processPhotoRequest(service, userID, "not-a-uuid"); response.Code != http.StatusNotFound {
		t.Fatalf("garbage id status = %d, want 404", response.Code)
	}
	if fake.getCalls != 0 {
		t.Fatalf("storage get calls = %d, want 0", fake.getCalls)
	}
}

func TestProcessRefusesNonPendingPhoto(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const key = "photos/approved"
	fake.objects[key] = testutil.PhotoJPEG(t, 10, 10)
	photoID := insertPhotoRow(t, userID, key, 1, moderation.StatusApproved, 0)
	if response := processPhotoRequest(service, userID, photoID); response.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", response.Code)
	}
	if fake.getCalls != 0 {
		t.Fatalf("storage get calls = %d, want 0", fake.getCalls)
	}
}

func TestProcessRejectsCrossOrigin(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const key = "photos/csrf"
	fake.objects[key] = testutil.PhotoJPEG(t, 10, 10)
	photoID := insertPhotoRow(t, userID, key, 1, moderation.StatusPending, 0)
	response := processPhotoRequestContext(context.Background(), service, userID, photoID, "https://evil.example")
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", response.Code)
	}
	if fake.getCalls != 0 {
		t.Fatalf("storage get calls = %d, want 0", fake.getCalls)
	}
}

func TestProcessConcurrentLoserKeepsWinner(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const originalKey = "photos/race"
	fake.objects[originalKey] = testutil.PhotoJPEG(t, 20, 20)
	photoID := insertPhotoRow(t, userID, originalKey, 1, moderation.StatusPending, 0)

	var codes [2]int
	var wait sync.WaitGroup
	for i := 0; i < 2; i++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			codes[index] = processPhotoRequest(service, userID, photoID).Code
		}(i)
	}
	wait.Wait()
	okCount, conflictCount := 0, 0
	for _, code := range codes {
		switch code {
		case http.StatusOK:
			okCount++
		case http.StatusConflict:
			conflictCount++
		}
	}
	if okCount != 1 || conflictCount != 1 {
		t.Fatalf("status codes = %v, want one 200 and one 409", codes)
	}
	if count := countPhotos(t); count != 1 {
		t.Fatalf("photo count = %d, want 1", count)
	}
	key := storedPhotoKey(t, photoID)
	if key != sanitizedObjectKey(photoID) {
		t.Fatalf("stored key = %q, want deterministic key", key)
	}
	fake.mu.Lock()
	_, exists := fake.objects[key]
	fake.mu.Unlock()
	if !exists {
		t.Fatalf("winner object %q is missing", key)
	}
	// main sanitized object + its thumbnail
	if fake.objectCount() != 2 {
		t.Fatalf("stored object count = %d, want 2 (object + thumb)", fake.objectCount())
	}
}

func TestProcessClaimSurvivesStaleCleanup(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const key = "photos/claim"
	fake.objects[key] = testutil.PhotoJPEG(t, 10, 10)
	photoID := insertPhotoRow(t, userID, key, 1, moderation.StatusPending, 59*time.Minute)

	ctx := context.Background()
	claimedKey, err := claimPendingPhoto(ctx, testutil.DB, photoID, userID)
	if err != nil || claimedKey != key {
		t.Fatalf("claim = %q, %v", claimedKey, err)
	}
	keys, err := cleanupStalePending(ctx, testutil.DB, userID)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 0 {
		t.Fatalf("cleanup removed a claimed row: %v", keys)
	}
	var count int
	if err := testutil.DB.QueryRow("SELECT count(*) FROM photos").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("photo count = %d, want 1", count)
	}

	const expiredKey = "photos/expired"
	fake.objects[expiredKey] = testutil.PhotoJPEG(t, 10, 10)
	expiredID := insertPhotoRow(t, userID, expiredKey, 2, moderation.StatusPending, 2*time.Hour)
	if _, err := claimPendingPhoto(ctx, testutil.DB, expiredID, userID); !errors.Is(err, errPhotoUploadExpired) {
		t.Fatalf("claim of expired row err = %v, want errPhotoUploadExpired", err)
	}
	if calls := fake.getCalls; calls != 0 {
		t.Fatalf("storage get calls = %d, want 0", calls)
	}
	keys, err = cleanupStalePending(ctx, testutil.DB, userID)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || keys[0] != expiredKey {
		t.Fatalf("cleanup keys = %v, want [%q]", keys, expiredKey)
	}

	// The handler path for an expired upload returns 409 without touching storage.
	service.Storage = fake
	expiredID2 := insertPhotoRow(t, userID, "photos/expired-2", 3, moderation.StatusPending, 2*time.Hour)
	if response := processPhotoRequest(service, userID, expiredID2); response.Code != http.StatusConflict {
		t.Fatalf("expired upload status = %d, want 409", response.Code)
	}
	if calls := fake.getCalls; calls != 0 {
		t.Fatalf("storage get calls = %d, want 0", calls)
	}
}

func TestPhotoEndpointsFailClosedWithoutStorage(t *testing.T) {
	service, userID, _ := newPhotoTestService(t)
	service.Storage = nil
	if response := uploadBytesRequest(service, userID, "image/jpeg", testutil.PhotoJPEG(t, 40, 30)); response.Code != http.StatusServiceUnavailable {
		t.Fatalf("upload status = %d, want 503", response.Code)
	}
	if response := processPhotoRequest(service, userID, "00000000-0000-4000-8000-000000000000"); response.Code != http.StatusServiceUnavailable {
		t.Fatalf("process status = %d, want 503", response.Code)
	}
}

func TestProcessStorageErrorsAreBoundedAndGeneric(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const key = "photos/leak"
	fake.getError = errors.New("bucket=private-bucket key=" + key + " signature=signature-secret")
	photoID := insertPhotoRow(t, userID, key, 1, moderation.StatusPending, 0)

	var logged bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logged)
	defer log.SetOutput(previous)

	response := processPhotoRequest(service, userID, photoID)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
	for _, leaked := range []string{"signature-secret", "private-bucket", key} {
		if strings.Contains(response.Body.String(), leaked) {
			t.Fatalf("response leaks %q: %s", leaked, response.Body.String())
		}
		if strings.Contains(logged.String(), leaked) {
			t.Fatalf("log leaks %q: %s", leaked, logged.String())
		}
	}

	blocking := &fakePhotoStorage{objects: map[string][]byte{key: testutil.PhotoJPEG(t, 10, 10)}, blockGet: true}
	service.Storage = blocking
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	response = processPhotoRequestContext(ctx, service, userID, photoID, "")
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("timeout status = %d, want 503", response.Code)
	}
	if strings.Contains(response.Body.String(), "signature-secret") {
		t.Fatal("timeout response leaks storage details")
	}
}

func TestProcessSanitizedPutFailureKeepsOriginal(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const originalKey = "photos/put-failure"
	fake.objects[originalKey] = testutil.PhotoJPEG(t, 20, 20)
	fake.putError = errors.New("put failed")
	photoID := insertPhotoRow(t, userID, originalKey, 1, moderation.StatusPending, 0)

	response := processPhotoRequest(service, userID, photoID)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503, body = %s", response.Code, response.Body.String())
	}
	if key := storedPhotoKey(t, photoID); key != originalKey {
		t.Fatalf("row key = %q, want %q", key, originalKey)
	}
	if _, ok := fake.objects[originalKey]; !ok {
		t.Fatal("retryable failure deleted the original object")
	}
	if count := countPhotos(t); count != 1 {
		t.Fatalf("photo count = %d, want 1", count)
	}
}

type fakeModeration struct {
	mu      sync.Mutex
	calls   int
	verdict moderation.Verdict
	err     error
	images  [][]byte
	hook    func(call int)
}

func (f *fakeModeration) Moderate(_ context.Context, image []byte) (moderation.Verdict, error) {
	f.mu.Lock()
	f.calls++
	call := f.calls
	verdict, err, hook := f.verdict, f.err, f.hook
	f.images = append(f.images, append([]byte(nil), image...))
	f.mu.Unlock()
	if hook != nil {
		hook(call)
	}
	return verdict, err
}

func (f *fakeModeration) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func approveModeration(context.Context, []byte) (moderation.Verdict, error) {
	return moderation.Verdict{Status: moderation.StatusApproved, Reference: "op-test"}, nil
}

type moderatorFunc func(context.Context, []byte) (moderation.Verdict, error)

func (f moderatorFunc) Moderate(ctx context.Context, image []byte) (moderation.Verdict, error) {
	return f(ctx, image)
}

type photoURLBody struct {
	PhotoID          string            `json:"photo_id"`
	Status           moderation.Status `json:"status"`
	URL              string            `json:"url"`
	ExpiresInSeconds int               `json:"expires_in_seconds"`
}

type photoListBody struct {
	Photos []struct {
		PhotoID      string            `json:"photo_id"`
		DisplayOrder int               `json:"display_order"`
		Status       moderation.Status `json:"status"`
	} `json:"photos"`
}

func TestProcessApprovesCleanPhoto(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const originalKey = "photos/approve"
	fake.objects[originalKey] = testutil.PhotoJPEGWithEXIF(t)
	photoID := insertPhotoRow(t, userID, originalKey, 1, moderation.StatusPending, 0)
	checker := &fakeModeration{verdict: moderation.Verdict{Status: moderation.StatusApproved, Reference: "op-approved"}}
	service.Moderator = checker

	response := processPhotoRequest(service, userID, photoID)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var body struct {
		PhotoID string            `json:"photo_id"`
		Status  moderation.Status `json:"status"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Status != moderation.StatusApproved {
		t.Fatalf("body status = %q, want approved", body.Status)
	}
	var status moderation.Status
	var reference sql.NullString
	if err := testutil.DB.QueryRow("SELECT moderation_status, provider_reference FROM photos WHERE id = $1", photoID).
		Scan(&status, &reference); err != nil {
		t.Fatal(err)
	}
	if status != moderation.StatusApproved || reference.String != "op-approved" {
		t.Fatalf("row = %q / %q", status, reference.String)
	}
	if checker.callCount() != 1 {
		t.Fatalf("moderation calls = %d", checker.callCount())
	}
	image := checker.images[0]
	if bytes.Contains(image, []byte("Exif")) || bytes.Contains(image, []byte("private-exif-marker")) {
		t.Fatal("moderator received raw EXIF bytes")
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(image))
	if err != nil || config.Width > maxPhotoDimension || config.Height > maxPhotoDimension {
		t.Fatalf("moderator image = %dx%d, %v", config.Width, config.Height, err)
	}
	eligible, err := photoApprovedForDiscovery(context.Background(), testutil.DB, userID)
	if err != nil || !eligible {
		t.Fatalf("discovery eligible = %v, %v", eligible, err)
	}
}

func TestProcessInconclusiveStaysPending(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const originalKey = "photos/inconclusive"
	fake.objects[originalKey] = testutil.PhotoJPEG(t, 20, 20)
	photoID := insertPhotoRow(t, userID, originalKey, 1, moderation.StatusPending, 0)
	checker := &fakeModeration{verdict: moderation.Verdict{Status: moderation.StatusPending}}
	service.Moderator = checker

	response := processPhotoRequest(service, userID, photoID)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var body struct {
		Status moderation.Status `json:"status"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Status != moderation.StatusPending {
		t.Fatalf("body status = %q, want pending", body.Status)
	}
	var status moderation.Status
	var reference sql.NullString
	if err := testutil.DB.QueryRow("SELECT moderation_status, provider_reference FROM photos WHERE id = $1", photoID).
		Scan(&status, &reference); err != nil {
		t.Fatal(err)
	}
	if status != moderation.StatusPending || reference.Valid {
		t.Fatalf("row = %q %#v", status, reference)
	}

	response = processPhotoRequest(service, userID, photoID)
	if response.Code != http.StatusOK {
		t.Fatalf("repeat status = %d, body = %s", response.Code, response.Body.String())
	}
	if checker.callCount() != 2 {
		t.Fatalf("moderation calls = %d, want 2", checker.callCount())
	}
	if count := countPhotos(t); count != 1 {
		t.Fatalf("photo count = %d", count)
	}
}

func TestProcessProviderFailureKeepsPending(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const originalKey = "photos/provider-failure"
	fake.objects[originalKey] = testutil.PhotoJPEG(t, 20, 20)
	photoID := insertPhotoRow(t, userID, originalKey, 1, moderation.StatusPending, 0)
	checker := &fakeModeration{err: errors.New("provider down")}
	service.Moderator = checker

	response := processPhotoRequest(service, userID, photoID)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
	var status moderation.Status
	if err := testutil.DB.QueryRow("SELECT moderation_status FROM photos WHERE id = $1", photoID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != moderation.StatusPending {
		t.Fatalf("status = %q, want pending", status)
	}
	key := storedPhotoKey(t, photoID)
	if key == originalKey {
		t.Fatal("post-swap failure did not keep the sanitized object")
	}
	if _, ok := fake.objects[key]; !ok {
		t.Fatal("sanitized object was deleted on a retryable failure")
	}

	checker.err = nil
	checker.verdict = moderation.Verdict{Status: moderation.StatusApproved, Reference: "op-retry"}
	if response := processPhotoRequest(service, userID, photoID); response.Code != http.StatusOK {
		t.Fatalf("retry status = %d, body = %s", response.Code, response.Body.String())
	}
}

func TestProcessUnconfiguredModerationFailsClosed(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const key = "photos/no-moderation"
	fake.objects[key] = testutil.PhotoJPEG(t, 20, 20)
	photoID := insertPhotoRow(t, userID, key, 1, moderation.StatusPending, 0)
	service.Moderator = nil
	var before time.Time
	if err := testutil.DB.QueryRow("SELECT updated_at FROM photos WHERE id = $1", photoID).Scan(&before); err != nil {
		t.Fatal(err)
	}

	if response := processPhotoRequest(service, userID, photoID); response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
	if fake.getCalls != 0 {
		t.Fatalf("storage get calls = %d, want 0", fake.getCalls)
	}
	var after time.Time
	if err := testutil.DB.QueryRow("SELECT updated_at FROM photos WHERE id = $1", photoID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if !after.Equal(before) {
		t.Fatal("fail-closed path claimed the row")
	}
}

func TestProcessRejectsInvalidImageBeforeModeration(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const key = "photos/invalid"
	fake.objects[key] = []byte("not an image")
	photoID := insertPhotoRow(t, userID, key, 1, moderation.StatusPending, 0)
	checker := &fakeModeration{verdict: moderation.Verdict{Status: moderation.StatusApproved}}
	service.Moderator = checker

	if response := processPhotoRequest(service, userID, photoID); response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.Code)
	}
	if checker.callCount() != 0 {
		t.Fatalf("moderation calls = %d, want 0", checker.callCount())
	}
	if count := countPhotos(t); count != 0 {
		t.Fatalf("photo count = %d", count)
	}
}

func TestProcessNonPendingIs409WithoutStorage(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const key = "photos/terminal"
	fake.objects[key] = testutil.PhotoJPEG(t, 20, 20)
	photoID := insertPhotoRow(t, userID, key, 1, moderation.StatusApproved, 0)
	checker := &fakeModeration{verdict: moderation.Verdict{Status: moderation.StatusApproved}}
	service.Moderator = checker

	if response := processPhotoRequest(service, userID, photoID); response.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", response.Code)
	}
	if fake.getCalls != 0 {
		t.Fatalf("storage get calls = %d", fake.getCalls)
	}
	if checker.callCount() != 0 {
		t.Fatalf("moderation calls = %d", checker.callCount())
	}
}

func TestModerationCasStaleKey(t *testing.T) {
	_, userID, _ := newPhotoTestService(t)
	photoID := insertPhotoRow(t, userID, "photos/cas", 1, moderation.StatusPending, 0)

	applied, err := applyModeration(context.Background(), testutil.DB, photoID, userID, "photos/stale", moderation.Verdict{Status: moderation.StatusApproved, Reference: "op-stale"})
	if err != nil {
		t.Fatalf("apply stale key: %v", err)
	}
	if applied {
		t.Fatal("stale key moderation was applied")
	}
	var status moderation.Status
	if err := testutil.DB.QueryRow("SELECT moderation_status FROM photos WHERE id = $1", photoID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != moderation.StatusPending {
		t.Fatalf("status = %q, want pending", status)
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := applyModeration(cancelled, testutil.DB, photoID, userID, "photos/cas", moderation.Verdict{Status: moderation.StatusApproved}); err == nil {
		t.Fatal("cancelled context did not surface a database error")
	}
}

func TestProcessRejectsConcurrentCallWhileProcessing(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const originalKey = "photos/race-moderation"
	fake.objects[originalKey] = testutil.PhotoJPEG(t, 20, 20)
	photoID := insertPhotoRow(t, userID, originalKey, 1, moderation.StatusPending, 0)

	firstInModeration := make(chan struct{})
	releaseFirst := make(chan struct{})
	service.Moderator = moderatorFunc(func(context.Context, []byte) (moderation.Verdict, error) {
		close(firstInModeration)
		<-releaseFirst
		return moderation.Verdict{Status: moderation.StatusRejected, Reference: "loser"}, nil
	})

	firstDone := make(chan int, 1)
	go func() { firstDone <- processPhotoRequest(service, userID, photoID).Code }()
	<-firstInModeration

	secondCode := processPhotoRequest(service, userID, photoID).Code
	close(releaseFirst)
	firstCode := <-firstDone

	if secondCode != http.StatusConflict {
		t.Fatalf("second process status = %d, want 409 while processing", secondCode)
	}
	if firstCode != http.StatusOK {
		t.Fatalf("first process status = %d, want 200", firstCode)
	}
	var status moderation.Status
	var reference sql.NullString
	if err := testutil.DB.QueryRow("SELECT moderation_status, provider_reference FROM photos WHERE id = $1", photoID).
		Scan(&status, &reference); err != nil {
		t.Fatal(err)
	}
	if status != moderation.StatusRejected || reference.String != "loser" {
		t.Fatalf("row = %q %q, want rejected/loser", status, reference.String)
	}
	if fake.objectCount() != 0 {
		t.Fatalf("stored object count = %d, want 0 after rejection", fake.objectCount())
	}
}

func TestModerationNeverLeaksImageOrSecrets(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const key = "photos/leak-moderation"
	fake.objects[key] = testutil.PhotoJPEG(t, 20, 20)
	photoID := insertPhotoRow(t, userID, key, 1, moderation.StatusPending, 0)
	service.Moderator = moderatorFunc(func(context.Context, []byte) (moderation.Verdict, error) {
		return moderation.Verdict{}, errors.New("api_secret=secret-value key=" + key + " signature=signature-secret")
	})

	var logged bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logged)
	defer log.SetOutput(previous)

	response := processPhotoRequest(service, userID, photoID)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
	for _, leaked := range []string{"secret-value", "signature-secret", key} {
		if strings.Contains(response.Body.String(), leaked) {
			t.Fatalf("response leaks %q: %s", leaked, response.Body.String())
		}
		if strings.Contains(logged.String(), leaked) {
			t.Fatalf("log leaks %q: %s", leaked, logged.String())
		}
	}
	jpegMagic := []byte{0xff, 0xd8, 0xff}
	if bytes.Contains(response.Body.Bytes(), jpegMagic) || bytes.Contains(logged.Bytes(), jpegMagic) {
		t.Fatal("image bytes leaked into the response or log")
	}
}

func TestProcessRejectsAndDeletesObject(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const originalKey = "photos/rejected"
	fake.objects[originalKey] = testutil.PhotoJPEG(t, 20, 20)
	photoID := insertPhotoRow(t, userID, originalKey, 1, moderation.StatusPending, 0)
	service.Moderator = moderatorFunc(func(context.Context, []byte) (moderation.Verdict, error) {
		return moderation.Verdict{Status: moderation.StatusRejected, Reference: "op-reject"}, nil
	})

	response := processPhotoRequest(service, userID, photoID)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var body struct {
		Status moderation.Status `json:"status"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Status != moderation.StatusRejected {
		t.Fatalf("body status = %q, want rejected", body.Status)
	}
	var status moderation.Status
	var reference sql.NullString
	if err := testutil.DB.QueryRow("SELECT moderation_status, provider_reference FROM photos WHERE id = $1", photoID).
		Scan(&status, &reference); err != nil {
		t.Fatal(err)
	}
	if status != moderation.StatusRejected || reference.String != "op-reject" {
		t.Fatalf("row = %q %q", status, reference.String)
	}
	if fake.objectCount() != 0 {
		t.Fatalf("rejected object was kept: %d", fake.objectCount())
	}
	if response := getPhotoURLRequest(service, userID, photoID); response.Code != http.StatusNotFound {
		t.Fatalf("rejected URL status = %d, want 404", response.Code)
	}
	if eligible, err := photoApprovedForDiscovery(context.Background(), testutil.DB, userID); err != nil || eligible {
		t.Fatalf("discovery eligible = %v, %v", eligible, err)
	}
	if response := uploadBytesRequest(service, userID, "image/jpeg", testutil.PhotoJPEG(t, 40, 30)); response.Code != http.StatusCreated {
		t.Fatalf("slot was not reusable, upload status = %d", response.Code)
	}
}

func TestDiscoveryEligibilityRequiresApprovedPhoto(t *testing.T) {
	_, userID, _ := newPhotoTestService(t)
	ctx := context.Background()
	eligible, err := photoApprovedForDiscovery(ctx, testutil.DB, userID)
	if err != nil || eligible {
		t.Fatalf("empty owner eligible = %v, %v", eligible, err)
	}
	insertPhotoRow(t, userID, "photos/pending-eligibility", 1, moderation.StatusPending, 0)
	if eligible, err := photoApprovedForDiscovery(ctx, testutil.DB, userID); err != nil || eligible {
		t.Fatalf("pending owner eligible = %v, %v", eligible, err)
	}
	insertPhotoRow(t, userID, "photos/rejected-eligibility", 2, moderation.StatusRejected, 0)
	if eligible, err := photoApprovedForDiscovery(ctx, testutil.DB, userID); err != nil || eligible {
		t.Fatalf("rejected owner eligible = %v, %v", eligible, err)
	}
	insertPhotoRow(t, userID, "photos/approved-eligibility", 3, moderation.StatusApproved, 0)
	if eligible, err := photoApprovedForDiscovery(ctx, testutil.DB, userID); err != nil || !eligible {
		t.Fatalf("approved owner eligible = %v, %v", eligible, err)
	}
	otherID := testutil.InsertUser(t, "other-photos@example.com")
	insertPhotoRow(t, otherID, "photos/other-approved", 1, moderation.StatusApproved, 0)
	if eligible, err := photoApprovedForDiscovery(ctx, testutil.DB, otherID); err != nil || !eligible {
		t.Fatalf("other owner eligibility = %v, %v", eligible, err)
	}
}

func TestPhotoURLIsOwnerOnlyShortLived(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const pendingKey = "photos/url-pending"
	pendingID := insertPhotoRow(t, userID, pendingKey, 1, moderation.StatusPending, 0)

	response := getPhotoURLRequest(service, userID, pendingID)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("headers = %v", response.Header())
	}
	var body photoURLBody
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Status != moderation.StatusPending || body.ExpiresInSeconds != 300 || body.URL == "" {
		t.Fatalf("body = %#v", body)
	}
	fake.mu.Lock()
	presignedKey := fake.presignedGetKeys[0]
	presignExpiry := fake.presignGetExpiries[0]
	fake.mu.Unlock()
	if presignedKey != pendingKey || presignExpiry != uploadURLExpiry {
		t.Fatalf("presign = %q %v", presignedKey, presignExpiry)
	}

	otherID := testutil.InsertUser(t, "other-url@example.com")
	foreign := getPhotoURLRequest(service, otherID, pendingID)
	unknown := getPhotoURLRequest(service, userID, "00000000-0000-4000-8000-000000000000")
	if foreign.Code != http.StatusNotFound || unknown.Code != http.StatusNotFound {
		t.Fatalf("foreign %d unknown %d, want 404", foreign.Code, unknown.Code)
	}
	if foreign.Body.String() != unknown.Body.String() {
		t.Fatal("foreign and unknown responses differ")
	}

	insertPhotoRow(t, userID, "photos/url-rejected", 2, moderation.StatusRejected, 0)
	var rejectedID string
	if err := testutil.DB.QueryRow("SELECT id FROM photos WHERE object_key = 'photos/url-rejected'").Scan(&rejectedID); err != nil {
		t.Fatal(err)
	}
	if response := getPhotoURLRequest(service, userID, rejectedID); response.Code != http.StatusNotFound {
		t.Fatalf("rejected URL status = %d, want 404", response.Code)
	}
}

func TestPhotoListIsOwnerOnly(t *testing.T) {
	service, userID, _ := newPhotoTestService(t)
	insertPhotoRow(t, userID, "photos/list-1", 1, moderation.StatusPending, 0)
	insertPhotoRow(t, userID, "photos/list-2", 2, moderation.StatusApproved, 0)
	insertPhotoRow(t, userID, "photos/list-3", 3, moderation.StatusRejected, 0)
	otherID := testutil.InsertUser(t, "other-list@example.com")
	insertPhotoRow(t, otherID, "photos/other-list", 1, moderation.StatusApproved, 0)

	response := getPhotoListRequest(service, userID)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", response.Header().Get("Cache-Control"))
	}
	var body photoListBody
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Photos) != 3 {
		t.Fatalf("photos = %d, want 3", len(body.Photos))
	}
	for index, item := range body.Photos {
		if item.DisplayOrder != index+1 || item.PhotoID == "" || item.Status == "" {
			t.Fatalf("item %d = %#v", index, item)
		}
	}
	for _, forbidden := range []string{"url", "object_key", "photos/list"} {
		if strings.Contains(response.Body.String(), forbidden) {
			t.Fatalf("list leaks %q: %s", forbidden, response.Body.String())
		}
	}

	var otherBody photoListBody
	ownList := getPhotoListRequest(service, otherID)
	if ownList.Code != http.StatusOK {
		t.Fatalf("other list status = %d", ownList.Code)
	}
	if err := json.Unmarshal(ownList.Body.Bytes(), &otherBody); err != nil {
		t.Fatal(err)
	}
	if len(otherBody.Photos) != 1 {
		t.Fatalf("other owner's list = %d photos, want 1", len(otherBody.Photos))
	}
	thirdID := testutil.InsertUser(t, "third-list@example.com")
	empty := getPhotoListRequest(service, thirdID)
	if empty.Code != http.StatusOK || !strings.Contains(empty.Body.String(), `"photos":[]`) {
		t.Fatalf("empty list = %d %s", empty.Code, empty.Body.String())
	}
}

func TestProcessModerationTimeoutKeepsPending(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	const key = "photos/moderation-timeout"
	fake.objects[key] = testutil.PhotoJPEG(t, 20, 20)
	photoID := insertPhotoRow(t, userID, key, 1, moderation.StatusPending, 0)
	service.Moderator = moderatorFunc(func(ctx context.Context, _ []byte) (moderation.Verdict, error) {
		<-ctx.Done()
		return moderation.Verdict{}, ctx.Err()
	})

	requestContext, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	response := processPhotoRequestContext(requestContext, service, userID, photoID, "")
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
	var status moderation.Status
	var reference sql.NullString
	if err := testutil.DB.QueryRow("SELECT moderation_status, provider_reference FROM photos WHERE id = $1", photoID).
		Scan(&status, &reference); err != nil {
		t.Fatal(err)
	}
	if status != moderation.StatusPending || reference.Valid {
		t.Fatalf("row = %q %#v", status, reference)
	}
	storedKey := storedPhotoKey(t, photoID)
	if _, ok := fake.objects[storedKey]; !ok {
		t.Fatal("timeout deleted the sanitized object")
	}
}

func uploadBytesRequest(service *Service, userID, contentType string, data []byte) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/photos", bytes.NewReader(data))
	request.Header.Set("Content-Type", contentType)
	response := httptest.NewRecorder()
	service.Upload(response, request, userID)
	return response
}

func TestUploadStoresSanitizedPhotoAtDeterministicKey(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)

	response := uploadBytesRequest(service, userID, "image/jpeg", testutil.PhotoJPEG(t, 40, 30))
	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var body photoProcessResponse
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	key := storedPhotoKey(t, body.PhotoID)
	if key != sanitizedObjectKey(body.PhotoID) {
		t.Fatalf("stored key = %q, want deterministic key", key)
	}
	fake.mu.Lock()
	_, exists := fake.objects[key]
	fake.mu.Unlock()
	if !exists {
		t.Fatalf("sanitized object %q missing", key)
	}
	if body.Status != moderation.StatusApproved {
		t.Fatalf("status = %q, want approved", body.Status)
	}
}

func TestUploadRejectsWrongTypeAndOversize(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	for _, test := range []struct {
		name        string
		contentType string
		data        []byte
	}{
		{name: "wrong type", contentType: "text/plain", data: []byte("hello")},
		{name: "oversize", contentType: "image/jpeg", data: bytes.Repeat([]byte{0}, MaxPhotoBytes+1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := uploadBytesRequest(service, userID, test.contentType, test.data)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", response.Code)
			}
		})
	}
	if fake.objectCount() != 0 {
		t.Fatalf("objects = %d, want 0", fake.objectCount())
	}
}

func TestUploadSlotLimit(t *testing.T) {
	service, userID, _ := newPhotoTestService(t)
	for order := 1; order <= 3; order++ {
		insertPhotoRow(t, userID, "photos/existing-"+string(rune('0'+order)), order, moderation.StatusApproved, 0)
	}
	response := uploadBytesRequest(service, userID, "image/jpeg", testutil.PhotoJPEG(t, 20, 20))
	if response.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", response.Code)
	}
}

func TestUploadRejectedByModerationDeletesObject(t *testing.T) {
	service, userID, fake := newPhotoTestService(t)
	service.Moderator = moderatorFunc(func(context.Context, []byte) (moderation.Verdict, error) {
		return moderation.Verdict{Status: moderation.StatusRejected, Reference: "reject"}, nil
	})
	response := uploadBytesRequest(service, userID, "image/jpeg", testutil.PhotoJPEG(t, 20, 20))
	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", response.Code)
	}
	if fake.objectCount() != 0 {
		t.Fatalf("objects = %d, want 0", fake.objectCount())
	}
}
