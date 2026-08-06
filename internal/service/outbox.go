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
const contentOutboxMaxPollInterval = 60 * time.Minute

// outboxNudge lets the write path tell the dispatcher that work exists, so the
// dispatcher can sleep for a long time without costing latency.
//
// The signal means "go back to fast polling", NOT "poll right now". Rows are
// enqueued inside a transaction and this fires before the commit, so an
// immediate read could miss them. Resetting to the base interval instead means
// the next poll is ~250ms away, which picks up the committed row regardless of
// exactly when the commit landed.
var outboxNudge = make(chan struct{}, 1)

func nudgeOutboxDispatcher() {
	select {
	case outboxNudge <- struct{}{}:
	default:
	}
}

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
	// Start ASLEEP, not at the base interval.
	//
	// The old code polled ~250ms after boot, so every bot that cold-started the
	// container issued a query and woke Postgres before any user had asked for
	// anything. Nothing can be in the outbox that this process has not been
	// told about: rows are written by the in-process write path, which nudges.
	// So the first poll waits for a nudge, and this initial delay is really a
	// safety net that a ~15-minute container never reaches.
	//
	// Rows orphaned by a container that died between commit and dispatch drain
	// on the next write instead of the next boot -- a write is the only thing
	// that can create them, and it resets the loop to the base interval, which
	// then claims the backlog too. See LAZY_DB_PLAN.md.
	delay := contentOutboxMaxPollInterval
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-d.stopCh:
			return
		case <-outboxNudge:
			// Something was just written. Drop back to the base interval; the
			// row will be visible by the time the next poll fires.
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			delay = d.pollInterval
			timer.Reset(delay)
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
