package passage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type EventPublisher interface {
	Publish(context.Context, OutboxEvent) error
}

type EventEnvelope struct {
	EventID        string          `json:"event_id"`
	Type           string          `json:"type"`
	Version        int             `json:"version"`
	OccurredAt     time.Time       `json:"occurred_at"`
	OrganizationID *string         `json:"organization_id,omitempty"`
	Data           json.RawMessage `json:"data"`
}

type WebhookPublisher struct {
	endpoint string
	secret   []byte
	client   *http.Client
}

func NewWebhookPublisher(endpoint string, signingSecret []byte, timeout time.Duration) (*WebhookPublisher, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Fragment != "" {
		return nil, errors.New("PASSAGE_EVENT_WEBHOOK_URL must be an absolute HTTP(S) URL without credentials or fragment")
	}
	if u.Scheme != "https" {
		host := u.Hostname()
		ip := net.ParseIP(host)
		if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return nil, errors.New("PASSAGE_EVENT_WEBHOOK_URL must use https except on loopback")
		}
	}
	if len(signingSecret) < 24 {
		return nil, errors.New("PASSAGE_EVENT_WEBHOOK_SECRET must be at least 24 bytes")
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	client := &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &WebhookPublisher{endpoint: u.String(), secret: append([]byte(nil), signingSecret...), client: client}, nil
}

func (p *WebhookPublisher) Publish(ctx context.Context, event OutboxEvent) error {
	if err := validateOutboxEvent(event); err != nil {
		return err
	}
	var organizationID *string
	if event.OrganizationID != "" {
		value := event.OrganizationID
		organizationID = &value
	}
	envelope := EventEnvelope{EventID: event.ID, Type: event.Type, Version: event.Version, OccurredAt: event.CreatedAt, OrganizationID: organizationID, Data: event.Payload}
	body, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Errorf("encode event envelope: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create event request: %w", err)
	}
	mac := hmac.New(sha256.New, p.secret)
	_, _ = mac.Write(body)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "passage-outbox/1")
	request.Header.Set("Idempotency-Key", event.ID)
	request.Header.Set("X-Passage-Event-ID", event.ID)
	request.Header.Set("X-Passage-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	response, err := p.client.Do(request)
	if err != nil {
		return fmt.Errorf("deliver event webhook: %w", err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("event webhook returned HTTP %d", response.StatusCode)
	}
	return nil
}

func validateOutboxEvent(event OutboxEvent) error {
	if !validUUID(event.ID) || event.Version != 1 || event.CreatedAt.IsZero() || !json.Valid(event.Payload) || len(event.Payload) == 0 || event.Payload[0] != '{' {
		return errors.New("invalid outbox event envelope")
	}
	if event.OrganizationID != "" && !validUUID(event.OrganizationID) {
		return errors.New("invalid outbox organization id")
	}
	allowed := map[string]bool{
		"user.created": true, "user.email_verified": true, "organization.created": true,
		"membership.created": true, "membership.role_changed": true, "membership.removed": true,
		"product_access.granted": true, "product_access.revoked": true,
		"authorization_code.issued": true, "authorization_code.exchanged": true,
		"external_identity.linked": true,
	}
	if !allowed[event.Type] {
		return fmt.Errorf("unsupported event type %q", event.Type)
	}
	return nil
}

func validUUID(value string) bool {
	parts := strings.Split(value, "-")
	if len(parts) != 5 || len(parts[0]) != 8 || len(parts[1]) != 4 || len(parts[2]) != 4 || len(parts[3]) != 4 || len(parts[4]) != 12 {
		return false
	}
	_, err := hex.DecodeString(strings.Join(parts, ""))
	return err == nil
}

type DeadLetterEvent struct {
	ID, Type, LastError string
	Attempts            int
	DeadLetteredAt      time.Time
}

func ListDeadLetterEvents(ctx context.Context, databaseURL string, limit int) ([]DeadLetterEvent, error) {
	if limit < 1 || limit > 1_000 {
		limit = 100
	}
	db, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(ctx, `SELECT id,event_type,attempts,COALESCE(last_error,''),dead_lettered_at FROM outbox_events WHERE dead_lettered_at IS NOT NULL ORDER BY dead_lettered_at LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []DeadLetterEvent
	for rows.Next() {
		var event DeadLetterEvent
		if err = rows.Scan(&event.ID, &event.Type, &event.Attempts, &event.LastError, &event.DeadLetteredAt); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

func ReplayOutboxEvents(ctx context.Context, databaseURL string, eventIDs []string) (int64, error) {
	if len(eventIDs) == 0 {
		return 0, errors.New("at least one event id is required")
	}
	for _, eventID := range eventIDs {
		if !validUUID(eventID) {
			return 0, fmt.Errorf("invalid event id %q", eventID)
		}
	}
	db, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	tag, err := db.Exec(ctx, `UPDATE outbox_events SET attempts=0,available_at=now(),published_at=NULL,last_error=NULL,dead_lettered_at=NULL,replay_count=replay_count+1 WHERE id=ANY($1::uuid[]) AND published_at IS NULL`, eventIDs)
	return tag.RowsAffected(), err
}
