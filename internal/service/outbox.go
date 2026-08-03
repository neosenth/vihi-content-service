package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"time"

	"github.com/neosenth/vihi-content-service/internal/events"
	"github.com/neosenth/vihi-content-service/internal/repository"
)

// contentOutboxMaxPollInterval caps the dispatcher's adaptive backoff. 250ms is
// right when events are flowing, and ruinous when they are not: on a
// scale-to-zero deployment a 4-per-second query keeps the managed Postgres
// awake permanently, which is billed by compute-time. So back off toward this
// ceiling while the outbox is empty and snap back to pollInterval the moment
// there is work.
//
// Nothing is lost by sleeping: enqueue happens in the same transaction as the
// write, so a row that appears mid-sleep is simply dispatched on the next pass.
// The only thing slowed is recovery of a row whose 30s lease was orphaned by a
// crash — that now takes up to one backoff window instead of 30s, which is an
// acceptable trade for a crash-only path.
const contentOutboxMaxPollInterval = 10 * time.Minute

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
	// A timer, not a fixed sleep: the delay changes between iterations (and a
	// select on it, unlike time.Sleep, stays responsive to Stop).
	delay := d.pollInterval
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-d.stopCh:
			return
		case <-timer.C:
			dispatched, err := d.dispatchOnce(context.Background())
			if err != nil && !errors.Is(err, context.Canceled) {
				slog.Warn("content outbox dispatch failed", "error", err)
			}
			if dispatched > 0 {
				delay = d.pollInterval
			} else if delay < contentOutboxMaxPollInterval {
				// x4, not x2: doubling from 250ms needs ~17 min of polling to reach
				// the ceiling, and a Cloud Run instance only lives ~15 min after the
				// last request -- the loop would die still polling and never let the
				// database suspend. x4 is quiet inside 6 min.
				delay *= 4
				if delay > contentOutboxMaxPollInterval {
					delay = contentOutboxMaxPollInterval
				}
			}
			timer.Reset(delay)
		}
	}
}

// dispatchOnce returns how many rows it claimed so the caller can decide whether
// to keep polling fast or back off.
func (d *ContentOutboxDispatcher) dispatchOnce(ctx context.Context) (int, error) {
	rows, err := d.repo.ClaimBatch(ctx, d.leaseOwner, d.batchSize, d.leaseDuration)
	if err != nil {
		return 0, err
	}
	for _, row := range rows {
		if err := d.publisher.PublishLifecycleEvent(ctx, row.ID.String(), row.EventType, row.Payload); err != nil {
			attemptCount := row.AttemptCount + 1
			retryAfter := computeContentOutboxRetry(attemptCount)
			if markErr := d.repo.MarkFailed(ctx, row.ID, attemptCount, time.Now().Add(retryAfter), err.Error()); markErr != nil {
				return len(rows), fmt.Errorf("publish failed: %v; mark failure: %w", err, markErr)
			}
			continue
		}
		if err := d.repo.MarkSucceeded(ctx, row.ID); err != nil {
			return len(rows), err
		}
	}
	return len(rows), nil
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
