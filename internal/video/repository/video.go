package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"git.xsenth.com/neosenth/vihi-content-service/internal/video/models"
)

// VideoRepository handles media asset persistence.
type VideoRepository struct {
	db *sqlx.DB
}

// NewVideoRepository creates a new video repository.
func NewVideoRepository(db *sqlx.DB) *VideoRepository {
	return &VideoRepository{db: db}
}

func (r *VideoRepository) DB() *sqlx.DB {
	return r.db
}

const videoSelectColumns = "id, content_id, user_id, status, duration_ms, sound_id, sound_start_ms, view_count, like_count, comment_count, share_count, save_count, metadata, content_hash, published_at, created_at, updated_at, deleted_at"

// Create inserts a new media asset row.
func (r *VideoRepository) Create(ctx context.Context, video *models.Video) error {
	query := `
		INSERT INTO videos (
			id, content_id, user_id, status, duration_ms,
			sound_id, sound_start_ms, metadata, content_hash, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7, $8, $9, $10, $11
		)
	`

	now := time.Now()
	if video.ID == uuid.Nil {
		video.ID = uuid.New()
	}
	if video.ContentID == uuid.Nil {
		return fmt.Errorf("content_id is required")
	}
	video.CreatedAt = now
	video.UpdatedAt = now
	soundStartMs := int32(0)
	if video.SoundStartMs != nil {
		soundStartMs = *video.SoundStartMs
		video.SoundStartMs = &soundStartMs
	}

	_, err := r.db.ExecContext(
		ctx,
		query,
		video.ID,
		video.ContentID,
		video.UserID,
		video.Status,
		video.DurationMs,
		video.SoundID,
		soundStartMs,
		video.Metadata,
		video.ContentHash,
		video.CreatedAt,
		video.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("failed to create video: %w", err)
	}

	return nil
}

// GetByID retrieves a media asset by ID.
func (r *VideoRepository) GetByID(ctx context.Context, id uuid.UUID) (*models.Video, error) {
	query := fmt.Sprintf(`SELECT %s FROM videos WHERE id = $1 AND deleted_at IS NULL`, videoSelectColumns)

	var video models.Video
	if err := r.db.GetContext(ctx, &video, query, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get video: %w", err)
	}

	return &video, nil
}

// UpdateStatus updates only the processing status of a media asset.
func (r *VideoRepository) UpdateStatus(ctx context.Context, id uuid.UUID, status string) error {
	query := `UPDATE videos SET status = $2, updated_at = $3 WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, id, status, time.Now())
	return err
}

func (r *VideoRepository) UpdateStatusTx(ctx context.Context, exec sqlx.ExtContext, id uuid.UUID, status string) error {
	query := `UPDATE videos SET status = $2, updated_at = $3 WHERE id = $1`
	_, err := exec.ExecContext(ctx, query, id, status, time.Now())
	return err
}

// UpdateStatusAndPublish marks the media asset ready and records its publish time.
func (r *VideoRepository) UpdateStatusAndPublish(ctx context.Context, id uuid.UUID) error {
	now := time.Now()
	query := `UPDATE videos SET status = $2, published_at = $3, updated_at = $3 WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, id, models.VideoStatusReady, now)
	return err
}

func (r *VideoRepository) UpdateStatusAndPublishTx(ctx context.Context, exec sqlx.ExtContext, id uuid.UUID) error {
	now := time.Now()
	query := `UPDATE videos SET status = $2, published_at = $3, updated_at = $3 WHERE id = $1`
	_, err := exec.ExecContext(ctx, query, id, models.VideoStatusReady, now)
	return err
}

// HardDelete permanently removes a media asset row.
func (r *VideoRepository) HardDelete(ctx context.Context, id uuid.UUID) error {
	query := `DELETE FROM videos WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, id)
	return err
}

// ListBySoundID retrieves ready media assets using a specific sound.
func (r *VideoRepository) ListBySoundID(ctx context.Context, soundID uuid.UUID) ([]*models.Video, error) {
	query := fmt.Sprintf(`
		SELECT %s FROM videos
		WHERE sound_id = $1 AND status = $2 AND deleted_at IS NULL
		ORDER BY published_at DESC NULLS LAST, created_at DESC
	`, videoSelectColumns)

	var videos []*models.Video
	if err := r.db.SelectContext(ctx, &videos, query, soundID, models.VideoStatusReady); err != nil {
		return nil, fmt.Errorf("failed to list videos by sound: %w", err)
	}

	return videos, nil
}

// IncrementViewCount increments the denormalized view count cache.
func (r *VideoRepository) IncrementViewCount(ctx context.Context, id uuid.UUID) (int64, error) {
	query := `
		UPDATE video_stats SET view_count = view_count + 1, updated_at = $2
		WHERE video_id = $1
		RETURNING view_count
	`

	var newCount int64
	if err := r.db.GetContext(ctx, &newCount, query, id, time.Now()); err != nil {
		return 0, fmt.Errorf("failed to increment view count in stats table: %w", err)
	}

	go func() {
		syncCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = r.db.ExecContext(syncCtx, "UPDATE videos SET view_count = $2 WHERE id = $1", id, newCount)
	}()

	return newCount, nil
}

// UpdateStats updates denormalized interaction counters.
func (r *VideoRepository) UpdateStats(ctx context.Context, id uuid.UUID, viewCount, likeCount, commentCount, shareCount, saveCount int64) error {
	query := `
		INSERT INTO video_stats (video_id, view_count, like_count, comment_count, share_count, save_count, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (video_id) DO UPDATE SET
			view_count = $2,
			like_count = $3,
			comment_count = $4,
			share_count = $5,
			save_count = $6,
			updated_at = $7
	`

	_, err := r.db.ExecContext(ctx, query, id, viewCount, likeCount, commentCount, shareCount, saveCount, time.Now())
	if err == nil {
		go func() {
			syncCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = r.db.ExecContext(syncCtx, `
				UPDATE videos SET
					view_count = $2, like_count = $3, comment_count = $4,
					share_count = $5, save_count = $6
				WHERE id = $1`,
				id, viewCount, likeCount, commentCount, shareCount, saveCount)
		}()
	}

	return err
}

// GetStats retrieves denormalized counters for a media asset.
func (r *VideoRepository) GetStats(ctx context.Context, videoID uuid.UUID) (*models.VideoStats, error) {
	query := `SELECT video_id, view_count, like_count, comment_count, share_count, save_count, updated_at FROM video_stats WHERE video_id = $1`
	var stats models.VideoStats
	if err := r.db.GetContext(ctx, &stats, query, videoID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &stats, nil
}

// GetStatsByVideoIDs retrieves statistics for multiple media assets in batch.
func (r *VideoRepository) GetStatsByVideoIDs(ctx context.Context, videoIDs []uuid.UUID) (map[uuid.UUID]*models.VideoStats, error) {
	if len(videoIDs) == 0 {
		return make(map[uuid.UUID]*models.VideoStats), nil
	}

	query, args, err := sqlx.In(`SELECT video_id, view_count, like_count, comment_count, share_count, save_count, updated_at FROM video_stats WHERE video_id IN (?)`, videoIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to build IN query for stats: %w", err)
	}
	query = r.db.Rebind(query)

	var statsList []*models.VideoStats
	if err := r.db.SelectContext(ctx, &statsList, query, args...); err != nil {
		return nil, fmt.Errorf("failed to batch get stats: %w", err)
	}

	result := make(map[uuid.UUID]*models.VideoStats, len(statsList))
	for _, s := range statsList {
		result[s.VideoID] = s
	}
	return result, nil
}
