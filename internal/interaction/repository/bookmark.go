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

// BookmarkRepository handles bookmark database operations
type BookmarkRepository struct {
	db *sqlx.DB
}

// NewBookmarkRepository creates a new bookmark repository
func NewBookmarkRepository(db *sqlx.DB) *BookmarkRepository {
	return &BookmarkRepository{db: db}
}

func (r *BookmarkRepository) IsBookmarkedTx(ctx context.Context, tx *sqlx.Tx, userID, contentID uuid.UUID) (bool, error) {
	if tx == nil {
		return false, fmt.Errorf("transaction is required")
	}
	query := `SELECT EXISTS(SELECT 1 FROM bookmarks WHERE user_id = $1 AND content_id = $2)`
	var exists bool
	if err := tx.GetContext(ctx, &exists, query, userID, contentID); err != nil {
		return false, fmt.Errorf("failed to check bookmark: %w", err)
	}
	return exists, nil
}

// Create inserts a new bookmark
func (r *BookmarkRepository) Create(ctx context.Context, bookmark *models.Bookmark) error {
	return r.CreateTx(ctx, r.db, bookmark)
}

func (r *BookmarkRepository) CreateTx(ctx context.Context, exec dbExecutor, bookmark *models.Bookmark) error {
	if bookmark.ID == uuid.Nil {
		bookmark.ID = uuid.New()
	}
	bookmark.CreatedAt = time.Now()

	query := `
		INSERT INTO bookmarks (id, user_id, content_id, collection_id, created_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (user_id, content_id) DO NOTHING
	`

	_, err := exec.ExecContext(ctx, query,
		bookmark.ID, bookmark.UserID, bookmark.ContentID, bookmark.CollectionID, bookmark.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("failed to create bookmark: %w", err)
	}

	return nil
}

// Delete removes a bookmark
func (r *BookmarkRepository) Delete(ctx context.Context, userID, contentID uuid.UUID) error {
	return r.DeleteTx(ctx, r.db, userID, contentID)
}

func (r *BookmarkRepository) DeleteTx(ctx context.Context, exec dbExecutor, userID, contentID uuid.UUID) error {
	query := `DELETE FROM bookmarks WHERE user_id = $1 AND content_id = $2`
	_, err := exec.ExecContext(ctx, query, userID, contentID)
	return err
}

// GetByUserAndVideo retrieves a bookmark by user and video
func (r *BookmarkRepository) GetByUserAndVideo(ctx context.Context, userID, contentID uuid.UUID) (*models.Bookmark, error) {
	query := `
		SELECT id, user_id, content_id, collection_id, created_at 
		FROM bookmarks 
		WHERE user_id = $1 AND content_id = $2
	`

	var bookmark models.Bookmark
	if err := r.db.GetContext(ctx, &bookmark, query, userID, contentID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get bookmark: %w", err)
	}

	return &bookmark, nil
}

// IsBookmarked checks if a content item is bookmarked by a user.
func (r *BookmarkRepository) IsBookmarked(ctx context.Context, userID, contentID uuid.UUID) (bool, error) {
	query := `SELECT EXISTS(SELECT 1 FROM bookmarks WHERE user_id = $1 AND content_id = $2)`

	var exists bool
	if err := r.db.GetContext(ctx, &exists, query, userID, contentID); err != nil {
		return false, fmt.Errorf("failed to check bookmark: %w", err)
	}

	return exists, nil
}

// GetContentBookmarkCount returns the bookmark count for a video
func (r *BookmarkRepository) GetContentBookmarkCount(ctx context.Context, contentID uuid.UUID) (int64, error) {
	return r.GetContentBookmarkCountTx(ctx, r.db, contentID)
}

func (r *BookmarkRepository) GetContentBookmarkCountTx(ctx context.Context, exec dbExecutor, contentID uuid.UUID) (int64, error) {
	query := `SELECT COUNT(*) FROM bookmarks WHERE content_id = $1`

	var count int64
	if err := exec.GetContext(ctx, &count, query, contentID); err != nil {
		return 0, fmt.Errorf("failed to get bookmark count: %w", err)
	}

	return count, nil
}

// GetUserBookmarks returns bookmarked content items for a user.
func (r *BookmarkRepository) GetUserBookmarks(ctx context.Context, userID uuid.UUID, collectionID *uuid.UUID, limit, offset int) ([]models.BookmarkedContent, int64, error) {
	// Build query based on collection filter
	var countQuery, query string
	var args []interface{}

	if collectionID != nil {
		countQuery = `SELECT COUNT(*) FROM bookmarks WHERE user_id = $1 AND collection_id = $2`
		query = `
			SELECT content_id, collection_id, created_at 
			FROM bookmarks 
			WHERE user_id = $1 AND collection_id = $2
			ORDER BY created_at DESC 
			LIMIT $3 OFFSET $4
		`
		args = []interface{}{userID, *collectionID, limit, offset}
	} else {
		countQuery = `SELECT COUNT(*) FROM bookmarks WHERE user_id = $1`
		query = `
			SELECT content_id, collection_id, created_at 
			FROM bookmarks 
			WHERE user_id = $1
			ORDER BY created_at DESC 
			LIMIT $2 OFFSET $3
		`
		args = []interface{}{userID, limit, offset}
	}

	// Get total count
	var total int64
	countArgs := args[:len(args)-2] // Remove limit and offset for count
	if collectionID != nil {
		countArgs = args[:2]
	} else {
		countArgs = args[:1]
	}
	if err := r.db.GetContext(ctx, &total, countQuery, countArgs...); err != nil {
		return nil, 0, fmt.Errorf("failed to count bookmarks: %w", err)
	}

	// Get bookmarks
	var bookmarks []models.BookmarkedContent
	if err := r.db.SelectContext(ctx, &bookmarks, query, args...); err != nil {
		return nil, 0, fmt.Errorf("failed to get bookmarks: %w", err)
	}

	return bookmarks, total, nil
}

// BatchCheckBookmarks checks if a user has bookmarked multiple content items.
func (r *BookmarkRepository) BatchCheckBookmarks(ctx context.Context, userID uuid.UUID, contentIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	if len(contentIDs) == 0 {
		return make(map[uuid.UUID]bool), nil
	}

	query, args, err := sqlx.In(`
		SELECT content_id FROM bookmarks 
		WHERE user_id = ? AND content_id IN (?)
	`, userID, contentIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to build query: %w", err)
	}

	query = r.db.Rebind(query)

	var bookmarkedIDs []uuid.UUID
	if err := r.db.SelectContext(ctx, &bookmarkedIDs, query, args...); err != nil {
		return nil, fmt.Errorf("failed to batch check bookmarks: %w", err)
	}

	result := make(map[uuid.UUID]bool)
	for _, id := range contentIDs {
		result[id] = false
	}
	for _, id := range bookmarkedIDs {
		result[id] = true
	}

	return result, nil
}

// UpdateCollection moves a bookmark to a different collection
func (r *BookmarkRepository) UpdateCollection(ctx context.Context, userID, contentID uuid.UUID, collectionID *uuid.UUID) error {
	query := `UPDATE bookmarks SET collection_id = $3 WHERE user_id = $1 AND content_id = $2`
	_, err := r.db.ExecContext(ctx, query, userID, contentID, collectionID)
	return err
}
