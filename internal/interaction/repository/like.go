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

// LikeRepository handles like database operations
type LikeRepository struct {
	db *sqlx.DB
}

// NewLikeRepository creates a new like repository
func NewLikeRepository(db *sqlx.DB) *LikeRepository {
	return &LikeRepository{db: db}
}

func (r *LikeRepository) IsContentLikedTx(ctx context.Context, tx *sqlx.Tx, userID, contentID uuid.UUID) (bool, error) {
	if tx == nil {
		return false, fmt.Errorf("transaction is required")
	}
	query := `SELECT EXISTS(SELECT 1 FROM content_likes WHERE user_id = $1 AND content_id = $2)`
	var exists bool
	if err := tx.GetContext(ctx, &exists, query, userID, contentID); err != nil {
		return false, fmt.Errorf("failed to check like: %w", err)
	}
	return exists, nil
}

// CreateContentLike creates a new video like
func (r *LikeRepository) CreateContentLike(ctx context.Context, userID, contentID uuid.UUID) (*models.ContentLike, error) {
	return r.CreateContentLikeTx(ctx, r.db, userID, contentID)
}

func (r *LikeRepository) CreateContentLikeTx(ctx context.Context, exec dbExecutor, userID, contentID uuid.UUID) (*models.ContentLike, error) {
	like := &models.ContentLike{
		ID:        uuid.New(),
		UserID:    userID,
		ContentID: contentID,
		CreatedAt: time.Now(),
	}

	query := `
		INSERT INTO content_likes (id, user_id, content_id, created_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, content_id) DO NOTHING
		RETURNING id, created_at
	`

	err := exec.QueryRowContext(ctx, query, like.ID, like.UserID, like.ContentID, like.CreatedAt).
		Scan(&like.ID, &like.CreatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// Already liked - return existing
			if tx, ok := exec.(*sqlx.Tx); ok {
				return r.getContentLikeExec(ctx, tx, userID, contentID)
			}
			return r.GetContentLike(ctx, userID, contentID)
		}
		return nil, fmt.Errorf("failed to create like: %w", err)
	}

	return like, nil
}

// DeleteContentLike removes a video like
func (r *LikeRepository) DeleteContentLike(ctx context.Context, userID, contentID uuid.UUID) error {
	return r.DeleteContentLikeTx(ctx, r.db, userID, contentID)
}

func (r *LikeRepository) DeleteContentLikeTx(ctx context.Context, exec dbExecutor, userID, contentID uuid.UUID) error {
	query := `DELETE FROM content_likes WHERE user_id = $1 AND content_id = $2`
	_, err := exec.ExecContext(ctx, query, userID, contentID)
	return err
}

// GetContentLike retrieves a specific like
func (r *LikeRepository) GetContentLike(ctx context.Context, userID, contentID uuid.UUID) (*models.ContentLike, error) {
	return r.getContentLikeExec(ctx, r.db, userID, contentID)
}

func (r *LikeRepository) getContentLikeExec(ctx context.Context, exec dbExecutor, userID, contentID uuid.UUID) (*models.ContentLike, error) {
	query := `SELECT id, user_id, content_id, created_at FROM content_likes WHERE user_id = $1 AND content_id = $2`

	var like models.ContentLike
	if err := exec.GetContext(ctx, &like, query, userID, contentID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get like: %w", err)
	}

	return &like, nil
}

// IsContentLiked checks if a user has liked a video
func (r *LikeRepository) IsContentLiked(ctx context.Context, userID, contentID uuid.UUID) (bool, error) {
	query := `SELECT EXISTS(SELECT 1 FROM content_likes WHERE user_id = $1 AND content_id = $2)`

	var exists bool
	if err := r.db.GetContext(ctx, &exists, query, userID, contentID); err != nil {
		return false, fmt.Errorf("failed to check like: %w", err)
	}

	return exists, nil
}

// GetContentLikeCount returns the like count for a video
func (r *LikeRepository) GetContentLikeCount(ctx context.Context, contentID uuid.UUID) (int64, error) {
	return r.GetContentLikeCountTx(ctx, r.db, contentID)
}

func (r *LikeRepository) GetContentLikeCountTx(ctx context.Context, exec dbExecutor, contentID uuid.UUID) (int64, error) {
	query := `SELECT COUNT(*) FROM content_likes WHERE content_id = $1`

	var count int64
	if err := exec.GetContext(ctx, &count, query, contentID); err != nil {
		return 0, fmt.Errorf("failed to get like count: %w", err)
	}

	return count, nil
}

// GetContentLikers returns users who liked a video with pagination
func (r *LikeRepository) GetContentLikers(ctx context.Context, contentID uuid.UUID, limit, offset int) ([]uuid.UUID, int64, error) {
	// Get total count
	countQuery := `SELECT COUNT(*) FROM content_likes WHERE content_id = $1`
	var total int64
	if err := r.db.GetContext(ctx, &total, countQuery, contentID); err != nil {
		return nil, 0, fmt.Errorf("failed to count likers: %w", err)
	}

	// Get user IDs
	query := `
		SELECT user_id FROM content_likes 
		WHERE content_id = $1 
		ORDER BY created_at DESC 
		LIMIT $2 OFFSET $3
	`

	var userIDs []uuid.UUID
	if err := r.db.SelectContext(ctx, &userIDs, query, contentID, limit, offset); err != nil {
		return nil, 0, fmt.Errorf("failed to get likers: %w", err)
	}

	return userIDs, total, nil
}

// GetUserLikedContents returns videos liked by a user with pagination
func (r *LikeRepository) GetUserLikedContents(ctx context.Context, userID uuid.UUID, limit, offset int) ([]models.LikedContent, int64, error) {
	// Get total count
	countQuery := `SELECT COUNT(*) FROM content_likes WHERE user_id = $1`
	var total int64
	if err := r.db.GetContext(ctx, &total, countQuery, userID); err != nil {
		return nil, 0, fmt.Errorf("failed to count liked videos: %w", err)
	}

	// Get liked videos
	query := `
		SELECT content_id, created_at FROM content_likes 
		WHERE user_id = $1 
		ORDER BY created_at DESC 
		LIMIT $2 OFFSET $3
	`

	var videos []models.LikedContent
	if err := r.db.SelectContext(ctx, &videos, query, userID, limit, offset); err != nil {
		return nil, 0, fmt.Errorf("failed to get liked videos: %w", err)
	}

	return videos, total, nil
}

// BatchCheckContentLikes checks if a user has liked multiple videos
func (r *LikeRepository) BatchCheckContentLikes(ctx context.Context, userID uuid.UUID, contentIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	if len(contentIDs) == 0 {
		return make(map[uuid.UUID]bool), nil
	}

	query, args, err := sqlx.In(`
		SELECT content_id FROM content_likes 
		WHERE user_id = ? AND content_id IN (?)
	`, userID, contentIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to build query: %w", err)
	}

	query = r.db.Rebind(query)

	var likedContentIDs []uuid.UUID
	if err := r.db.SelectContext(ctx, &likedContentIDs, query, args...); err != nil {
		return nil, fmt.Errorf("failed to batch check likes: %w", err)
	}

	result := make(map[uuid.UUID]bool)
	for _, id := range contentIDs {
		result[id] = false
	}
	for _, id := range likedContentIDs {
		result[id] = true
	}

	return result, nil
}

// CreateCommentLike creates a new comment like
func (r *LikeRepository) CreateCommentLike(ctx context.Context, userID, commentID uuid.UUID) (*models.CommentLike, error) {
	like := &models.CommentLike{
		ID:        uuid.New(),
		UserID:    userID,
		CommentID: commentID,
		CreatedAt: time.Now(),
	}

	query := `
		INSERT INTO comment_likes (id, user_id, comment_id, created_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, comment_id) DO NOTHING
	`

	_, err := r.db.ExecContext(ctx, query, like.ID, like.UserID, like.CommentID, like.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("failed to create comment like: %w", err)
	}

	return like, nil
}

// DeleteCommentLike removes a comment like
func (r *LikeRepository) DeleteCommentLike(ctx context.Context, userID, commentID uuid.UUID) error {
	query := `DELETE FROM comment_likes WHERE user_id = $1 AND comment_id = $2`
	_, err := r.db.ExecContext(ctx, query, userID, commentID)
	return err
}

// IsCommentLiked checks if a user has liked a comment
func (r *LikeRepository) IsCommentLiked(ctx context.Context, userID, commentID uuid.UUID) (bool, error) {
	query := `SELECT EXISTS(SELECT 1 FROM comment_likes WHERE user_id = $1 AND comment_id = $2)`

	var exists bool
	if err := r.db.GetContext(ctx, &exists, query, userID, commentID); err != nil {
		return false, fmt.Errorf("failed to check comment like: %w", err)
	}

	return exists, nil
}

// BatchCheckCommentLikes checks if a user has liked multiple comments
func (r *LikeRepository) BatchCheckCommentLikes(ctx context.Context, userID uuid.UUID, commentIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	if len(commentIDs) == 0 {
		return make(map[uuid.UUID]bool), nil
	}

	query, args, err := sqlx.In(`
		SELECT comment_id FROM comment_likes 
		WHERE user_id = ? AND comment_id IN (?)
	`, userID, commentIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to build query: %w", err)
	}

	query = r.db.Rebind(query)

	var likedCommentIDs []uuid.UUID
	if err := r.db.SelectContext(ctx, &likedCommentIDs, query, args...); err != nil {
		return nil, fmt.Errorf("failed to batch check comment likes: %w", err)
	}

	result := make(map[uuid.UUID]bool)
	for _, id := range commentIDs {
		result[id] = false
	}
	for _, id := range likedCommentIDs {
		result[id] = true
	}

	return result, nil
}
