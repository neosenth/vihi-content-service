package repository

import (
	"context"
	"encoding/json"
	"regexp"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/models"
)

func TestEventRepositoryCreateTxInsertsEventWithoutPartitionDDL(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	sqlxDB := sqlx.NewDb(db, "sqlmock")
	repo := NewEventRepository(sqlxDB)

	userID := uuid.New()
	viewID := uuid.New()
	playbackPositionMs := int32(1234)
	event := &models.ContentEvent{
		ContentID:          uuid.New(),
		UserID:             &userID,
		SessionID:          "session-1",
		ViewID:             &viewID,
		EventType:          "loop",
		PlaybackPositionMs: &playbackPositionMs,
		ClientTimestamp:    mustTimestamp(t, "2026-04-12T09:10:11Z"),
		Metadata:           models.JSONMap{"source": "profile"},
	}

	metadataJSON, err := json.Marshal(event.Metadata)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	mock.ExpectExec(regexp.QuoteMeta(`
		INSERT INTO content_events (
			id, content_id, user_id, session_id, view_id, event_type,
			playback_position_ms, client_timestamp, server_timestamp, metadata
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`)).
		WithArgs(
			sqlmock.AnyArg(),
			event.ContentID,
			sqlmock.AnyArg(),
			event.SessionID,
			sqlmock.AnyArg(),
			event.EventType,
			sqlmock.AnyArg(),
			event.ClientTimestamp,
			sqlmock.AnyArg(),
			metadataJSON,
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	if err := repo.CreateTx(context.Background(), sqlxDB, event); err != nil {
		t.Fatalf("CreateTx: %v", err)
	}
	if event.ID == uuid.Nil {
		t.Fatalf("expected event ID to be populated")
	}
	if event.ServerTimestamp.IsZero() {
		t.Fatalf("expected server timestamp to be populated")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

func TestEventRepositoryBatchCreateTxInsertsBatchWithoutPartitionDDL(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	sqlxDB := sqlx.NewDb(db, "sqlmock")
	repo := NewEventRepository(sqlxDB)

	eventOne := &models.ContentEvent{
		ContentID:       uuid.New(),
		SessionID:       "session-1",
		EventType:       "loop",
		ClientTimestamp: mustTimestamp(t, "2026-04-12T09:10:11Z"),
		Metadata:        models.JSONMap{"source": "feed"},
	}
	eventTwo := &models.ContentEvent{
		ContentID:       uuid.New(),
		SessionID:       "session-2",
		EventType:       "skip",
		ClientTimestamp: mustTimestamp(t, "2026-04-12T09:11:11Z"),
		Metadata:        models.JSONMap{"source": "profile"},
	}

	metadataOne, err := json.Marshal(eventOne.Metadata)
	if err != nil {
		t.Fatalf("json.Marshal eventOne: %v", err)
	}
	metadataTwo, err := json.Marshal(eventTwo.Metadata)
	if err != nil {
		t.Fatalf("json.Marshal eventTwo: %v", err)
	}

	mock.ExpectBegin()
	prepared := mock.ExpectPrepare(regexp.QuoteMeta(`
		INSERT INTO content_events (
			id, content_id, user_id, session_id, view_id, event_type,
			playback_position_ms, client_timestamp, server_timestamp, metadata
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`))
	prepared.ExpectExec().
		WithArgs(
			sqlmock.AnyArg(),
			eventOne.ContentID,
			eventOne.UserID,
			eventOne.SessionID,
			eventOne.ViewID,
			eventOne.EventType,
			eventOne.PlaybackPositionMs,
			eventOne.ClientTimestamp,
			sqlmock.AnyArg(),
			metadataOne,
		).
		WillReturnResult(sqlmock.NewResult(1, 1))
	prepared.ExpectExec().
		WithArgs(
			sqlmock.AnyArg(),
			eventTwo.ContentID,
			eventTwo.UserID,
			eventTwo.SessionID,
			eventTwo.ViewID,
			eventTwo.EventType,
			eventTwo.PlaybackPositionMs,
			eventTwo.ClientTimestamp,
			sqlmock.AnyArg(),
			metadataTwo,
		).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	inserted, err := repo.BatchCreateTx(context.Background(), nil, []*models.ContentEvent{eventOne, eventTwo})
	if err != nil {
		t.Fatalf("BatchCreateTx: %v", err)
	}
	if inserted != 2 {
		t.Fatalf("expected 2 inserted events, got %d", inserted)
	}
	if eventOne.ID == uuid.Nil || eventTwo.ID == uuid.Nil {
		t.Fatalf("expected batch insert to populate IDs")
	}
	if eventOne.ServerTimestamp.IsZero() || eventTwo.ServerTimestamp.IsZero() {
		t.Fatalf("expected batch insert to populate server timestamps")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

func mustTimestamp(t *testing.T, value string) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatalf("time.Parse: %v", err)
	}
	return ts
}
