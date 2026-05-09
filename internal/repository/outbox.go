package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"git.xsenth.com/neosenth/vihi-content-service/internal/models"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type ContentOutboxRepository struct {
	db *sqlx.DB
}

func NewContentOutboxRepository(db *sqlx.DB) *ContentOutboxRepository {
	return &ContentOutboxRepository{db: db}
}

func (r *ContentOutboxRepository) EnqueueTx(ctx context.Context, tx *sqlx.Tx, eventType, contentID string, payload any) (uuid.UUID, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return uuid.Nil, fmt.Errorf("marshal outbox payload: %w", err)
	}
	id := uuid.New()
	_, err = tx.ExecContext(ctx, `
INSERT INTO content_outbox_events (
  id, event_type, content_id, payload, status, attempt_count, available_at, created_at
) VALUES ($1, $2, $3, $4, $5, 0, NOW(), NOW())
`, id, eventType, contentID, body, models.OutboxStatusPending)
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert content outbox row: %w", err)
	}
	return id, nil
}

func (r *ContentOutboxRepository) EnqueueContentPublishedOnceTx(
	ctx context.Context,
	tx *sqlx.Tx,
	contentID string,
	payload any,
) (uuid.UUID, bool, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("marshal outbox payload: %w", err)
	}
	id := uuid.New()
	var insertedID uuid.UUID
	err = tx.QueryRowxContext(ctx, `
INSERT INTO content_outbox_events (
  id, event_type, content_id, payload, status, attempt_count, available_at, created_at
) VALUES ($1, $2, $3, $4, $5, 0, NOW(), NOW())
ON CONFLICT (content_id, event_type) WHERE event_type = 'content.published' DO NOTHING
RETURNING id
`, id, models.ContentEventPublished, contentID, body, models.OutboxStatusPending).Scan(&insertedID)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("insert content.published outbox row: %w", err)
	}
	return insertedID, true, nil
}

func (r *ContentOutboxRepository) ClaimBatch(ctx context.Context, leaseOwner string, limit int, leaseDuration time.Duration) ([]*models.ContentOutboxEvent, error) {
	if limit <= 0 {
		limit = 50
	}
	if leaseDuration <= 0 {
		leaseDuration = 30 * time.Second
	}
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin outbox claim transaction: %w", err)
	}
	defer tx.Rollback()

	rows := []*models.ContentOutboxEvent{}
	if err := tx.SelectContext(ctx, &rows, `
SELECT id, event_type, content_id, payload, status, attempt_count, available_at, lease_owner, lease_expires_at, last_error, created_at, dispatched_at
FROM content_outbox_events
WHERE status IN ($1, $2)
  AND available_at <= NOW()
  AND (lease_expires_at IS NULL OR lease_expires_at <= NOW())
ORDER BY created_at
LIMIT $3
FOR UPDATE SKIP LOCKED
`, models.OutboxStatusPending, models.OutboxStatusFailed, limit); err != nil {
		return nil, fmt.Errorf("select outbox rows: %w", err)
	}

	if len(rows) == 0 {
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("commit empty outbox claim: %w", err)
		}
		return nil, nil
	}

	leaseExpiresAt := time.Now().Add(leaseDuration)
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	query, args, err := sqlx.In(`
UPDATE content_outbox_events
SET status = ?, lease_owner = ?, lease_expires_at = ?, last_error = NULL
WHERE id IN (?)
`, models.OutboxStatusProcessing, leaseOwner, leaseExpiresAt, ids)
	if err != nil {
		return nil, fmt.Errorf("build outbox claim update: %w", err)
	}
	query = tx.Rebind(query)
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return nil, fmt.Errorf("mark outbox rows leased: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit outbox claim: %w", err)
	}

	for _, row := range rows {
		row.Status = models.OutboxStatusProcessing
		row.LeaseOwner = &leaseOwner
		row.LeaseExpiresAt = &leaseExpiresAt
	}
	return rows, nil
}

func (r *ContentOutboxRepository) MarkSucceeded(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `
UPDATE content_outbox_events
SET status = $2, dispatched_at = NOW(), lease_owner = NULL, lease_expires_at = NULL, last_error = NULL
WHERE id = $1
`, id, models.OutboxStatusDispatched)
	if err != nil {
		return fmt.Errorf("mark outbox success: %w", err)
	}
	return nil
}

func (r *ContentOutboxRepository) MarkFailed(ctx context.Context, id uuid.UUID, attemptCount int, retryAt time.Time, lastErr string) error {
	_, err := r.db.ExecContext(ctx, `
UPDATE content_outbox_events
SET status = $2,
    attempt_count = $3,
    available_at = $4,
    lease_owner = NULL,
    lease_expires_at = NULL,
    last_error = $5
WHERE id = $1
`, id, models.OutboxStatusFailed, attemptCount, retryAt, lastErr)
	if err != nil {
		return fmt.Errorf("mark outbox failure: %w", err)
	}
	return nil
}
