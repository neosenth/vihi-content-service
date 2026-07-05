package models

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// ContentEngagementStats holds aggregated engagement statistics for a video
type ContentEngagementStats struct {
	ContentID          uuid.UUID `db:"content_id"`
	ViewCount          int64     `db:"view_count"`
	UniqueViewers      int64     `db:"unique_viewers"`
	TotalWatchTimeMs   int64     `db:"total_watch_time_ms"`
	AvgWatchPercentage float32   `db:"avg_watch_percentage"`
	CompletionRate     float32   `db:"completion_rate"`
	ReplayCount        int64     `db:"replay_count"`
	SkipCount          int64     `db:"skip_count"`
	LikeCount          int64     `db:"like_count"`
	CommentCount       int64     `db:"comment_count"`
	ShareCount         int64     `db:"share_count"`
	BookmarkCount      int64     `db:"bookmark_count"`
	EngagementRate     float32   `db:"engagement_rate"`
	LastCalculatedAt   time.Time `db:"last_calculated_at"`
	CreatedAt          time.Time `db:"created_at"`
	UpdatedAt          time.Time `db:"updated_at"`
}

// UserEngagementProfile holds aggregated engagement profile for a user
type UserEngagementProfile struct {
	UserID uuid.UUID `db:"user_id"`

	// Aggregated metrics
	TotalWatchTimeMs   int64 `db:"total_watch_time_ms"`
	TotalVideosWatched int64 `db:"total_videos_watched"`
	TotalLikes         int64 `db:"total_likes"`
	TotalComments      int64 `db:"total_comments"`
	TotalShares        int64 `db:"total_shares"`
	TotalBookmarks     int64 `db:"total_bookmarks"`

	// Computed rates
	AvgWatchTimeSeconds       float32 `db:"avg_watch_time_seconds"`
	AvgSessionDurationMinutes float32 `db:"avg_session_duration_minutes"`
	AvgVideosPerSession       int32   `db:"avg_videos_per_session"`
	LikeRate                  float32 `db:"like_rate"`
	CommentRate               float32 `db:"comment_rate"`
	ShareRate                 float32 `db:"share_rate"`

	// Preferences (stored as JSON)
	ContentPreferencesJSON JSONArray `db:"content_preferences"`
	PreferredHashtagsJSON  JSONArray `db:"preferred_hashtags"`
	PreferredSoundsJSON    JSONArray `db:"preferred_sounds"`
	PreferredCreatorsJSON  JSONArray `db:"preferred_creators"`

	// Parsed preferences
	ContentPreferences []ContentPreference `db:"-"`
	PreferredHashtags  []string            `db:"-"`
	PreferredSounds    []string            `db:"-"`
	PreferredCreators  []string            `db:"-"`

	LastCalculatedAt time.Time `db:"last_calculated_at"`
	CreatedAt        time.Time `db:"created_at"`
	UpdatedAt        time.Time `db:"updated_at"`
}

// ContentPreference represents a user's affinity for a content category
type ContentPreference struct {
	Category      string  `json:"category"`
	AffinityScore float32 `json:"affinity_score"`
}

// JSONArray is a custom type for JSONB array columns
type JSONArray []interface{}

// Scan implements the sql.Scanner interface
func (j *JSONArray) Scan(value interface{}) error {
	if value == nil {
		*j = make(JSONArray, 0)
		return nil
	}
	bytes, ok := value.([]byte)
	if !ok {
		return nil
	}
	return json.Unmarshal(bytes, j)
}

// InteractionCounter represents a cached counter value
type InteractionCounter struct {
	EntityType   string    `db:"entity_type"`
	EntityID     uuid.UUID `db:"entity_id"`
	CounterType  string    `db:"counter_type"`
	Count        int64     `db:"count"`
	LastSyncedAt time.Time `db:"last_synced_at"`
}

// CounterType represents types of interaction counters
type CounterType string

const (
	CounterTypeLike     CounterType = "like"
	CounterTypeComment  CounterType = "comment"
	CounterTypeShare    CounterType = "share"
	CounterTypeBookmark CounterType = "bookmark"
	CounterTypeView     CounterType = "view"
)

// EntityType for counters
const (
	EntityTypeContent = "video"
	EntityTypeComment = "comment"
)

// ContentInteractionState holds all interaction states for a video
type ContentInteractionState struct {
	IsLiked            bool  `db:"is_liked"`
	IsBookmarked       bool  `db:"is_bookmarked"`
	IsFollowingCreator bool  `db:"-"` // Populated from user service
	HasCommented       bool  `db:"has_commented"`
	LikeCount          int64 `db:"like_count"`
	CommentCount       int64 `db:"comment_count"`
	ShareCount         int64 `db:"share_count"`
	BookmarkCount      int64 `db:"bookmark_count"`
	ViewCount          int64 `db:"view_count"`
}
