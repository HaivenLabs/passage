package passage

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ExternalIdentityProvider keeps provider protocol details outside Passage's
// account and session domain.
type ExternalIdentityProvider interface {
	AuthorizationURL(state, nonce string) string
	Authenticate(context.Context, string, string) (ExternalIdentity, error)
}

type ExternalIdentity struct {
	Subject       string
	Email         string
	EmailVerified bool
}

type GoogleIdentityProvider struct {
	clientID, clientSecret, redirectURL                string
	authorizationEndpoint, tokenEndpoint, jwksEndpoint string
	httpClient                                         *http.Client
	mu                                                 sync.Mutex
	keys                                               map[string]*rsa.PublicKey
	keysExpiresAt                                      time.Time
}

func NewGoogleIdentityProvider(clientID, clientSecret, redirectURL string) (*GoogleIdentityProvider, error) {
	if strings.TrimSpace(clientID) == "" || strings.TrimSpace(clientSecret) == "" {
		return nil, errors.New("Google identity requires a client ID and client secret")
	}
	redirect, err := url.Parse(redirectURL)
	if err != nil || redirect.Scheme == "" || redirect.Host == "" || redirect.User != nil || redirect.Fragment != "" {
		return nil, errors.New("Google redirect URL must be an absolute URL without credentials or fragment")
	}
	redirectIP := net.ParseIP(redirect.Hostname())
	if redirect.Scheme != "https" && redirect.Hostname() != "localhost" && (redirectIP == nil || !redirectIP.IsLoopback()) {
		return nil, errors.New("Google redirect URL must use https except on loopback")
	}
	return &GoogleIdentityProvider{
		clientID: clientID, clientSecret: clientSecret, redirectURL: redirectURL,
		authorizationEndpoint: "https://accounts.google.com/o/oauth2/v2/auth",
		tokenEndpoint:         "https://oauth2.googleapis.com/token",
		jwksEndpoint:          "https://www.googleapis.com/oauth2/v3/certs",
		httpClient:            &http.Client{Timeout: 10 * time.Second},
	}, nil
}

func (p *GoogleIdentityProvider) AuthorizationURL(state, nonce string) string {
	query := url.Values{
		"client_id": {p.clientID}, "redirect_uri": {p.redirectURL},
		"response_type": {"code"}, "scope": {"openid email profile"},
		"state": {state}, "nonce": {nonce}, "prompt": {"select_account"},
	}
	return p.authorizationEndpoint + "?" + query.Encode()
}

func (p *GoogleIdentityProvider) Authenticate(ctx context.Context, code, expectedNonce string) (ExternalIdentity, error) {
	form := url.Values{"code": {code}, "client_id": {p.clientID}, "client_secret": {p.clientSecret}, "redirect_uri": {p.redirectURL}, "grant_type": {"authorization_code"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return ExternalIdentity{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return ExternalIdentity{}, fmt.Errorf("exchange Google authorization code: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return ExternalIdentity{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return ExternalIdentity{}, fmt.Errorf("Google token endpoint returned HTTP %d", resp.StatusCode)
	}
	var token struct {
		IDToken string `json:"id_token"`
	}
	if json.Unmarshal(body, &token) != nil || token.IDToken == "" {
		return ExternalIdentity{}, errors.New("Google token response did not contain an ID token")
	}
	return p.verifyIDToken(ctx, token.IDToken, expectedNonce)
}

func (p *GoogleIdentityProvider) verifyIDToken(ctx context.Context, raw, expectedNonce string) (ExternalIdentity, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return ExternalIdentity{}, errors.New("invalid Google ID token")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return ExternalIdentity{}, errors.New("invalid Google ID token header")
	}
	var header struct {
		Algorithm string `json:"alg"`
		KeyID     string `json:"kid"`
	}
	if json.Unmarshal(headerBytes, &header) != nil || header.Algorithm != "RS256" || header.KeyID == "" {
		return ExternalIdentity{}, errors.New("unsupported Google ID token signature")
	}
	key, err := p.signingKey(ctx, header.KeyID)
	if err != nil {
		return ExternalIdentity{}, err
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return ExternalIdentity{}, errors.New("invalid Google ID token signature")
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature) != nil {
		return ExternalIdentity{}, errors.New("invalid Google ID token signature")
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ExternalIdentity{}, errors.New("invalid Google ID token payload")
	}
	var claims struct {
		Issuer        string `json:"iss"`
		Subject       string `json:"sub"`
		Audience      string `json:"aud"`
		ExpiresAt     int64  `json:"exp"`
		IssuedAt      int64  `json:"iat"`
		Nonce         string `json:"nonce"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
	}
	if json.Unmarshal(payloadBytes, &claims) != nil {
		return ExternalIdentity{}, errors.New("invalid Google ID token claims")
	}
	now := time.Now().Unix()
	issuerOK := claims.Issuer == "https://accounts.google.com" || claims.Issuer == "accounts.google.com"
	nonceOK := subtle.ConstantTimeCompare(hashToken(claims.Nonce), hashToken(expectedNonce)) == 1
	email, emailOK := normalizedEmail(claims.Email)
	if !issuerOK || claims.Audience != p.clientID || claims.Subject == "" || claims.ExpiresAt <= now || claims.IssuedAt > now+60 || !nonceOK || !emailOK || !claims.EmailVerified {
		return ExternalIdentity{}, errors.New("Google ID token claims are invalid")
	}
	return ExternalIdentity{Subject: claims.Subject, Email: email, EmailVerified: true}, nil
}

func (p *GoogleIdentityProvider) signingKey(ctx context.Context, keyID string) (*rsa.PublicKey, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if key := p.keys[keyID]; key != nil && time.Now().Before(p.keysExpiresAt) {
		return key, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.jwksEndpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch Google signing keys: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Google signing keys returned HTTP %d", resp.StatusCode)
	}
	var jwks struct {
		Keys []struct {
			KeyID     string `json:"kid"`
			KeyType   string `json:"kty"`
			Algorithm string `json:"alg"`
			Modulus   string `json:"n"`
			Exponent  string `json:"e"`
		} `json:"keys"`
	}
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	if decoder.Decode(&jwks) != nil {
		return nil, errors.New("invalid Google signing keys")
	}
	keys := map[string]*rsa.PublicKey{}
	for _, jwk := range jwks.Keys {
		if jwk.KeyType != "RSA" || jwk.Algorithm != "RS256" {
			continue
		}
		nBytes, nErr := base64.RawURLEncoding.DecodeString(jwk.Modulus)
		eBytes, eErr := base64.RawURLEncoding.DecodeString(jwk.Exponent)
		if nErr != nil || eErr != nil || len(eBytes) == 0 || len(eBytes) > 4 {
			continue
		}
		var padded [4]byte
		copy(padded[4-len(eBytes):], eBytes)
		exponent := int(binary.BigEndian.Uint32(padded[:]))
		if exponent > 1 {
			keys[jwk.KeyID] = &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: exponent}
		}
	}
	p.keys, p.keysExpiresAt = keys, time.Now().Add(time.Hour)
	if key := keys[keyID]; key != nil {
		return key, nil
	}
	return nil, errors.New("Google signing key was not found")
}
