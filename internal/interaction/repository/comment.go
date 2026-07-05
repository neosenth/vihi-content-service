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

const visibleCommentPredicate = `(c.is_deleted = FALSE OR EXISTS (
		SELECT 1 FROM comments child
		WHERE child.parent_id = c.id AND child.is_deleted = FALSE
	))`

// CommentRepository handles comment database operations
type CommentRepository struct {
	db *sqlx.DB
}

// NewCommentRepository creates a new comment repository
func NewCommentRepository(db *sqlx.DB) *CommentRepository {
	return &CommentRepository{db: db}
}

// Create inserts a new comment
func (r *CommentRepository) Create(ctx context.Context, comment *models.Comment) error {
	return r.CreateTx(ctx, r.db, comment)
}

func (r *CommentRepository) CreateTx(ctx context.Context, exec dbExecutor, comment *models.Comment) error {
	if comment.ID == uuid.Nil {
		comment.ID = uuid.New()
	}
	now := time.Now()
	comment.CreatedAt = now
	comment.UpdatedAt = now

	query := `
		INSERT INTO comments (id, content_id, user_id, parent_id, content, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`

	_, err := exec.ExecContext(ctx, query,
		comment.ID, comment.ContentID, comment.UserID, comment.ParentID,
		comment.Content, comment.CreatedAt, comment.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("failed to create comment: %w", err)
	}

	return nil
}

// GetByID retrieves a comment by ID
func (r *CommentRepository) GetByID(ctx context.Context, id uuid.UUID) (*models.Comment, error) {
	query := `
		SELECT id, content_id, user_id, parent_id, content, like_count, reply_count,
		       is_pinned, is_creator_liked, is_deleted, created_at, updated_at, deleted_at
		FROM comments WHERE id = $1
	`

	var comment models.Comment
	if err := r.db.GetContext(ctx, &comment, query, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get comment: %w", err)
	}

	return &comment, nil
}

// Update updates a comment's content
func (r *CommentRepository) Update(ctx context.Context, id uuid.UUID, content string) error {
	return r.UpdateTx(ctx, r.db, id, content)
}

func (r *CommentRepository) UpdateTx(ctx context.Context, exec dbExecutor, id uuid.UUID, content string) error {
	query := `UPDATE comments SET content = $2, updated_at = $3 WHERE id = $1 AND is_deleted = FALSE`
	_, err := exec.ExecContext(ctx, query, id, content, time.Now())
	return err
}

// Delete soft-deletes a comment
func (r *CommentRepository) Delete(ctx context.Context, id uuid.UUID) error {
	now := time.Now()
	query := `UPDATE comments SET is_deleted = TRUE, deleted_at = $2, updated_at = $2 WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, id, now)
	return err
}

// GetContentComments retrieves top-level comments for a content item.
func (r *CommentRepository) GetContentComments(ctx context.Context, contentID uuid.UUID, sortBy models.CommentSortBy, limit, offset int) ([]*models.Comment, int64, error) {
	// Get total count
	countQuery := fmt.Sprintf(
		`SELECT COUNT(*) FROM comments c WHERE c.content_id = $1 AND c.parent_id IS NULL AND %s`,
		visibleCommentPredicate,
	)
	var total int64
	if err := r.db.GetContext(ctx, &total, countQuery, contentID); err != nil {
		return nil, 0, fmt.Errorf("failed to count comments: %w", err)
	}

	// Determine ORDER BY clause
	var orderBy string
	switch sortBy {
	case models.CommentSortByNewest:
		orderBy = "created_at DESC"
	case models.CommentSortByOldest:
		orderBy = "created_at ASC"
	case models.CommentSortByPopular:
		orderBy = "like_count DESC, created_at DESC"
	default:
		orderBy = "like_count DESC, created_at DESC"
	}

	query := fmt.Sprintf(`
		SELECT c.id, c.content_id, c.user_id, c.parent_id,
		       CASE WHEN c.is_deleted THEN '[deleted]' ELSE c.content END AS content,
		       c.like_count, c.reply_count, c.is_pinned, c.is_creator_liked, c.is_deleted,
		       c.created_at, c.updated_at, c.deleted_at
		FROM comments c
		WHERE c.content_id = $1 AND c.parent_id IS NULL AND %s
		ORDER BY is_pinned DESC, %s
		LIMIT $2 OFFSET $3
	`, visibleCommentPredicate, orderBy)

	var comments []*models.Comment
	if err := r.db.SelectContext(ctx, &comments, query, contentID, limit, offset); err != nil {
		return nil, 0, fmt.Errorf("failed to get comments: %w", err)
	}

	return comments, total, nil
}

// GetCommentReplies retrieves replies to a comment
func (r *CommentRepository) GetCommentReplies(ctx context.Context, commentID uuid.UUID, limit, offset int) ([]*models.Comment, int64, error) {
	// Get total count
	countQuery := fmt.Sprintf(
		`SELECT COUNT(*) FROM comments c WHERE c.parent_id = $1 AND %s`,
		visibleCommentPredicate,
	)
	var total int64
	if err := r.db.GetContext(ctx, &total, countQuery, commentID); err != nil {
		return nil, 0, fmt.Errorf("failed to count replies: %w", err)
	}

	query := fmt.Sprintf(`
		SELECT c.id, c.content_id, c.user_id, c.parent_id,
		       CASE WHEN c.is_deleted THEN '[deleted]' ELSE c.content END AS content,
		       c.like_count, c.reply_count, c.is_pinned, c.is_creator_liked, c.is_deleted,
		       c.created_at, c.updated_at, c.deleted_at
		FROM comments c
		WHERE c.parent_id = $1 AND %s
		ORDER BY created_at ASC
		LIMIT $2 OFFSET $3
	`, visibleCommentPredicate)

	var replies []*models.Comment
	if err := r.db.SelectContext(ctx, &replies, query, commentID, limit, offset); err != nil {
		return nil, 0, fmt.Errorf("failed to get replies: %w", err)
	}

	return replies, total, nil
}

// GetContentCommentCount returns the comment count for a video
func (r *CommentRepository) GetContentCommentCount(ctx context.Context, contentID uuid.UUID) (int64, error) {
	return r.GetContentCommentCountTx(ctx, r.db, contentID)
}

func (r *CommentRepository) GetContentCommentCountTx(ctx context.Context, exec dbExecutor, contentID uuid.UUID) (int64, error) {
	query := fmt.Sprintf(
		`SELECT COUNT(*) FROM comments c WHERE c.content_id = $1 AND %s`,
		visibleCommentPredicate,
	)

	var count int64
	if err := exec.GetContext(ctx, &count, query, contentID); err != nil {
		return 0, fmt.Errorf("failed to get comment count: %w", err)
	}

	return count, nil
}

// HasVisibleReplies returns true when a comment has at least one visible reply.
func (r *CommentRepository) HasVisibleReplies(ctx context.Context, commentID uuid.UUID) (bool, error) {
	query := `
		SELECT EXISTS(
			SELECT 1 FROM comments
			WHERE parent_id = $1 AND is_deleted = FALSE
		)
	`
	var exists bool
	if err := r.db.GetContext(ctx, &exists, query, commentID); err != nil {
		return false, fmt.Errorf("failed to check visible replies: %w", err)
	}
	return exists, nil
}

// Tombstone marks a comment as deleted while preserving it for thread continuity.
func (r *CommentRepository) Tombstone(ctx context.Context, id uuid.UUID) error {
	now := time.Now()
	query := `
		UPDATE comments
		SET content = '[deleted]', is_deleted = TRUE, deleted_at = $2, updated_at = $2
		WHERE id = $1
	`
	_, err := r.db.ExecContext(ctx, query, id, now)
	return err
}

// ListAncestorIDs returns the parent chain for a comment (direct parent first).
func (r *CommentRepository) ListAncestorIDs(ctx context.Context, commentID uuid.UUID) ([]uuid.UUID, error) {
	query := `
		WITH RECURSIVE ancestors AS (
			SELECT parent_id
			FROM comments
			WHERE id = $1
			UNION ALL
			SELECT c.parent_id
			FROM comments c
			JOIN ancestors a ON c.id = a.parent_id
			WHERE a.parent_id IS NOT NULL
		)
		SELECT parent_id
		FROM ancestors
		WHERE parent_id IS NOT NULL
	`
	var ids []uuid.UUID
	if err := r.db.SelectContext(ctx, &ids, query, commentID); err != nil {
		return nil, fmt.Errorf("failed to list ancestors: %w", err)
	}
	return ids, nil
}

// RecomputeReplyCount recalculates visible direct replies for a parent comment.
func (r *CommentRepository) RecomputeReplyCount(ctx context.Context, parentID uuid.UUID) error {
	query := `
		UPDATE comments p
		SET reply_count = (
			SELECT COUNT(*)
			FROM comments child
			WHERE child.parent_id = p.id
			  AND (
			    child.is_deleted = FALSE OR EXISTS (
			      SELECT 1
			      FROM comments grandchild
			      WHERE grandchild.parent_id = child.id
			        AND grandchild.is_deleted = FALSE
			    )
			  )
		),
		updated_at = NOW()
		WHERE p.id = $1
	`
	if _, err := r.db.ExecContext(ctx, query, parentID); err != nil {
		return fmt.Errorf("failed to recompute reply_count: %w", err)
	}
	return nil
}

// DeleteAndReconcileCounts applies delete/tombstone mutation and returns authoritative
// post-delete count + delta using a single repeatable-read transaction.
func (r *CommentRepository) DeleteAndReconcileCounts(ctx context.Context, commentID, contentID uuid.UUID) (int64, int64, error) {
	tx, err := r.db.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return 0, 0, fmt.Errorf("failed to begin delete transaction: %w", err)
	}
	return r.DeleteAndReconcileCountsTx(ctx, tx, commentID, contentID, true)
}

func (r *CommentRepository) DeleteAndReconcileCountsTx(ctx context.Context, tx *sqlx.Tx, commentID, contentID uuid.UUID, commit bool) (int64, int64, error) {
	if tx == nil {
		return 0, 0, fmt.Errorf("transaction is required")
	}
	var err error
	if commit {
		defer func() {
			_ = tx.Rollback()
		}()
	}

	// Serialize per-video comment mutations inside this transaction.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, contentID.String()); err != nil {
		return 0, 0, fmt.Errorf("failed to acquire advisory lock: %w", err)
	}

	beforeCountQuery := fmt.Sprintf(
		`SELECT COUNT(*) FROM comments c WHERE c.content_id = $1 AND %s`,
		visibleCommentPredicate,
	)
	var beforeCount int64
	if err := tx.GetContext(ctx, &beforeCount, beforeCountQuery, contentID); err != nil {
		return 0, 0, fmt.Errorf("failed to get pre-delete count: %w", err)
	}

	var hasVisibleReplies bool
	if err := tx.GetContext(ctx, &hasVisibleReplies, `
		SELECT EXISTS(
			SELECT 1 FROM comments
			WHERE parent_id = $1 AND is_deleted = FALSE
		)
	`, commentID); err != nil {
		return 0, 0, fmt.Errorf("failed to check visible replies: %w", err)
	}

	now := time.Now()
	var result sql.Result
	if hasVisibleReplies {
		result, err = tx.ExecContext(ctx, `
			UPDATE comments
			SET content = '[deleted]', is_deleted = TRUE, deleted_at = $2, updated_at = $2
			WHERE id = $1 AND is_deleted = FALSE
		`, commentID, now)
		if err != nil {
			return 0, 0, fmt.Errorf("failed to tombstone comment: %w", err)
		}
	} else {
		result, err = tx.ExecContext(ctx, `
			UPDATE comments
			SET is_deleted = TRUE, deleted_at = $2, updated_at = $2
			WHERE id = $1 AND is_deleted = FALSE
		`, commentID, now)
		if err != nil {
			return 0, 0, fmt.Errorf("failed to delete comment: %w", err)
		}
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return 0, 0, fmt.Errorf("comment already deleted")
	}

	ancestorQuery := `
		WITH RECURSIVE ancestors AS (
			SELECT parent_id
			FROM comments
			WHERE id = $1
			UNION ALL
			SELECT c.parent_id
			FROM comments c
			JOIN ancestors a ON c.id = a.parent_id
			WHERE a.parent_id IS NOT NULL
		)
		SELECT parent_id
		FROM ancestors
		WHERE parent_id IS NOT NULL
	`
	var ancestorIDs []uuid.UUID
	if err := tx.SelectContext(ctx, &ancestorIDs, ancestorQuery, commentID); err != nil {
		return 0, 0, fmt.Errorf("failed to list ancestors: %w", err)
	}
	for _, ancestorID := range ancestorIDs {
		if _, err := tx.ExecContext(ctx, `
			UPDATE comments p
			SET reply_count = (
				SELECT COUNT(*)
				FROM comments child
				WHERE child.parent_id = p.id
				  AND (
				    child.is_deleted = FALSE OR EXISTS (
				      SELECT 1
				      FROM comments grandchild
				      WHERE grandchild.parent_id = child.id
				        AND grandchild.is_deleted = FALSE
				    )
				  )
			),
			updated_at = NOW()
			WHERE p.id = $1
		`, ancestorID); err != nil {
			return 0, 0, fmt.Errorf("failed to recompute ancestor reply_count: %w", err)
		}
	}

	var afterCount int64
	if err := tx.GetContext(ctx, &afterCount, beforeCountQuery, contentID); err != nil {
		return 0, 0, fmt.Errorf("failed to get post-delete count: %w", err)
	}

	if commit {
		if err := tx.Commit(); err != nil {
			return 0, 0, fmt.Errorf("failed to commit delete transaction: %w", err)
		}
	}

	return afterCount, afterCount - beforeCount, nil
}

// GetCommentLikeCount returns the like count for a comment
func (r *CommentRepository) GetCommentLikeCount(ctx context.Context, commentID uuid.UUID) (int64, error) {
	query := `SELECT like_count FROM comments WHERE id = $1`

	var count int64
	if err := r.db.GetContext(ctx, &count, query, commentID); err != nil {
		return 0, fmt.Errorf("failed to get comment like count: %w", err)
	}

	return count, nil
}

// SetPinned sets the pinned status of a comment
func (r *CommentRepository) SetPinned(ctx context.Context, commentID uuid.UUID, isPinned bool) error {
	query := `UPDATE comments SET is_pinned = $2, updated_at = $3 WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, commentID, isPinned, time.Now())
	return err
}

// SetCreatorLiked sets the creator liked status of a comment
func (r *CommentRepository) SetCreatorLiked(ctx context.Context, commentID uuid.UUID, isLiked bool) error {
	query := `UPDATE comments SET is_creator_liked = $2, updated_at = $3 WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, commentID, isLiked, time.Now())
	return err
}

// HasUserCommented checks if a user has commented on a video
func (r *CommentRepository) HasUserCommented(ctx context.Context, userID, contentID uuid.UUID) (bool, error) {
	query := `SELECT EXISTS(SELECT 1 FROM comments WHERE user_id = $1 AND content_id = $2 AND is_deleted = FALSE)`

	var exists bool
	if err := r.db.GetContext(ctx, &exists, query, userID, contentID); err != nil {
		return false, fmt.Errorf("failed to check user comment: %w", err)
	}

	return exists, nil
}

// BatchHasUserCommented returns which of the given video IDs the user has commented on.
func (r *CommentRepository) BatchHasUserCommented(ctx context.Context, userID uuid.UUID, contentIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	if len(contentIDs) == 0 {
		return nil, nil
	}
	query, args, err := sqlx.In(`
		SELECT DISTINCT content_id FROM comments
		WHERE user_id = ? AND content_id IN (?) AND is_deleted = FALSE
	`, userID, contentIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to build batch comment query: %w", err)
	}
	query = r.db.Rebind(query)
	var ids []uuid.UUID
	if err := r.db.SelectContext(ctx, &ids, query, args...); err != nil {
		return nil, fmt.Errorf("failed to batch check user comments: %w", err)
	}
	out := make(map[uuid.UUID]bool)
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

// GetCommentsByIDs retrieves multiple comments by their IDs
func (r *CommentRepository) GetCommentsByIDs(ctx context.Context, ids []uuid.UUID) ([]*models.Comment, error) {
	if len(ids) == 0 {
		return []*models.Comment{}, nil
	}

	query, args, err := sqlx.In(`
		SELECT id, content_id, user_id, parent_id, content, like_count, reply_count,
		       is_pinned, is_creator_liked, is_deleted, created_at, updated_at, deleted_at
		FROM comments WHERE id IN (?) AND is_deleted = FALSE
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to build query: %w", err)
	}

	query = r.db.Rebind(query)

	var comments []*models.Comment
	if err := r.db.SelectContext(ctx, &comments, query, args...); err != nil {
		return nil, fmt.Errorf("failed to get comments: %w", err)
	}

	return comments, nil
}
