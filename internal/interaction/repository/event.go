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

// EventRepository handles event database operations
type EventRepository struct {
	db *sqlx.DB
}

// NewEventRepository creates a new event repository
func NewEventRepository(db *sqlx.DB) *EventRepository {
	return &EventRepository{db: db}
}

// Create inserts a new event record
func (r *EventRepository) Create(ctx context.Context, event *models.ContentEvent) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	if err := r.CreateTx(ctx, tx, event); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

func (r *EventRepository) CreateTx(ctx context.Context, exec dbExecutor, event *models.ContentEvent) error {
	if event.ID == uuid.Nil {
		event.ID = uuid.New()
	}
	event.ServerTimestamp = time.Now()

	metadataJSON, err := json.Marshal(event.Metadata)
	if err != nil {
		metadataJSON = []byte("{}")
	}

	query := `
		INSERT INTO content_events (
			id, content_id, user_id, session_id, view_id, event_type,
			playback_position_ms, client_timestamp, server_timestamp, metadata
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`

	_, err = exec.ExecContext(ctx, query,
		event.ID, event.ContentID, event.UserID, event.SessionID, event.ViewID, event.EventType,
		event.PlaybackPositionMs, event.ClientTimestamp, event.ServerTimestamp, metadataJSON,
	)
	if err != nil {
		return fmt.Errorf("failed to create event: %w", err)
	}

	return nil
}

// BatchCreate inserts multiple events
func (r *EventRepository) BatchCreate(ctx context.Context, events []*models.ContentEvent) (int, error) {
	return r.BatchCreateTx(ctx, nil, events)
}

func (r *EventRepository) BatchCreateTx(ctx context.Context, tx *sqlx.Tx, events []*models.ContentEvent) (int, error) {
	if len(events) == 0 {
		return 0, nil
	}

	query := `
		INSERT INTO content_events (
			id, content_id, user_id, session_id, view_id, event_type,
			playback_position_ms, client_timestamp, server_timestamp, metadata
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`

	now := time.Now()
	inserted := 0

	ownsTx := false
	var err error
	if tx == nil {
		tx, err = r.db.BeginTxx(ctx, nil)
		if err != nil {
			return 0, fmt.Errorf("failed to begin transaction: %w", err)
		}
		ownsTx = true
		defer tx.Rollback()
	}

	stmt, err := tx.PrepareContext(ctx, query)
	if err != nil {
		return 0, fmt.Errorf("failed to prepare statement: %w", err)
	}
	defer stmt.Close()

	for _, event := range events {
		if event.ID == uuid.Nil {
			event.ID = uuid.New()
		}
		event.ServerTimestamp = now

		metadataJSON, err := json.Marshal(event.Metadata)
		if err != nil {
			metadataJSON = []byte("{}")
		}

		_, err = stmt.ExecContext(ctx,
			event.ID, event.ContentID, event.UserID, event.SessionID, event.ViewID, event.EventType,
			event.PlaybackPositionMs, event.ClientTimestamp, event.ServerTimestamp, metadataJSON,
		)
		if err != nil {
			return inserted, fmt.Errorf("failed to create batch event %s: %w", event.ID, err)
		}
		inserted++
	}

	if ownsTx {
		if err := tx.Commit(); err != nil {
			return 0, fmt.Errorf("failed to commit transaction: %w", err)
		}
	}

	return inserted, nil
}

// GetContentEvents retrieves events for a video
func (r *EventRepository) GetContentEvents(ctx context.Context, contentID uuid.UUID, eventTypes []string, limit, offset int) ([]*models.ContentEvent, error) {
	var query string
	var args []interface{}

	if len(eventTypes) > 0 {
		q, a, err := sqlx.In(`
			SELECT id, content_id, user_id, session_id, view_id, event_type,
			       playback_position_ms, client_timestamp, server_timestamp, metadata
			FROM content_events 
			WHERE content_id = ? AND event_type IN (?)
			ORDER BY server_timestamp DESC 
			LIMIT ? OFFSET ?
		`, contentID, eventTypes, limit, offset)
		if err != nil {
			return nil, fmt.Errorf("failed to build query: %w", err)
		}
		query = r.db.Rebind(q)
		args = a
	} else {
		query = `
			SELECT id, content_id, user_id, session_id, view_id, event_type,
			       playback_position_ms, client_timestamp, server_timestamp, metadata
			FROM content_events 
			WHERE content_id = $1
			ORDER BY server_timestamp DESC 
			LIMIT $2 OFFSET $3
		`
		args = []interface{}{contentID, limit, offset}
	}

	var events []*models.ContentEvent
	if err := r.db.SelectContext(ctx, &events, query, args...); err != nil {
		return nil, fmt.Errorf("failed to get video events: %w", err)
	}

	return events, nil
}

// GetUserEvents retrieves events for a user
func (r *EventRepository) GetUserEvents(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.ContentEvent, error) {
	query := `
		SELECT id, content_id, user_id, session_id, view_id, event_type,
		       playback_position_ms, client_timestamp, server_timestamp, metadata
		FROM content_events 
		WHERE user_id = $1
		ORDER BY server_timestamp DESC 
		LIMIT $2 OFFSET $3
	`

	var events []*models.ContentEvent
	if err := r.db.SelectContext(ctx, &events, query, userID, limit, offset); err != nil {
		return nil, fmt.Errorf("failed to get user events: %w", err)
	}

	return events, nil
}

// GetSessionEvents retrieves events for a session
func (r *EventRepository) GetSessionEvents(ctx context.Context, sessionID string) ([]*models.ContentEvent, error) {
	query := `
		SELECT id, content_id, user_id, session_id, view_id, event_type,
		       playback_position_ms, client_timestamp, server_timestamp, metadata
		FROM content_events 
		WHERE session_id = $1
		ORDER BY client_timestamp ASC
	`

	var events []*models.ContentEvent
	if err := r.db.SelectContext(ctx, &events, query, sessionID); err != nil {
		return nil, fmt.Errorf("failed to get session events: %w", err)
	}

	return events, nil
}

// CountEventsByType counts events by type for a video
func (r *EventRepository) CountEventsByType(ctx context.Context, contentID uuid.UUID) (map[string]int64, error) {
	query := `
		SELECT event_type, COUNT(*) as count 
		FROM content_events 
		WHERE content_id = $1 
		GROUP BY event_type
	`

	type eventCount struct {
		EventType string `db:"event_type"`
		Count     int64  `db:"count"`
	}

	var counts []eventCount
	if err := r.db.SelectContext(ctx, &counts, query, contentID); err != nil {
		return nil, fmt.Errorf("failed to count events: %w", err)
	}

	result := make(map[string]int64)
	for _, ec := range counts {
		result[ec.EventType] = ec.Count
	}

	return result, nil
}

// GetReplayCount returns the replay count for a video
func (r *EventRepository) GetReplayCount(ctx context.Context, contentID uuid.UUID) (int64, error) {
	query := `SELECT COUNT(*) FROM content_events WHERE content_id = $1 AND event_type = 'replay'`

	var count int64
	if err := r.db.GetContext(ctx, &count, query, contentID); err != nil {
		return 0, fmt.Errorf("failed to get replay count: %w", err)
	}

	return count, nil
}

// GetSkipCount returns the skip count for a video
func (r *EventRepository) GetSkipCount(ctx context.Context, contentID uuid.UUID) (int64, error) {
	query := `SELECT COUNT(*) FROM content_events WHERE content_id = $1 AND event_type = 'skip'`

	var count int64
	if err := r.db.GetContext(ctx, &count, query, contentID); err != nil {
		return 0, fmt.Errorf("failed to get skip count: %w", err)
	}

	return count, nil
}
