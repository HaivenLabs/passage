package main

import (
	"context"
	"errors"
	"testing"

	"github.com/haivenlabs/passage/backend/internal/passage"
)

type countingOutbox struct {
	remaining int
	calls     int
	err       error
}

func (c *countingOutbox) PublishOutboxOnce(ctx context.Context, publish func(context.Context, passage.OutboxEvent) error) (bool, error) {
	c.calls++
	if c.err != nil {
		return false, c.err
	}
	if c.remaining == 0 {
		return false, nil
	}
	c.remaining--
	return true, publish(ctx, passage.OutboxEvent{})
}

type noopPublisher struct{}

func (noopPublisher) Publish(context.Context, passage.OutboxEvent) error { return nil }

func TestDrainOutboxIsBoundedAndStopsWhenEmpty(t *testing.T) {
	queue := &countingOutbox{remaining: 200}
	processed, err := drainOutbox(context.Background(), queue, noopPublisher{}, 100)
	if err != nil || processed != 100 || queue.calls != 100 {
		t.Fatalf("bounded drain=%d calls=%d err=%v", processed, queue.calls, err)
	}
	queue = &countingOutbox{remaining: 2}
	processed, err = drainOutbox(context.Background(), queue, noopPublisher{}, 100)
	if err != nil || processed != 2 || queue.calls != 3 {
		t.Fatalf("empty drain=%d calls=%d err=%v", processed, queue.calls, err)
	}
	queue = &countingOutbox{remaining: 2, err: errors.New("database unavailable")}
	if _, err = drainOutbox(context.Background(), queue, noopPublisher{}, 100); err == nil || queue.calls != 1 {
		t.Fatal("drain did not stop on error")
	}
}
