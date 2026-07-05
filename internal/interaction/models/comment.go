package models

import (
	"time"

	"github.com/google/uuid"
)

// Comment represents a comment on a video
type Comment struct {
	ID             uuid.UUID  `db:"id"`
	ContentID      uuid.UUID  `db:"content_id"`
	UserID         uuid.UUID  `db:"user_id"`
	ParentID       *uuid.UUID `db:"parent_id"`
	Content        string     `db:"content"`
	LikeCount      int64      `db:"like_count"`
	ReplyCount     int64      `db:"reply_count"`
	IsPinned       bool       `db:"is_pinned"`
	IsCreatorLiked bool       `db:"is_creator_liked"`
	IsDeleted      bool       `db:"is_deleted"`
	CreatedAt      time.Time  `db:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at"`
	DeletedAt      *time.Time `db:"deleted_at"`

	// Populated at query time
	User    *UserSummary `db:"-"`
	IsLiked bool         `db:"-"`
}

// IsReply returns true if this comment is a reply to another comment
func (c *Comment) IsReply() bool {
	return c.ParentID != nil
}

// CommentSortBy represents comment sorting options
type CommentSortBy string

const (
	CommentSortByNewest  CommentSortBy = "newest"
	CommentSortByOldest  CommentSortBy = "oldest"
	CommentSortByPopular CommentSortBy = "popular"
)

// ValidateCommentSortBy checks if a sort option is valid
func ValidateCommentSortBy(sortBy string) CommentSortBy {
	switch CommentSortBy(sortBy) {
	case CommentSortByNewest, CommentSortByOldest, CommentSortByPopular:
		return CommentSortBy(sortBy)
	default:
		return CommentSortByPopular // Default to popular
	}
}
