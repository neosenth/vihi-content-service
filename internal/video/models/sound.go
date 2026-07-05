package models

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Sound represents an audio track that can be reused across videos
type Sound struct {
	ID              uuid.UUID  `db:"id"`
	Title           string     `db:"title"`
	Artist          *string    `db:"artist"`
	OriginalVideoID *uuid.UUID `db:"original_video_id"`
	S3Bucket        string     `db:"s3_bucket"`
	S3Key           string     `db:"s3_key"`
	DurationMs      *int32     `db:"duration_ms"`
	UseCount        int64      `db:"use_count"`
	IsOriginal      bool       `db:"is_original"`
	CoverURL        *string    `db:"cover_url"`
	CreatedAt       time.Time  `db:"created_at"`
	UpdatedAt       time.Time  `db:"updated_at"`
}

// GetAudioURL returns the public URL for the audio file
func (s *Sound) GetAudioURL() string {
	return fmt.Sprintf("https://%s.s3.amazonaws.com/%s", s.S3Bucket, s.S3Key)
}

// GetCoverURL returns the cover image URL, or empty string if none
func (s *Sound) GetCoverURL() string {
	if s.CoverURL != nil {
		return *s.CoverURL
	}
	return ""
}

// GetArtistName returns the artist name or "Original Sound" for user-created sounds
func (s *Sound) GetArtistName() string {
	if s.Artist != nil && *s.Artist != "" {
		return *s.Artist
	}
	if s.IsOriginal {
		return "Original Sound"
	}
	return "Unknown Artist"
}

// IsTrending returns true if the sound has high usage
func (s *Sound) IsTrending(threshold int64) bool {
	return s.UseCount >= threshold
}
