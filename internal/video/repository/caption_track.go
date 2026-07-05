package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"git.xsenth.com/neosenth/vihi-content-service/internal/video/models"
)

type CaptionTrackRepository struct {
	db *sqlx.DB
}

func NewCaptionTrackRepository(db *sqlx.DB) *CaptionTrackRepository {
	return &CaptionTrackRepository{db: db}
}

const captionTrackSelectColumns = "id, video_id, locale, is_source, file_format, s3_bucket, s3_key, processing_status, created_at, updated_at"

func (r *CaptionTrackRepository) Upsert(ctx context.Context, track *models.CaptionTrack) (*models.CaptionTrack, error) {
	if track.ID == uuid.Nil {
		track.ID = uuid.New()
	}
	now := time.Now()
	track.CreatedAt = now
	track.UpdatedAt = now
	var out models.CaptionTrack
	err := r.db.GetContext(ctx, &out, `
INSERT INTO caption_tracks (
  id, video_id, locale, is_source, file_format, s3_bucket, s3_key, processing_status, created_at, updated_at
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
)
ON CONFLICT (video_id, locale, file_format) DO UPDATE SET
  is_source = EXCLUDED.is_source,
  s3_bucket = EXCLUDED.s3_bucket,
  s3_key = EXCLUDED.s3_key,
  processing_status = EXCLUDED.processing_status,
  updated_at = EXCLUDED.updated_at
RETURNING `+captionTrackSelectColumns,
		track.ID, track.VideoID, track.Locale, track.IsSource, track.FileFormat,
		track.S3Bucket, track.S3Key, track.ProcessingStatus, track.CreatedAt, track.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("upsert caption track: %w", err)
	}
	return &out, nil
}

func (r *CaptionTrackRepository) ListByVideoID(ctx context.Context, videoID uuid.UUID) ([]*models.CaptionTrack, error) {
	out := []*models.CaptionTrack{}
	err := r.db.SelectContext(ctx, &out, `SELECT `+captionTrackSelectColumns+`
FROM caption_tracks
WHERE video_id = $1
ORDER BY is_source DESC, locale ASC`, videoID)
	if err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("list caption tracks: %w", err)
	}
	return out, nil
}
