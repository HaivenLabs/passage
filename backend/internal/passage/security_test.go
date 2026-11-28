package passage

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestNormalizedEmailRejectsDisplayNames(t *testing.T) {
	if got, ok := normalizedEmail(" Person <person@example.com> "); ok || got == "" {
		t.Fatalf("display-name address accepted: %q", got)
	}
	if got, ok := normalizedEmail("Person@Example.COM"); !ok || got != "person@example.com" {
		t.Fatalf("normalization=%q %v", got, ok)
	}
}

func TestRateLimiterFailsClosedAtLimit(t *testing.T) {
	l := newMemoryRateLimiter(2, time.Hour, 100)
	if ok, _ := l.Allow(context.Background(), "test", "x"); !ok {
		t.Fatal("first request denied")
	}
	if ok, _ := l.Allow(context.Background(), "test", "x"); !ok {
		t.Fatal("second request denied")
	}
	if ok, _ := l.Allow(context.Background(), "test", "x"); ok {
		t.Fatal("unexpected rate limiter result")
	}
}

func TestProductJWTIsEd25519Signed(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	a := &App{private: priv, public: pub}
	token, err := a.sign(map[string]any{"iss": "https://passage.test", "aud": "heard", "sub": "u", "exp": time.Now().Add(time.Minute).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatal("not compact JWT")
	}
	signed := parts[0] + "." + parts[1]
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(pub, []byte(signed), sig) {
		t.Fatal("signature failed")
	}
	headerBytes, _ := base64.RawURLEncoding.DecodeString(parts[0])
	var header map[string]string
	_ = json.Unmarshal(headerBytes, &header)
	if header["alg"] != "EdDSA" || header["kid"] != "passage-ed25519-1" {
		t.Fatalf("bad header: %#v", header)
	}
}

func TestOpaqueTokenHashNeverEqualsToken(t *testing.T) {
	token := randomToken(32)
	if string(hashToken(token)) == token {
		t.Fatal("token stored in plaintext")
	}
	if len(hashToken(token)) != 32 {
		t.Fatal("expected SHA-256")
	}
}

func TestFakeEmailScopesMessagesByAddress(t *testing.T) {
	f := &FakeEmail{}
	_ = f.Deliver("verify_email", "a@example.com", "secret-a")
	_ = f.Deliver("password_reset", "b@example.com", "secret-b")
	got := f.For("a@example.com")
	if len(got) != 1 || got[0].Token != "secret-a" {
		t.Fatalf("unexpected messages: %#v", got)
	}
}

func TestOutboxBackoffIsBounded(t *testing.T) {
	if outboxBackoff(1) != time.Second {
		t.Fatal("first retry")
	}
	if outboxBackoff(99) != 128*time.Second {
		t.Fatal("retry cap")
	}
}
