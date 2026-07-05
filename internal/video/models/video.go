package models

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// VideoStatus represents the current state of a video
const (
	VideoStatusPending    = "pending"
	VideoStatusUploading  = "uploading"
	VideoStatusProcessing = "processing"
	VideoStatusReady      = "ready"
	VideoStatusFailed     = "failed"
	VideoStatusDeleted    = "deleted"
)

// Video represents a video in the system
type Video struct {
	ID           uuid.UUID  `db:"id"`
	ContentID    uuid.UUID  `db:"content_id"`
	UserID       uuid.UUID  `db:"user_id"`
	Status       string     `db:"status"`
	DurationMs   *int32     `db:"duration_ms"`
	SoundID      *uuid.UUID `db:"sound_id"`
	SoundStartMs *int32     `db:"sound_start_ms"`

	// Stats (eventually consistent, moved to VideoStats table)
	ViewCount    int64 `db:"view_count"`
	LikeCount    int64 `db:"like_count"`
	CommentCount int64 `db:"comment_count"`
	ShareCount   int64 `db:"share_count"`
	SaveCount    int64 `db:"save_count"`

	// Flexible metadata (JSONB)
	Metadata    JSONB   `db:"metadata"`
	ContentHash *string `db:"content_hash"`

	// Timestamps
	PublishedAt *time.Time `db:"published_at"`
	CreatedAt   time.Time  `db:"created_at"`
	UpdatedAt   time.Time  `db:"updated_at"`
	DeletedAt   *time.Time `db:"deleted_at"` // Soft delete timestamp

	// Joined fields (not stored in videos table)
	Sound   *Sound       `db:"-"`
	Files   []*VideoFile `db:"-"`
	Creator *UserSummary `db:"-"`
}

// IsReady returns true if the video is ready for playback
func (v *Video) IsReady() bool {
	return v.Status == VideoStatusReady
}

// IsDeleted returns true if the video has been soft deleted
func (v *Video) IsDeleted() bool {
	return v.DeletedAt != nil
}

// CanBeEditedBy checks if a user can edit this video
func (v *Video) CanBeEditedBy(userID uuid.UUID) bool {
	return v.UserID == userID
}

// UserSummary contains minimal user info for embedding in videos
type UserSummary struct {
	ID        uuid.UUID
	Username  string
	AvatarURL string
}

// VideoStats represents statistics for a video
type VideoStats struct {
	VideoID      uuid.UUID `db:"video_id"`
	ViewCount    int64     `db:"view_count"`
	LikeCount    int64     `db:"like_count"`
	CommentCount int64     `db:"comment_count"`
	ShareCount   int64     `db:"share_count"`
	SaveCount    int64     `db:"save_count"`
	UpdatedAt    time.Time `db:"updated_at"`
}

// JSONB is a map[string]interface{} representing a JSON object in PostgreSQL
type JSONB map[string]interface{}

// Value implements the driver.Valuer interface
func (j JSONB) Value() (driver.Value, error) {
	return json.Marshal(j)
}

// Scan implements the sql.Scanner interface
func (j *JSONB) Scan(value interface{}) error {
	b, ok := value.([]byte)
	if !ok {
		return errors.New("type assertion to []byte failed")
	}

	return json.Unmarshal(b, &j)
}
