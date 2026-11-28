package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	passagemigrations "github.com/haivenlabs/passage/backend"
	"github.com/haivenlabs/passage/backend/internal/passage"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("passage_stopped", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	environment := strings.TrimSpace(os.Getenv("PASSAGE_ENV"))
	if environment != "development" && environment != "test" && environment != "production" {
		return errors.New("PASSAGE_ENV must be explicitly set to development, test, or production")
	}
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		if environment == "production" {
			return errors.New("DATABASE_URL is required in production")
		}
		dsn = "postgres://passage:passage@localhost:5432/passage?sslmode=disable"
	}
	ctx := context.Background()
	if err := passagemigrations.Run(ctx, dsn); err != nil {
		return err
	}
	if len(os.Args) > 1 && os.Args[1] == "outbox" {
		return runOutboxCommand(ctx, dsn, log, os.Args[2:])
	}
	hostedURL := env("PASSAGE_HOSTED_URL", "http://localhost:3000")
	emailMode := strings.TrimSpace(os.Getenv("PASSAGE_EMAIL_PROVIDER"))
	var email passage.EmailProvider
	switch emailMode {
	case "fake":
		if environment == "production" {
			return errors.New("PASSAGE_EMAIL_PROVIDER=fake is forbidden in production")
		}
		email = passage.NewFakeEmail()
	case "smtp":
		timeout, err := parsePositiveDuration(env("PASSAGE_SMTP_TIMEOUT", "10s"))
		if err != nil {
			return errors.New("PASSAGE_SMTP_TIMEOUT must be a positive duration")
		}
		email, err = passage.NewSMTPEmail(os.Getenv("PASSAGE_SMTP_URL"), os.Getenv("PASSAGE_SMTP_FROM"), hostedURL, timeout)
		if err != nil {
			return err
		}
	default:
		return errors.New("PASSAGE_EMAIL_PROVIDER must be explicitly set to fake or smtp")
	}
	rateBackend := strings.TrimSpace(os.Getenv("PASSAGE_RATE_LIMIT_BACKEND"))
	if rateBackend == "" && environment != "production" {
		rateBackend = "memory"
	}
	appConfig := passage.Config{
		Environment:                environment,
		Issuer:                     env("PASSAGE_ISSUER", "http://localhost:8080"),
		HostedURL:                  hostedURL,
		CookieDomain:               os.Getenv("PASSAGE_COOKIE_DOMAIN"),
		EmailProviderName:          emailMode,
		EmailProvider:              email,
		EnableDevEmailAPI:          strings.EqualFold(strings.TrimSpace(os.Getenv("PASSAGE_ENABLE_DEV_EMAIL_API")), "true"),
		RateLimitBackend:           rateBackend,
		IdempotencySecret:          []byte(os.Getenv("PASSAGE_IDEMPOTENCY_SECRET")),
		TrustedProxyCIDRs:          csv(os.Getenv("PASSAGE_TRUSTED_PROXY_CIDRS")),
		ProviderConfigurationToken: os.Getenv("PASSAGE_PROVIDER_CONFIGURATION_TOKEN"),
		ApplicationCallbacks: map[string][]string{
			"heard": csv(os.Getenv("PASSAGE_HEARD_CALLBACK_URIS")),
			"qurl":  csv(os.Getenv("PASSAGE_QURL_CALLBACK_URIS")),
		},
	}
	app, err := passage.New(ctx, dsn, appConfig, log)
	if err != nil {
		return err
	}
	defer app.Close()
	var publisher passage.EventPublisher
	if webhookURL := strings.TrimSpace(os.Getenv("PASSAGE_EVENT_WEBHOOK_URL")); webhookURL != "" {
		publisher, err = passage.NewWebhookPublisher(webhookURL, []byte(os.Getenv("PASSAGE_EVENT_WEBHOOK_SECRET")), 10*time.Second)
		if err != nil {
			return err
		}
	} else if environment == "production" {
		return errors.New("PASSAGE_EVENT_WEBHOOK_URL is required in production")
	} else {
		log.Warn("outbox_publisher_disabled", "message", "events remain queued until a publisher is configured")
	}
	serverCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if publisher != nil {
		batchSize, parseErr := parseBoundedInt(env("PASSAGE_OUTBOX_BATCH_SIZE", "100"), 1, 1_000)
		if parseErr != nil {
			return errors.New("PASSAGE_OUTBOX_BATCH_SIZE must be between 1 and 1000")
		}
		go runOutboxWorker(serverCtx, app, publisher, batchSize, log)
	}
	s := &http.Server{Addr: env("HTTP_ADDR", ":8080"), Handler: app.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	serverErrors := make(chan error, 1)
	go func() {
		log.Info("passage_started", "addr", s.Addr)
		serverErrors <- s.ListenAndServe()
	}()
	select {
	case <-serverCtx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return s.Shutdown(shutdownCtx)
	case err = <-serverErrors:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

type outboxProcessor interface {
	PublishOutboxOnce(context.Context, func(context.Context, passage.OutboxEvent) error) (bool, error)
}

func runOutboxWorker(ctx context.Context, app outboxProcessor, publisher passage.EventPublisher, batchSize int, log *slog.Logger) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			processed, err := drainOutbox(ctx, app, publisher, batchSize)
			if err != nil {
				log.Error("outbox_worker_failed", "error", err)
			} else if processed > 0 {
				log.Debug("outbox_batch_processed", "count", processed)
			}
		}
	}
}

func drainOutbox(ctx context.Context, app outboxProcessor, publisher passage.EventPublisher, max int) (int, error) {
	processed := 0
	for processed < max {
		if err := ctx.Err(); err != nil {
			return processed, err
		}
		found, err := app.PublishOutboxOnce(ctx, publisher.Publish)
		if err != nil || !found {
			return processed, err
		}
		processed++
	}
	return processed, nil
}

func runOutboxCommand(ctx context.Context, dsn string, log *slog.Logger, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: passage outbox list-dead | passage outbox replay <event-id>...")
	}
	switch args[0] {
	case "list-dead":
		events, err := passage.ListDeadLetterEvents(ctx, dsn, 100)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(events)
	case "replay":
		count, err := passage.ReplayOutboxEvents(ctx, dsn, args[1:])
		if err == nil {
			log.Info("outbox_events_replayed", "count", count)
		}
		return err
	default:
		return errors.New("usage: passage outbox list-dead | passage outbox replay <event-id>...")
	}
}

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func parsePositiveDuration(value string) (time.Duration, error) {
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, errors.New("duration must be positive")
	}
	return duration, nil
}

func parseBoundedInt(value string, minimum, maximum int) (int, error) {
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < minimum || parsed > maximum {
		return 0, errors.New("integer is out of range")
	}
	return parsed, nil
}
func csv(value string) []string {
	var out []string
	for _, v := range strings.Split(value, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}
