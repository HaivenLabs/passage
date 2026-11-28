package passage

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestGoogleProviderUsesAuthorizationCodeOIDCAndVerifiesIdentity(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	kid := "google-test-key"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if r.Method != http.MethodPost {
				t.Errorf("token method=%s", r.Method)
			}
			_ = r.ParseForm()
			if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "one-time-code" || r.Form.Get("client_secret") != "secret" {
				t.Errorf("token form=%v", r.Form)
			}
			claims := map[string]any{"iss": "https://accounts.google.com", "sub": "google-subject-1", "aud": "client-id", "exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix(), "nonce": "expected-nonce", "email": "Person@Example.com", "email_verified": true}
			_ = json.NewEncoder(w).Encode(map[string]string{"id_token": signedGoogleTestToken(t, privateKey, kid, claims)})
		case "/jwks":
			e := big.NewInt(int64(privateKey.PublicKey.E)).Bytes()
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{"kid": kid, "kty": "RSA", "alg": "RS256", "n": base64.RawURLEncoding.EncodeToString(privateKey.PublicKey.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(e)}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p, err := NewGoogleIdentityProvider("client-id", "secret", "https://identity.example/api/v1/auth/external/google/callback")
	if err != nil {
		t.Fatal(err)
	}
	p.authorizationEndpoint, p.tokenEndpoint, p.jwksEndpoint, p.httpClient = server.URL+"/authorize", server.URL+"/token", server.URL+"/jwks", server.Client()
	authorization, _ := url.Parse(p.AuthorizationURL("csrf-state", "expected-nonce"))
	if authorization.Query().Get("scope") != "openid email profile" || authorization.Query().Get("response_type") != "code" || authorization.Query().Get("state") != "csrf-state" {
		t.Fatalf("authorization query=%v", authorization.Query())
	}
	identity, err := p.Authenticate(context.Background(), "one-time-code", "expected-nonce")
	if err != nil {
		t.Fatal(err)
	}
	if identity.Subject != "google-subject-1" || identity.Email != "person@example.com" || !identity.EmailVerified {
		t.Fatalf("identity=%+v", identity)
	}
	if _, err = p.Authenticate(context.Background(), "one-time-code", "replayed-nonce"); err == nil {
		t.Fatal("ID token with a different nonce was accepted")
	}
}

func TestGoogleProviderRejectsUnsafeConfigurationAndReturns(t *testing.T) {
	if _, err := NewGoogleIdentityProvider("", "secret", "https://identity.example/callback"); err == nil {
		t.Fatal("missing client ID accepted")
	}
	if _, err := NewGoogleIdentityProvider("client", "secret", "/relative"); err == nil {
		t.Fatal("relative redirect accepted")
	}
	if _, err := NewGoogleIdentityProvider("client", "secret", "http://identity.example/callback"); err == nil {
		t.Fatal("insecure public redirect accepted")
	}
	if safeExternalReturn("https://evil.example") || safeExternalReturn("//evil.example") || safeExternalReturn("/\\evil.example") || !safeExternalReturn("/api/v1/oauth/authorize?client_id=heard") {
		t.Fatal("return_to validation is unsafe")
	}
}

func TestProductionIdentityProvidersAreApplicationScoped(t *testing.T) {
	heardGoogle := fakeExternalIdentityProvider{}
	app := &App{cfg: Config{
		Environment:       "production",
		IdentityProviders: map[string]ExternalIdentityProvider{"google": fakeExternalIdentityProvider{}},
		ApplicationIdentityProviders: map[string]map[string]ExternalIdentityProvider{
			"heard": {"google": heardGoogle},
		},
	}}
	if provider, _ := app.identityProvider(context.Background(), "heard", "google"); provider == nil {
		t.Fatal("Heard-scoped Google provider was not resolved")
	}
	if provider, _ := app.identityProvider(context.Background(), "qurl", "google"); provider != nil {
		t.Fatal("Heard Google credentials leaked into another application")
	}
}

func signedGoogleTestToken(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": kid, "typ": "JWT"})
	payload, _ := json.Marshal(claims)
	unsigned := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(unsigned))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join([]string{unsigned, base64.RawURLEncoding.EncodeToString(signature)}, ".")
}
