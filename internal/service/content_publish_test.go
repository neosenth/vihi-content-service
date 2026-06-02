package service

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"

	"git.xsenth.com/neosenth/vihi-content-service/internal/repository"
)

func TestPublishContentPublishesDraftContent(t *testing.T) {
	svc, mock, cleanup := newPublishContentTestService(t)
	defer cleanup()

	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT " + contentSelectColumnsForTest + " FROM contents WHERE content_id = $1",
	)).
		WithArgs("content-1").
		WillReturnRows(contentRowForTest("content-1", "creator-1", "draft"))
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`
	UPDATE contents
	SET
  state = CASE WHEN state = 'draft' THEN 'live' ELSE state END,
  updated_at = CASE WHEN state = 'draft' THEN NOW() ELSE updated_at END
WHERE content_id = $1 AND creator_id = $2 AND state IN ('draft', 'live')
RETURNING `+contentSelectColumnsForTest)).
		WithArgs("content-1", "creator-1").
		WillReturnRows(contentRowForTest("content-1", "creator-1", "live"))
	mock.ExpectQuery(regexp.QuoteMeta(`
	INSERT INTO content_outbox_events (
	  id, event_type, content_id, payload, status, attempt_count, available_at, created_at
) VALUES ($1, $2, $3, $4, $5, 0, NOW(), NOW())
ON CONFLICT (content_id, event_type) WHERE event_type = 'content.published' DO NOTHING
RETURNING id
	`)).
		WithArgs(sqlmock.AnyArg(), "content.published", "content-1", sqlmock.AnyArg(), "pending").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("00000000-0000-0000-0000-000000000001"))
	mock.ExpectCommit()

	published, err := svc.PublishContent(
		context.Background(),
		"content-1",
		"creator-1",
		nil,
	)
	if err != nil {
		t.Fatalf("PublishContent returned error: %v", err)
	}
	if published == nil || published.State != "live" {
		t.Fatalf("expected live content, got %+v", published)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations not met: %v", err)
	}
}

func TestPublishContentAllowsAlreadyLiveContent(t *testing.T) {
	svc, mock, cleanup := newPublishContentTestService(t)
	defer cleanup()

	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT " + contentSelectColumnsForTest + " FROM contents WHERE content_id = $1",
	)).
		WithArgs("content-1").
		WillReturnRows(contentRowForTest("content-1", "creator-1", "live"))
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`
	INSERT INTO content_outbox_events (
	  id, event_type, content_id, payload, status, attempt_count, available_at, created_at
) VALUES ($1, $2, $3, $4, $5, 0, NOW(), NOW())
ON CONFLICT (content_id, event_type) WHERE event_type = 'content.published' DO NOTHING
RETURNING id
	`)).
		WithArgs(sqlmock.AnyArg(), "content.published", "content-1", sqlmock.AnyArg(), "pending").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("00000000-0000-0000-0000-000000000002"))
	mock.ExpectCommit()

	published, err := svc.PublishContent(
		context.Background(),
		"content-1",
		"creator-1",
		nil,
	)
	if err != nil {
		t.Fatalf("PublishContent returned error: %v", err)
	}
	if published == nil || published.State != "live" {
		t.Fatalf("expected live content, got %+v", published)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations not met: %v", err)
	}
}

func TestPublishContentReturnsSanitizedNotFound(t *testing.T) {
	svc, mock, cleanup := newPublishContentTestService(t)
	defer cleanup()

	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT " + contentSelectColumnsForTest + " FROM contents WHERE content_id = $1",
	)).
		WithArgs("missing-content").
		WillReturnError(sql.ErrNoRows)

	_, err := svc.PublishContent(
		context.Background(),
		"missing-content",
		"creator-1",
		nil,
	)
	if err == nil {
		t.Fatal("expected PublishContent to fail")
	}

	var policyErr *PolicyError
	if !errors.As(err, &policyErr) {
		t.Fatalf("expected PolicyError, got %T", err)
	}
	if policyErr.ReasonCode != "not_found" {
		t.Fatalf("expected not_found reason, got %q", policyErr.ReasonCode)
	}
	if policyErr.Error() != "content not found" {
		t.Fatalf("expected sanitized message, got %q", policyErr.Error())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations not met: %v", err)
	}
}

func newPublishContentTestService(
	t *testing.T,
) (*ContentService, sqlmock.Sqlmock, func()) {
	t.Helper()

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() failed: %v", err)
	}

	sqlxDB := sqlx.NewDb(db, "sqlmock")
	repo := repository.NewContentRepository(sqlxDB)
	outboxRepo := repository.NewContentOutboxRepository(sqlxDB)
	svc := NewContentService(repo, outboxRepo, nil, nil)

	cleanup := func() {
		_ = sqlxDB.Close()
	}

	return svc, mock, cleanup
}

func contentRowForTest(
	contentID string,
	creatorID string,
	state string,
) *sqlmock.Rows {
	now := time.Unix(1_700_000_000, 0).UTC()
	return sqlmock.NewRows([]string{
		"content_id",
		"creator_id",
		"content_type",
		"state",
		"visibility",
		"moderation_state",
		"hero_media_asset_id",
		"hls_url",
		"thumbnail_url",
		"body_text",
		"body_locale",
		"ai_analysis_job_id",
		"audio_locale_hint",
		"audio_locale_confidence",
		"audio_speech_present",
		"audio_is_mixed_language",
		"audio_locale_alternatives",
		"processing_status",
		"hashtags",
		"mentions",
		"location_lat",
		"location_lng",
		"place_name",
		"place_id",
		"gig_id",
		"gig_title",
		"currency",
		"estimated_price",
		"accepted_price",
		"gig_status",
		"quote_count",
		"urgency",
		"location_name",
		"created_at",
		"updated_at",
		"archived_at",
		"tombstoned_at",
	}).AddRow(
		contentID,
		creatorID,
		"video_post",
		state,
		"public",
		"none",
		"media-1",
		"https://cdn.example.com/video/master.m3u8",
		"https://cdn.example.com/video/thumb.jpg",
		"caption",
		"en",
		"",
		"",
		0.0,
		false,
		false,
		"{}",
		"ready",
		"{}",
		"{}",
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		now,
		now,
		nil,
		nil,
	)
}

const contentSelectColumnsForTest = "content_id, creator_id, content_type, state, visibility, moderation_state, COALESCE(hero_media_asset_id::text, '') AS hero_media_asset_id, hls_url, thumbnail_url, body_text, body_locale, ai_analysis_job_id, audio_locale_hint, audio_locale_confidence, audio_speech_present, audio_is_mixed_language, audio_locale_alternatives, processing_status, hashtags, mentions, location_lat, location_lng, place_name, place_id, gig_id, gig_title, currency, estimated_price, accepted_price, gig_status, quote_count, urgency, location_name, created_at, updated_at, archived_at, tombstoned_at"
