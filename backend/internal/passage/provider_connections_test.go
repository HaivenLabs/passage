package passage

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProviderSecretEncryptionRoundTripAndRandomNonce(t *testing.T) {
	app := &App{cfg: Config{ProviderConfigurationToken: "configuration-token-long-enough"}}
	first, err := app.encryptProviderSecret([]byte("google-secret"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := app.encryptProviderSecret([]byte("google-secret"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first, []byte("google-secret")) || bytes.Equal(first, second) {
		t.Fatal("provider secret was not randomized and encrypted")
	}
	plain, err := app.decryptProviderSecret(first)
	if err != nil || string(plain) != "google-secret" {
		t.Fatalf("decrypt=%q err=%v", plain, err)
	}
}

func TestProviderConfigurationRejectsMissingServiceAuthentication(t *testing.T) {
	app := &App{cfg: Config{ProviderConfigurationToken: "configuration-token-long-enough"}}
	req := httptest.NewRequest(http.MethodPut, "/api/v1/internal/applications/heard/identity-providers/google", strings.NewReader(`{"provider_client_id":"id","provider_client_secret":"secret","redirect_uri":"http://localhost/callback"}`))
	req.SetPathValue("client_id", "heard")
	req.SetPathValue("provider", "google")
	rec := httptest.NewRecorder()
	app.configureIdentityProvider(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}
