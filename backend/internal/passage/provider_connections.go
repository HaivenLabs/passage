package passage

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"net/http"
	"strings"
)

type identityProviderConnectionRequest struct {
	ProviderClientID     string `json:"provider_client_id"`
	ProviderClientSecret string `json:"provider_client_secret"`
	RedirectURI          string `json:"redirect_uri"`
}

func (a *App) configureIdentityProvider(w http.ResponseWriter, r *http.Request) {
	expected := strings.TrimSpace(a.cfg.ProviderConfigurationToken)
	provided := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if expected == "" || len(provided) != len(expected) || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		fail(w, r, http.StatusUnauthorized, "invalid_service_credentials", "Service authentication failed.")
		return
	}
	clientID, providerName := r.PathValue("client_id"), r.PathValue("provider")
	if clientID != "heard" || providerName != "google" {
		fail(w, r, http.StatusNotFound, "provider_not_found", "Provider connection was not found.")
		return
	}
	var input identityProviderConnectionRequest
	if !decode(w, r, &input) {
		return
	}
	input.ProviderClientID, input.ProviderClientSecret, input.RedirectURI = strings.TrimSpace(input.ProviderClientID), strings.TrimSpace(input.ProviderClientSecret), strings.TrimSpace(input.RedirectURI)
	if _, err := NewGoogleIdentityProvider(input.ProviderClientID, input.ProviderClientSecret, input.RedirectURI); err != nil {
		fail(w, r, http.StatusBadRequest, "invalid_provider_configuration", "Provider configuration is invalid.")
		return
	}
	ciphertext, err := a.encryptProviderSecret([]byte(input.ProviderClientSecret))
	if err != nil {
		fail(w, r, http.StatusInternalServerError, "internal_error", "Unable to configure provider.")
		return
	}
	_, err = a.db.Exec(r.Context(), `INSERT INTO identity_provider_connections(application_client_id,provider,provider_client_id,encrypted_client_secret,redirect_uri) VALUES($1,$2,$3,$4,$5) ON CONFLICT(application_client_id,provider) DO UPDATE SET provider_client_id=excluded.provider_client_id,encrypted_client_secret=excluded.encrypted_client_secret,redirect_uri=excluded.redirect_uri,updated_at=now()`, clientID, providerName, input.ProviderClientID, ciphertext, input.RedirectURI)
	if err != nil {
		fail(w, r, http.StatusInternalServerError, "internal_error", "Unable to configure provider.")
		return
	}
	_, _ = a.db.Exec(r.Context(), `INSERT INTO audit_events(action,target_type,target_id,request_id,metadata) VALUES('identity_provider.configured','application',$1,$2,jsonb_build_object('provider',$3))`, clientID, requestID(r), providerName)
	a.log.Info("identity_provider_configured", "request_id", requestID(r), "application", clientID, "provider", providerName)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) storedIdentityProvider(ctx context.Context, clientID, providerName string) (ExternalIdentityProvider, error) {
	if a.db == nil || strings.TrimSpace(a.cfg.ProviderConfigurationToken) == "" {
		return nil, nil
	}
	var providerClientID, redirectURI string
	var encrypted []byte
	err := a.db.QueryRow(ctx, `SELECT provider_client_id,encrypted_client_secret,redirect_uri FROM identity_provider_connections WHERE application_client_id=$1 AND provider=$2`, clientID, providerName).Scan(&providerClientID, &encrypted, &redirectURI)
	if err != nil {
		return nil, nil
	}
	secret, err := a.decryptProviderSecret(encrypted)
	if err != nil {
		return nil, err
	}
	if providerName == "google" {
		return NewGoogleIdentityProvider(providerClientID, string(secret), redirectURI)
	}
	return nil, nil
}

func (a *App) providerAEAD() (cipher.AEAD, error) {
	keyMaterial := a.idempotencySecret
	if len(keyMaterial) == 0 {
		keyMaterial = []byte(strings.TrimSpace(a.cfg.ProviderConfigurationToken))
	}
	if len(keyMaterial) == 0 {
		return nil, errors.New("provider credential encryption key is missing")
	}
	key := sha256.Sum256(append([]byte("passage-provider-credentials-v1:"), keyMaterial...))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (a *App) encryptProviderSecret(plain []byte) ([]byte, error) {
	aead, err := a.providerAEAD()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plain, nil), nil
}

func (a *App) decryptProviderSecret(value []byte) ([]byte, error) {
	aead, err := a.providerAEAD()
	if err != nil {
		return nil, err
	}
	if len(value) < aead.NonceSize() {
		return nil, errors.New("invalid encrypted provider secret")
	}
	return aead.Open(nil, value[:aead.NonceSize()], value[aead.NonceSize():], nil)
}
