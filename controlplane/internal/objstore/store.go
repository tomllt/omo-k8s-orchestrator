// Package objstore implements api.ObjectStore against S3-compatible object
// storage (S3, MinIO, etc.) using only net/http and an in-house SigV4 signer,
// so the controlplane needs no additional Go dependencies.
package objstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
)

// Config describes an S3-compatible endpoint and its credentials.
type Config struct {
	Endpoint  string // base URL, e.g. "http://minio.minio.svc:9000" (no scheme -> http://)
	Bucket    string
	Region    string
	AccessKey string
	SecretKey string
	PathStyle bool // true -> endpoint/bucket/key, false -> bucket.endpoint/key
}

// DefaultRegion is used when S3_REGION is unset.
const DefaultRegion = "us-east-1"

const (
	defaultPresignTTL = 5 * time.Minute
	maxPresignTTL     = 7 * 24 * time.Hour // S3 rejects presigned URLs longer than 7 days
	maxErrorBodyBytes = 512
)

// ConfigFromEnv builds a Config from S3_ENDPOINT, S3_BUCKET, S3_REGION (default us-east-1),
// S3_ACCESS_KEY, S3_SECRET_KEY and S3_PATH_STYLE (default true). ok is false when endpoint,
// bucket or either key is missing.
func ConfigFromEnv() (Config, bool) {
	cfg := Config{
		Endpoint:  strings.TrimSpace(os.Getenv("S3_ENDPOINT")),
		Bucket:    strings.TrimSpace(os.Getenv("S3_BUCKET")),
		Region:    strings.TrimSpace(os.Getenv("S3_REGION")),
		AccessKey: os.Getenv("S3_ACCESS_KEY"),
		SecretKey: os.Getenv("S3_SECRET_KEY"),
		PathStyle: envBool("S3_PATH_STYLE", true),
	}
	if cfg.Region == "" {
		cfg.Region = DefaultRegion
	}
	ok := cfg.Endpoint != "" && cfg.Bucket != "" && cfg.AccessKey != "" && cfg.SecretKey != ""
	return cfg, ok
}

func envBool(key string, def bool) bool {
	raw := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if raw == "" {
		return def
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return def
	}
	return v
}

// Store is an S3-backed api.ObjectStore.
type Store struct {
	cfg      Config
	endpoint *url.URL
	client   *http.Client
}

var _ api.ObjectStore = (*Store)(nil)

// New validates cfg and returns a Store. Endpoint may be given without a scheme
// (http:// is assumed).
func New(cfg Config) (*Store, error) {
	cfg.Endpoint = strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	cfg.Bucket = strings.Trim(strings.TrimSpace(cfg.Bucket), "/")
	if cfg.Endpoint == "" || cfg.Bucket == "" || cfg.AccessKey == "" || cfg.SecretKey == "" {
		return nil, errors.New("objstore: endpoint, bucket, access key and secret key are required")
	}
	if cfg.Region == "" {
		cfg.Region = DefaultRegion
	}
	if !strings.Contains(cfg.Endpoint, "://") {
		cfg.Endpoint = "http://" + cfg.Endpoint
	}
	endpoint, err := url.Parse(cfg.Endpoint)
	if err != nil || endpoint.Scheme == "" || endpoint.Host == "" {
		return nil, fmt.Errorf("objstore: invalid endpoint %q", cfg.Endpoint)
	}
	return &Store{cfg: cfg, endpoint: endpoint, client: &http.Client{}}, nil
}

// objectURL builds the request URL for key.
func (s *Store) objectURL(key string) (*url.URL, error) {
	clean := strings.TrimLeft(key, "/")
	if clean == "" || strings.Contains(clean, "..") {
		return nil, fmt.Errorf("objstore: invalid object key %q", key)
	}
	u := *s.endpoint
	u.RawQuery, u.Fragment = "", ""
	if s.cfg.PathStyle {
		u.Path = "/" + s.cfg.Bucket + "/" + clean
	} else {
		u.Host = s.cfg.Bucket + "." + s.endpoint.Host
		u.Path = "/" + clean
	}
	// Pin the strict encoding so the sent path matches the signed canonical path.
	u.RawPath = canonicalURI(u.Path)
	return &u, nil
}

func (s *Store) do(ctx context.Context, method string, key string, body []byte, setHeaders func(http.Header)) (*http.Response, error) {
	u, err := s.objectURL(key)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("objstore: build %s request for %q: %w", method, key, err)
	}
	if setHeaders != nil {
		setHeaders(req.Header)
	}
	signRequest(req, body, s.cfg, time.Now())

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("objstore: %s %q: %w", method, key, err)
	}
	return resp, nil
}

func (s *Store) closeBody(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyBytes))
	_ = resp.Body.Close()
}

// statusError renders a non-2xx S3 response as an error with a bounded body excerpt.
func statusError(resp *http.Response, method, key string) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	_ = resp.Body.Close()
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		return fmt.Errorf("objstore: %s %q: unexpected status %d", method, key, resp.StatusCode)
	}
	return fmt.Errorf("objstore: %s %q: unexpected status %d: %s", method, key, resp.StatusCode, msg)
}

// PutObject uploads data to key after verifying data matches expectedSHA256 (when non-empty);
// a mismatch returns an error wrapping api.ErrArtifactDigestCheck before any request is sent.
func (s *Store) PutObject(ctx context.Context, key string, data []byte, expectedSHA256 string) (api.ObjectMeta, error) {
	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	if expectedSHA256 != "" && !strings.EqualFold(expectedSHA256, actual) {
		return api.ObjectMeta{}, fmt.Errorf("%w: key %s sha256 %s, expected %s", api.ErrArtifactDigestCheck, key, actual, expectedSHA256)
	}

	resp, err := s.do(ctx, http.MethodPut, key, data, func(h http.Header) {
		h.Set("Content-Type", "application/octet-stream")
		h.Set(metaSHA256Header, actual)
	})
	if err != nil {
		return api.ObjectMeta{}, err
	}
	defer s.closeBody(resp)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return api.ObjectMeta{}, statusError(resp, http.MethodPut, key)
	}
	return api.ObjectMeta{Key: key, Bytes: int64(len(data)), SHA256: actual}, nil
}

// HeadObject returns size and SHA-256 metadata for key. A missing key yields (zero, false, nil).
func (s *Store) HeadObject(ctx context.Context, key string) (api.ObjectMeta, bool, error) {
	resp, err := s.do(ctx, http.MethodHead, key, nil, nil)
	if err != nil {
		return api.ObjectMeta{}, false, err
	}
	defer s.closeBody(resp)
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return api.ObjectMeta{}, false, nil
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return api.ObjectMeta{}, false, statusError(resp, http.MethodHead, key)
	}
	return api.ObjectMeta{
		Key:    key,
		Bytes:  resp.ContentLength,
		SHA256: strings.ToLower(strings.TrimSpace(resp.Header.Get(metaSHA256Header))),
	}, true, nil
}

// PresignGet returns a SigV4 presigned GET URL for key valid for ttl.
func (s *Store) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, time.Time, error) {
	if err := ctx.Err(); err != nil {
		return "", time.Time{}, err
	}
	if ttl <= 0 {
		ttl = defaultPresignTTL
	}
	if ttl > maxPresignTTL {
		ttl = maxPresignTTL
	}
	u, err := s.objectURL(key)
	if err != nil {
		return "", time.Time{}, err
	}
	now := time.Now().UTC()
	signed, err := presignURL(http.MethodGet, u.String(), s.cfg, ttl, now)
	if err != nil {
		return "", time.Time{}, err
	}
	return signed, now.Add(ttl), nil
}
