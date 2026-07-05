package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/models"
)

// ViewRepository handles view database operations
type ViewRepository struct {
	db *sqlx.DB
}

// NewViewRepository creates a new view repository
func NewViewRepository(db *sqlx.DB) *ViewRepository {
	return &ViewRepository{db: db}
}

// Create inserts a new view record
func (r *ViewRepository) Create(ctx context.Context, view *models.ContentView) error {
	return r.CreateTx(ctx, r.db, view)
}

func (r *ViewRepository) CreateTx(ctx context.Context, exec dbExecutor, view *models.ContentView) error {
	if view.ID == uuid.Nil {
		view.ID = uuid.New()
	}
	view.StartedAt = time.Now()

	query := `
		INSERT INTO content_views (
			id, content_id, user_id, session_id, view_source, referrer_content_id,
			watch_time_ms, media_duration_ms, watch_percentage, replay_count, loop_count,
			is_sound_on, is_fullscreen, exit_reason, started_at,
			device_type, app_version, country_code
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18
		)
		ON CONFLICT (user_id, content_id, session_id) WHERE user_id IS NOT NULL
		DO UPDATE SET
			watch_time_ms = GREATEST(content_views.watch_time_ms, EXCLUDED.watch_time_ms),
			watch_percentage = GREATEST(content_views.watch_percentage, EXCLUDED.watch_percentage)
		RETURNING id
	`

	err := exec.QueryRowContext(ctx, query,
		view.ID, view.ContentID, view.UserID, view.SessionID, view.ViewSource, view.ReferrerContentID,
		view.WatchTimeMs, view.MediaDurationMs, view.WatchPercentage, view.ReplayCount, view.LoopCount,
		view.IsSoundOn, view.IsFullscreen, view.ExitReason, view.StartedAt,
		view.DeviceType, view.AppVersion, view.CountryCode,
	).Scan(&view.ID)

	if err != nil {
		return fmt.Errorf("failed to create view: %w", err)
	}

	return nil
}

// GetByID retrieves a view by ID
func (r *ViewRepository) GetByID(ctx context.Context, id uuid.UUID) (*models.ContentView, error) {
	return r.GetByIDTx(ctx, r.db, id)
}

func (r *ViewRepository) GetByIDTx(ctx context.Context, exec dbExecutor, id uuid.UUID) (*models.ContentView, error) {
	query := `
		SELECT id, content_id, user_id, session_id, view_source, referrer_content_id,
		       watch_time_ms, media_duration_ms, watch_percentage, replay_count, loop_count,
		       is_sound_on, is_fullscreen, exit_reason, started_at, completed_at,
		       device_type, app_version, country_code
		FROM content_views WHERE id = $1
	`

	var view models.ContentView
	if err := exec.GetContext(ctx, &view, query, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get view: %w", err)
	}

	return &view, nil
}

// GetRecentViewByUserAndContent checks for a recent view session
func (r *ViewRepository) GetRecentViewByUserAndContent(ctx context.Context, userID, contentID uuid.UUID, sessionWindow time.Duration) (*models.ContentView, error) {
	return r.GetRecentViewByUserAndContentTx(ctx, r.db, userID, contentID, sessionWindow)
}

func (r *ViewRepository) GetRecentViewByUserAndContentTx(ctx context.Context, exec dbExecutor, userID, contentID uuid.UUID, sessionWindow time.Duration) (*models.ContentView, error) {
	query := `
		SELECT id, content_id, user_id, session_id, view_source, referrer_content_id,
		       watch_time_ms, media_duration_ms, watch_percentage, replay_count, loop_count,
		       is_sound_on, is_fullscreen, exit_reason, started_at, completed_at,
		       device_type, app_version, country_code
		FROM content_views 
		WHERE user_id = $1 AND content_id = $2 AND started_at > $3
		ORDER BY started_at DESC
		LIMIT 1
	`

	cutoff := time.Now().Add(-sessionWindow)

	var view models.ContentView
	if err := exec.GetContext(ctx, &view, query, userID, contentID, cutoff); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get recent view: %w", err)
	}

	return &view, nil
}

// UpdateProgress updates the watch progress for a view
func (r *ViewRepository) UpdateProgress(ctx context.Context, viewID uuid.UUID, watchTimeMs int32, watchPercentage float32, isSoundOn, isFullscreen bool) error {
	query := `
		UPDATE content_views SET
			watch_time_ms = GREATEST(watch_time_ms, $2),
			watch_percentage = GREATEST(watch_percentage, $3),
			is_sound_on = $4,
			is_fullscreen = $5
		WHERE id = $1
	`

	_, err := r.db.ExecContext(ctx, query, viewID, watchTimeMs, watchPercentage, isSoundOn, isFullscreen)
	return err
}

// Complete marks a view session as completed
func (r *ViewRepository) Complete(ctx context.Context, viewID uuid.UUID, watchTimeMs int32, watchPercentage float32, replayCount, loopCount int32, exitReason string) error {
	return r.CompleteTx(ctx, r.db, viewID, watchTimeMs, watchPercentage, replayCount, loopCount, exitReason)
}

func (r *ViewRepository) CompleteTx(ctx context.Context, exec dbExecutor, viewID uuid.UUID, watchTimeMs int32, watchPercentage float32, replayCount, loopCount int32, exitReason string) error {
	now := time.Now()
	query := `
		UPDATE content_views SET
			watch_time_ms = $2,
			watch_percentage = $3,
			replay_count = $4,
			loop_count = $5,
			exit_reason = $6,
			completed_at = $7
		WHERE id = $1
	`

	_, err := exec.ExecContext(ctx, query, viewID, watchTimeMs, watchPercentage, replayCount, loopCount, exitReason, now)
	return err
}

// GetContentViewCount returns the total view count for a video
func (r *ViewRepository) GetContentViewCount(ctx context.Context, contentID uuid.UUID) (int64, error) {
	query := `SELECT COUNT(*) FROM content_views WHERE content_id = $1`

	var count int64
	if err := r.db.GetContext(ctx, &count, query, contentID); err != nil {
		return 0, fmt.Errorf("failed to get view count: %w", err)
	}

	return count, nil
}

// GetContentUniqueViewerCount returns the unique viewer count for a video
func (r *ViewRepository) GetContentUniqueViewerCount(ctx context.Context, contentID uuid.UUID) (int64, error) {
	query := `SELECT COUNT(DISTINCT user_id) FROM content_views WHERE content_id = $1 AND user_id IS NOT NULL`

	var count int64
	if err := r.db.GetContext(ctx, &count, query, contentID); err != nil {
		return 0, fmt.Errorf("failed to get unique viewer count: %w", err)
	}

	return count, nil
}

// GetContentViewStats returns aggregate view statistics for a video
func (r *ViewRepository) GetContentViewStats(ctx context.Context, contentID uuid.UUID) (*ContentViewStats, error) {
	query := `
		SELECT 
			COUNT(*) as view_count,
			COUNT(DISTINCT user_id) FILTER (WHERE user_id IS NOT NULL) as unique_viewers,
			COALESCE(SUM(watch_time_ms), 0) as total_watch_time_ms,
			COALESCE(AVG(watch_percentage), 0) as avg_watch_percentage,
			COUNT(*) FILTER (WHERE watch_percentage >= 0.9) as completion_count,
			COALESCE(SUM(replay_count), 0) as total_replays,
			COUNT(*) FILTER (WHERE watch_time_ms < 2000) as skip_count
		FROM content_views 
		WHERE content_id = $1
	`

	var stats ContentViewStats
	if err := r.db.GetContext(ctx, &stats, query, contentID); err != nil {
		return nil, fmt.Errorf("failed to get view stats: %w", err)
	}

	return &stats, nil
}

// ContentViewStats holds aggregate view statistics
type ContentViewStats struct {
	ViewCount          int64   `db:"view_count"`
	UniqueViewers      int64   `db:"unique_viewers"`
	TotalWatchTimeMs   int64   `db:"total_watch_time_ms"`
	AvgWatchPercentage float32 `db:"avg_watch_percentage"`
	CompletionCount    int64   `db:"completion_count"`
	TotalReplays       int64   `db:"total_replays"`
	SkipCount          int64   `db:"skip_count"`
}

// GetUserViewHistory returns a user's recent view history
func (r *ViewRepository) GetUserViewHistory(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.ContentView, error) {
	query := `
		SELECT id, content_id, user_id, session_id, view_source, referrer_content_id,
		       watch_time_ms, media_duration_ms, watch_percentage, replay_count, loop_count,
		       is_sound_on, is_fullscreen, exit_reason, started_at, completed_at,
		       device_type, app_version, country_code
		FROM content_views 
		WHERE user_id = $1
		ORDER BY started_at DESC 
		LIMIT $2 OFFSET $3
	`

	var views []*models.ContentView
	if err := r.db.SelectContext(ctx, &views, query, userID, limit, offset); err != nil {
		return nil, fmt.Errorf("failed to get user view history: %w", err)
	}

	return views, nil
}
