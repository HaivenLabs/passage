package passage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	passagemigrations "github.com/haivenlabs/passage/backend"
	"github.com/jackc/pgx/v5/pgxpool"
)

func containsCookie(cookies []*http.Cookie, name string) bool {
	for _, cookie := range cookies {
		if cookie.Name == name && cookie.Value != "" {
			return true
		}
	}
	return false
}

func TestRegistrationVerificationLoginAndTenantIsolation(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reset := func() {
		t.Helper()
		if _, resetErr := db.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); resetErr != nil {
			t.Fatal(resetErr)
		}
	}
	assertMigrated := func() {
		t.Helper()
		var versions, apps int
		if scanErr := db.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&versions); scanErr != nil || versions != 6 {
			t.Fatalf("migration versions=%d err=%v", versions, scanErr)
		}
		if scanErr := db.QueryRow(ctx, `SELECT count(*) FROM applications`).Scan(&apps); scanErr != nil || apps != 2 {
			t.Fatalf("applications=%d err=%v", apps, scanErr)
		}
	}
	reset()
	if err = passagemigrations.RunPool(ctx, db); err != nil {
		t.Fatalf("clean migrations: %v", err)
	}
	assertMigrated()
	if err = passagemigrations.RunPool(ctx, db); err != nil {
		t.Fatalf("idempotent migration rerun: %v", err)
	}
	assertMigrated()
	downSQL, err := os.ReadFile(filepath.Join("..", "..", "migrations", "000002_product_handoffs.down.sql"))
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, string(downSQL)); err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM schema_migrations WHERE version=2`)
	}
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var removed bool
	if err = db.QueryRow(ctx, `SELECT to_regclass('public.authorization_codes') IS NULL`).Scan(&removed); err != nil || !removed {
		t.Fatalf("down did not remove handoff tables: %v", err)
	}
	if err = passagemigrations.RunPool(ctx, db); err != nil {
		t.Fatalf("reapply after down: %v", err)
	}
	assertMigrated()
	reset()
	migration, err := os.ReadFile(filepath.Join("..", "..", "migrations", "000001_slice1.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, string(migration)); err != nil {
		t.Fatal(err)
	}
	if err = passagemigrations.RunPool(ctx, db); err != nil {
		t.Fatalf("upgrade existing Slice 1 schema: %v", err)
	}
	assertMigrated()
	a, err := New(ctx, dsn, Config{Environment: "test", EmailProviderName: "fake", EmailProvider: NewFakeEmail(), RateLimitBackend: "memory", ProviderConfigurationToken: "configuration-token-long-enough", IdentityProviders: map[string]ExternalIdentityProvider{"google": fakeExternalIdentityProvider{identity: ExternalIdentity{Subject: "google-owner-1", Email: "owner@example.com", EmailVerified: true}}}}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	server := httptest.NewServer(a.Handler())
	defer server.Close()
	providerRequest, _ := http.NewRequest(http.MethodPut, server.URL+"/api/v1/internal/applications/heard/identity-providers/google", strings.NewReader(`{"provider_client_id":"heard-google-client","provider_client_secret":"heard-google-secret","redirect_uri":"http://localhost:3020/api/v1/auth/external/google/callback"}`))
	providerRequest.Header.Set("Content-Type", "application/json")
	providerRequest.Header.Set("Authorization", "Bearer configuration-token-long-enough")
	providerResponse, providerErr := http.DefaultClient.Do(providerRequest)
	if providerErr != nil || providerResponse.StatusCode != http.StatusNoContent {
		t.Fatalf("configure provider status=%v err=%v", providerResponse, providerErr)
	}
	providerResponse.Body.Close()
	var encryptedSecret []byte
	if err = db.QueryRow(ctx, `SELECT encrypted_client_secret FROM identity_provider_connections WHERE application_client_id='heard' AND provider='google'`).Scan(&encryptedSecret); err != nil || bytes.Contains(encryptedSecret, []byte("heard-google-secret")) {
		t.Fatalf("provider secret was not persisted safely: err=%v", err)
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	callWithKey := func(method, path, body, csrf, idempotencyKey string) (*http.Response, string) {
		req, _ := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Request-ID", "test-request")
		if idempotencyKey != "" {
			req.Header.Set("Idempotency-Key", idempotencyKey)
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		resp, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, string(b)
	}
	call := func(method, path, body, csrf string) (*http.Response, string) {
		return callWithKey(method, path, body, csrf, "slice1-test-key")
	}
	unauthenticatedClient := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	unauthenticatedRequest, _ := http.NewRequest(http.MethodGet, server.URL+"/api/v1/oauth/authorize?client_id=heard&redirect_uri="+url.QueryEscape("http://localhost:3010/api/v1/auth/callback")+"&state=state-unauthenticated&code_challenge="+strings.Repeat("c", 43)+"&code_challenge_method=S256", nil)
	unauthenticatedResponse, err := unauthenticatedClient.Do(unauthenticatedRequest)
	if err != nil {
		t.Fatal(err)
	}
	unauthenticatedLocation, _ := url.Parse(unauthenticatedResponse.Header.Get("Location"))
	unauthenticatedResponse.Body.Close()
	if unauthenticatedResponse.StatusCode != http.StatusFound || unauthenticatedLocation.Scheme != "http" || unauthenticatedLocation.Host != "localhost:3000" || unauthenticatedLocation.Path != "/login" || !strings.HasPrefix(unauthenticatedLocation.Query().Get("return_to"), "/api/v1/oauth/authorize?") {
		t.Fatalf("unsafe cross-origin login continuation: %d %s", unauthenticatedResponse.StatusCode, unauthenticatedLocation)
	}
	resp, _ := call("POST", "/api/v1/auth/register", `{"email":"owner@example.com","password":"correct horse battery staple"}`, "")
	if resp.StatusCode != 201 {
		t.Fatalf("register=%d", resp.StatusCode)
	}
	resp, _ = call("POST", "/api/v1/auth/register", `{"email":"owner@example.com","password":"correct horse battery staple"}`, "")
	if resp.StatusCode != 201 || resp.Header.Get("Idempotency-Replayed") != "true" {
		t.Fatalf("registration idempotency=%d replay=%q", resp.StatusCode, resp.Header.Get("Idempotency-Replayed"))
	}
	var registrationRequestHash []byte
	if err := db.QueryRow(ctx, `SELECT request_hash FROM idempotency_keys WHERE operation='auth.register' AND key='slice1-test-key'`).Scan(&registrationRequestHash); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(registrationRequestHash, hashToken("owner@example.com\x00correct horse battery staple")) {
		t.Fatal("registration stored a fast password-derived fingerprint")
	}
	messages := a.mail.For("owner@example.com")
	if len(messages) != 1 {
		t.Fatal("verification not delivered")
	}
	resp, _ = call("POST", "/api/v1/auth/verify-email", `{"token":"`+messages[0].Token+`"}`, "")
	if resp.StatusCode != 204 {
		t.Fatalf("verify=%d", resp.StatusCode)
	}
	if cookies := jar.Cookies(reqURL(t, server.URL)); !containsCookie(cookies, sessionCookie) {
		t.Fatal("email verification did not establish an authenticated session")
	}
	var ownerID string
	if err := db.QueryRow(ctx, `SELECT id FROM users WHERE email='owner@example.com'`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO external_identities(provider,subject,user_id,email_at_link_time) VALUES('google','google-owner-1',$1,'owner@example.com')`, ownerID); err != nil {
		t.Fatal(err)
	}
	resp, _ = call("POST", "/api/v1/auth/login", `{"email":"owner@example.com","password":"correct horse battery staple"}`, "")
	if resp.StatusCode != 200 {
		t.Fatalf("login=%d", resp.StatusCode)
	}
	csrf := ""
	for _, c := range jar.Cookies(reqURL(t, server.URL)) {
		if c.Name == csrfCookie {
			csrf = c.Value
		}
	}
	resp, orgBody := call("POST", "/api/v1/organizations", `{"name":"Acme"}`, csrf)
	if resp.StatusCode != 201 {
		t.Fatalf("create org=%d", resp.StatusCode)
	}
	var org struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(orgBody), &org); err != nil || org.ID == "" {
		t.Fatalf("organization response: %s", orgBody)
	}
	resp, _ = call("POST", "/api/v1/organizations", `{"name":"Acme"}`, csrf)
	if resp.StatusCode != 201 || resp.Header.Get("Idempotency-Replayed") != "true" {
		t.Fatalf("organization idempotency=%d", resp.StatusCode)
	}
	resp, _ = call("POST", "/api/v1/organizations", `{"name":"Changed payload"}`, csrf)
	if resp.StatusCode != 409 {
		t.Fatalf("idempotency conflict=%d", resp.StatusCode)
	}
	resp, _ = call("POST", "/api/v1/organizations", `{"name":"No CSRF"}`, "")
	if resp.StatusCode != 403 {
		t.Fatalf("csrf failure=%d", resp.StatusCode)
	}
	// A random tenant id is indistinguishable from an inaccessible tenant.
	resp, _ = call("PUT", "/api/v1/organizations/00000000-0000-4000-8000-000000000000/product-access/heard", "{}", csrf)
	if resp.StatusCode != 403 {
		t.Fatalf("cross-tenant grant=%d", resp.StatusCode)
	}
	resp, _ = call("PUT", "/api/v1/organizations/"+org.ID+"/product-access/heard", "{}", csrf)
	if resp.StatusCode != 200 {
		t.Fatalf("grant heard=%d", resp.StatusCode)
	}
	// Given Heard renders its own Google button, the provider round trip resumes
	// the exact PKCE request without a Passage-hosted login screen.
	externalJar, _ := cookiejar.New(nil)
	externalClient := &http.Client{Jar: externalJar, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	externalReturn := "/api/v1/oauth/authorize?client_id=heard&redirect_uri=" + url.QueryEscape("http://localhost:3010/api/v1/auth/callback") + "&state=state-google-headless&code_challenge=" + strings.Repeat("c", 43) + "&code_challenge_method=S256"
	externalStart, _ := externalClient.Get(server.URL + "/api/v1/auth/external/google/start?return_to=" + url.QueryEscape(externalReturn))
	providerLocation, _ := url.Parse(externalStart.Header.Get("Location"))
	externalStart.Body.Close()
	if externalStart.StatusCode != http.StatusFound || providerLocation.Host != "provider.example" || providerLocation.Query().Get("state") == "" {
		t.Fatalf("external start=%d %s", externalStart.StatusCode, providerLocation)
	}
	externalCallback, _ := externalClient.Get(server.URL + "/api/v1/auth/external/google/callback?code=provider-code&state=" + url.QueryEscape(providerLocation.Query().Get("state")))
	continuationLocation, _ := url.Parse(externalCallback.Header.Get("Location"))
	externalCallback.Body.Close()
	if externalCallback.StatusCode != http.StatusFound || continuationLocation.Path != "/api/v1/oauth/authorize" {
		t.Fatalf("external callback=%d %s", externalCallback.StatusCode, continuationLocation)
	}
	externalAuthorize, _ := externalClient.Get(server.URL + continuationLocation.RequestURI())
	productLocation, _ := url.Parse(externalAuthorize.Header.Get("Location"))
	externalAuthorize.Body.Close()
	if externalAuthorize.StatusCode != http.StatusFound || productLocation.Host != "localhost:3010" || productLocation.Query().Get("code") == "" || productLocation.Query().Get("state") != "state-google-headless" {
		t.Fatalf("headless product return=%d %s", externalAuthorize.StatusCode, productLocation)
	}
	var linkedIdentities int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM external_identities WHERE provider='google' AND subject='google-owner-1'`).Scan(&linkedIdentities); err != nil || linkedIdentities != 1 {
		t.Fatalf("linked identities=%d err=%v", linkedIdentities, err)
	}
	// Given the customer completes the provider flow after Passage's ten-minute
	// state window, return the validated product callback so Heard can offer a
	// fresh sign-in instead of showing a Passage-hosted error.
	expiredStart, _ := externalClient.Get(server.URL + "/api/v1/auth/external/google/start?return_to=" + url.QueryEscape(externalReturn))
	expiredProviderLocation, _ := url.Parse(expiredStart.Header.Get("Location"))
	expiredStart.Body.Close()
	if expiredStart.StatusCode != http.StatusFound {
		t.Fatalf("expired external start=%d", expiredStart.StatusCode)
	}
	if _, err := db.Exec(ctx, `UPDATE external_auth_requests SET expires_at=now()-interval '1 second' WHERE state_hash=$1`, hashToken(expiredProviderLocation.Query().Get("state"))); err != nil {
		t.Fatal(err)
	}
	expiredProviderCallback, _ := externalClient.Get(server.URL + "/api/v1/auth/external/google/callback?code=provider-code&state=" + url.QueryEscape(expiredProviderLocation.Query().Get("state")))
	expiredProviderReturn, _ := url.Parse(expiredProviderCallback.Header.Get("Location"))
	expiredProviderCallback.Body.Close()
	if expiredProviderCallback.StatusCode != http.StatusFound || expiredProviderReturn.Host != "localhost:3010" || expiredProviderReturn.Path != "/api/v1/auth/callback" || expiredProviderReturn.Query().Get("error") != "provider_session_expired" || expiredProviderReturn.Query().Get("state") != "state-google-headless" {
		t.Fatalf("expired Google state did not return to product: status=%d location=%s", expiredProviderCallback.StatusCode, expiredProviderReturn)
	}
	// Sign in with Google must never silently provision an unknown identity.
	a.cfg.IdentityProviders["google"] = fakeExternalIdentityProvider{identity: ExternalIdentity{Subject: "google-unknown-1", Email: "owner@example.com", EmailVerified: true}}
	unknownStart, _ := externalClient.Get(server.URL + "/api/v1/auth/external/google/start?return_to=" + url.QueryEscape(externalReturn))
	unknownProviderLocation, _ := url.Parse(unknownStart.Header.Get("Location"))
	unknownStart.Body.Close()
	unknownCallback, _ := externalClient.Get(server.URL + "/api/v1/auth/external/google/callback?code=provider-code&state=" + url.QueryEscape(unknownProviderLocation.Query().Get("state")))
	unknownLocation, _ := url.Parse(unknownCallback.Header.Get("Location"))
	unknownCallback.Body.Close()
	if unknownCallback.StatusCode != http.StatusFound || unknownLocation.Query().Get("error") != "identity_not_registered" {
		t.Fatalf("unknown Google identity was not rejected: status=%d location=%s", unknownCallback.StatusCode, unknownLocation)
	}
	var ownerUsers int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM users WHERE email='owner@example.com'`).Scan(&ownerUsers); err != nil || ownerUsers != 1 {
		t.Fatalf("unknown Google identity changed users: count=%d err=%v", ownerUsers, err)
	}
	// Sign up with Google is a distinct, explicit intent. It may create only a
	// new verified identity, then atomically bootstrap the requested product org.
	a.cfg.IdentityProviders["google"] = fakeExternalIdentityProvider{identity: ExternalIdentity{Subject: "google-signup-1", Email: "google-owner@example.com", EmailVerified: true}}
	signupReturn := "/api/v1/oauth/authorize?client_id=heard&redirect_uri=" + url.QueryEscape("http://localhost:3010/api/v1/auth/callback") + "&state=state-google-signup&code_challenge=" + strings.Repeat("d", 43) + "&code_challenge_method=S256&intent=register&organization_name=" + url.QueryEscape("Google Cafe")
	signupStart, _ := externalClient.Get(server.URL + "/api/v1/auth/external/google/start?return_to=" + url.QueryEscape(signupReturn))
	signupProviderLocation, _ := url.Parse(signupStart.Header.Get("Location"))
	signupStart.Body.Close()
	signupCallback, _ := externalClient.Get(server.URL + "/api/v1/auth/external/google/callback?code=provider-code&state=" + url.QueryEscape(signupProviderLocation.Query().Get("state")))
	signupContinuation, _ := url.Parse(signupCallback.Header.Get("Location"))
	signupCallback.Body.Close()
	if signupCallback.StatusCode != http.StatusFound || signupContinuation.Path != "/api/v1/oauth/authorize" {
		t.Fatalf("Google signup did not resume product authorization: %d %s", signupCallback.StatusCode, signupContinuation)
	}
	signupAuthorize, _ := externalClient.Get(server.URL + signupContinuation.RequestURI())
	signupProductLocation, _ := url.Parse(signupAuthorize.Header.Get("Location"))
	signupAuthorize.Body.Close()
	if signupAuthorize.StatusCode != http.StatusFound || signupProductLocation.Host != "localhost:3010" || signupProductLocation.Query().Get("code") == "" {
		t.Fatalf("Google signup did not return directly to Heard: %d %s", signupAuthorize.StatusCode, signupProductLocation)
	}
	var googleUsers, googleIdentities, googleMemberships int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM users WHERE email='google-owner@example.com'`).Scan(&googleUsers); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM external_identities WHERE provider='google' AND subject='google-signup-1'`).Scan(&googleIdentities); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM organization_memberships m JOIN users u ON u.id=m.user_id WHERE u.email='google-owner@example.com' AND m.role='owner'`).Scan(&googleMemberships); err != nil {
		t.Fatal(err)
	}
	if googleUsers != 1 || googleIdentities != 1 || googleMemberships != 1 {
		t.Fatalf("Google signup provisioning users=%d identities=%d owner_memberships=%d", googleUsers, googleIdentities, googleMemberships)
	}
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	verifier := strings.Repeat("v", 43)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	authorize := func(state, redirect, ch string) (*http.Response, string) {
		path := "/api/v1/oauth/authorize?client_id=heard&redirect_uri=" + url.QueryEscape(redirect) + "&state=" + url.QueryEscape(state) + "&code_challenge=" + url.QueryEscape(ch) + "&code_challenge_method=S256"
		return call("GET", path, "", "")
	}
	callback := "http://localhost:3010/api/v1/auth/callback"
	resp, _ = authorize("state-1234567890-safe", callback, challenge)
	if resp.StatusCode != 302 {
		t.Fatalf("authorize=%d", resp.StatusCode)
	}
	location, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	code := location.Query().Get("code")
	if code == "" || location.Query().Get("state") != "state-1234567890-safe" || location.Query().Get("access_token") != "" {
		t.Fatalf("unsafe callback %s", location)
	}
	var plaintextCodes int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM authorization_codes WHERE code_hash=$1`, []byte(code)).Scan(&plaintextCodes); err != nil || plaintextCodes != 0 {
		t.Fatalf("authorization code stored in plaintext count=%d err=%v", plaintextCodes, err)
	}
	exchange := func(codeValue, clientID, redirect, check string) (*http.Response, string) {
		payload, _ := json.Marshal(map[string]string{"grant_type": "authorization_code", "code": codeValue, "client_id": clientID, "redirect_uri": redirect, "code_verifier": check})
		return call("POST", "/api/v1/oauth/token", string(payload), "")
	}
	resp, tokenBody := exchange(code, "heard", callback, verifier)
	if resp.StatusCode != 200 || strings.Contains(resp.Header.Get("Location"), "access_token") {
		t.Fatalf("exchange=%d %s", resp.StatusCode, tokenBody)
	}
	resp, _ = exchange(code, "heard", callback, verifier)
	if resp.StatusCode != 400 {
		t.Fatalf("replay=%d", resp.StatusCode)
	}
	resp, _ = authorize("state-wrong-verifier", callback, challenge)
	wrongLocation, _ := url.Parse(resp.Header.Get("Location"))
	resp, _ = exchange(wrongLocation.Query().Get("code"), "heard", callback, strings.Repeat("x", 43))
	if resp.StatusCode != 400 {
		t.Fatalf("wrong verifier=%d", resp.StatusCode)
	}
	resp, _ = authorize("state-wrong-client", callback, challenge)
	wrongClientLocation, _ := url.Parse(resp.Header.Get("Location"))
	resp, _ = exchange(wrongClientLocation.Query().Get("code"), "qurl", callback, verifier)
	if resp.StatusCode != 400 {
		t.Fatalf("wrong client=%d", resp.StatusCode)
	}
	resp, _ = authorize("state-expired-code", callback, challenge)
	expiredLocation, _ := url.Parse(resp.Header.Get("Location"))
	expiredCode := expiredLocation.Query().Get("code")
	_, _ = db.Exec(ctx, `UPDATE authorization_codes SET expires_at=now()-interval '1 second' WHERE code_hash=$1`, hashToken(expiredCode))
	resp, _ = exchange(expiredCode, "heard", callback, verifier)
	if resp.StatusCode != 400 {
		t.Fatalf("expired=%d", resp.StatusCode)
	}
	resp, _ = authorize("state-open-redirect", "https://evil.example/callback", challenge)
	if resp.StatusCode != 400 || resp.Header.Get("Location") != "" {
		t.Fatalf("open redirect accepted=%d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	var audits, outbox int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM audit_events`).Scan(&audits); err != nil || audits < 3 {
		t.Fatalf("audit events=%d err=%v", audits, err)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM outbox_events`).Scan(&outbox); err != nil || outbox < 3 {
		t.Fatalf("outbox events=%d err=%v", outbox, err)
	}
	var handoffAudits, handoffEvents int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action IN ('authorization_code.issued','authorization_code.exchanged')`).Scan(&handoffAudits)
	_ = db.QueryRow(ctx, `SELECT count(*) FROM outbox_events WHERE event_type IN ('authorization_code.issued','authorization_code.exchanged')`).Scan(&handoffEvents)
	if handoffAudits < 2 || handoffEvents < 2 {
		t.Fatalf("handoff audit/outbox=%d/%d", handoffAudits, handoffEvents)
	}

	// Given a newly verified account with no memberships, Passage can create
	// exactly one owner organization and grant the requesting product.
	resp, registrationBody := callWithKey("POST", "/api/v1/auth/register", `{"email":"new-owner@example.com","password":"another correct horse battery"}`, "", "new-user-register-key")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("new registration=%d %s", resp.StatusCode, registrationBody)
	}
	var registration struct {
		UserID string `json:"user_id"`
	}
	_ = json.Unmarshal([]byte(registrationBody), &registration)
	newMessages := a.mail.For("new-owner@example.com")
	if len(newMessages) != 1 {
		t.Fatalf("new verification messages=%d", len(newMessages))
	}
	resp, _ = call("POST", "/api/v1/auth/verify-email", `{"token":"`+newMessages[0].Token+`"}`, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("new verification=%d", resp.StatusCode)
	}
	resp, _ = call("POST", "/api/v1/auth/login", `{"email":"new-owner@example.com","password":"another correct horse battery"}`, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("new login=%d", resp.StatusCode)
	}
	csrf = ""
	for _, cookie := range jar.Cookies(reqURL(t, server.URL)) {
		if cookie.Name == csrfCookie {
			csrf = cookie.Value
		}
	}
	autoOnboardingPath := "/api/v1/oauth/authorize?client_id=heard&redirect_uri=" + url.QueryEscape(callback) + "&state=state-new-onboarding&code_challenge=" + url.QueryEscape(challenge) + "&code_challenge_method=S256&intent=register&organization_name=" + url.QueryEscape("New Restaurant")
	resp, _ = call("GET", autoOnboardingPath, "", "")
	onboardingLocation, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusFound || onboardingLocation.Host != "localhost:3010" || onboardingLocation.Query().Get("code") == "" {
		t.Fatalf("headless onboarding continuation=%d %s", resp.StatusCode, onboardingLocation)
	}
	resp, _ = exchange(onboardingLocation.Query().Get("code"), "heard", callback, verifier)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("headless onboarding exchange=%d", resp.StatusCode)
	}
	var membershipCount int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM organization_memberships WHERE user_id=$1 AND role='owner'`, registration.UserID).Scan(&membershipCount)
	if membershipCount != 1 {
		t.Fatalf("bootstrap owner memberships=%d", membershipCount)
	}
	_, _ = db.Exec(ctx, `UPDATE sessions SET active_organization_id=NULL WHERE user_id=$1`, registration.UserID)
	resp, _ = callWithKey("POST", "/api/v1/onboarding/product-access", `{"product_key":"qurl","organization_name":"Unauthorized second org"}`, csrf, "second-bootstrap-key")
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("second bootstrap=%d", resp.StatusCode)
	}
	var organizationCount int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM organization_memberships WHERE user_id=$1`, registration.UserID).Scan(&organizationCount)
	if organizationCount != 1 {
		t.Fatalf("second bootstrap created membership=%d", organizationCount)
	}
	var bootstrappedOrg string
	_ = db.QueryRow(ctx, `SELECT organization_id FROM organization_memberships WHERE user_id=$1`, registration.UserID).Scan(&bootstrappedOrg)
	resp, _ = call("POST", "/api/v1/organizations/"+bootstrappedOrg+"/activate", `{}`, csrf)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reactivate bootstrap org=%d", resp.StatusCode)
	}
	resp, _ = authorize("state-onboarding-complete", callback, challenge)
	completedLocation, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusFound || completedLocation.Host != "localhost:3010" || completedLocation.Query().Get("code") == "" {
		t.Fatalf("authorize after onboarding=%d %s", resp.StatusCode, completedLocation)
	}
	resp, _ = exchange(completedLocation.Query().Get("code"), "heard", callback, verifier)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("exchange after onboarding=%d", resp.StatusCode)
	}

	// Given an event on its eighth failed delivery, the worker dead-letters it
	// and the operator replay path makes it eligible without changing payload.
	_, _ = db.Exec(ctx, `UPDATE outbox_events SET published_at=now() WHERE published_at IS NULL`)
	deadLetterID := "00000000-0000-4000-8000-000000000099"
	_, err = db.Exec(ctx, `INSERT INTO outbox_events(id,event_type,version,payload,attempts) VALUES($1,'user.created',1,$2,7)`, deadLetterID, []byte(`{"user_id":"00000000-0000-4000-8000-000000000098"}`))
	if err != nil {
		t.Fatal(err)
	}
	processed, err := a.PublishOutboxOnce(ctx, func(context.Context, OutboxEvent) error { return errors.New("provider unavailable") })
	if err != nil || !processed {
		t.Fatalf("dead letter delivery=%v/%v", processed, err)
	}
	var deadLettered bool
	_ = db.QueryRow(ctx, `SELECT dead_lettered_at IS NOT NULL FROM outbox_events WHERE id=$1`, deadLetterID).Scan(&deadLettered)
	if !deadLettered {
		t.Fatal("event was not dead-lettered")
	}
	replayed, err := ReplayOutboxEvents(ctx, dsn, []string{deadLetterID})
	if err != nil || replayed != 1 {
		t.Fatalf("outbox replay=%d/%v", replayed, err)
	}
	var replayCount, attempts int
	_ = db.QueryRow(ctx, `SELECT replay_count,attempts FROM outbox_events WHERE id=$1 AND dead_lettered_at IS NULL`, deadLetterID).Scan(&replayCount, &attempts)
	if replayCount != 1 || attempts != 0 {
		t.Fatalf("replay state=%d/%d", replayCount, attempts)
	}

	// A provider outage never strands a committed registration behind
	// email_exists: registration succeeds and the generic resend path recovers.
	workingEmail := a.email
	a.email = failingEmailProvider{}
	resp, _ = callWithKey("POST", "/api/v1/auth/register", `{"email":"delivery-outage@example.com","password":"a recoverable registration password"}`, "", "delivery-outage-register")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("registration during provider outage=%d", resp.StatusCode)
	}
	a.email = workingEmail
	resp, body := call("POST", "/api/v1/auth/verification/resend", `{"email":"delivery-outage@example.com"}`, "")
	if resp.StatusCode != http.StatusAccepted || body != "" || len(a.mail.For("delivery-outage@example.com")) != 1 {
		t.Fatalf("verification resend recovery=%d %q", resp.StatusCode, body)
	}
	resp, nonexistentBody := call("POST", "/api/v1/auth/verification/resend", `{"email":"does-not-exist@example.com"}`, "")
	if resp.StatusCode != http.StatusAccepted || nonexistentBody != body {
		t.Fatalf("verification resend enumerated account=%d %q", resp.StatusCode, nonexistentBody)
	}

	previousHash := generatePasswordHash
	hashCalls := 0
	generatePasswordHash = func(password []byte, cost int) ([]byte, error) {
		hashCalls++
		return previousHash(password, cost)
	}
	resp, _ = call("POST", "/api/v1/auth/password-reset/confirm", `{"token":"invalid-token","password":"a sufficiently long password"}`, "")
	generatePasswordHash = previousHash
	if resp.StatusCode != http.StatusBadRequest || hashCalls != 0 {
		t.Fatalf("invalid reset status/hash calls=%d/%d", resp.StatusCode, hashCalls)
	}
}

type failingEmailProvider struct{}

func (failingEmailProvider) Deliver(string, string, string) error {
	return errors.New("provider unavailable")
}

type fakeExternalIdentityProvider struct{ identity ExternalIdentity }

func (f fakeExternalIdentityProvider) AuthorizationURL(state, nonce string) string {
	return "https://provider.example/authorize?state=" + url.QueryEscape(state) + "&nonce=" + url.QueryEscape(nonce)
}

func (f fakeExternalIdentityProvider) Authenticate(context.Context, string, string) (ExternalIdentity, error) {
	return f.identity, nil
}

func reqURL(t *testing.T, raw string) *url.URL {
	r, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
