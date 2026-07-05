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

// StatsRepository handles stats database operations
type StatsRepository struct {
	db *sqlx.DB
}

// NewStatsRepository creates a new stats repository
func NewStatsRepository(db *sqlx.DB) *StatsRepository {
	return &StatsRepository{db: db}
}

// GetContentEngagementStats retrieves engagement stats for a video
func (r *StatsRepository) GetContentEngagementStats(ctx context.Context, contentID uuid.UUID) (*models.ContentEngagementStats, error) {
	query := `
		SELECT content_id, view_count, unique_viewers, total_watch_time_ms, avg_watch_percentage,
		       completion_rate, replay_count, skip_count, like_count, comment_count,
		       share_count, bookmark_count, engagement_rate, last_calculated_at, created_at, updated_at
		FROM content_engagement_stats WHERE content_id = $1
	`

	var stats models.ContentEngagementStats
	if err := r.db.GetContext(ctx, &stats, query, contentID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get video stats: %w", err)
	}

	return &stats, nil
}

// GetContentEngagementStatsBatch returns engagement stats for multiple videos (for discovery/feed).
func (r *StatsRepository) GetContentEngagementStatsBatch(ctx context.Context, contentIDs []uuid.UUID) (map[uuid.UUID]*models.ContentEngagementStats, error) {
	if len(contentIDs) == 0 {
		return make(map[uuid.UUID]*models.ContentEngagementStats), nil
	}
	args := make([]interface{}, len(contentIDs))
	for i, id := range contentIDs {
		args[i] = id
	}
	query, args, err := sqlx.In(`
		SELECT content_id, view_count, unique_viewers, total_watch_time_ms, avg_watch_percentage,
		       completion_rate, replay_count, skip_count, like_count, comment_count,
		       share_count, bookmark_count, engagement_rate, last_calculated_at, created_at, updated_at
		FROM content_engagement_stats WHERE content_id IN (?)
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("build query: %w", err)
	}
	query = r.db.Rebind(query)
	var rows []models.ContentEngagementStats
	if err := r.db.SelectContext(ctx, &rows, query, args...); err != nil {
		return nil, fmt.Errorf("failed to get video stats batch: %w", err)
	}
	out := make(map[uuid.UUID]*models.ContentEngagementStats, len(rows))
	for i := range rows {
		out[rows[i].ContentID] = &rows[i]
	}
	return out, nil
}

// UpsertContentEngagementStats creates or updates engagement stats for a video
func (r *StatsRepository) UpsertContentEngagementStats(ctx context.Context, stats *models.ContentEngagementStats) error {
	now := time.Now()
	stats.LastCalculatedAt = now
	stats.UpdatedAt = now

	query := `
		INSERT INTO content_engagement_stats (
			content_id, view_count, unique_viewers, total_watch_time_ms, avg_watch_percentage,
			completion_rate, replay_count, skip_count, like_count, comment_count,
			share_count, bookmark_count, engagement_rate, last_calculated_at, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $15)
		ON CONFLICT (content_id) DO UPDATE SET
			view_count = EXCLUDED.view_count,
			unique_viewers = EXCLUDED.unique_viewers,
			total_watch_time_ms = EXCLUDED.total_watch_time_ms,
			avg_watch_percentage = EXCLUDED.avg_watch_percentage,
			completion_rate = EXCLUDED.completion_rate,
			replay_count = EXCLUDED.replay_count,
			skip_count = EXCLUDED.skip_count,
			like_count = EXCLUDED.like_count,
			comment_count = EXCLUDED.comment_count,
			share_count = EXCLUDED.share_count,
			bookmark_count = EXCLUDED.bookmark_count,
			engagement_rate = EXCLUDED.engagement_rate,
			last_calculated_at = EXCLUDED.last_calculated_at,
			updated_at = EXCLUDED.updated_at
	`

	_, err := r.db.ExecContext(ctx, query,
		stats.ContentID, stats.ViewCount, stats.UniqueViewers, stats.TotalWatchTimeMs, stats.AvgWatchPercentage,
		stats.CompletionRate, stats.ReplayCount, stats.SkipCount, stats.LikeCount, stats.CommentCount,
		stats.ShareCount, stats.BookmarkCount, stats.EngagementRate, stats.LastCalculatedAt, now,
	)
	if err != nil {
		return fmt.Errorf("failed to upsert video stats: %w", err)
	}

	return nil
}

// GetUserEngagementProfile retrieves engagement profile for a user
func (r *StatsRepository) GetUserEngagementProfile(ctx context.Context, userID uuid.UUID) (*models.UserEngagementProfile, error) {
	query := `
		SELECT user_id, total_watch_time_ms, total_videos_watched, total_likes, total_comments,
		       total_shares, total_bookmarks, avg_watch_time_seconds, avg_session_duration_minutes,
		       avg_videos_per_session, like_rate, comment_rate, share_rate,
		       content_preferences, preferred_hashtags, preferred_sounds, preferred_creators,
		       last_calculated_at, created_at, updated_at
		FROM user_engagement_profiles WHERE user_id = $1
	`

	var profile models.UserEngagementProfile
	if err := r.db.GetContext(ctx, &profile, query, userID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get user profile: %w", err)
	}

	return &profile, nil
}

// UpsertUserEngagementProfile creates or updates engagement profile for a user
func (r *StatsRepository) UpsertUserEngagementProfile(ctx context.Context, profile *models.UserEngagementProfile) error {
	now := time.Now()
	profile.LastCalculatedAt = now
	profile.UpdatedAt = now

	query := `
		INSERT INTO user_engagement_profiles (
			user_id, total_watch_time_ms, total_videos_watched, total_likes, total_comments,
			total_shares, total_bookmarks, avg_watch_time_seconds, avg_session_duration_minutes,
			avg_videos_per_session, like_rate, comment_rate, share_rate,
			content_preferences, preferred_hashtags, preferred_sounds, preferred_creators,
			last_calculated_at, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $19)
		ON CONFLICT (user_id) DO UPDATE SET
			total_watch_time_ms = EXCLUDED.total_watch_time_ms,
			total_videos_watched = EXCLUDED.total_videos_watched,
			total_likes = EXCLUDED.total_likes,
			total_comments = EXCLUDED.total_comments,
			total_shares = EXCLUDED.total_shares,
			total_bookmarks = EXCLUDED.total_bookmarks,
			avg_watch_time_seconds = EXCLUDED.avg_watch_time_seconds,
			avg_session_duration_minutes = EXCLUDED.avg_session_duration_minutes,
			avg_videos_per_session = EXCLUDED.avg_videos_per_session,
			like_rate = EXCLUDED.like_rate,
			comment_rate = EXCLUDED.comment_rate,
			share_rate = EXCLUDED.share_rate,
			content_preferences = EXCLUDED.content_preferences,
			preferred_hashtags = EXCLUDED.preferred_hashtags,
			preferred_sounds = EXCLUDED.preferred_sounds,
			preferred_creators = EXCLUDED.preferred_creators,
			last_calculated_at = EXCLUDED.last_calculated_at,
			updated_at = EXCLUDED.updated_at
	`

	_, err := r.db.ExecContext(ctx, query,
		profile.UserID, profile.TotalWatchTimeMs, profile.TotalVideosWatched, profile.TotalLikes, profile.TotalComments,
		profile.TotalShares, profile.TotalBookmarks, profile.AvgWatchTimeSeconds, profile.AvgSessionDurationMinutes,
		profile.AvgVideosPerSession, profile.LikeRate, profile.CommentRate, profile.ShareRate,
		profile.ContentPreferencesJSON, profile.PreferredHashtagsJSON, profile.PreferredSoundsJSON, profile.PreferredCreatorsJSON,
		profile.LastCalculatedAt, now,
	)
	if err != nil {
		return fmt.Errorf("failed to upsert user profile: %w", err)
	}

	return nil
}

// GetInteractionCounter retrieves a counter value
func (r *StatsRepository) GetInteractionCounter(ctx context.Context, entityType string, entityID uuid.UUID, counterType string) (int64, error) {
	query := `SELECT count FROM interaction_counters WHERE entity_type = $1 AND entity_id = $2 AND counter_type = $3`

	var count int64
	if err := r.db.GetContext(ctx, &count, query, entityType, entityID, counterType); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("failed to get counter: %w", err)
	}

	return count, nil
}

// UpsertInteractionCounter creates or updates a counter
func (r *StatsRepository) UpsertInteractionCounter(ctx context.Context, entityType string, entityID uuid.UUID, counterType string, count int64) error {
	now := time.Now()
	query := `
		INSERT INTO interaction_counters (entity_type, entity_id, counter_type, count, last_synced_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (entity_type, entity_id, counter_type) DO UPDATE SET
			count = EXCLUDED.count,
			last_synced_at = EXCLUDED.last_synced_at
	`

	_, err := r.db.ExecContext(ctx, query, entityType, entityID, counterType, count, now)
	return err
}

// IncrementCounter increments a counter atomically
func (r *StatsRepository) IncrementCounter(ctx context.Context, entityType string, entityID uuid.UUID, counterType string, delta int64) (int64, error) {
	now := time.Now()
	query := `
		INSERT INTO interaction_counters (entity_type, entity_id, counter_type, count, last_synced_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (entity_type, entity_id, counter_type) DO UPDATE SET
			count = interaction_counters.count + $4,
			last_synced_at = $5
		RETURNING count
	`

	var newCount int64
	if err := r.db.GetContext(ctx, &newCount, query, entityType, entityID, counterType, delta, now); err != nil {
		return 0, fmt.Errorf("failed to increment counter: %w", err)
	}

	return newCount, nil
}
