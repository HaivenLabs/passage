// Package passage provides a small HTTP client and middleware helpers for
// Haiven products integrating with Passage. It deliberately has no framework
// or JWT dependency: services can use the cookie session endpoint or a future
// token verifier without coupling product code to Passage internals.
package passage

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Product string

const (
	ProductPassage Product = "passage"
	ProductQURL    Product = "qurl"
	ProductHeard   Product = "heard"
)

type User struct {
	ID            string `json:"id"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	DisplayName   string `json:"display_name,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`
}

type Organization struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug,omitempty"`
	Role string `json:"role,omitempty"`
}

type Session struct {
	ID            string         `json:"id,omitempty"`
	User          User           `json:"user"`
	Organization  *Organization  `json:"organization,omitempty"`
	Organizations []Organization `json:"organizations,omitempty"`
	Product       Product        `json:"product,omitempty"`
	Permissions   []string       `json:"permissions,omitempty"`
	ExpiresAt     string         `json:"expires_at,omitempty"`
}

type Account struct {
	UserID               string   `json:"user_id"`
	Email                string   `json:"email"`
	EmailVerified        bool     `json:"email_verified"`
	ActiveOrganizationID *string  `json:"active_organization_id"`
	Roles                []string `json:"roles"`
}

type RegisterResult struct {
	UserID        string `json:"user_id"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
}

type LoginResult struct {
	UserID string `json:"user_id"`
	Email  string `json:"email"`
}

type ProductToken struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
}

type PKCEPair struct{ CodeVerifier, CodeChallenge string }

type ProductHandoffOptions struct {
	RedirectURI   string
	State         string
	CodeChallenge string
}

type ProductClaims struct {
	Issuer    string   `json:"iss"`
	Audience  string   `json:"aud"`
	Subject   string   `json:"sub"`
	OrgID     string   `json:"org_id"`
	Roles     []string `json:"roles"`
	Products  []string `json:"products"`
	IssuedAt  int64    `json:"iat"`
	ExpiresAt int64    `json:"exp"`
	KeyID     string   `json:"kid,omitempty"`
}

type MutationOptions struct {
	CSRFToken      string
	IdempotencyKey string
}

type ErrorPayload struct {
	Code          string              `json:"code"`
	Message       string              `json:"message"`
	Details       any                 `json:"details,omitempty"`
	CorrelationID string              `json:"correlation_id,omitempty"`
	FieldErrors   map[string][]string `json:"field_errors,omitempty"`
}

type APIError struct {
	Status  int
	Payload ErrorPayload
}

func (e *APIError) Error() string {
	if e.Payload.Code == "" {
		return fmt.Sprintf("passage request failed with status %d", e.Status)
	}
	return fmt.Sprintf("passage %s: %s", e.Payload.Code, e.Payload.Message)
}

type ClientOptions struct {
	BaseURL      string
	Product      Product
	HTTPClient   *http.Client
	ServiceToken string
	Timeout      time.Duration
	CallbackURI  string
}

type Client struct {
	baseURL      string
	product      Product
	httpClient   *http.Client
	serviceToken string
	callbackURI  string
}

func NewClient(options ClientOptions) (*Client, error) {
	if strings.TrimSpace(options.BaseURL) == "" {
		return nil, errors.New("passage: BaseURL is required")
	}
	u, err := url.Parse(options.BaseURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("passage: invalid BaseURL: %q", options.BaseURL)
	}
	if options.Product == "" {
		return nil, errors.New("passage: Product is required")
	}
	client := options.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: options.Timeout}
	}
	return &Client{baseURL: strings.TrimRight(options.BaseURL, "/"), product: options.Product, httpClient: client, serviceToken: options.ServiceToken, callbackURI: options.CallbackURI}, nil
}

func (c *Client) AuthURL(action, returnTo, state string) (string, error) {
	if action != "login" && action != "register" {
		return "", fmt.Errorf("passage: unsupported auth action %q", action)
	}
	u, err := url.Parse(c.baseURL + "/auth/" + action)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("product", string(c.product))
	q.Set("return_to", returnTo)
	if state != "" {
		q.Set("state", state)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (c *Client) ProductHandoffURL(options ProductHandoffOptions) (string, error) {
	if options.RedirectURI == "" {
		options.RedirectURI = c.callbackURI
	}
	if options.RedirectURI == "" || len(options.State) < 16 || len(options.State) > 512 || len(options.CodeChallenge) != 43 || !validPKCE(options.CodeChallenge) {
		return "", errors.New("passage: invalid PKCE handoff options")
	}
	u, err := url.Parse(c.baseURL + "/api/v1/oauth/authorize")
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("client_id", string(c.product))
	q.Set("redirect_uri", options.RedirectURI)
	q.Set("state", options.State)
	q.Set("code_challenge", options.CodeChallenge)
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// ExternalProviderHandoffURL starts social sign-in without requiring a
// Passage-hosted screen. The product owns the visible button and copy.
func (c *Client) ExternalProviderHandoffURL(provider string, options ProductHandoffOptions) (string, error) {
	if provider != "google" && provider != "apple" && provider != "github" && provider != "linkedin" && provider != "microsoft" {
		return "", errors.New("passage: unsupported external identity provider")
	}
	authorize, err := c.ProductHandoffURL(options)
	if err != nil {
		return "", err
	}
	authorizeURL, _ := url.Parse(authorize)
	start, err := url.Parse(c.baseURL + "/api/v1/auth/external/" + provider + "/start")
	if err != nil {
		return "", err
	}
	query := start.Query()
	query.Set("return_to", authorizeURL.RequestURI())
	start.RawQuery = query.Encode()
	return start.String(), nil
}

func GeneratePKCE() (PKCEPair, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return PKCEPair{}, err
	}
	verifier := base64.RawURLEncoding.EncodeToString(bytes)
	digest := sha256.Sum256([]byte(verifier))
	return PKCEPair{CodeVerifier: verifier, CodeChallenge: base64.RawURLEncoding.EncodeToString(digest[:])}, nil
}

func ParseAuthorizationCallback(rawURL string) (code, state string, err error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", "", err
	}
	code, state = u.Query().Get("code"), u.Query().Get("state")
	if code == "" || state == "" {
		return "", "", errors.New("passage: callback must include code and state")
	}
	return code, state, nil
}

func (c *Client) Register(ctx context.Context, email, password string) (RegisterResult, error) {
	var out RegisterResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/register", map[string]string{"email": email, "password": password}, &out)
	return out, err
}

func (c *Client) VerifyEmail(ctx context.Context, token string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/auth/verify-email", map[string]string{"token": token}, nil)
}

func (c *Client) Login(ctx context.Context, email, password string) (LoginResult, error) {
	var out LoginResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/login", map[string]string{"email": email, "password": password}, &out)
	return out, err
}

func (c *Client) Logout(ctx context.Context, cookies []*http.Cookie, options ...MutationOptions) error {
	req, err := c.request(ctx, http.MethodPost, "/api/v1/auth/logout", nil)
	if err != nil {
		return err
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	applyMutationHeaders(req, options)
	return c.send(req, nil)
}

func (c *Client) Account(ctx context.Context, cookies []*http.Cookie) (*Account, error) {
	req, err := c.request(ctx, http.MethodGet, "/api/v1/account", nil)
	if err != nil {
		return nil, err
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	var out Account
	if err := c.send(req, &out); err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && (apiErr.Status == http.StatusNotFound || apiErr.Status == http.StatusUnauthorized) {
			return nil, nil
		}
		return nil, err
	}
	return &out, nil
}

// CurrentSession is retained as a semantic alias for Account for product code.
func (c *Client) CurrentSession(ctx context.Context, cookies []*http.Cookie) (*Account, error) {
	return c.Account(ctx, cookies)
}

func (c *Client) ListOrganizations(ctx context.Context, cookies []*http.Cookie) ([]Organization, error) {
	req, err := c.request(ctx, http.MethodGet, "/api/v1/organizations", nil)
	if err != nil {
		return nil, err
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	var envelope struct {
		Organizations []Organization `json:"organizations"`
	}
	if err := c.send(req, &envelope); err != nil {
		return nil, err
	}
	return envelope.Organizations, nil
}

func (c *Client) CreateOrganization(ctx context.Context, name string, cookies []*http.Cookie, options ...MutationOptions) (Organization, error) {
	req, err := c.request(ctx, http.MethodPost, "/api/v1/organizations", map[string]string{"name": name})
	if err != nil {
		return Organization{}, err
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	applyMutationHeaders(req, options)
	var out Organization
	if err := c.send(req, &out); err != nil {
		return Organization{}, err
	}
	return out, nil
}

func (c *Client) ActivateOrganization(ctx context.Context, organizationID string, cookies []*http.Cookie, options ...MutationOptions) error {
	req, err := c.request(ctx, http.MethodPost, "/api/v1/organizations/"+url.PathEscape(organizationID)+"/activate", nil)
	if err != nil {
		return err
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	applyMutationHeaders(req, options)
	return c.send(req, nil)
}

func (c *Client) IssueProductToken(ctx context.Context, cookies []*http.Cookie, options ...MutationOptions) (ProductToken, error) {
	req, err := c.request(ctx, http.MethodPost, "/api/v1/product-token", map[string]string{"audience": string(c.product)})
	if err != nil {
		return ProductToken{}, err
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	applyMutationHeaders(req, options)
	var out ProductToken
	if err := c.send(req, &out); err != nil {
		return ProductToken{}, err
	}
	return out, nil
}

func (c *Client) ExchangeProductAuthorizationCode(ctx context.Context, code, redirectURI, codeVerifier string) (ProductToken, error) {
	if code == "" || redirectURI == "" || !validPKCE(codeVerifier) {
		return ProductToken{}, errors.New("passage: invalid authorization code exchange")
	}
	var out ProductToken
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/oauth/token", map[string]string{"grant_type": "authorization_code", "code": code, "client_id": string(c.product), "redirect_uri": redirectURI, "code_verifier": codeVerifier}, &out)
	return out, err
}

// CheckProductAccess issues the short-lived product token and reports whether
// Passage granted this product access for the active organization.
func (c *Client) CheckProductAccess(ctx context.Context, organizationID string, cookies []*http.Cookie, options ...MutationOptions) (bool, error) {
	account, err := c.Account(ctx, cookies)
	if err != nil || account == nil || account.ActiveOrganizationID == nil || *account.ActiveOrganizationID != organizationID {
		return false, err
	}
	_, err = c.IssueProductToken(ctx, cookies, options...)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusForbidden {
		return false, nil
	}
	return err == nil, err
}

func (c *Client) JWKS(ctx context.Context) ([]byte, error) {
	req, err := c.request(ctx, http.MethodGet, "/.well-known/jwks.json", nil)
	if err != nil {
		return nil, err
	}
	response, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, &APIError{Status: response.StatusCode, Payload: ErrorPayload{Code: "jwks_unavailable", Message: http.StatusText(response.StatusCode)}}
	}
	return data, nil
}

// VerifyProductToken verifies the signature and mandatory claims on a Passage
// product token. Fetch and cache the public key from JWKS in the product
// service; do not fetch it on every request.
func VerifyProductToken(token string, key ed25519.PublicKey, issuer string, audience Product, now time.Time) (ProductClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ProductClaims{}, errors.New("passage: malformed product token")
	}
	decode := func(value string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(value) }
	headerBytes, err := decode(parts[0])
	if err != nil {
		return ProductClaims{}, errors.New("passage: malformed token header")
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if json.Unmarshal(headerBytes, &header) != nil || header.Alg != "EdDSA" || header.Kid == "" {
		return ProductClaims{}, errors.New("passage: unsupported token header")
	}
	payloadBytes, err := decode(parts[1])
	if err != nil {
		return ProductClaims{}, errors.New("passage: malformed token claims")
	}
	var claims ProductClaims
	if json.Unmarshal(payloadBytes, &claims) != nil {
		return ProductClaims{}, errors.New("passage: malformed token claims")
	}
	signature, err := decode(parts[2])
	if err != nil || len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, []byte(parts[0]+"."+parts[1]), signature) {
		return ProductClaims{}, errors.New("passage: invalid token signature")
	}
	if claims.Issuer != issuer || claims.Audience != string(audience) || claims.Subject == "" || claims.OrgID == "" || claims.ExpiresAt <= now.Unix() || claims.IssuedAt > now.Add(2*time.Minute).Unix() {
		return ProductClaims{}, errors.New("passage: invalid token claims")
	}
	claims.KeyID = header.Kid
	return claims, nil
}

func applyMutationHeaders(req *http.Request, options []MutationOptions) {
	if len(options) == 0 {
		return
	}
	if options[0].CSRFToken != "" {
		req.Header.Set("X-CSRF-Token", options[0].CSRFToken)
	}
	if options[0].IdempotencyKey != "" {
		req.Header.Set("Idempotency-Key", options[0].IdempotencyKey)
	}
}

func validPKCE(value string) bool {
	if len(value) < 43 || len(value) > 128 {
		return false
	}
	for _, c := range value {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '.' || c == '_' || c == '~') {
			return false
		}
	}
	return true
}

func (c *Client) request(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = strings.NewReader(string(data))
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.serviceToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.serviceToken)
	}
	return req, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, body, out any) error {
	req, err := c.request(ctx, method, path, body)
	if err != nil {
		return err
	}
	return c.send(req, out)
}

func (c *Client) send(req *http.Request, out any) error {
	response, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var payload ErrorPayload
		_ = json.Unmarshal(data, &payload)
		if payload.Message == "" {
			payload.Message = http.StatusText(response.StatusCode)
		}
		return &APIError{Status: response.StatusCode, Payload: payload}
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

// SessionFromRequest resolves a product admin request through the Passage
// session cookie. It returns nil for an unauthenticated request.
func (c *Client) SessionFromRequest(r *http.Request) (*Account, error) {
	return c.CurrentSession(r.Context(), r.Cookies())
}

// RequireSession is a compact product middleware guard. Product handlers must
// still enforce their own resource-level authorization after this check.
func (c *Client) RequireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session, err := c.SessionFromRequest(r)
		if err != nil {
			http.Error(w, `{"code":"passage_unavailable","message":"identity service unavailable"}`, http.StatusBadGateway)
			return
		}
		if session == nil {
			http.Error(w, `{"code":"unauthenticated","message":"a valid Passage session is required"}`, http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), sessionKey{}, session)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type sessionKey struct{}

func SessionFromContext(ctx context.Context) (*Account, bool) {
	session, ok := ctx.Value(sessionKey{}).(*Account)
	return session, ok
}
