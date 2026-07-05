package repository

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/models"
)

// InteractionFlagsRepository reads/writes user_content_interaction_flags for fast batch state.
type InteractionFlagsRepository struct {
	db *sqlx.DB
}

// NewInteractionFlagsRepository creates a new flags repository.
func NewInteractionFlagsRepository(db *sqlx.DB) *InteractionFlagsRepository {
	return &InteractionFlagsRepository{db: db}
}

// GetBatch returns interaction flags for the given user and video IDs (one query).
// Missing rows mean all false; only rows that exist are returned, so merge with contentIDs to fill false.
func (r *InteractionFlagsRepository) GetBatch(ctx context.Context, userID uuid.UUID, contentIDs []uuid.UUID) (map[uuid.UUID]*models.ContentInteractionState, error) {
	if len(contentIDs) == 0 {
		return make(map[uuid.UUID]*models.ContentInteractionState), nil
	}
	query, args, err := sqlx.In(`
		SELECT user_id, content_id, is_liked, is_bookmarked, is_commented
		FROM user_content_interaction_flags
		WHERE user_id = ? AND content_id IN (?)
	`, userID, contentIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to build flags batch query: %w", err)
	}
	query = r.db.Rebind(query)
	var rows []struct {
		UserID       uuid.UUID `db:"user_id"`
		ContentID    uuid.UUID `db:"content_id"`
		IsLiked      bool      `db:"is_liked"`
		IsBookmarked bool      `db:"is_bookmarked"`
		IsCommented  bool      `db:"is_commented"`
	}
	if err := r.db.SelectContext(ctx, &rows, query, args...); err != nil {
		return nil, fmt.Errorf("failed to get interaction flags: %w", err)
	}
	result := make(map[uuid.UUID]*models.ContentInteractionState)
	for _, vid := range contentIDs {
		result[vid] = &models.ContentInteractionState{}
	}
	for _, row := range rows {
		result[row.ContentID] = &models.ContentInteractionState{
			IsLiked:      row.IsLiked,
			IsBookmarked: row.IsBookmarked,
			HasCommented: row.IsCommented,
		}
	}
	return result, nil
}

// SetLiked upserts is_liked for (user_id, content_id). Preserves is_bookmarked and is_commented on conflict.
func (r *InteractionFlagsRepository) SetLiked(ctx context.Context, userID, contentID uuid.UUID, liked bool) error {
	query := `
		INSERT INTO user_content_interaction_flags (user_id, content_id, is_liked, is_bookmarked, is_commented, updated_at)
		VALUES ($1, $2, $3, FALSE, FALSE, NOW())
		ON CONFLICT (user_id, content_id) DO UPDATE SET is_liked = EXCLUDED.is_liked, updated_at = NOW()
	`
	_, err := r.db.ExecContext(ctx, query, userID, contentID, liked)
	return err
}

// SetBookmarked upserts is_bookmarked for (user_id, content_id). Preserves is_liked and is_commented on conflict.
func (r *InteractionFlagsRepository) SetBookmarked(ctx context.Context, userID, contentID uuid.UUID, bookmarked bool) error {
	query := `
		INSERT INTO user_content_interaction_flags (user_id, content_id, is_liked, is_bookmarked, is_commented, updated_at)
		VALUES ($1, $2, FALSE, $3, FALSE, NOW())
		ON CONFLICT (user_id, content_id) DO UPDATE SET is_bookmarked = EXCLUDED.is_bookmarked, updated_at = NOW()
	`
	_, err := r.db.ExecContext(ctx, query, userID, contentID, bookmarked)
	return err
}

// SetCommented sets is_commented for (user_id, content_id). Preserves is_liked and is_bookmarked on conflict.
func (r *InteractionFlagsRepository) SetCommented(ctx context.Context, userID, contentID uuid.UUID, commented bool) error {
	query := `
		INSERT INTO user_content_interaction_flags (user_id, content_id, is_liked, is_bookmarked, is_commented, updated_at)
		VALUES ($1, $2, FALSE, FALSE, $3, NOW())
		ON CONFLICT (user_id, content_id) DO UPDATE SET is_commented = EXCLUDED.is_commented, updated_at = NOW()
	`
	_, err := r.db.ExecContext(ctx, query, userID, contentID, commented)
	return err
}
