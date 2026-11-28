package passage

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestAuthURLAndLogin(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auth/login" || r.Header.Get("Accept") != "application/json" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(LoginResult{UserID: "u1", Email: "a@example.com"})
	}))
	defer server.Close()
	c, err := NewClient(ClientOptions{BaseURL: server.URL, Product: ProductHeard})
	if err != nil {
		t.Fatal(err)
	}
	auth, err := c.AuthURL("register", "http://heard.local/onboarding", "state")
	if err != nil {
		t.Fatal(err)
	}
	if auth == "" {
		t.Fatal("empty auth URL")
	}
	login, err := c.Login(context.Background(), "a@example.com", "pw")
	if err != nil || login.UserID != "u1" {
		t.Fatalf("login: %#v %v", login, err)
	}
}

func TestStructuredErrorAndMiddleware(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":"unauthenticated","message":"no session"}`))
	}))
	defer server.Close()
	c, _ := NewClient(ClientOptions{BaseURL: server.URL, Product: ProductQURL})
	session, err := c.CurrentSession(context.Background(), nil)
	if err != nil || session != nil {
		t.Fatalf("unauthenticated session should be nil: %#v %v", session, err)
	}
}

func TestDecodedListsAndAccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/organizations":
			_, _ = w.Write([]byte(`{"organizations":[{"id":"org1","name":"Cafe"}]}`))
		case "/api/v1/account":
			_, _ = w.Write([]byte(`{"user_id":"u1","email":"a@example.com","email_verified":true,"active_organization_id":"org1"}`))
		case "/api/v1/product-token":
			_, _ = w.Write([]byte(`{"access_token":"token","token_type":"Bearer","expires_in":300}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c, _ := NewClient(ClientOptions{BaseURL: server.URL, Product: ProductHeard})
	orgs, err := c.ListOrganizations(context.Background(), nil)
	if err != nil || len(orgs) != 1 || orgs[0].ID != "org1" {
		t.Fatalf("organizations: %#v %v", orgs, err)
	}
	allowed, err := c.CheckProductAccess(context.Background(), "org1", nil)
	if err != nil || !allowed {
		t.Fatalf("access: %v %v", allowed, err)
	}
}

func TestVerifyProductToken(t *testing.T) {
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Now().UTC().Truncate(time.Second)
	encode := func(value any) string {
		raw, _ := json.Marshal(value)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	header := encode(map[string]string{"alg": "EdDSA", "kid": "passage-ed25519-1"})
	payload := encode(map[string]any{"iss": "http://passage", "aud": "heard", "sub": "user-1", "org_id": "org-1", "roles": []string{"owner"}, "products": []string{"heard"}, "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix()})
	signed := header + "." + payload
	token := signed + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(private, []byte(signed)))
	claims, err := VerifyProductToken(token, public, "http://passage", ProductHeard, now)
	if err != nil || claims.Subject != "user-1" || claims.KeyID != "passage-ed25519-1" {
		t.Fatalf("claims: %#v %v", claims, err)
	}
	tampered := strings.Replace(token, payload, payload+"A", 1)
	_, err = VerifyProductToken(tampered, public, "http://passage", ProductHeard, now)
	if err == nil {
		t.Fatal("tampered token was accepted")
	}
}

func TestPKCEHandoffAndExchange(t *testing.T) {
	pair, err := GeneratePKCE()
	if err != nil || len(pair.CodeVerifier) != 43 || len(pair.CodeChallenge) != 43 {
		t.Fatalf("pkce: %#v %v", pair, err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/oauth/token" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"jwt","token_type":"Bearer","expires_in":300}`))
	}))
	defer server.Close()
	c, _ := NewClient(ClientOptions{BaseURL: server.URL, Product: ProductHeard, CallbackURI: "http://localhost:3010/api/v1/auth/callback"})
	handoff, err := c.ProductHandoffURL(ProductHandoffOptions{State: "state-with-at-least-16", CodeChallenge: pair.CodeChallenge})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(handoff)
	if u.Query().Get("client_id") != "heard" || u.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("handoff URL: %s", handoff)
	}
	external, err := c.ExternalProviderHandoffURL("google", ProductHandoffOptions{State: "state-with-at-least-16", CodeChallenge: pair.CodeChallenge})
	if err != nil {
		t.Fatal(err)
	}
	externalURL, _ := url.Parse(external)
	continuation, _ := url.Parse(externalURL.Query().Get("return_to"))
	if externalURL.Path != "/api/v1/auth/external/google/start" || continuation.Path != "/api/v1/oauth/authorize" || continuation.Query().Get("client_id") != "heard" {
		t.Fatalf("external handoff URL: %s", external)
	}
	token, err := c.ExchangeProductAuthorizationCode(context.Background(), "once", "http://localhost:3010/api/v1/auth/callback", pair.CodeVerifier)
	if err != nil || token.AccessToken != "jwt" {
		t.Fatalf("exchange: %#v %v", token, err)
	}
	if _, _, err := ParseAuthorizationCallback("http://localhost/callback?state=only"); err == nil {
		t.Fatal("missing code accepted")
	}
}
