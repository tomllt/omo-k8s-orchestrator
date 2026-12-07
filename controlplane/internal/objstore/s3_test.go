package objstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
)

// fakeS3 is a minimal S3-compatible server backing httptest.
type fakeS3 struct {
	mu        sync.Mutex
	objects   map[string]storedObject
	puts      int
	heads     int
	putAuth   string
	putBody   []byte
	putSha256 string
}

type storedObject struct {
	data []byte
	etag string
}

func newFakeS3() *fakeS3 {
	return &fakeS3{objects: make(map[string]storedObject)}
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.URL.Path, "/test-bucket/")
	switch r.Method {
	case http.MethodPut:
		f.mu.Lock()
		f.puts++
		f.putAuth = r.Header.Get("Authorization")
		f.putSha256 = r.Header.Get("X-Amz-Content-Sha256")
		body, err := io.ReadAll(r.Body)
		if err != nil {
			f.mu.Unlock()
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.putBody = body
		sum := sha256.Sum256(body)
		f.objects[key] = storedObject{data: body, etag: hex.EncodeToString(sum[:16])}
		f.mu.Unlock()
		w.Header().Set("ETag", fmt.Sprintf(`"%s"`, f.objectsEtag(key)))
		w.WriteHeader(http.StatusOK)
	case http.MethodHead:
		f.mu.Lock()
		defer f.mu.Unlock()
		f.heads++
		obj, ok := f.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(obj.data)))
		w.Header().Set("ETag", fmt.Sprintf(`"%s"`, obj.etag))
		w.Header().Set(metaSHA256Header, sha256Hex(obj.data))
		w.WriteHeader(http.StatusOK)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (f *fakeS3) objectsEtag(key string) string {
	obj := f.objects[key]
	return obj.etag
}

func newTestStore(t *testing.T, srv *httptest.Server) *Store {
	t.Helper()
	store, err := New(Config{
		Endpoint:  srv.URL,
		Bucket:    "test-bucket",
		Region:    "us-east-1",
		AccessKey: "AKIDEXAMPLE",
		SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		PathStyle: true,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return store
}

func TestPutObjectStoresBodyWithSigV4Authorization(t *testing.T) {
	fake := newFakeS3()
	srv := httptest.NewServer(fake)
	defer srv.Close()
	store := newTestStore(t, srv)

	body := []byte("hello artifact body")
	sum := sha256.Sum256(body)
	sha := hex.EncodeToString(sum[:])

	meta, err := store.PutObject(context.Background(), "task-1/attempt-1/patch", body, sha)
	if err != nil {
		t.Fatalf("PutObject: %v", err)
	}
	if meta.Key != "task-1/attempt-1/patch" {
		t.Fatalf("meta.Key = %q", meta.Key)
	}
	if meta.Bytes != int64(len(body)) || meta.SHA256 != sha {
		t.Fatalf("meta = %+v, want bytes=%d sha=%s", meta, len(body), sha)
	}

	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.puts != 1 {
		t.Fatalf("fake received %d PUTs, want 1", fake.puts)
	}
	if !strings.HasPrefix(fake.putAuth, "AWS4-HMAC-SHA256 Credential=") {
		t.Fatalf("Authorization = %q, want AWS4-HMAC-SHA256 Credential= prefix", fake.putAuth)
	}
	if !strings.Contains(fake.putAuth, "SignedHeaders=") || !strings.Contains(fake.putAuth, "Signature=") {
		t.Fatalf("Authorization = %q lacks SignedHeaders/Signature", fake.putAuth)
	}
	if fake.putSha256 != sha {
		t.Fatalf("X-Amz-Content-Sha256 = %q, want %q", fake.putSha256, sha)
	}
	if string(fake.putBody) != string(body) {
		t.Fatalf("stored body = %q, want %q", fake.putBody, body)
	}
}

func TestPutObjectDigestMismatchNeverReachesServer(t *testing.T) {
	fake := newFakeS3()
	srv := httptest.NewServer(fake)
	defer srv.Close()
	store := newTestStore(t, srv)

	_, err := store.PutObject(context.Background(), "task-1/attempt-1/report", []byte("content"), "deadbeef")
	if err == nil {
		t.Fatal("PutObject: expected digest mismatch error")
	}
	if !strings.Contains(err.Error(), api.ErrArtifactDigestCheck.Error()) {
		t.Fatalf("error %v does not wrap %v", err, api.ErrArtifactDigestCheck)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.puts != 0 || fake.heads != 0 {
		t.Fatalf("fake received %d PUTs / %d HEADs, want 0/0", fake.puts, fake.heads)
	}
}

func TestHeadObjectReturnsStoredMetadataAnd404ForMissing(t *testing.T) {
	fake := newFakeS3()
	srv := httptest.NewServer(fake)
	defer srv.Close()
	store := newTestStore(t, srv)

	body := []byte(`{"summary":"ok","filesChanged":[],"checks":[],"risks":[],"nextSteps":[]}`)
	if _, err := store.PutObject(context.Background(), "t/a/report", body, ""); err != nil {
		t.Fatalf("PutObject: %v", err)
	}

	meta, ok, err := store.HeadObject(context.Background(), "t/a/report")
	if err != nil || !ok {
		t.Fatalf("HeadObject: ok=%v err=%v", ok, err)
	}
	sum := sha256.Sum256(body)
	if meta.Key != "t/a/report" || meta.Bytes != int64(len(body)) || meta.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("HeadObject meta = %+v, want bytes=%d sha=%s", meta, len(body), hex.EncodeToString(sum[:]))
	}

	missing, ok, err := store.HeadObject(context.Background(), "t/a/missing")
	if err != nil {
		t.Fatalf("HeadObject(missing): err=%v, want nil", err)
	}
	if ok {
		t.Fatal("HeadObject(missing): ok=true, want false")
	}
	if missing != (api.ObjectMeta{}) {
		t.Fatalf("HeadObject(missing) = %+v, want zero value", missing)
	}
}

func TestPresignGetIncludesSignatureQueryParams(t *testing.T) {
	fake := newFakeS3()
	srv := httptest.NewServer(fake)
	defer srv.Close()
	store := newTestStore(t, srv)

	now := time.Now().UTC()
	signed, expiresAt, err := store.PresignGet(context.Background(), "t/a/patch", 10*time.Minute)
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}

	u, err := url.Parse(signed)
	if err != nil {
		t.Fatalf("parse signed url: %v", err)
	}
	q := u.Query()
	for _, name := range []string{"X-Amz-Algorithm", "X-Amz-Credential", "X-Amz-Signature", "X-Amz-Expires"} {
		if q.Get(name) == "" {
			t.Fatalf("signed url %s lacks %s", signed, name)
		}
	}
	if q.Get("X-Amz-Algorithm") != "AWS4-HMAC-SHA256" {
		t.Fatalf("X-Amz-Algorithm = %q", q.Get("X-Amz-Algorithm"))
	}
	if q.Get("X-Amz-Expires") != "600" {
		t.Fatalf("X-Amz-Expires = %q, want 600", q.Get("X-Amz-Expires"))
	}
	if u.Path != "/test-bucket/t/a/patch" {
		t.Fatalf("path = %q", u.Path)
	}
	if !expiresAt.After(now) {
		t.Fatalf("expiresAt %v not after %v", expiresAt, now)
	}
}

func TestPresignedURLSignatureIsValidSigV4(t *testing.T) {
	fake := newFakeS3()
	srv := httptest.NewServer(fake)
	defer srv.Close()
	store := newTestStore(t, srv)
	cfg := store.cfg

	if _, err := store.PutObject(context.Background(), "sig/key", []byte("payload"), ""); err != nil {
		t.Fatalf("PutObject: %v", err)
	}

	signed, _, err := store.PresignGet(context.Background(), "sig/key", 5*time.Minute)
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}

	// Recompute the signature independently and require equality.
	u, err := url.Parse(signed)
	if err != nil {
		t.Fatalf("parse signed url: %v", err)
	}
	q := u.Query()
	if q.Get("X-Amz-Signature") == "" {
		t.Fatal("signed url lacks X-Amz-Signature")
	}
	amzDate, err := time.Parse("20060102T150405Z", q.Get("X-Amz-Date"))
	if err != nil {
		t.Fatalf("parse X-Amz-Date %q: %v", q.Get("X-Amz-Date"), err)
	}
	dateStamp := amzDate.Format("20060102")

	creds := q.Get("X-Amz-Credential")
	if !strings.HasPrefix(creds, cfg.AccessKey+"/"+dateStamp+"/"+cfg.Region+"/s3/aws4_request") {
		t.Fatalf("X-Amz-Credential = %q", creds)
	}

	pairs := queryPairs(q, nil)
	canonical := strings.Join([]string{
		http.MethodGet,
		canonicalURI(u.Path),
		canonicalQueryString(pairs),
		"host:" + u.Host + "\n",
		"host",
		unsignedPayload,
	}, "\n")
	scope := dateStamp + "/" + cfg.Region + "/s3/aws4_request"
	expect := hmacSHA256Hex(signingKey(cfg.SecretKey, dateStamp, cfg.Region),
		[]byte(stringToSign(amzDate.Format("20060102T150405Z"), scope, canonical)))
	if q.Get("X-Amz-Signature") != expect {
		t.Fatalf("signature = %q, independently computed %q", q.Get("X-Amz-Signature"), expect)
	}
}
