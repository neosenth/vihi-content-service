package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/models"
)

type InteractionEventLogRepository struct {
	db *sqlx.DB
}

func NewInteractionEventLogRepository(db *sqlx.DB) *InteractionEventLogRepository {
	return &InteractionEventLogRepository{db: db}
}

func (r *InteractionEventLogRepository) CreateTx(ctx context.Context, tx *sqlx.Tx, event *models.InteractionEventLog) (*models.InteractionEventLog, error) {
	if tx == nil {
		return nil, fmt.Errorf("transaction is required")
	}
	if event == nil {
		return nil, fmt.Errorf("event is required")
	}
	if event.ID == uuid.Nil {
		event.ID = uuid.New()
	}
	payloadJSON, err := json.Marshal(event.Payload)
	if err != nil {
		return nil, fmt.Errorf("marshal interaction event payload: %w", err)
	}
	const q = `
		INSERT INTO interaction_event_log (
			id, event_type, content_id, user_id, aggregate_id, payload
		) VALUES (
			$1, $2, $3, $4, $5, $6
		)
		RETURNING id, event_type, content_id, user_id, aggregate_id, payload, created_at
	`
	out := &models.InteractionEventLog{}
	if err := tx.QueryRowxContext(
		ctx,
		q,
		event.ID,
		event.EventType,
		event.ContentID,
		event.UserID,
		event.AggregateID,
		payloadJSON,
	).StructScan(out); err != nil {
		return nil, fmt.Errorf("create interaction event log: %w", err)
	}
	return out, nil
}

type InteractionOutboxRepository struct {
	db *sqlx.DB
}

func NewInteractionOutboxRepository(db *sqlx.DB) *InteractionOutboxRepository {
	return &InteractionOutboxRepository{db: db}
}

func (r *InteractionOutboxRepository) EnqueueTx(ctx context.Context, tx *sqlx.Tx, event *models.InteractionOutboxEvent) (*models.InteractionOutboxEvent, error) {
	if tx == nil {
		return nil, fmt.Errorf("transaction is required")
	}
	if event == nil {
		return nil, fmt.Errorf("outbox event is required")
	}
	if event.ID == uuid.Nil {
		event.ID = uuid.New()
	}
	if event.Status == "" {
		event.Status = models.OutboxStatusPending
	}
	if event.AvailableAt.IsZero() {
		event.AvailableAt = time.Now().UTC()
	}
	payloadJSON, err := json.Marshal(event.Payload)
	if err != nil {
		return nil, fmt.Errorf("marshal outbox payload: %w", err)
	}
	const q = `
		INSERT INTO interaction_outbox_events (
			id, interaction_event_id, subject, message_key, idempotency_key, payload,
			status, attempt_count, available_at, lease_owner, lease_expires_at, last_error
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11, $12
		)
		ON CONFLICT (idempotency_key) DO UPDATE SET
			payload = EXCLUDED.payload,
			subject = EXCLUDED.subject,
			message_key = EXCLUDED.message_key,
			interaction_event_id = EXCLUDED.interaction_event_id
		RETURNING id, interaction_event_id, subject, message_key, idempotency_key, payload,
			status, attempt_count, available_at, lease_owner, lease_expires_at, last_error,
			created_at, updated_at, dispatched_at
	`
	out := &models.InteractionOutboxEvent{}
	if err := tx.QueryRowxContext(
		ctx,
		q,
		event.ID,
		event.InteractionEventID,
		event.Subject,
		event.MessageKey,
		event.IdempotencyKey,
		payloadJSON,
		event.Status,
		event.AttemptCount,
		event.AvailableAt,
		event.LeaseOwner,
		event.LeaseExpiresAt,
		event.LastError,
	).StructScan(out); err != nil {
		return nil, fmt.Errorf("enqueue interaction outbox event: %w", err)
	}
	return out, nil
}

func (r *InteractionOutboxRepository) LeasePending(ctx context.Context, workerID string, batchSize int, leaseFor time.Duration) ([]*models.InteractionOutboxEvent, error) {
	if batchSize <= 0 {
		batchSize = 50
	}
	if leaseFor <= 0 {
		leaseFor = 30 * time.Second
	}
	now := time.Now().UTC()
	leaseUntil := now.Add(leaseFor)

	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin outbox lease transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	const q = `
		WITH claimable AS (
			SELECT id
			FROM interaction_outbox_events
			WHERE (
				status = 'pending' AND available_at <= $1
			) OR (
				status = 'leased' AND lease_expires_at IS NOT NULL AND lease_expires_at <= $1
			)
			ORDER BY available_at ASC, created_at ASC
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		UPDATE interaction_outbox_events o
		SET status = 'leased',
			attempt_count = o.attempt_count + 1,
			lease_owner = $3,
			lease_expires_at = $4,
			last_error = NULL,
			updated_at = NOW()
		FROM claimable
		WHERE o.id = claimable.id
		RETURNING o.id, o.interaction_event_id, o.subject, o.message_key, o.idempotency_key, o.payload,
			o.status, o.attempt_count, o.available_at, o.lease_owner, o.lease_expires_at,
			o.last_error, o.created_at, o.updated_at, o.dispatched_at
	`
	var out []*models.InteractionOutboxEvent
	if err := tx.SelectContext(ctx, &out, q, now, batchSize, workerID, leaseUntil); err != nil {
		return nil, fmt.Errorf("lease outbox events: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit outbox lease transaction: %w", err)
	}
	return out, nil
}

func (r *InteractionOutboxRepository) MarkDispatched(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE interaction_outbox_events
		SET status = $2,
			dispatched_at = NOW(),
			lease_owner = NULL,
			lease_expires_at = NULL,
			last_error = NULL,
			updated_at = NOW()
		WHERE id = $1
	`, id, models.OutboxStatusDispatched)
	if err != nil {
		return fmt.Errorf("mark interaction outbox dispatched: %w", err)
	}
	return nil
}

func (r *InteractionOutboxRepository) MarkRetry(ctx context.Context, id uuid.UUID, next time.Time, lastError string, deadLetter bool) error {
	status := models.OutboxStatusPending
	if deadLetter {
		status = models.OutboxStatusDeadLetter
	}
	_, err := r.db.ExecContext(ctx, `
		UPDATE interaction_outbox_events
		SET status = $2,
			available_at = $3,
			lease_owner = NULL,
			lease_expires_at = NULL,
			last_error = $4,
			updated_at = NOW()
		WHERE id = $1
	`, id, status, next.UTC(), nullableString(lastError))
	if err != nil {
		return fmt.Errorf("mark interaction outbox retry: %w", err)
	}
	return nil
}

func nullableString(v string) interface{} {
	if v == "" {
		return nil
	}
	return v
}
