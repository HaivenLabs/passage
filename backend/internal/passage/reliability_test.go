package passage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestConfigFailsClosedForEnvironmentAndProviders(t *testing.T) {
	base := Config{
		Environment:       "test",
		Issuer:            "http://passage.test",
		HostedURL:         "http://hosted.test",
		EmailProviderName: "fake",
		EmailProvider:     NewFakeEmail(),
		RateLimitBackend:  "memory",
	}
	for name, mutate := range map[string]func(*Config){
		"empty environment":   func(c *Config) { c.Environment = "" },
		"unknown environment": func(c *Config) { c.Environment = "prod" },
		"missing provider":    func(c *Config) { c.EmailProvider = nil },
		"unknown provider":    func(c *Config) { c.EmailProviderName = "console" },
		"disguised fake":      func(c *Config) { c.EmailProviderName = "smtp" },
		"fake production": func(c *Config) {
			c.Environment = "production"
			c.Issuer = "https://passage.test"
			c.HostedURL = "https://hosted.test"
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := base
			mutate(&cfg)
			if err := cfg.validate(); err == nil {
				t.Fatal("configuration was accepted")
			}
		})
	}
}

func TestDevEmailInspectionRequiresExplicitFlag(t *testing.T) {
	newApp := func(enabled bool) *App {
		fake := NewFakeEmail()
		_ = fake.Deliver("verify_email", "person@example.com", "secret")
		return &App{cfg: Config{Environment: "test", EmailProviderName: "fake", EnableDevEmailAPI: enabled}, mail: fake, log: discardLogger(), limiter: newMemoryRateLimiter(10, time.Minute, 100)}
	}
	request := httptest.NewRequest(http.MethodGet, "http://passage.test/api/v1/dev/emails?email=person@example.com", nil)
	response := httptest.NewRecorder()
	newApp(false).Handler().ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("disabled inspection=%d", response.Code)
	}
	request = httptest.NewRequest(http.MethodGet, "http://passage.test/api/v1/dev/emails?email=person@example.com", nil)
	response = httptest.NewRecorder()
	newApp(true).Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "secret") {
		t.Fatalf("enabled inspection=%d %s", response.Code, response.Body.String())
	}
}

func TestSMTPProviderConfigurationRequiresTLSAndSafeHeaders(t *testing.T) {
	if _, err := NewSMTPEmail("smtp://mailer:secret@mail.example:587", "Passage <accounts@example.com>", "https://passage.example", 5*time.Second); err != nil {
		t.Fatalf("valid SMTP configuration: %v", err)
	}
	if _, err := NewSMTPEmail("http://mail.example", "accounts@example.com", "https://passage.example", time.Second); err == nil {
		t.Fatal("non-SMTP URL accepted")
	}
	if _, err := NewSMTPEmail("smtp://mail.example:587", "bad\r\nBcc: victim@example.com", "https://passage.example", time.Second); err == nil {
		t.Fatal("header injection accepted")
	}
}

func TestClientIPDropsEphemeralPortAndNormalizesIPv4(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "http://passage.test/api/v1/auth/login", nil)
	req.RemoteAddr = "[::ffff:192.0.2.10]:49152"
	if got := clientIP(req, nil); got != "192.0.2.10" {
		t.Fatalf("clientIP=%q", got)
	}
	req.RemoteAddr = "192.0.2.10:49153"
	if got := clientIP(req, nil); got != "192.0.2.10" {
		t.Fatalf("clientIP=%q", got)
	}
}

func TestClientIPOnlyTrustsForwardingHeadersFromConfiguredProxy(t *testing.T) {
	trusted, err := parseTrustedProxies([]string{"10.0.0.0/8", "192.168.0.0/16"})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "http://passage.test/login", nil)
	request.RemoteAddr = "203.0.113.9:50000"
	request.Header.Set("X-Forwarded-For", "198.51.100.20")
	if got := clientIP(request, trusted); got != "203.0.113.9" {
		t.Fatalf("spoofed header trusted: %q", got)
	}
	request.RemoteAddr = "10.0.0.8:443"
	request.Header.Set("X-Forwarded-For", "198.51.100.20, 192.168.1.4")
	if got := clientIP(request, trusted); got != "198.51.100.20" {
		t.Fatalf("trusted chain=%q", got)
	}
	request.Header.Set("Forwarded", `for=198.51.100.21;proto=https, for=192.168.1.4`)
	if got := clientIP(request, trusted); got != "198.51.100.21" {
		t.Fatalf("Forwarded chain=%q", got)
	}
}

func TestTrustedProxyConfigurationFailsClosed(t *testing.T) {
	if _, err := parseTrustedProxies([]string{"not-a-cidr"}); err == nil {
		t.Fatal("invalid CIDR accepted")
	}
}

func TestMemoryRateLimiterExpiresAndBoundsKeys(t *testing.T) {
	now := time.Unix(1_000, 0)
	l := newMemoryRateLimiter(2, time.Minute, 2)
	l.now = func() time.Time { return now }
	ctx := context.Background()
	for _, key := range []string{"a", "b", "c"} {
		allowed, err := l.Allow(ctx, "login", key)
		if err != nil || (key != "c" && !allowed) || (key == "c" && allowed) {
			t.Fatalf("allow %q = %v, %v", key, allowed, err)
		}
	}
	if len(l.entries) > 2 {
		t.Fatalf("unbounded keys: %d", len(l.entries))
	}
	if allowed, _ := l.Allow(ctx, "login", "b"); !allowed {
		t.Fatal("second request unexpectedly denied")
	}
	if allowed, _ := l.Allow(ctx, "login", "b"); allowed {
		t.Fatal("limit not enforced")
	}
	now = now.Add(2 * time.Minute)
	if allowed, _ := l.Allow(ctx, "login", "c"); !allowed {
		t.Fatal("expired bucket was not reset")
	}
}

func TestWebhookPublisherSignsValidatedEnvelope(t *testing.T) {
	secret := []byte("a-long-webhook-signing-secret")
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		mac := hmac.New(sha256.New, secret)
		_, _ = mac.Write(body)
		if r.Header.Get("X-Passage-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
			t.Error("invalid signature")
		}
		if r.Header.Get("Idempotency-Key") != "00000000-0000-4000-8000-000000000001" {
			t.Error("missing event idempotency key")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	publisher, err := NewWebhookPublisher(server.URL, secret, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	event := OutboxEvent{ID: "00000000-0000-4000-8000-000000000001", Type: "user.created", Version: 1, Payload: []byte(`{"user_id":"00000000-0000-4000-8000-000000000002"}`), CreatedAt: time.Unix(1_000, 0).UTC()}
	if err = publisher.Publish(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"event_id":"00000000-0000-4000-8000-000000000001"`) || !strings.Contains(string(body), `"occurred_at"`) {
		t.Fatalf("invalid envelope: %s", body)
	}
}

func TestWebhookPublisherRejectsInvalidEnvelopeBeforeDelivery(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer server.Close()
	publisher, err := NewWebhookPublisher(server.URL, []byte("a-long-webhook-signing-secret"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	err = publisher.Publish(context.Background(), OutboxEvent{ID: "not-a-uuid", Type: "user.created", Version: 1, Payload: []byte(`{}`), CreatedAt: time.Now()})
	if err == nil || called {
		t.Fatalf("invalid event delivered: err=%v called=%v", err, called)
	}
}

func TestWebhookPublisherNeverFollowsRedirects(t *testing.T) {
	receivedAtTarget := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { receivedAtTarget = true }))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	publisher, err := NewWebhookPublisher(redirect.URL, []byte("a-long-webhook-signing-secret"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	event := OutboxEvent{ID: "00000000-0000-4000-8000-000000000001", Type: "user.created", Version: 1, Payload: []byte(`{"user_id":"00000000-0000-4000-8000-000000000002"}`), CreatedAt: time.Now().UTC()}
	if err = publisher.Publish(context.Background(), event); err == nil || receivedAtTarget {
		t.Fatalf("redirect followed: err=%v received=%v", err, receivedAtTarget)
	}
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
