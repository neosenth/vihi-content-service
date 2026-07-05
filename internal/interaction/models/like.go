package models

import (
	"time"

	"github.com/google/uuid"
)

// ContentLike represents a user's like on a video
type ContentLike struct {
	ID        uuid.UUID `db:"id"`
	UserID    uuid.UUID `db:"user_id"`
	ContentID uuid.UUID `db:"content_id"`
	CreatedAt time.Time `db:"created_at"`
}

// CommentLike represents a user's like on a comment
type CommentLike struct {
	ID        uuid.UUID `db:"id"`
	UserID    uuid.UUID `db:"user_id"`
	CommentID uuid.UUID `db:"comment_id"`
	CreatedAt time.Time `db:"created_at"`
}

// LikedContent represents a video that a user has liked
type LikedContent struct {
	ContentID uuid.UUID `db:"content_id"`
	LikedAt   time.Time `db:"created_at"`
}
