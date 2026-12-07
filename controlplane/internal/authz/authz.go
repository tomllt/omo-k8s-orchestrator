package authz

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/contract"
)

const (
	argonMemory       uint32 = 16 * 1024 // 16 MiB (fast in unit tests while genuine Argon2id)
	argonTime         uint32 = 1
	argonThreads      uint8  = 2
	argonKeyLen       uint32 = 32
	defaultAccessTTL         = 15 * time.Minute
	defaultRefreshTTL        = 30 * 24 * time.Hour
	defaultIssuer            = "omo-controlplane"
	defaultAudience          = "omo-api"
	defaultClockSkew         = 30 * time.Second

	// MinSigningSecretBytes is the shortest SigningSecret accepted when
	// Config.RequireSecret is set. An HS256 key should be at least as long as
	// the hash output (256 bits) so the signature cannot be brute-forced from
	// a handful of candidate short secrets.
	MinSigningSecretBytes = 32
)

// Signing-secret startup gates. They are sentinel values so callers can tell
// a missing secret from a weak one with errors.Is.
var (
	ErrSigningSecretRequired = errors.New("authz: SigningSecret is required when RequireSecret is set")
	ErrSigningSecretTooShort = fmt.Errorf("authz: SigningSecret must be at least %d bytes when RequireSecret is set", MinSigningSecretBytes)
)

// devSigningSecret is the fallback used when RequireSecret is unset and no
// SigningSecret is given. It is published in this source, so it only ever
// signs development and test tokens; production refuses to start on it.
const devSigningSecret = "omo-dev-signing-secret-32-bytes!!"

type actorCtxKey struct{}

// Actor is the authenticated principal injected by JWT middleware (Task 134).
type Actor struct {
	UserID          string
	Email           string
	Role            string
	IsPlatformAdmin bool
	JTI             string
	SID             string
}

// WithActor attaches Actor to ctx.
func WithActor(ctx context.Context, a Actor) context.Context {
	return context.WithValue(ctx, actorCtxKey{}, a)
}

// ActorFrom extracts Actor from ctx.
func ActorFrom(ctx context.Context) (Actor, bool) {
	a, ok := ctx.Value(actorCtxKey{}).(Actor)
	if !ok || a.UserID == "" {
		return Actor{}, false
	}
	return a, true
}

// HashPassword hashes plaintext using Argon2id with a random 16-byte salt in PHC string format (Task 43).
func HashPassword(password string) (string, error) {
	if len(password) == 0 {
		return "", errors.New("authz: empty password")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	), nil
}

// VerifyPassword verifies a plaintext password against a stored Argon2id PHC hash in constant time.
func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var mem, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &t, &p); err != nil {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false
	}
	actual := argon2.IDKey([]byte(password), salt, t, mem, p, uint32(len(expected)))
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

// CreateUser inserts a user storing ONLY the Argon2id hash (Task 43).
func CreateUser(ctx context.Context, db *sql.DB, id, email, password string) error {
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `
		INSERT INTO users (id, email, password_hash, status)
		VALUES (?, ?, ?, 'active')`, id, strings.ToLower(strings.TrimSpace(email)), hash)
	return err
}

// UpdatePassword replaces a user's password with a fresh Argon2id hash (Task 43).
func UpdatePassword(ctx context.Context, db *sql.DB, userID, newPassword string) error {
	hash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, hash, userID)
	return err
}

// Claims is the JWT payload signed by the control plane (Tasks 132, 134).
type Claims struct {
	Sub   string `json:"sub"`
	Email string `json:"email"`
	Role  string `json:"role"`
	Iss   string `json:"iss"`
	Aud   string `json:"aud"`
	JTI   string `json:"jti"`
	SID   string `json:"sid,omitempty"`
	IAT   int64  `json:"iat"`
	NBF   int64  `json:"nbf"`
	EXP   int64  `json:"exp"`
}

type failBucket struct {
	failures  int
	blockedAt time.Time
	backoff   time.Duration
}

// Config configures the AuthZ service.
type Config struct {
	PlatformAdminIDs map[string]bool
	// SigningSecret is the HS256 key. When RequireSecret is set it must be
	// present and at least MinSigningSecretBytes long, or NewService fails.
	SigningSecret []byte
	RequireSecret bool
	AccessTTL     time.Duration
	// RefreshTTL bounds the lifetime of a refresh token; zero or negative
	// means 30 days.
	RefreshTTL  time.Duration
	Issuer      string
	Audience    string
	ClockSkew   time.Duration
	MaxFailures int
	// TrustedProxy opts in to X-Forwarded-For only when the immediate proxy
	// appends the connecting client's IP as the final entry.
	TrustedProxy bool
	Now          func() time.Time
}

// Service implements login, refresh rotation, logout revocation, /me, rate limiting, and JWT middleware.
type Service struct {
	db           *sql.DB
	adminIDs     map[string]bool
	secret       []byte
	accessTTL    time.Duration
	refreshTTL   time.Duration
	issuer       string
	audience     string
	clockSkew    time.Duration
	maxFailures  int
	trustedProxy bool
	nowFn        func() time.Time
	dummyHash    string

	mu          sync.Mutex
	revokedJTIs map[string]bool // Local access-token revocation; refresh state lives in users.
	failLimits  map[string]*failBucket
}

// NewService creates an AuthZ Service. With Config.RequireSecret set it
// returns ErrSigningSecretRequired for an absent secret and
// ErrSigningSecretTooShort for one shorter than MinSigningSecretBytes; any
// other environment (RequireSecret unset) falls back to the published
// development secret so tests and local runs need no configuration.
func NewService(db *sql.DB, cfg Config) (*Service, error) {
	if cfg.RequireSecret {
		if len(cfg.SigningSecret) == 0 {
			return nil, ErrSigningSecretRequired
		}
		if len(cfg.SigningSecret) < MinSigningSecretBytes {
			return nil, ErrSigningSecretTooShort
		}
	}
	if len(cfg.SigningSecret) == 0 {
		cfg.SigningSecret = []byte(devSigningSecret)
	}
	if cfg.AccessTTL <= 0 || cfg.AccessTTL > 30*time.Minute {
		cfg.AccessTTL = defaultAccessTTL
	}
	if cfg.RefreshTTL <= 0 {
		cfg.RefreshTTL = defaultRefreshTTL
	}
	if cfg.Issuer == "" {
		cfg.Issuer = defaultIssuer
	}
	if cfg.Audience == "" {
		cfg.Audience = defaultAudience
	}
	if cfg.ClockSkew <= 0 {
		cfg.ClockSkew = defaultClockSkew
	}
	if cfg.MaxFailures <= 0 {
		cfg.MaxFailures = 3
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	dummy, _ := HashPassword("dummy-constant-time-password")
	return &Service{
		db:           db,
		adminIDs:     cfg.PlatformAdminIDs,
		secret:       cfg.SigningSecret,
		accessTTL:    cfg.AccessTTL,
		refreshTTL:   cfg.RefreshTTL,
		issuer:       cfg.Issuer,
		audience:     cfg.Audience,
		clockSkew:    cfg.ClockSkew,
		maxFailures:  cfg.MaxFailures,
		trustedProxy: cfg.TrustedProxy,
		nowFn:        cfg.Now,
		dummyHash:    dummy,
		revokedJTIs:  make(map[string]bool),
		failLimits:   make(map[string]*failBucket),
	}, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Service) SignJWT(c Claims) (string, error) {
	headerJSON, _ := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	payloadJSON, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	h := base64.RawURLEncoding.EncodeToString(headerJSON)
	p := base64.RawURLEncoding.EncodeToString(payloadJSON)
	signingInput := h + "." + p
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(signingInput))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return signingInput + "." + sig, nil
}

func (s *Service) VerifyJWT(token string) (Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Claims{}, errors.New("malformed jwt")
	}
	signingInput := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(signingInput))
	wantSig := mac.Sum(nil)
	gotSig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || subtle.ConstantTimeCompare(gotSig, wantSig) != 1 {
		return Claims{}, errors.New("invalid signature")
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Claims{}, errors.New("invalid payload encoding")
	}
	var c Claims
	if err := json.Unmarshal(payloadBytes, &c); err != nil {
		return Claims{}, errors.New("invalid claims json")
	}
	now := s.nowFn().Unix()
	skew := int64(s.clockSkew.Seconds())
	if c.Iss != s.issuer || c.Aud != s.audience {
		return Claims{}, errors.New("invalid iss or aud")
	}
	if c.EXP <= now-skew {
		return Claims{}, errors.New("token expired")
	}
	if c.NBF > now+skew {
		return Claims{}, errors.New("token not yet valid")
	}
	s.mu.Lock()
	revoked := s.revokedJTIs[c.JTI]
	s.mu.Unlock()
	if revoked {
		return Claims{}, errors.New("token revoked")
	}
	return c, nil
}

func writeAuthError(w http.ResponseWriter, code contract.ErrorCode, msg string) {
	def, ok := contract.ErrorDefinitionFor(code)
	status := http.StatusInternalServerError
	if ok {
		status = def.HTTP
	}
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="omo-controlplane"`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"code":    string(code),
			"message": msg,
		},
	})
}

func hashRefreshToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Service) issueAccessToken(now time.Time, userID, email, sid string, isAdmin bool) (accessToken string, exp time.Time) {
	exp = now.Add(s.accessTTL)
	role := "member"
	if isAdmin {
		role = "platform_admin"
	}
	jti := "jti_" + randomHex(12)
	accessToken, _ = s.SignJWT(Claims{
		Sub:   userID,
		Email: email,
		Role:  role,
		Iss:   s.issuer,
		Aud:   s.audience,
		JTI:   jti,
		SID:   sid,
		IAT:   now.Unix(),
		NBF:   now.Unix(),
		EXP:   exp.Unix(),
	})
	return accessToken, exp
}

// The token carries its session ID for binding and 256 random bits for secrecy.
// Clients treat the whole value as opaque.
func newRefreshToken(sid string) string {
	return "rft_" + sid + "." + randomHex(32)
}

const clearRefreshSessionSQL = `
	UPDATE users SET refresh_token_hash = NULL, refresh_token_sid = NULL,
	       refresh_token_expires_at = NULL, refresh_token_rotated_at = NULL
	WHERE id = ? AND refresh_token_sid = ?`

func writeInternalError(w http.ResponseWriter, msg string) {
	writeAuthError(w, "internal_error", msg)
}

func (s *Service) recordAuthFailureAudit(ctx context.Context, email, ip, reason string) {
	detail, _ := json.Marshal(map[string]any{"email": email, "ip": ip, "reason": reason})
	_, _ = s.db.ExecContext(ctx, `
		INSERT INTO audit_log (actor, actor_role, action, outcome, at, detail)
		VALUES (?, 'anonymous', 'auth_login_failed', 'rejected', ?, ?)`,
		email, s.nowFn().Format(time.RFC3339Nano), string(detail),
	)
}

// HandleLogin serves POST /api/v1/auth/login (Tasks 132, 135).
func (s *Service) HandleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAuthError(w, contract.CodeMethodNotAllowed, "Method not allowed")
		return
	}
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAuthError(w, contract.CodeInvalidRequest, "Invalid JSON")
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	ip := r.RemoteAddr
	if host, _, err := net.SplitHostPort(ip); err == nil {
		ip = host
	}
	if s.trustedProxy {
		if values := r.Header.Values("X-Forwarded-For"); len(values) > 0 {
			last := values[len(values)-1]
			last = last[strings.LastIndexByte(last, ',')+1:]
			if forwarded := net.ParseIP(strings.TrimSpace(last)); forwarded != nil {
				ip = forwarded.String()
			}
		}
	}
	limitKey := ip + "|" + email

	now := s.nowFn()
	s.mu.Lock()
	b, hasBucket := s.failLimits[limitKey]
	if hasBucket && b.failures >= s.maxFailures && now.Before(b.blockedAt.Add(b.backoff)) {
		s.mu.Unlock()
		s.recordAuthFailureAudit(r.Context(), email, ip, "rate_limited")
		writeAuthError(w, contract.CodeRateLimited, "Too many failed login attempts")
		return
	}
	s.mu.Unlock()

	var userID, hash, userStatus string
	err := s.db.QueryRowContext(r.Context(), `
		SELECT id, password_hash, status
		FROM users WHERE email = ?`, email).Scan(&userID, &hash, &userStatus)

	isAdmin := s.adminIDs != nil && s.adminIDs[userID]
	valid := false
	if err != nil {
		// Run dummy argon2id verification so unknown email has same timing as wrong password.
		_ = VerifyPassword(req.Password, s.dummyHash)
	} else if userStatus == "active" {
		valid = VerifyPassword(req.Password, hash)
	}

	if !valid {
		s.mu.Lock()
		if b == nil {
			b = &failBucket{}
			s.failLimits[limitKey] = b
		}
		b.failures++
		if b.failures >= s.maxFailures {
			b.blockedAt = now
			if b.backoff == 0 {
				b.backoff = 30 * time.Second
			} else if b.backoff < 15*time.Minute {
				b.backoff *= 2
			}
		}
		s.mu.Unlock()
		s.recordAuthFailureAudit(r.Context(), email, ip, "invalid_credentials")
		writeAuthError(w, contract.CodeUnauthenticated, "Invalid email or password")
		return
	}

	// Success clears failure counter.
	s.mu.Lock()
	delete(s.failLimits, limitKey)
	s.mu.Unlock()

	sid := "sid_" + randomHex(12)
	refresh := newRefreshToken(sid)
	now = s.nowFn().UTC()
	err = s.db.QueryRowContext(r.Context(), `
		UPDATE users SET refresh_token_hash = ?, refresh_token_sid = ?,
		       refresh_token_expires_at = ?, refresh_token_rotated_at = ?
		WHERE id = ? AND status = 'active' RETURNING id`,
		hashRefreshToken(refresh), sid, now.Add(s.refreshTTL).Format(time.RFC3339Nano),
		now.Format(time.RFC3339Nano), userID,
	).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		writeAuthError(w, contract.CodeUnauthenticated, "Invalid email or password")
		return
	}
	if err != nil {
		writeInternalError(w, "Unable to persist session")
		return
	}
	access, exp := s.issueAccessToken(now, userID, email, sid, isAdmin)
	writeTokenPair(w, access, refresh, exp)
}

func writeTokenPair(w http.ResponseWriter, access, refresh string, exp time.Time) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"accessToken":  access,
		"refreshToken": refresh,
		"expiresAt":    exp.Format(time.RFC3339),
	})
}

// HandleRefresh serves POST /api/v1/auth/refresh (Task 133).
func (s *Service) HandleRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAuthError(w, contract.CodeMethodNotAllowed, "Method not allowed")
		return
	}
	var req struct {
		RefreshToken string `json:"refreshToken"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.RefreshToken == "" {
		writeAuthError(w, contract.CodeUnauthenticated, "Invalid refresh token")
		return
	}

	invalid := func() {
		writeAuthError(w, contract.CodeUnauthenticated, "Refresh token invalid or already used")
	}
	ctx := r.Context()
	hash := hashRefreshToken(req.RefreshToken)
	var userID, email string
	var rowSID, expiresAt sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT id, refresh_token_sid, refresh_token_expires_at
		FROM users WHERE refresh_token_hash = ? AND status = 'active'`, hash).
		Scan(&userID, &rowSID, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		invalid()
		return
	}
	if err != nil {
		writeInternalError(w, "Unable to read session")
		return
	}
	prefix, _, ok := strings.Cut(req.RefreshToken, ".")
	sid := rowSID.String
	if !ok || sid == "" || prefix != "rft_"+sid {
		invalid()
		return
	}
	now := s.nowFn().UTC()
	deadline, err := time.Parse(time.RFC3339Nano, expiresAt.String)
	if err != nil || !now.Before(deadline) {
		if _, err := s.db.ExecContext(ctx, clearRefreshSessionSQL+` AND refresh_token_hash = ?`, userID, sid, hash); err != nil {
			writeInternalError(w, "Unable to clear expired session")
			return
		}
		invalid()
		return
	}

	// Replace the hash atomically so a concurrent refresh, logout, or new
	// login cannot be overwritten. Rotation does not extend the deadline.
	refresh := newRefreshToken(sid)
	err = s.db.QueryRowContext(ctx, `
		UPDATE users SET refresh_token_hash = ?, refresh_token_rotated_at = ?
		WHERE id = ? AND refresh_token_sid = ? AND refresh_token_hash = ?
		      AND status = 'active'
		RETURNING email`, hashRefreshToken(refresh), now.Format(time.RFC3339Nano), userID, sid, hash).
		Scan(&email)
	if errors.Is(err, sql.ErrNoRows) {
		invalid()
		return
	}
	if err != nil {
		writeInternalError(w, "Unable to rotate session")
		return
	}
	access, exp := s.issueAccessToken(now, userID, email, sid, s.adminIDs[userID])
	writeTokenPair(w, access, refresh, exp)
}

// HandleLogout serves POST /api/v1/auth/logout (Task 180).
func (s *Service) HandleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAuthError(w, contract.CodeMethodNotAllowed, "Method not allowed")
		return
	}
	actor, ok := ActorFrom(r.Context())
	if !ok {
		writeAuthError(w, contract.CodeUnauthenticated, "Authentication required")
		return
	}
	// The refresh token outlives the access JWT, so the session is ended in
	// the database. An older JWT cannot clear a newer login's session.
	if actor.SID != "" {
		if _, err := s.db.ExecContext(r.Context(), clearRefreshSessionSQL, actor.UserID, actor.SID); err != nil {
			writeInternalError(w, "Unable to complete logout")
			return
		}
	}
	s.mu.Lock()
	s.revokedJTIs[actor.JTI] = true
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{"loggedOut": true})
}

// HandleMe serves GET /api/v1/auth/me (Task 181).
func (s *Service) HandleMe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAuthError(w, contract.CodeMethodNotAllowed, "Method not allowed")
		return
	}
	actor, ok := ActorFrom(r.Context())
	if !ok {
		writeAuthError(w, contract.CodeUnauthenticated, "Authentication required")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"userId":          actor.UserID,
		"email":           actor.Email,
		"role":            actor.Role,
		"isPlatformAdmin": actor.IsPlatformAdmin,
	})
}

// Middleware enforces JWT auth on all routes except login, refresh, /healthz, /readyz (Tasks 134, 136).
func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/login", "/api/v1/auth/refresh", "/healthz", "/readyz":
			next.ServeHTTP(w, r)
			return
		}

		authHeader := r.Header.Get("Authorization")
		if !strings.HasPrefix(authHeader, "Bearer ") {
			writeAuthError(w, contract.CodeUnauthenticated, "Bearer token required")
			return
		}
		rawTok := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
		claims, err := s.VerifyJWT(rawTok)
		if err != nil {
			writeAuthError(w, contract.CodeUnauthenticated, "Invalid or expired token")
			return
		}
		actor := Actor{
			UserID:          claims.Sub,
			Email:           claims.Email,
			Role:            claims.Role,
			IsPlatformAdmin: claims.Role == "platform_admin",
			JTI:             claims.JTI,
			SID:             claims.SID,
		}
		next.ServeHTTP(w, r.WithContext(WithActor(r.Context(), actor)))
	})
}

// ServeAuthMux returns an http.Handler mounting the 4 auth endpoints behind Middleware.
func (s *Service) ServeAuthMux(protected http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/auth/login", s.HandleLogin)
	mux.HandleFunc("/api/v1/auth/refresh", s.HandleRefresh)
	mux.HandleFunc("/api/v1/auth/logout", s.HandleLogout)
	mux.HandleFunc("/api/v1/auth/me", s.HandleMe)
	if protected != nil {
		mux.Handle("/", protected)
	}
	return s.Middleware(mux)
}

// RequireAdmin returns 403 forbidden without leaking resource existence if caller is not platform_admin (Task 136).
func RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, ok := ActorFrom(r.Context())
		if !ok {
			writeAuthError(w, contract.CodeUnauthenticated, "Authentication required")
			return
		}
		if !actor.IsPlatformAdmin {
			writeAuthError(w, contract.CodeForbidden, "Forbidden")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ParseStatusCode helper (unused externally, keeps strconv imported cleanly).
var _ = strconv.Itoa
