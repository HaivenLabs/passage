package passage

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

const sessionCookie = "passage_session"
const csrfCookie = "passage_csrf"

var dummyPasswordHash = func() string {
	h, _ := bcrypt.GenerateFromPassword([]byte("passage-dummy-password"), 12)
	return string(h)
}()

var generatePasswordHash = bcrypt.GenerateFromPassword

type Config struct {
	Environment                  string
	Issuer                       string
	HostedURL                    string
	CookieDomain                 string
	SessionTTL                   time.Duration
	TokenTTL                     time.Duration
	EmailProviderName            string
	EmailProvider                EmailProvider
	EnableDevEmailAPI            bool
	RateLimiter                  RateLimiter
	RateLimitBackend             string
	IdempotencySecret            []byte
	TrustedProxyCIDRs            []string
	ApplicationCallbacks         map[string][]string
	IdentityProviders            map[string]ExternalIdentityProvider
	ApplicationIdentityProviders map[string]map[string]ExternalIdentityProvider
	ProviderConfigurationToken   string
}

type App struct {
	db                *pgxpool.Pool
	cfg               Config
	log               *slog.Logger
	private           ed25519.PrivateKey
	public            ed25519.PublicKey
	mail              *FakeEmail
	email             EmailProvider
	limiter           RateLimiter
	idempotencySecret []byte
	trustedProxies    []*net.IPNet
}

func (cfg Config) validate() error {
	if cfg.Environment != "development" && cfg.Environment != "test" && cfg.Environment != "production" {
		return errors.New("PASSAGE_ENV must be explicitly set to development, test, or production")
	}
	if cfg.EmailProviderName != "fake" && cfg.EmailProviderName != "smtp" {
		return errors.New("PASSAGE_EMAIL_PROVIDER must be explicitly set to fake or smtp")
	}
	if cfg.EmailProvider == nil {
		return errors.New("configured email provider is required")
	}
	if _, fake := cfg.EmailProvider.(*FakeEmail); fake && cfg.EmailProviderName != "fake" {
		return errors.New("FakeEmail provider requires explicit fake mode")
	}
	if cfg.RateLimitBackend != "memory" && cfg.RateLimitBackend != "postgres" {
		return errors.New("PASSAGE_RATE_LIMIT_BACKEND must be explicitly set to memory or postgres")
	}
	if cfg.Environment == "production" && cfg.RateLimitBackend != "postgres" {
		return errors.New("production requires PASSAGE_RATE_LIMIT_BACKEND=postgres")
	}
	if cfg.Environment == "production" && cfg.EmailProviderName != "smtp" {
		return errors.New("production requires PASSAGE_EMAIL_PROVIDER=smtp")
	}
	if cfg.EnableDevEmailAPI && (cfg.Environment == "production" || cfg.EmailProviderName != "fake") {
		return errors.New("PASSAGE_ENABLE_DEV_EMAIL_API is allowed only with fake email in development or test")
	}
	if cfg.Environment == "production" && len(cfg.IdempotencySecret) < 32 {
		return errors.New("PASSAGE_IDEMPOTENCY_SECRET must be at least 32 bytes in production")
	}
	if cfg.Environment == "production" && len(cfg.IdentityProviders) != 0 {
		return errors.New("production identity providers must be scoped to an application")
	}
	if cfg.Environment == "production" && len(strings.TrimSpace(cfg.ProviderConfigurationToken)) < 32 {
		return errors.New("PASSAGE_PROVIDER_CONFIGURATION_TOKEN must be at least 32 characters in production")
	}
	if _, err := parseTrustedProxies(cfg.TrustedProxyCIDRs); err != nil {
		return err
	}
	return nil
}

func New(ctx context.Context, databaseURL string, cfg Config, log *slog.Logger) (*App, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if cfg.Issuer == "" {
		cfg.Issuer = "http://localhost:8080"
	}
	if cfg.HostedURL == "" {
		cfg.HostedURL = "http://localhost:3000"
	}
	issuerURL, issuerErr := url.Parse(cfg.Issuer)
	hostedURL, hostedErr := url.Parse(cfg.HostedURL)
	if issuerErr != nil || issuerURL.Scheme == "" || issuerURL.Host == "" || hostedErr != nil || hostedURL.Scheme == "" || hostedURL.Host == "" {
		return nil, errors.New("Passage issuer and hosted URLs must be absolute")
	}
	if cfg.Environment == "production" && (issuerURL.Scheme != "https" || hostedURL.Scheme != "https") {
		return nil, errors.New("Passage issuer and hosted URLs must use https in production")
	}
	if cfg.SessionTTL == 0 {
		cfg.SessionTTL = 24 * time.Hour
	}
	if cfg.TokenTTL == 0 {
		cfg.TokenTTL = 5 * time.Minute
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err = pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		pool.Close()
		return nil, err
	}
	if encoded := os.Getenv("PASSAGE_ED25519_PRIVATE_KEY"); encoded != "" {
		raw, e := base64.RawStdEncoding.DecodeString(encoded)
		if e != nil || len(raw) != ed25519.PrivateKeySize {
			pool.Close()
			return nil, errors.New("PASSAGE_ED25519_PRIVATE_KEY must be base64 raw Ed25519 private key")
		}
		priv = ed25519.PrivateKey(raw)
		pub = priv.Public().(ed25519.PublicKey)
	} else if cfg.Environment == "production" {
		pool.Close()
		return nil, errors.New("PASSAGE_ED25519_PRIVATE_KEY is required in production")
	}
	limiter := cfg.RateLimiter
	if limiter == nil {
		if cfg.RateLimitBackend == "postgres" {
			limiter = NewPostgresRateLimiter(pool, 10, time.Minute)
		} else {
			limiter = newMemoryRateLimiter(10, time.Minute, 10_000)
		}
	}
	idempotencySecret := cfg.IdempotencySecret
	if len(idempotencySecret) == 0 {
		idempotencySecret = make([]byte, 32)
		if _, err = rand.Read(idempotencySecret); err != nil {
			pool.Close()
			return nil, err
		}
	}
	var fake *FakeEmail
	if cfg.EmailProviderName == "fake" {
		var ok bool
		fake, ok = cfg.EmailProvider.(*FakeEmail)
		if !ok {
			pool.Close()
			return nil, errors.New("fake email mode requires FakeEmail provider")
		}
	}
	trustedProxies, _ := parseTrustedProxies(cfg.TrustedProxyCIDRs)
	return &App{db: pool, cfg: cfg, log: log, private: priv, public: pub, mail: fake, email: cfg.EmailProvider, limiter: limiter, idempotencySecret: idempotencySecret, trustedProxies: trustedProxies}, nil
}
func (a *App) Close() { a.db.Close() }

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", a.health)
	mux.HandleFunc("GET /readyz", a.ready)
	mux.HandleFunc("GET /.well-known/jwks.json", a.jwks)
	mux.HandleFunc("POST /api/v1/auth/register", a.register)
	mux.HandleFunc("POST /api/v1/auth/verify-email", a.verifyEmail)
	mux.HandleFunc("POST /api/v1/auth/verification/resend", a.resendVerification)
	mux.HandleFunc("POST /api/v1/auth/login", a.login)
	mux.HandleFunc("GET /api/v1/auth/providers", a.listIdentityProviders)
	mux.HandleFunc("GET /api/v1/auth/external/{provider}/start", a.startExternalAuth)
	mux.HandleFunc("GET /api/v1/auth/external/{provider}/callback", a.finishExternalAuth)
	mux.HandleFunc("POST /api/v1/auth/logout", a.logout)
	mux.HandleFunc("POST /api/v1/auth/password-reset/request", a.resetRequest)
	mux.HandleFunc("POST /api/v1/auth/password-reset/confirm", a.resetConfirm)
	mux.HandleFunc("GET /api/v1/account", a.account)
	mux.HandleFunc("GET /api/v1/organizations", a.listOrganizations)
	mux.HandleFunc("POST /api/v1/organizations", a.createOrganization)
	mux.HandleFunc("POST /api/v1/onboarding/product-access", a.provisionProductAccess)
	mux.HandleFunc("POST /api/v1/organizations/{organization_id}/activate", a.activateOrganization)
	mux.HandleFunc("POST /api/v1/organizations/{organization_id}/members", a.addMember)
	mux.HandleFunc("GET /api/v1/products", a.listProducts)
	mux.HandleFunc("PUT /api/v1/organizations/{organization_id}/product-access/{product_key}", a.grantProduct)
	mux.HandleFunc("POST /api/v1/product-token", a.productToken)
	mux.HandleFunc("GET /api/v1/oauth/authorize", a.authorize)
	mux.HandleFunc("POST /api/v1/oauth/token", a.exchangeCode)
	mux.HandleFunc("PUT /api/v1/internal/applications/{client_id}/identity-providers/{provider}", a.configureIdentityProvider)
	if a.cfg.EnableDevEmailAPI && (a.cfg.Environment == "development" || a.cfg.Environment == "test") && a.cfg.EmailProviderName == "fake" {
		mux.HandleFunc("GET /api/v1/dev/emails", a.devEmails)
	}
	return a.middleware(mux)
}

type apiError struct {
	Code          string            `json:"code"`
	Message       string            `json:"message"`
	CorrelationID string            `json:"correlation_id"`
	FieldErrors   map[string]string `json:"field_errors,omitempty"`
}

func requestID(r *http.Request) string { return r.Header.Get("X-Request-ID") }
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, r *http.Request, status int, code, msg string) {
	writeJSON(w, status, apiError{Code: code, Message: msg, CorrelationID: requestID(r)})
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		fail(w, r, 400, "invalid_request", "Request body is invalid.")
		return false
	}
	return true
}

func (a *App) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if id == "" {
			id = randomToken(16)
		}
		r.Header.Set("X-Request-ID", id)
		w.Header().Set("X-Request-ID", id)
		w.Header().Set("Cache-Control", "no-store")
		start := time.Now()
		next.ServeHTTP(w, r)
		a.log.Info("http_request", "request_id", id, "method", r.Method, "path", r.URL.Path, "duration_ms", time.Since(start).Milliseconds())
	})
}
func (a *App) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]string{"status": "ok"})
}
func (a *App) ready(w http.ResponseWriter, r *http.Request) {
	ctx, c := context.WithTimeout(r.Context(), time.Second)
	defer c()
	if err := a.db.Ping(ctx); err != nil {
		fail(w, r, 503, "not_ready", "Database is unavailable.")
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ready"})
}
func (a *App) jwks(w http.ResponseWriter, r *http.Request) {
	x := base64.RawURLEncoding.EncodeToString(a.public)
	writeJSON(w, 200, map[string]any{"keys": []any{map[string]string{"kty": "OKP", "crv": "Ed25519", "use": "sig", "alg": "EdDSA", "kid": "passage-ed25519-1", "x": x}}})
}

func normalizedEmail(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	a, err := mail.ParseAddress(s)
	return s, err == nil && a.Address == s
}
func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
func hashToken(s string) []byte { h := sha256.Sum256([]byte(s)); return h[:] }
func uuid() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func (a *App) register(w http.ResponseWriter, r *http.Request) {
	if !a.allow(r, "register") {
		fail(w, r, 429, "rate_limited", "Try again later.")
		return
	}
	var in struct{ Email, Password string }
	if !decode(w, r, &in) {
		return
	}
	email, ok := normalizedEmail(in.Email)
	if !ok || len(in.Password) < 12 {
		fail(w, r, 400, "validation_failed", "Use a valid email and a password of at least 12 characters.")
		return
	}
	idem, handled := a.idempotency(w, r, base64.RawURLEncoding.EncodeToString(hashToken(email)), "auth.register", []byte(email+"\x00"+in.Password), false)
	if handled {
		return
	}
	h, err := generatePasswordHash([]byte(in.Password), 12)
	if err != nil {
		fail(w, r, 500, "internal_error", "Unable to register.")
		return
	}
	token := randomToken(32)
	uid := uuid()
	body := map[string]any{"user_id": uid, "email": email, "email_verified": false, "verification_delivery": "requested"}
	tx, err := a.db.Begin(r.Context())
	if err == nil {
		defer tx.Rollback(r.Context())
		var replay *idempotencyResponse
		replay, err = a.lockIdempotency(r.Context(), tx, idem)
		if replay != nil || errors.Is(err, errIdempotencyConflict) {
			_ = tx.Rollback(r.Context())
			writeIdempotencyResult(w, r, replay, err)
			return
		}
		if err == nil {
			_, err = tx.Exec(r.Context(), `INSERT INTO users(id,email) VALUES($1,$2)`, uid, email)
		}
		if err == nil {
			_, err = tx.Exec(r.Context(), `INSERT INTO password_credentials(user_id,password_hash) VALUES($1,$2)`, uid, string(h))
		}
		if err == nil {
			_, err = tx.Exec(r.Context(), `INSERT INTO one_time_tokens(token_hash,user_id,purpose,expires_at) VALUES($1,$2,'verify_email',now()+interval '24 hours')`, hashToken(token), uid)
		}
		if err == nil {
			err = a.record(tx, r, uid, "", "user.registered", "user", uid, "user.created", map[string]any{"user_id": uid})
		}
		if err == nil {
			err = storeIdempotency(r.Context(), tx, idem, 201, body)
		}
		if err == nil {
			err = tx.Commit(r.Context())
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "unique") {
			fail(w, r, 409, "email_exists", "An account already exists for this email.")
		} else {
			fail(w, r, 500, "internal_error", "Unable to register.")
		}
		return
	}
	if err := a.email.Deliver("verify_email", email, token); err != nil {
		a.log.Error("email_delivery_failed", "request_id", requestID(r), "kind", "verify_email")
	}
	writeJSON(w, 201, body)
}
func (a *App) verifyEmail(w http.ResponseWriter, r *http.Request) {
	if !a.allow(r, "verify_email") {
		fail(w, r, 429, "rate_limited", "Try again later.")
		return
	}
	var in struct{ Token string }
	if !decode(w, r, &in) {
		return
	}
	var uid, session, csrf string
	tx, err := a.db.Begin(r.Context())
	if err == nil {
		defer tx.Rollback(r.Context())
		err = tx.QueryRow(r.Context(), `UPDATE one_time_tokens SET used_at=now() WHERE token_hash=$1 AND purpose='verify_email' AND used_at IS NULL AND expires_at>now() RETURNING user_id`, hashToken(in.Token)).Scan(&uid)
		if err == nil {
			_, err = tx.Exec(r.Context(), `UPDATE users SET email_verified_at=COALESCE(email_verified_at,now()) WHERE id=$1`, uid)
		}
		if err == nil {
			_, err = tx.Exec(r.Context(), `UPDATE one_time_tokens SET used_at=COALESCE(used_at,now()) WHERE user_id=$1 AND purpose='verify_email'`, uid)
		}
		if err == nil {
			err = a.record(tx, r, uid, "", "user.email_verified", "user", uid, "user.email_verified", map[string]any{"user_id": uid})
		}
		if err == nil {
			session, csrf, err = a.createSession(r.Context(), tx, uid, nil)
		}
		if err == nil {
			_, err = tx.Exec(r.Context(), `INSERT INTO audit_events(actor_user_id,action,target_type,request_id) VALUES($1,'session.created','session',$2)`, uid, requestID(r))
		}
		if err == nil {
			err = tx.Commit(r.Context())
		}
	}
	if err != nil {
		fail(w, r, 400, "invalid_or_expired_token", "Verification link is invalid or expired.")
		return
	}
	a.setCookies(w, session, csrf)
	w.WriteHeader(204)
}

func (a *App) resendVerification(w http.ResponseWriter, r *http.Request) {
	if !a.allow(r, "verification_resend") {
		fail(w, r, 429, "rate_limited", "Try again later.")
		return
	}
	var in struct{ Email string }
	if !decode(w, r, &in) {
		return
	}
	email, valid := normalizedEmail(in.Email)
	if !valid {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var uid string
	if err := a.db.QueryRow(r.Context(), `SELECT id FROM users WHERE email=$1 AND email_verified_at IS NULL`, email).Scan(&uid); err != nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	token := randomToken(32)
	if _, err := a.db.Exec(r.Context(), `INSERT INTO one_time_tokens(token_hash,user_id,purpose,expires_at) VALUES($1,$2,'verify_email',now()+interval '24 hours')`, hashToken(token), uid); err != nil {
		a.log.Error("verification_token_create_failed", "request_id", requestID(r))
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if err := a.email.Deliver("verify_email", email, token); err != nil {
		a.log.Error("email_delivery_failed", "request_id", requestID(r), "kind", "verify_email_resend")
	}
	w.WriteHeader(http.StatusAccepted)
}

func (a *App) login(w http.ResponseWriter, r *http.Request) {
	if !a.allow(r, "login") {
		fail(w, r, 429, "rate_limited", "Try again later.")
		return
	}
	var in struct{ Email, Password string }
	if !decode(w, r, &in) {
		return
	}
	email, _ := normalizedEmail(in.Email)
	var uid, hash string
	var verified bool
	err := a.db.QueryRow(r.Context(), `SELECT u.id,c.password_hash,u.email_verified_at IS NOT NULL FROM users u JOIN password_credentials c ON c.user_id=u.id WHERE u.email=$1`, email).Scan(&uid, &hash, &verified)
	if err != nil {
		hash = dummyPasswordHash
	}
	passwordOK := bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) == nil
	if err != nil || !passwordOK {
		fail(w, r, 401, "invalid_credentials", "Email or password is incorrect.")
		return
	}
	if !verified {
		fail(w, r, 403, "email_not_verified", "Verify your email before signing in.")
		return
	}
	session, csrf := randomToken(32), randomToken(24)
	_, err = a.db.Exec(r.Context(), `INSERT INTO sessions(token_hash,user_id,csrf_hash,expires_at) VALUES($1,$2,$3,$4)`, hashToken(session), uid, hashToken(csrf), time.Now().Add(a.cfg.SessionTTL))
	if err != nil {
		fail(w, r, 500, "internal_error", "Unable to sign in.")
		return
	}
	_, _ = a.db.Exec(r.Context(), `INSERT INTO audit_events(actor_user_id,action,target_type,target_id,request_id) VALUES($1,'session.created','session',NULL,$2)`, uid, requestID(r))
	a.setCookies(w, session, csrf)
	writeJSON(w, 200, map[string]any{"user_id": uid, "email": email})
}
func (a *App) setCookies(w http.ResponseWriter, session, csrf string) {
	secure := a.cfg.Environment == "production"
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: session, Path: "/", Domain: a.cfg.CookieDomain, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: int(a.cfg.SessionTTL.Seconds())})
	http.SetCookie(w, &http.Cookie{Name: csrfCookie, Value: csrf, Path: "/", Domain: a.cfg.CookieDomain, HttpOnly: false, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: int(a.cfg.SessionTTL.Seconds())})
}

func (a *App) createSession(ctx context.Context, tx pgx.Tx, userID string, activeOrganization any) (session, csrf string, err error) {
	session, csrf = randomToken(32), randomToken(24)
	_, err = tx.Exec(ctx, `INSERT INTO sessions(token_hash,user_id,active_organization_id,csrf_hash,expires_at) VALUES($1,$2,$3,$4,$5)`, hashToken(session), userID, activeOrganization, hashToken(csrf), time.Now().Add(a.cfg.SessionTTL))
	return session, csrf, err
}

func (a *App) listIdentityProviders(w http.ResponseWriter, r *http.Request) {
	clientID := strings.TrimSpace(r.URL.Query().Get("client_id"))
	configured := a.cfg.ApplicationIdentityProviders[clientID]
	if configured == nil && a.cfg.Environment != "production" {
		configured = a.cfg.IdentityProviders
	}
	providers := make([]string, 0, len(configured))
	for _, name := range []string{"google", "apple", "github", "linkedin", "microsoft"} {
		provider, _ := a.identityProvider(r.Context(), clientID, name)
		if provider != nil {
			providers = append(providers, name)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": providers})
}

func (a *App) identityProvider(ctx context.Context, clientID, providerName string) (ExternalIdentityProvider, error) {
	if providers := a.cfg.ApplicationIdentityProviders[clientID]; providers != nil {
		if provider := providers[providerName]; provider != nil {
			return provider, nil
		}
	}
	if a.cfg.Environment != "production" {
		if provider := a.cfg.IdentityProviders[providerName]; provider != nil {
			return provider, nil
		}
	}
	return a.storedIdentityProvider(ctx, clientID, providerName)
}

func safeExternalReturn(value string) bool {
	return strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "//") && !strings.Contains(value, "\\")
}

func (a *App) validExternalProductReturn(ctx context.Context, value string) bool {
	if !safeExternalReturn(value) {
		return false
	}
	continuation, err := url.Parse(value)
	if err != nil || continuation.Path != "/api/v1/oauth/authorize" || continuation.Host != "" || continuation.Scheme != "" {
		return false
	}
	query := continuation.Query()
	state, challenge := query.Get("state"), query.Get("code_challenge")
	if query.Get("code_challenge_method") != "S256" || len(state) < 16 || len(state) > 512 || !validPKCE(challenge, 43, 43) {
		return false
	}
	clientID, redirectURI := query.Get("client_id"), query.Get("redirect_uri")
	registered := false
	if configured, ok := a.cfg.ApplicationCallbacks[clientID]; ok {
		for _, candidate := range configured {
			if candidate == redirectURI {
				registered = true
			}
		}
	} else if err = a.db.QueryRow(ctx, `SELECT $2=ANY(callback_uris) FROM applications WHERE client_id=$1`, clientID, redirectURI).Scan(&registered); err != nil {
		return false
	}
	return registered
}

func (a *App) startExternalAuth(w http.ResponseWriter, r *http.Request) {
	if !a.allow(r, "external_auth_start") {
		fail(w, r, 429, "rate_limited", "Try again later.")
		return
	}
	providerName := r.PathValue("provider")
	returnTo := r.URL.Query().Get("return_to")
	if !a.validExternalProductReturn(r.Context(), returnTo) {
		fail(w, r, 400, "invalid_return_to", "The sign-in return is invalid.")
		return
	}
	continuation, _ := url.Parse(returnTo)
	provider, _ := a.identityProvider(r.Context(), continuation.Query().Get("client_id"), providerName)
	if provider == nil {
		fail(w, r, 404, "provider_unavailable", "This sign-in method is unavailable.")
		return
	}
	state, nonce := randomToken(32), randomToken(32)
	_, err := a.db.Exec(r.Context(), `INSERT INTO external_auth_requests(state_hash,provider,nonce,return_to,expires_at) VALUES($1,$2,$3,$4,now()+interval '10 minutes')`, hashToken(state), providerName, nonce, returnTo)
	if err != nil {
		fail(w, r, 500, "internal_error", "Unable to start sign in.")
		return
	}
	http.Redirect(w, r, provider.AuthorizationURL(state, nonce), http.StatusFound)
}

func (a *App) finishExternalAuth(w http.ResponseWriter, r *http.Request) {
	if !a.allow(r, "external_auth_callback") {
		fail(w, r, 429, "rate_limited", "Try again later.")
		return
	}
	providerName := r.PathValue("provider")
	state, code := r.URL.Query().Get("state"), r.URL.Query().Get("code")
	var nonce, returnTo string
	err := a.db.QueryRow(r.Context(), `UPDATE external_auth_requests SET used_at=now() WHERE state_hash=$1 AND provider=$2 AND used_at IS NULL AND expires_at>now() RETURNING nonce,return_to`, hashToken(state), providerName).Scan(&nonce, &returnTo)
	if err != nil || (code == "" && r.URL.Query().Get("error") == "") {
		if expiredReturn, ok := a.consumeExpiredExternalAuthReturn(r.Context(), state, providerName); ok {
			a.externalAuthFailure(w, r, "provider_session_expired", expiredReturn)
			return
		}
		a.externalAuthFailure(w, r, "invalid_state")
		return
	}
	if r.URL.Query().Get("error") != "" {
		a.externalAuthFailure(w, r, "access_denied", returnTo)
		return
	}
	continuation, parseErr := url.Parse(returnTo)
	if parseErr != nil {
		a.externalAuthFailure(w, r, "invalid_state")
		return
	}
	provider, _ := a.identityProvider(r.Context(), continuation.Query().Get("client_id"), providerName)
	if provider == nil {
		a.externalAuthFailure(w, r, "provider_unavailable", returnTo)
		return
	}
	external, err := provider.Authenticate(r.Context(), code, nonce)
	if err != nil {
		a.log.Error("external_identity_failed", "request_id", requestID(r), "provider", providerName, "error", err)
		a.externalAuthFailure(w, r, "provider_failed", returnTo)
		return
	}
	tx, err := a.db.Begin(r.Context())
	if err != nil {
		a.externalAuthFailure(w, r, "internal_error", returnTo)
		return
	}
	defer tx.Rollback(r.Context())
	var userID string
	err = tx.QueryRow(r.Context(), `SELECT user_id FROM external_identities WHERE provider=$1 AND subject=$2 FOR UPDATE`, providerName, external.Subject).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		if continuation.Query().Get("intent") != "register" {
			// Sign in must never silently become sign up or link by email.
			_ = tx.Rollback(r.Context())
			a.externalAuthFailure(w, r, "identity_not_registered", returnTo)
			return
		}
		email, validEmail := normalizedEmail(external.Email)
		if !validEmail || !external.EmailVerified {
			_ = tx.Rollback(r.Context())
			a.externalAuthFailure(w, r, "identity_unverified", returnTo)
			return
		}
		userID = uuid()
		err = tx.QueryRow(r.Context(), `INSERT INTO users(id,email,email_verified_at) VALUES($1,$2,now()) ON CONFLICT(email) DO NOTHING RETURNING id`, userID, email).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			// A matching email is not proof that the provider subject belongs to
			// the existing account. Linking requires an authenticated account flow.
			_ = tx.Rollback(r.Context())
			a.externalAuthFailure(w, r, "identity_conflict", returnTo)
			return
		}
		if err == nil {
			_, err = tx.Exec(r.Context(), `INSERT INTO external_identities(provider,subject,user_id,email_at_link_time) VALUES($1,$2,$3,$4)`, providerName, external.Subject, userID, email)
		}
		if err == nil {
			err = a.record(tx, r, userID, "", "user.external_registered", "user", userID, "user.created", map[string]any{"user_id": userID})
		}
		if err == nil {
			err = a.record(tx, r, userID, "", "external_identity.linked", "external_identity", providerName, "external_identity.linked", map[string]any{"user_id": userID, "provider": providerName})
		}
	} else if err == nil {
		_, err = tx.Exec(r.Context(), `UPDATE external_identities SET last_authenticated_at=now() WHERE provider=$1 AND subject=$2`, providerName, external.Subject)
	}
	var activeOrganization any
	if err == nil {
		continuation, _ := url.Parse(returnTo)
		clientID := continuation.Query().Get("client_id")
		var organizationID string
		organizationErr := tx.QueryRow(r.Context(), `SELECT m.organization_id FROM organization_memberships m JOIN product_access_grants g ON g.organization_id=m.organization_id AND g.product_key=$2 WHERE m.user_id=$1 ORDER BY m.created_at LIMIT 1`, userID, clientID).Scan(&organizationID)
		if organizationErr == nil {
			activeOrganization = organizationID
		} else if !errors.Is(organizationErr, pgx.ErrNoRows) {
			err = organizationErr
		}
	}
	var session, csrf string
	if err == nil {
		session, csrf, err = a.createSession(r.Context(), tx, userID, activeOrganization)
	}
	if err == nil {
		_, err = tx.Exec(r.Context(), `INSERT INTO audit_events(actor_user_id,action,target_type,request_id,metadata) VALUES($1,'session.created','session',$2,$3)`, userID, requestID(r), fmt.Sprintf(`{"provider":%q}`, providerName))
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		a.log.Error("external_identity_commit_failed", "request_id", requestID(r), "provider", providerName, "error", err)
		a.externalAuthFailure(w, r, "internal_error", returnTo)
		return
	}
	a.setCookies(w, session, csrf)
	hosted, _ := url.Parse(a.cfg.HostedURL)
	hosted.Path = returnTo
	hosted.RawPath = ""
	// returnTo may include a query; parse it relative to preserve the complete
	// headless product authorization request without permitting another origin.
	if relative, parseErr := url.Parse(returnTo); parseErr == nil {
		hosted.Path, hosted.RawQuery = relative.Path, relative.RawQuery
	}
	http.Redirect(w, r, hosted.String(), http.StatusFound)
}

func (a *App) consumeExpiredExternalAuthReturn(ctx context.Context, state, provider string) (string, bool) {
	if state == "" {
		return "", false
	}
	var returnTo string
	err := a.db.QueryRow(ctx, `UPDATE external_auth_requests SET used_at=now() WHERE state_hash=$1 AND provider=$2 AND used_at IS NULL AND expires_at<=now() RETURNING return_to`, hashToken(state), provider).Scan(&returnTo)
	if err != nil || !a.validExternalProductReturn(ctx, returnTo) {
		return "", false
	}
	return returnTo, true
}

func (a *App) externalAuthFailure(w http.ResponseWriter, r *http.Request, code string, returnTo ...string) {
	if len(returnTo) == 1 && a.validExternalProductReturn(r.Context(), returnTo[0]) {
		continuation, _ := url.Parse(returnTo[0])
		callback, _ := url.Parse(continuation.Query().Get("redirect_uri"))
		query := callback.Query()
		query.Set("error", code)
		query.Set("state", continuation.Query().Get("state"))
		callback.RawQuery = query.Encode()
		http.Redirect(w, r, callback.String(), http.StatusFound)
		return
	}
	hosted, err := url.Parse(a.cfg.HostedURL)
	if err != nil {
		fail(w, r, 401, "external_auth_failed", "Unable to sign in with this provider.")
		return
	}
	hosted.Path = "/login"
	query := hosted.Query()
	query.Set("external_error", code)
	hosted.RawQuery = query.Encode()
	http.Redirect(w, r, hosted.String(), http.StatusFound)
}

func (a *App) clearCookies(w http.ResponseWriter) {
	secure := a.cfg.Environment == "production"
	for _, name := range []string{sessionCookie, csrfCookie} {
		http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", Domain: a.cfg.CookieDomain, HttpOnly: name == sessionCookie, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: -1, Expires: time.Unix(1, 0)})
	}
}

type identity struct {
	SessionID, UserID, Email string
	ActiveOrg                *string
	CSRFHash                 []byte
}

func (a *App) auth(r *http.Request) (identity, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return identity{}, err
	}
	var i identity
	err = a.db.QueryRow(r.Context(), `SELECT s.id,s.user_id,u.email,s.active_organization_id,s.csrf_hash FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.revoked_at IS NULL AND s.expires_at>now()`, hashToken(c.Value)).Scan(&i.SessionID, &i.UserID, &i.Email, &i.ActiveOrg, &i.CSRFHash)
	return i, err
}
func (a *App) csrf(r *http.Request, i identity) bool {
	c, err := r.Cookie(csrfCookie)
	if err != nil {
		return false
	}
	provided := hashToken(r.Header.Get("X-CSRF-Token"))
	cookieHash := hashToken(c.Value)
	return subtle.ConstantTimeCompare(cookieHash, i.CSRFHash) == 1 && subtle.ConstantTimeCompare(provided, i.CSRFHash) == 1
}
func (a *App) require(w http.ResponseWriter, r *http.Request, change bool) (identity, bool) {
	i, err := a.auth(r)
	if err != nil {
		fail(w, r, 401, "unauthenticated", "Sign in is required.")
		return i, false
	}
	if change && !a.csrf(r, i) {
		fail(w, r, 403, "csrf_failed", "Refresh the page and try again.")
		return i, false
	}
	return i, true
}
func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	i, ok := a.require(w, r, true)
	if !ok {
		return
	}
	_, _ = a.db.Exec(r.Context(), `UPDATE sessions SET revoked_at=now() WHERE id=$1`, i.SessionID)
	_, _ = a.db.Exec(r.Context(), `INSERT INTO audit_events(actor_user_id,action,target_type,target_id,request_id) VALUES($1,'session.revoked','session',$2,$3)`, i.UserID, i.SessionID, requestID(r))
	a.clearCookies(w)
	w.WriteHeader(204)
}

func (a *App) resetRequest(w http.ResponseWriter, r *http.Request) {
	if !a.allow(r, "reset") {
		fail(w, r, 429, "rate_limited", "Try again later.")
		return
	}
	var in struct{ Email string }
	if !decode(w, r, &in) {
		return
	}
	email, _ := normalizedEmail(in.Email)
	var uid string
	if a.db.QueryRow(r.Context(), `SELECT id FROM users WHERE email=$1`, email).Scan(&uid) == nil {
		t := randomToken(32)
		_, _ = a.db.Exec(r.Context(), `INSERT INTO one_time_tokens(token_hash,user_id,purpose,expires_at) VALUES($1,$2,'password_reset',now()+interval '30 minutes')`, hashToken(t), uid)
		if err := a.email.Deliver("password_reset", email, t); err != nil {
			a.log.Error("email_delivery_failed", "request_id", requestID(r), "kind", "password_reset")
		}
	}
	w.WriteHeader(202)
}
func (a *App) resetConfirm(w http.ResponseWriter, r *http.Request) {
	if !a.allow(r, "reset_confirm") {
		fail(w, r, 429, "rate_limited", "Try again later.")
		return
	}
	var in struct{ Token, Password string }
	if !decode(w, r, &in) {
		return
	}
	if len(in.Password) < 12 {
		fail(w, r, 400, "validation_failed", "Password must be at least 12 characters.")
		return
	}
	tx, err := a.db.Begin(r.Context())
	var uid string
	if err == nil {
		defer tx.Rollback(r.Context())
		err = tx.QueryRow(r.Context(), `SELECT user_id FROM one_time_tokens WHERE token_hash=$1 AND purpose='password_reset' AND used_at IS NULL AND expires_at>now() FOR UPDATE`, hashToken(in.Token)).Scan(&uid)
		var h []byte
		if err == nil {
			h, err = generatePasswordHash([]byte(in.Password), 12)
		}
		if err == nil {
			_, err = tx.Exec(r.Context(), `UPDATE password_credentials SET password_hash=$1,updated_at=now() WHERE user_id=$2`, string(h), uid)
		}
		if err == nil {
			_, err = tx.Exec(r.Context(), `UPDATE sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, uid)
		}
		if err == nil {
			_, err = tx.Exec(r.Context(), `UPDATE one_time_tokens SET used_at=COALESCE(used_at,now()) WHERE user_id=$1 AND purpose='password_reset'`, uid)
		}
		if err == nil {
			err = tx.Commit(r.Context())
		}
	}
	if err != nil {
		fail(w, r, 400, "invalid_or_expired_token", "Reset link is invalid or expired.")
		return
	}
	w.WriteHeader(204)
}

func (a *App) account(w http.ResponseWriter, r *http.Request) {
	i, ok := a.require(w, r, false)
	if !ok {
		return
	}
	roles := []string{}
	if i.ActiveOrg != nil {
		rows, _ := a.db.Query(r.Context(), `SELECT role FROM organization_memberships WHERE organization_id=$1 AND user_id=$2`, *i.ActiveOrg, i.UserID)
		if rows != nil {
			defer rows.Close()
			for rows.Next() {
				var x string
				_ = rows.Scan(&x)
				roles = append(roles, x)
			}
		}
	}
	writeJSON(w, 200, map[string]any{"user_id": i.UserID, "email": i.Email, "email_verified": true, "active_organization_id": i.ActiveOrg, "roles": roles})
}
func (a *App) listOrganizations(w http.ResponseWriter, r *http.Request) {
	i, ok := a.require(w, r, false)
	if !ok {
		return
	}
	rows, err := a.db.Query(r.Context(), `SELECT o.id,o.name,m.role FROM organizations o JOIN organization_memberships m ON m.organization_id=o.id WHERE m.user_id=$1 ORDER BY o.created_at`, i.UserID)
	if err != nil {
		fail(w, r, 500, "internal_error", "Unable to list organizations.")
		return
	}
	defer rows.Close()
	out := []any{}
	for rows.Next() {
		var id, n, role string
		_ = rows.Scan(&id, &n, &role)
		out = append(out, map[string]string{"id": id, "name": n, "role": role})
	}
	writeJSON(w, 200, map[string]any{"organizations": out})
}
func (a *App) createOrganization(w http.ResponseWriter, r *http.Request) {
	i, ok := a.require(w, r, true)
	if !ok {
		return
	}
	var in struct{ Name string }
	if !decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 120 {
		fail(w, r, 400, "validation_failed", "Organization name is required.")
		return
	}
	idem, handled := a.idempotency(w, r, i.UserID, "organizations.create", []byte(in.Name), false)
	if handled {
		return
	}
	oid := uuid()
	body := map[string]string{"id": oid, "name": in.Name, "role": "owner"}
	tx, err := a.db.Begin(r.Context())
	if err == nil {
		defer tx.Rollback(r.Context())
		var replay *idempotencyResponse
		replay, err = a.lockIdempotency(r.Context(), tx, idem)
		if replay != nil || errors.Is(err, errIdempotencyConflict) {
			_ = tx.Rollback(r.Context())
			writeIdempotencyResult(w, r, replay, err)
			return
		}
		if err == nil {
			_, err = tx.Exec(r.Context(), `INSERT INTO organizations(id,name) VALUES($1,$2)`, oid, in.Name)
		}
		if err == nil {
			_, err = tx.Exec(r.Context(), `INSERT INTO organization_memberships(organization_id,user_id,role) VALUES($1,$2,'owner')`, oid, i.UserID)
		}
		if err == nil {
			_, err = tx.Exec(r.Context(), `UPDATE sessions SET active_organization_id=$1 WHERE id=$2`, oid, i.SessionID)
		}
		if err == nil {
			err = a.record(tx, r, i.UserID, oid, "organization.created", "organization", oid, "organization.created", map[string]any{"organization_id": oid})
		}
		if err == nil {
			err = storeIdempotency(r.Context(), tx, idem, 201, body)
		}
		if err == nil {
			err = tx.Commit(r.Context())
		}
	}
	if err != nil {
		fail(w, r, 500, "internal_error", "Unable to create organization.")
		return
	}
	writeJSON(w, 201, body)
}

func (a *App) provisionProductAccess(w http.ResponseWriter, r *http.Request) {
	i, ok := a.require(w, r, true)
	if !ok {
		return
	}
	var in struct {
		ProductKey       string `json:"product_key"`
		OrganizationName string `json:"organization_name"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.OrganizationName = strings.TrimSpace(in.OrganizationName)
	if in.ProductKey != "heard" && in.ProductKey != "qurl" {
		fail(w, r, 400, "validation_failed", "Product must be heard or qurl.")
		return
	}
	if len(in.OrganizationName) > 120 {
		fail(w, r, 400, "validation_failed", "Organization name must be 120 characters or fewer.")
		return
	}
	idem, handled := a.idempotency(w, r, i.UserID, "onboarding.product_access", []byte(in.ProductKey+"\x00"+in.OrganizationName), true)
	if handled {
		return
	}
	tx, err := a.db.Begin(r.Context())
	if err != nil {
		fail(w, r, 500, "internal_error", "Unable to prepare product access.")
		return
	}
	defer tx.Rollback(r.Context())
	replay, err := a.lockIdempotency(r.Context(), tx, idem)
	if writeIdempotencyResult(w, r, replay, err) {
		return
	}
	// Lock the account so two different idempotency keys cannot bootstrap two
	// first organizations concurrently.
	if _, err = tx.Exec(r.Context(), `SELECT id FROM users WHERE id=$1 FOR UPDATE`, i.UserID); err != nil {
		fail(w, r, 500, "internal_error", "Unable to prepare product access.")
		return
	}
	organizationID, organizationName, role := "", "", ""
	status := http.StatusOK
	if i.ActiveOrg == nil {
		var memberships int
		if err = tx.QueryRow(r.Context(), `SELECT count(*) FROM organization_memberships WHERE user_id=$1`, i.UserID).Scan(&memberships); err != nil {
			fail(w, r, 500, "internal_error", "Unable to prepare product access.")
			return
		}
		if memberships != 0 {
			fail(w, r, 409, "organization_selection_required", "Select one of your existing organizations before continuing.")
			return
		}
		if in.OrganizationName == "" {
			fail(w, r, 400, "organization_name_required", "Name your organization to continue.")
			return
		}
		organizationID, organizationName, role, status = uuid(), in.OrganizationName, "owner", http.StatusCreated
		if _, err = tx.Exec(r.Context(), `INSERT INTO organizations(id,name) VALUES($1,$2)`, organizationID, organizationName); err == nil {
			_, err = tx.Exec(r.Context(), `INSERT INTO organization_memberships(organization_id,user_id,role) VALUES($1,$2,'owner')`, organizationID, i.UserID)
		}
		if err == nil {
			_, err = tx.Exec(r.Context(), `UPDATE sessions SET active_organization_id=$1 WHERE id=$2`, organizationID, i.SessionID)
		}
		if err == nil {
			err = a.record(tx, r, i.UserID, organizationID, "organization.created", "organization", organizationID, "organization.created", map[string]any{"organization_id": organizationID})
		}
	} else {
		organizationID = *i.ActiveOrg
		err = tx.QueryRow(r.Context(), `SELECT o.name,m.role FROM organizations o JOIN organization_memberships m ON m.organization_id=o.id WHERE o.id=$1 AND m.user_id=$2 FOR UPDATE OF m`, organizationID, i.UserID).Scan(&organizationName, &role)
		if err != nil || (role != "owner" && role != "admin") {
			fail(w, r, 403, "forbidden", "Owner or admin role is required to enable a product.")
			return
		}
	}
	if err != nil {
		fail(w, r, 500, "internal_error", "Unable to prepare product access.")
		return
	}
	var granted bool
	if err = tx.QueryRow(r.Context(), `INSERT INTO product_access_grants(organization_id,product_key) VALUES($1,$2) ON CONFLICT DO NOTHING RETURNING true`, organizationID, in.ProductKey).Scan(&granted); errors.Is(err, pgx.ErrNoRows) {
		err = nil
		granted = false
	}
	if err == nil && granted {
		err = a.record(tx, r, i.UserID, organizationID, "product_access.granted", "product", in.ProductKey, "product_access.granted", map[string]any{"product_key": in.ProductKey})
	}
	body := map[string]string{"organization_id": organizationID, "organization_name": organizationName, "role": role, "product_key": in.ProductKey}
	if err == nil {
		err = storeIdempotency(r.Context(), tx, idem, status, body)
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		fail(w, r, 500, "internal_error", "Unable to prepare product access.")
		return
	}
	writeJSON(w, status, body)
}

func (a *App) activateOrganization(w http.ResponseWriter, r *http.Request) {
	i, ok := a.require(w, r, true)
	if !ok {
		return
	}
	oid := r.PathValue("organization_id")
	tag, err := a.db.Exec(r.Context(), `UPDATE sessions SET active_organization_id=$1 WHERE id=$2 AND EXISTS(SELECT 1 FROM organization_memberships WHERE organization_id=$1 AND user_id=$3)`, oid, i.SessionID, i.UserID)
	if err != nil || tag.RowsAffected() != 1 {
		fail(w, r, 404, "organization_not_found", "Organization is unavailable.")
		return
	}
	writeJSON(w, 200, map[string]string{"active_organization_id": oid})
}
func roleAllowed(s string) bool {
	return s == "owner" || s == "admin" || s == "manager" || s == "member" || s == "viewer"
}
func (a *App) actorRole(ctx context.Context, oid, uid string) (string, error) {
	var role string
	err := a.db.QueryRow(ctx, `SELECT role FROM organization_memberships WHERE organization_id=$1 AND user_id=$2`, oid, uid).Scan(&role)
	return role, err
}
func (a *App) addMember(w http.ResponseWriter, r *http.Request) {
	i, ok := a.require(w, r, true)
	if !ok {
		return
	}
	oid := r.PathValue("organization_id")
	role, err := a.actorRole(r.Context(), oid, i.UserID)
	if err != nil || (role != "owner" && role != "admin") {
		fail(w, r, 403, "forbidden", "Owner or admin role is required.")
		return
	}
	var in struct{ Email, Role string }
	if !decode(w, r, &in) {
		return
	}
	email, valid := normalizedEmail(in.Email)
	if !valid || !roleAllowed(in.Role) || in.Role == "owner" {
		fail(w, r, 400, "validation_failed", "Email or role is invalid.")
		return
	}
	if in.Role == "admin" && role != "owner" {
		fail(w, r, 403, "forbidden", "Only an owner can assign the admin role.")
		return
	}
	var uid string
	if a.db.QueryRow(r.Context(), `SELECT id FROM users WHERE email=$1 AND email_verified_at IS NOT NULL`, email).Scan(&uid) != nil {
		fail(w, r, 404, "user_not_found", "Verified user was not found.")
		return
	}
	idem, handled := a.idempotency(w, r, i.UserID, "memberships.upsert:"+oid, []byte(email+"\x00"+in.Role), false)
	if handled {
		return
	}
	body := map[string]string{"user_id": uid, "email": email, "role": in.Role}
	tx, err := a.db.Begin(r.Context())
	if err == nil {
		defer tx.Rollback(r.Context())
		var replay *idempotencyResponse
		replay, err = a.lockIdempotency(r.Context(), tx, idem)
		if replay != nil || errors.Is(err, errIdempotencyConflict) {
			_ = tx.Rollback(r.Context())
			writeIdempotencyResult(w, r, replay, err)
			return
		}
		var existingRole string
		existingErr := tx.QueryRow(r.Context(), `SELECT role FROM organization_memberships WHERE organization_id=$1 AND user_id=$2 FOR UPDATE`, oid, uid).Scan(&existingRole)
		if existingErr == nil && existingRole == "owner" {
			_ = tx.Rollback(r.Context())
			fail(w, r, 403, "owner_protected", "Owner membership cannot be changed through this endpoint.")
			return
		}
		if err == nil {
			_, err = tx.Exec(r.Context(), `INSERT INTO organization_memberships(organization_id,user_id,role) VALUES($1,$2,$3) ON CONFLICT(organization_id,user_id) DO UPDATE SET role=EXCLUDED.role`, oid, uid, in.Role)
		}
		if err == nil {
			err = a.record(tx, r, i.UserID, oid, "membership.upserted", "membership", uid, "membership.created", map[string]any{"user_id": uid, "role": in.Role})
		}
		if err == nil {
			err = storeIdempotency(r.Context(), tx, idem, 201, body)
		}
		if err == nil {
			err = tx.Commit(r.Context())
		}
	}
	if err != nil {
		fail(w, r, 500, "internal_error", "Unable to update membership.")
		return
	}
	writeJSON(w, 201, body)
}
func (a *App) listProducts(w http.ResponseWriter, r *http.Request) {
	_, ok := a.require(w, r, false)
	if !ok {
		return
	}
	rows, err := a.db.Query(r.Context(), `SELECT key,name FROM products ORDER BY key`)
	if err != nil {
		fail(w, r, 500, "internal_error", "Unable to list products.")
		return
	}
	defer rows.Close()
	out := []any{}
	for rows.Next() {
		var k, n string
		_ = rows.Scan(&k, &n)
		out = append(out, map[string]string{"key": k, "name": n})
	}
	writeJSON(w, 200, map[string]any{"products": out})
}
func (a *App) grantProduct(w http.ResponseWriter, r *http.Request) {
	i, ok := a.require(w, r, true)
	if !ok {
		return
	}
	oid, p := r.PathValue("organization_id"), r.PathValue("product_key")
	if p != "heard" && p != "qurl" {
		fail(w, r, 404, "product_not_found", "Product was not found.")
		return
	}
	role, err := a.actorRole(r.Context(), oid, i.UserID)
	if err != nil || (role != "owner" && role != "admin") {
		fail(w, r, 403, "forbidden", "Owner or admin role is required.")
		return
	}
	idem, handled := a.idempotency(w, r, i.UserID, "product_access.grant:"+oid, []byte(p), false)
	if handled {
		return
	}
	body := map[string]string{"organization_id": oid, "product_key": p}
	tx, err := a.db.Begin(r.Context())
	if err == nil {
		defer tx.Rollback(r.Context())
		var replay *idempotencyResponse
		replay, err = a.lockIdempotency(r.Context(), tx, idem)
		if replay != nil || errors.Is(err, errIdempotencyConflict) {
			_ = tx.Rollback(r.Context())
			writeIdempotencyResult(w, r, replay, err)
			return
		}
		if err == nil {
			_, err = tx.Exec(r.Context(), `INSERT INTO product_access_grants(organization_id,product_key) VALUES($1,$2) ON CONFLICT DO NOTHING`, oid, p)
		}
		if err == nil {
			err = a.record(tx, r, i.UserID, oid, "product_access.granted", "product", p, "product_access.granted", map[string]any{"product_key": p})
		}
		if err == nil {
			err = storeIdempotency(r.Context(), tx, idem, 200, body)
		}
		if err == nil {
			err = tx.Commit(r.Context())
		}
	}
	if err != nil {
		fail(w, r, 404, "product_not_found", "Product was not found.")
		return
	}
	writeJSON(w, 200, body)
}
func (a *App) productToken(w http.ResponseWriter, r *http.Request) {
	i, ok := a.require(w, r, true)
	if !ok {
		return
	}
	if i.ActiveOrg == nil {
		fail(w, r, 403, "organization_required", "Select an organization.")
		return
	}
	var in struct{ Audience string }
	if !decode(w, r, &in) {
		return
	}
	if in.Audience != "heard" && in.Audience != "qurl" {
		fail(w, r, 400, "invalid_audience", "Audience must be heard or qurl.")
		return
	}
	var role string
	var granted bool
	err := a.db.QueryRow(r.Context(), `SELECT m.role, EXISTS(SELECT 1 FROM product_access_grants g WHERE g.organization_id=m.organization_id AND g.product_key=$3) FROM organization_memberships m WHERE m.organization_id=$1 AND m.user_id=$2`, *i.ActiveOrg, i.UserID, in.Audience).Scan(&role, &granted)
	if err != nil || !granted {
		fail(w, r, 403, "product_access_denied", "Organization does not have product access.")
		return
	}
	now := time.Now().UTC()
	claims := map[string]any{"iss": a.cfg.Issuer, "aud": in.Audience, "sub": i.UserID, "org_id": *i.ActiveOrg, "roles": []string{role}, "products": []string{in.Audience}, "iat": now.Unix(), "exp": now.Add(a.cfg.TokenTTL).Unix(), "jti": uuid()}
	token, err := a.sign(claims)
	if err != nil {
		fail(w, r, 500, "internal_error", "Unable to issue token.")
		return
	}
	writeJSON(w, 200, map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": int(a.cfg.TokenTTL.Seconds())})
}

func (a *App) authorize(w http.ResponseWriter, r *http.Request) {
	if !a.allow(r, "oauth_authorize") {
		fail(w, r, 429, "rate_limited", "Try again later.")
		return
	}
	clientID, redirectURI, state, challenge := r.URL.Query().Get("client_id"), r.URL.Query().Get("redirect_uri"), r.URL.Query().Get("state"), r.URL.Query().Get("code_challenge")
	if r.URL.Query().Get("code_challenge_method") != "S256" || len(state) < 16 || len(state) > 512 || !validPKCE(challenge, 43, 43) {
		fail(w, r, 400, "invalid_authorization_request", "Authorization request is invalid.")
		return
	}
	parsedRedirect, parseErr := url.Parse(redirectURI)
	if parseErr != nil || parsedRedirect.Scheme == "" || parsedRedirect.Host == "" || parsedRedirect.Fragment != "" || parsedRedirect.User != nil || (a.cfg.Environment == "production" && parsedRedirect.Scheme != "https") {
		fail(w, r, 400, "invalid_redirect_uri", "Callback URI is not registered for this application.")
		return
	}
	registered := false
	if configured, ok := a.cfg.ApplicationCallbacks[clientID]; ok {
		for _, candidate := range configured {
			if candidate == redirectURI {
				registered = true
			}
		}
	} else if err := a.db.QueryRow(r.Context(), `SELECT $2=ANY(callback_uris) FROM applications WHERE client_id=$1`, clientID, redirectURI).Scan(&registered); err != nil {
		registered = false
	}
	if !registered {
		fail(w, r, 400, "invalid_redirect_uri", "Callback URI is not registered for this application.")
		return
	}
	i, err := a.auth(r)
	if err != nil {
		hosted, parseErr := url.Parse(a.cfg.HostedURL)
		if parseErr != nil {
			fail(w, r, 401, "unauthenticated", "Sign in is required.")
			return
		}
		hosted.Path = "/login"
		if r.URL.Query().Get("intent") == "register" {
			hosted.Path = "/signup"
		}
		returnTo := r.URL.RequestURI()
		q := hosted.Query()
		q.Set("return_to", returnTo)
		hosted.RawQuery = q.Encode()
		http.Redirect(w, r, hosted.String(), http.StatusFound)
		return
	}
	if i.ActiveOrg == nil && r.URL.Query().Get("intent") == "register" {
		organizationName := strings.TrimSpace(r.URL.Query().Get("organization_name"))
		if organizationName != "" {
			organizationID, bootstrapErr := a.bootstrapProductOrganization(r, i, clientID, organizationName)
			if bootstrapErr != nil {
				fail(w, r, 409, "organization_setup_failed", "We could not create this workspace. Sign in to choose an existing organization or try again.")
				return
			}
			i.ActiveOrg = &organizationID
		}
	}
	if i.ActiveOrg == nil {
		a.redirectToProductOnboarding(w, r, clientID)
		return
	}
	var role string
	var granted bool
	err = a.db.QueryRow(r.Context(), `SELECT m.role,EXISTS(SELECT 1 FROM product_access_grants g WHERE g.organization_id=m.organization_id AND g.product_key=$3) FROM organization_memberships m WHERE m.organization_id=$1 AND m.user_id=$2`, *i.ActiveOrg, i.UserID, clientID).Scan(&role, &granted)
	if err != nil {
		fail(w, r, 403, "product_access_denied", "Organization does not have product access.")
		return
	}
	if !granted {
		if role == "owner" || role == "admin" {
			a.redirectToProductOnboarding(w, r, clientID)
			return
		}
		fail(w, r, 403, "product_access_denied", "Organization does not have product access.")
		return
	}
	code := randomToken(32)
	tx, err := a.db.Begin(r.Context())
	if err == nil {
		defer tx.Rollback(r.Context())
		_, err = tx.Exec(r.Context(), `INSERT INTO authorization_codes(code_hash,client_id,redirect_uri,user_id,organization_id,code_challenge,expires_at) VALUES($1,$2,$3,$4,$5,$6,now()+interval '2 minutes')`, hashToken(code), clientID, redirectURI, i.UserID, *i.ActiveOrg, challenge)
		if err == nil {
			err = a.record(tx, r, i.UserID, *i.ActiveOrg, "authorization_code.issued", "application", clientID, "authorization_code.issued", map[string]any{"client_id": clientID})
		}
		if err == nil {
			err = tx.Commit(r.Context())
		}
	}
	if err != nil {
		fail(w, r, 500, "internal_error", "Unable to continue to the product.")
		return
	}
	callback, _ := url.Parse(redirectURI)
	q := callback.Query()
	q.Set("code", code)
	q.Set("state", state)
	callback.RawQuery = q.Encode()
	http.Redirect(w, r, callback.String(), http.StatusFound)
}

func (a *App) bootstrapProductOrganization(r *http.Request, i identity, product, organizationName string) (string, error) {
	organizationName = strings.TrimSpace(organizationName)
	if (product != "heard" && product != "qurl") || organizationName == "" || len(organizationName) > 120 {
		return "", errors.New("invalid product organization bootstrap")
	}
	tx, err := a.db.Begin(r.Context())
	if err != nil {
		return "", err
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `SELECT id FROM users WHERE id=$1 FOR UPDATE`, i.UserID); err != nil {
		return "", err
	}
	var memberships int
	if err = tx.QueryRow(r.Context(), `SELECT count(*) FROM organization_memberships WHERE user_id=$1`, i.UserID).Scan(&memberships); err != nil || memberships != 0 {
		if err == nil {
			err = errors.New("existing organization selection required")
		}
		return "", err
	}
	organizationID := uuid()
	if _, err = tx.Exec(r.Context(), `INSERT INTO organizations(id,name) VALUES($1,$2)`, organizationID, organizationName); err == nil {
		_, err = tx.Exec(r.Context(), `INSERT INTO organization_memberships(organization_id,user_id,role) VALUES($1,$2,'owner')`, organizationID, i.UserID)
	}
	if err == nil {
		_, err = tx.Exec(r.Context(), `INSERT INTO product_access_grants(organization_id,product_key) VALUES($1,$2)`, organizationID, product)
	}
	if err == nil {
		_, err = tx.Exec(r.Context(), `UPDATE sessions SET active_organization_id=$1 WHERE id=$2`, organizationID, i.SessionID)
	}
	if err == nil {
		err = a.record(tx, r, i.UserID, organizationID, "organization.created", "organization", organizationID, "organization.created", map[string]any{"organization_id": organizationID})
	}
	if err == nil {
		err = a.record(tx, r, i.UserID, organizationID, "product_access.granted", "product", product, "product_access.granted", map[string]any{"product_key": product})
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	return organizationID, err
}

func (a *App) redirectToProductOnboarding(w http.ResponseWriter, r *http.Request, product string) {
	hosted, err := url.Parse(a.cfg.HostedURL)
	if err != nil {
		fail(w, r, 500, "internal_error", "Unable to continue product onboarding.")
		return
	}
	hosted.Path = "/onboarding/" + product
	query := hosted.Query()
	query.Set("authorize_url", r.URL.RequestURI())
	hosted.RawQuery = query.Encode()
	http.Redirect(w, r, hosted.String(), http.StatusFound)
}

func (a *App) exchangeCode(w http.ResponseWriter, r *http.Request) {
	if !a.allow(r, "oauth_exchange") {
		fail(w, r, 429, "rate_limited", "Try again later.")
		return
	}
	var in struct {
		GrantType    string `json:"grant_type"`
		Code         string `json:"code"`
		ClientID     string `json:"client_id"`
		RedirectURI  string `json:"redirect_uri"`
		CodeVerifier string `json:"code_verifier"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.GrantType != "authorization_code" || in.Code == "" || !validPKCE(in.CodeVerifier, 43, 128) {
		fail(w, r, 400, "invalid_grant", "Authorization code is invalid or expired.")
		return
	}
	challengeBytes := sha256.Sum256([]byte(in.CodeVerifier))
	challenge := base64.RawURLEncoding.EncodeToString(challengeBytes[:])
	tx, err := a.db.Begin(r.Context())
	if err != nil {
		fail(w, r, 500, "internal_error", "Unable to exchange authorization code.")
		return
	}
	defer tx.Rollback(r.Context())
	var clientID, redirectURI, userID, orgID, storedChallenge string
	err = tx.QueryRow(r.Context(), `SELECT client_id,redirect_uri,user_id,organization_id,code_challenge FROM authorization_codes WHERE code_hash=$1 AND used_at IS NULL AND expires_at>now() FOR UPDATE`, hashToken(in.Code)).Scan(&clientID, &redirectURI, &userID, &orgID, &storedChallenge)
	if err != nil || clientID != in.ClientID || redirectURI != in.RedirectURI || subtle.ConstantTimeCompare([]byte(challenge), []byte(storedChallenge)) != 1 {
		fail(w, r, 400, "invalid_grant", "Authorization code is invalid or expired.")
		return
	}
	var role string
	var granted bool
	err = tx.QueryRow(r.Context(), `SELECT m.role,EXISTS(SELECT 1 FROM product_access_grants g WHERE g.organization_id=m.organization_id AND g.product_key=$3) FROM organization_memberships m WHERE m.organization_id=$1 AND m.user_id=$2`, orgID, userID, clientID).Scan(&role, &granted)
	if err != nil || !granted {
		fail(w, r, 400, "invalid_grant", "Authorization code is invalid or expired.")
		return
	}
	tag, err := tx.Exec(r.Context(), `UPDATE authorization_codes SET used_at=now() WHERE code_hash=$1 AND used_at IS NULL`, hashToken(in.Code))
	if err != nil || tag.RowsAffected() != 1 {
		fail(w, r, 400, "invalid_grant", "Authorization code is invalid or expired.")
		return
	}
	now := time.Now().UTC()
	claims := map[string]any{"iss": a.cfg.Issuer, "aud": clientID, "sub": userID, "org_id": orgID, "roles": []string{role}, "products": []string{clientID}, "iat": now.Unix(), "exp": now.Add(a.cfg.TokenTTL).Unix(), "jti": uuid()}
	token, err := a.sign(claims)
	if err == nil {
		err = a.record(tx, r, userID, orgID, "authorization_code.exchanged", "application", clientID, "authorization_code.exchanged", map[string]any{"client_id": clientID})
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		fail(w, r, 500, "internal_error", "Unable to exchange authorization code.")
		return
	}
	writeJSON(w, 200, map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": int(a.cfg.TokenTTL.Seconds())})
}

func validPKCE(value string, min, max int) bool {
	if len(value) < min || len(value) > max {
		return false
	}
	for _, c := range value {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '.' || c == '_' || c == '~') {
			return false
		}
	}
	return true
}

func (a *App) sign(claims map[string]any) (string, error) {
	header, _ := json.Marshal(map[string]string{"alg": "EdDSA", "typ": "JWT", "kid": "passage-ed25519-1"})
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	h, p := base64.RawURLEncoding.EncodeToString(header), base64.RawURLEncoding.EncodeToString(payload)
	signed := h + "." + p
	sig := ed25519.Sign(a.private, []byte(signed))
	return signed + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}
func (a *App) devEmails(w http.ResponseWriter, r *http.Request) {
	if a.mail == nil {
		fail(w, r, 404, "not_found", "Not found.")
		return
	}
	email, _ := normalizedEmail(r.URL.Query().Get("email"))
	writeJSON(w, 200, map[string]any{"messages": a.mail.For(email)})
}
func (a *App) record(tx pgx.Tx, r *http.Request, actor, org, action, targetType, targetID, event string, payload map[string]any) error {
	var orgArg any
	if org != "" {
		orgArg = org
	}
	_, err := tx.Exec(r.Context(), `INSERT INTO audit_events(actor_user_id,organization_id,action,target_type,target_id,request_id) VALUES($1,$2,$3,$4,$5,$6)`, actor, orgArg, action, targetType, targetID, requestID(r))
	if err != nil {
		return err
	}
	body, _ := json.Marshal(payload)
	_, err = tx.Exec(r.Context(), `INSERT INTO outbox_events(event_type,organization_id,payload) VALUES($1,$2,$3)`, event, orgArg, body)
	return err
}

func (a *App) allow(r *http.Request, op string) bool {
	allowed, err := a.limiter.Allow(r.Context(), op, clientIP(r, a.trustedProxies))
	if err != nil {
		a.log.Error("rate_limit_failed", "request_id", requestID(r), "operation", op, "error", err)
		return false
	}
	return allowed
}

type OutboxEvent struct {
	ID, Type, OrganizationID string
	Version, Attempts        int
	Payload                  json.RawMessage
	CreatedAt                time.Time
}

// PublishOutboxOnce safely claims one event. Multiple workers may call it concurrently.
// The publisher must be idempotent by event ID.
func (a *App) PublishOutboxOnce(ctx context.Context, publish func(context.Context, OutboxEvent) error) (bool, error) {
	tx, err := a.db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var e OutboxEvent
	err = tx.QueryRow(ctx, `SELECT id,event_type,version,COALESCE(organization_id::text,''),payload,attempts,created_at FROM outbox_events WHERE published_at IS NULL AND dead_lettered_at IS NULL AND available_at<=now() ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&e.ID, &e.Type, &e.Version, &e.OrganizationID, &e.Payload, &e.Attempts, &e.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if validationErr := validateOutboxEvent(e); validationErr != nil {
		err = validationErr
	} else {
		err = publish(ctx, e)
	}
	if err != nil {
		attempt := e.Attempts + 1
		delay := outboxBackoff(attempt)
		lastError := "publisher_error"
		if strings.Contains(err.Error(), "outbox event") || strings.Contains(err.Error(), "event type") || strings.Contains(err.Error(), "organization id") {
			lastError = "invalid_event"
		}
		_, updateErr := tx.Exec(ctx, `UPDATE outbox_events SET attempts=attempts+1,last_error=$2,available_at=CASE WHEN $4 THEN 'infinity'::timestamptz ELSE now()+$3::interval END,dead_lettered_at=CASE WHEN $4 THEN now() ELSE dead_lettered_at END WHERE id=$1`, e.ID, lastError, fmt.Sprintf("%d seconds", int(delay.Seconds())), attempt >= 8)
		if updateErr != nil {
			return true, updateErr
		}
		a.log.Error("outbox_delivery_failed", "event_id", e.ID, "event_type", e.Type, "attempt", attempt, "dead_lettered", attempt >= 8, "error", err)
		return true, tx.Commit(ctx)
	}
	_, err = tx.Exec(ctx, `UPDATE outbox_events SET published_at=now(),attempts=attempts+1,last_error=NULL WHERE id=$1`, e.ID)
	if err != nil {
		return true, err
	}
	return true, tx.Commit(ctx)
}
func outboxBackoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 8 {
		attempt = 8
	}
	return time.Duration(1<<uint(attempt-1)) * time.Second
}

type idempotencyRequest struct {
	key, principal, operation string
	requestHash               []byte
	lockID                    int64
}

type idempotencyResponse struct {
	status int
	body   []byte
}

var errIdempotencyConflict = errors.New("idempotency key request conflict")

func (a *App) idempotency(w http.ResponseWriter, r *http.Request, principal, operation string, canonical []byte, required bool) (idempotencyRequest, bool) {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" && !required {
		return idempotencyRequest{}, false
	}
	if len(key) < 8 || len(key) > 128 {
		fail(w, r, 400, "invalid_idempotency_key", "Idempotency-Key must be 8 to 128 characters.")
		return idempotencyRequest{}, true
	}
	mac := hmac.New(sha256.New, a.idempotencySecret)
	_, _ = mac.Write([]byte(principal))
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write([]byte(operation))
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write(canonical)
	requestHash := mac.Sum(nil)
	lockHash := sha256.Sum256([]byte(principal + "\x00" + operation + "\x00" + key))
	return idempotencyRequest{key: key, principal: principal, operation: operation, requestHash: requestHash, lockID: int64(binary.BigEndian.Uint64(lockHash[:8]))}, false
}

func (a *App) lockIdempotency(ctx context.Context, tx pgx.Tx, request idempotencyRequest) (*idempotencyResponse, error) {
	if request.key == "" {
		return nil, nil
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, request.lockID); err != nil {
		return nil, err
	}
	var storedHash, body []byte
	var status int
	err := tx.QueryRow(ctx, `SELECT request_hash,response_status,response_body FROM idempotency_keys WHERE principal=$1 AND operation=$2 AND key=$3`, request.principal, request.operation, request.key).Scan(&storedHash, &status, &body)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(storedHash, request.requestHash) != 1 {
		return nil, errIdempotencyConflict
	}
	return &idempotencyResponse{status: status, body: body}, nil
}

func storeIdempotency(ctx context.Context, tx pgx.Tx, request idempotencyRequest, status int, body any) error {
	if request.key == "" {
		return nil
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO idempotency_keys(principal,operation,key,request_hash,response_status,response_body) VALUES($1,$2,$3,$4,$5,$6)`, request.principal, request.operation, request.key, request.requestHash, status, raw)
	return err
}

func writeIdempotencyResult(w http.ResponseWriter, r *http.Request, replay *idempotencyResponse, err error) bool {
	if errors.Is(err, errIdempotencyConflict) {
		fail(w, r, 409, "idempotency_conflict", "Idempotency-Key was already used for a different request.")
		return true
	}
	if err != nil {
		fail(w, r, 500, "internal_error", "Unable to safely process this request.")
		return true
	}
	if replay == nil {
		return false
	}
	w.Header().Set("Idempotency-Replayed", "true")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(replay.status)
	_, _ = w.Write(replay.body)
	return true
}
