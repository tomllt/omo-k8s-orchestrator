package objstore

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// AWS Signature Version 4 constants (S3 service, "aws4_request" terminal scope).
const (
	sigv4Algorithm  = "AWS4-HMAC-SHA256"
	unsignedPayload = "UNSIGNED-PAYLOAD"
	amzTimeFormat   = "20060102T150405Z"
	amzDateFormat   = "20060102"
	s3Service       = "s3"
	aws4Request     = "aws4_request"
)

// metaSHA256Header is the S3 user metadata header carrying the object's
// hex SHA-256 so HeadObject can report a real digest for integrity checks.
const metaSHA256Header = "X-Amz-Meta-Sha256"

// queryPair is one raw (unencoded) query parameter used to build canonical query strings.
type queryPair struct {
	key, value string
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}

func hmacSHA256Hex(key, data []byte) string {
	return hex.EncodeToString(hmacSHA256(key, data))
}

// signingKey derives the SigV4 signing key: HMAC(HMAC(HMAC("AWS4"+secret, date), region), service, "aws4_request").
func signingKey(secret, dateStamp, region string) []byte {
	k := hmacSHA256([]byte("AWS4"+secret), []byte(dateStamp))
	k = hmacSHA256(k, []byte(region))
	k = hmacSHA256(k, []byte(s3Service))
	return hmacSHA256(k, []byte(aws4Request))
}

// credential returns the SigV4 credential scope string for a given date.
func (c Config) credential(dateStamp string) string {
	return strings.Join([]string{c.AccessKey, dateStamp, c.Region, s3Service, aws4Request}, "/")
}

// uriEscape percent-encodes everything but the RFC 3986 unreserved characters,
// optionally leaving "/" unescaped. Output is uppercase hex, as SigV4 requires.
func uriEscape(s string, encodeSlash bool) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9'),
			c == '-', c == '_', c == '.', c == '~':
			b.WriteByte(c)
		case c == '/' && !encodeSlash:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// canonicalURI encodes a decoded URL path segment by segment, keeping "/" separators.
func canonicalURI(path string) string {
	if path == "" {
		return "/"
	}
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = uriEscape(s, false)
	}
	return strings.Join(segs, "/")
}

// queryPairs flattens url.Values (plus extra parameters) into raw pairs.
func queryPairs(v url.Values, extra []queryPair) []queryPair {
	pairs := make([]queryPair, 0, len(v)+len(extra))
	for k, vals := range v {
		if k == "X-Amz-Signature" {
			continue
		}
		for _, val := range vals {
			pairs = append(pairs, queryPair{k, val})
		}
	}
	return append(pairs, extra...)
}

// canonicalQueryString sorts pairs by key then value and renders key=value pairs
// joined by "&", using strict SigV4 encoding.
func canonicalQueryString(pairs []queryPair) string {
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].key != pairs[j].key {
			return pairs[i].key < pairs[j].key
		}
		return pairs[i].value < pairs[j].value
	})
	parts := make([]string, len(pairs))
	for i, p := range pairs {
		parts[i] = uriEscape(p.key, true) + "=" + uriEscape(p.value, true)
	}
	return strings.Join(parts, "&")
}

// signedHeaders lists the host header and every x-amz-* header on the request
// (lowercase, sorted) and renders the canonical header block.
func signedHeaders(h http.Header, host string) (canonical, names string) {
	values := map[string][]string{"host": {strings.TrimSpace(host)}}
	for name, vals := range h {
		lower := strings.ToLower(name)
		if !strings.HasPrefix(lower, "x-amz-") || lower == "x-amz-signature" {
			continue
		}
		for _, v := range vals {
			values[lower] = append(values[lower], strings.TrimSpace(v))
		}
	}
	ordered := make([]string, 0, len(values))
	for name := range values {
		ordered = append(ordered, name)
	}
	sort.Strings(ordered)
	var b strings.Builder
	for _, name := range ordered {
		b.WriteString(name)
		b.WriteString(":")
		b.WriteString(strings.Join(values[name], ","))
		b.WriteString("\n")
	}
	return b.String(), strings.Join(ordered, ";")
}

func stringToSign(amzDate, scope, canonicalRequest string) string {
	return strings.Join([]string{sigv4Algorithm, amzDate, scope, sha256Hex([]byte(canonicalRequest))}, "\n")
}

// requestHost returns the Host header value the client will send for req.
func requestHost(req *http.Request) string {
	if req.Host != "" {
		return req.Host
	}
	return req.URL.Host
}

// signRequest adds X-Amz-Date, X-Amz-Content-Sha256 and a SigV4 Authorization
// header to req. The payload hash is the SHA-256 of body (empty body -> sha256("").
func signRequest(req *http.Request, body []byte, cfg Config, now time.Time) {
	now = now.UTC()
	amzDate := now.Format(amzTimeFormat)
	dateStamp := now.Format(amzDateFormat)

	payloadHash := sha256Hex(body)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	canonicalHeaders, signed := signedHeaders(req.Header, requestHost(req))
	canonicalRequest := strings.Join([]string{
		req.Method,
		canonicalURI(req.URL.Path),
		canonicalQueryString(queryPairs(req.URL.Query(), nil)),
		canonicalHeaders,
		signed,
		payloadHash,
	}, "\n")

	scope := dateStamp + "/" + cfg.Region + "/" + s3Service + "/" + aws4Request
	signature := hmacSHA256Hex(signingKey(cfg.SecretKey, dateStamp, cfg.Region), []byte(stringToSign(amzDate, scope, canonicalRequest)))
	req.Header.Set("Authorization", fmt.Sprintf("%s Credential=%s, SignedHeaders=%s, Signature=%s",
		sigv4Algorithm, cfg.credential(dateStamp), signed, signature))
}

// presignURL returns rawURL with the SigV4 query parameters
// (X-Amz-Algorithm, X-Amz-Credential, X-Amz-Date, X-Amz-Expires, X-Amz-SignedHeaders, X-Amz-Signature)
// appended. The payload hash is UNSIGNED-PAYLOAD.
func presignURL(method, rawURL string, cfg Config, ttl time.Duration, now time.Time) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("objstore: parse url %q: %w", rawURL, err)
	}
	if u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("objstore: url %q lacks scheme/host", rawURL)
	}
	now = now.UTC()
	amzDate := now.Format(amzTimeFormat)
	dateStamp := now.Format(amzDateFormat)

	expires := int64(ttl / time.Second)
	if ttl > 0 && expires == 0 {
		expires = 1
	}
	pairs := queryPairs(u.Query(), []queryPair{
		{"X-Amz-Algorithm", sigv4Algorithm},
		{"X-Amz-Credential", cfg.credential(dateStamp)},
		{"X-Amz-Date", amzDate},
		{"X-Amz-Expires", strconv.FormatInt(expires, 10)},
		{"X-Amz-SignedHeaders", "host"},
	})
	query := canonicalQueryString(pairs)
	canonicalRequest := strings.Join([]string{
		method,
		canonicalURI(u.Path),
		query,
		"host:" + u.Host + "\n",
		"host",
		unsignedPayload,
	}, "\n")

	scope := dateStamp + "/" + cfg.Region + "/" + s3Service + "/" + aws4Request
	signature := hmacSHA256Hex(signingKey(cfg.SecretKey, dateStamp, cfg.Region), []byte(stringToSign(amzDate, scope, canonicalRequest)))

	// Pin RawPath to the strict SigV4 encoding so the sent path equals the canonical one.
	u.RawPath = canonicalURI(u.Path)
	u.RawQuery = query + "&X-Amz-Signature=" + signature
	return u.String(), nil
}
