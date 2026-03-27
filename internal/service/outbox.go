package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"time"

	"git.xsenth.com/neosenth/vihi-content-service/internal/events"
	"git.xsenth.com/neosenth/vihi-content-service/internal/repository"
)

type ContentOutboxDispatcher struct {
	repo          *repository.ContentOutboxRepository
	publisher     *events.Publisher
	leaseOwner    string
	batchSize     int
	pollInterval  time.Duration
	leaseDuration time.Duration
	stopCh        chan struct{}
}

func NewContentOutboxDispatcher(repo *repository.ContentOutboxRepository, publisher *events.Publisher) *ContentOutboxDispatcher {
	return &ContentOutboxDispatcher{
		repo:          repo,
		publisher:     publisher,
		leaseOwner:    fmt.Sprintf("content-outbox-%d", time.Now().UnixNano()),
		batchSize:     50,
		pollInterval:  250 * time.Millisecond,
		leaseDuration: 30 * time.Second,
		stopCh:        make(chan struct{}),
	}
}

func (d *ContentOutboxDispatcher) Start() {
	if d == nil || d.repo == nil || d.publisher == nil || !d.publisher.Enabled() {
		return
	}
	go d.loop()
}

func (d *ContentOutboxDispatcher) Stop() {
	if d == nil {
		return
	}
	select {
	case <-d.stopCh:
	default:
		close(d.stopCh)
	}
}

func (d *ContentOutboxDispatcher) loop() {
	for {
		select {
		case <-d.stopCh:
			return
		default:
		}
		if err := d.dispatchOnce(context.Background()); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("content outbox dispatch failed", "error", err)
			time.Sleep(d.pollInterval)
			continue
		}
		time.Sleep(d.pollInterval)
	}
}

func (d *ContentOutboxDispatcher) dispatchOnce(ctx context.Context) error {
	rows, err := d.repo.ClaimBatch(ctx, d.leaseOwner, d.batchSize, d.leaseDuration)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := d.publisher.PublishLifecycleEvent(ctx, row.ID.String(), row.EventType, row.Payload); err != nil {
			attemptCount := row.AttemptCount + 1
			retryAfter := computeContentOutboxRetry(attemptCount)
			if markErr := d.repo.MarkFailed(ctx, row.ID, attemptCount, time.Now().Add(retryAfter), err.Error()); markErr != nil {
				return fmt.Errorf("publish failed: %v; mark failure: %w", err, markErr)
			}
			continue
		}
		if err := d.repo.MarkSucceeded(ctx, row.ID); err != nil {
			return err
		}
	}
	return nil
}

func computeContentOutboxRetry(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	backoff := 2 * time.Second
	for i := 1; i < attempt && backoff < 5*time.Minute; i++ {
		backoff *= 2
		if backoff > 5*time.Minute {
			backoff = 5 * time.Minute
			break
		}
	}
	jitter := time.Duration(rand.Int63n(int64(time.Second)))
	return backoff + jitter
}
