package models

import (
	"time"

	"github.com/google/uuid"
)

// Bookmark represents a saved/bookmarked content item.
type Bookmark struct {
	ID           uuid.UUID  `db:"id"`
	UserID       uuid.UUID  `db:"user_id"`
	ContentID    uuid.UUID  `db:"content_id"`
	CollectionID *uuid.UUID `db:"collection_id"`
	CreatedAt    time.Time  `db:"created_at"`
}

// BookmarkedContent represents a content item that a user has bookmarked.
type BookmarkedContent struct {
	ContentID    uuid.UUID  `db:"content_id"`
	CollectionID *uuid.UUID `db:"collection_id"`
	BookmarkedAt time.Time  `db:"created_at"`
}

// BookmarkCollection represents a user's collection for organizing bookmarks
type BookmarkCollection struct {
	ID        uuid.UUID `db:"id"`
	UserID    uuid.UUID `db:"user_id"`
	Name      string    `db:"name"`
	Count     int64     `db:"count"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}
