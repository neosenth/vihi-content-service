package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/models"
)

// ShareRepository handles share database operations
type ShareRepository struct {
	db *sqlx.DB
}

// NewShareRepository creates a new share repository
func NewShareRepository(db *sqlx.DB) *ShareRepository {
	return &ShareRepository{db: db}
}

// Create inserts a new share record
func (r *ShareRepository) Create(ctx context.Context, share *models.ContentShare) error {
	return r.CreateTx(ctx, r.db, share)
}

func (r *ShareRepository) CreateTx(ctx context.Context, exec dbExecutor, share *models.ContentShare) error {
	if share.ID == uuid.Nil {
		share.ID = uuid.New()
	}
	share.CreatedAt = time.Now()

	query := `
		INSERT INTO content_shares (id, user_id, content_id, platform, recipient_user_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`

	_, err := exec.ExecContext(ctx, query,
		share.ID, share.UserID, share.ContentID, share.Platform, share.RecipientUserID, share.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("failed to create share: %w", err)
	}

	return nil
}

// GetContentShareCount returns the total share count for a video
func (r *ShareRepository) GetContentShareCount(ctx context.Context, contentID uuid.UUID) (int64, error) {
	return r.GetContentShareCountTx(ctx, r.db, contentID)
}

func (r *ShareRepository) GetContentShareCountTx(ctx context.Context, exec dbExecutor, contentID uuid.UUID) (int64, error) {
	query := `SELECT COUNT(*) FROM content_shares WHERE content_id = $1`

	var count int64
	if err := exec.GetContext(ctx, &count, query, contentID); err != nil {
		return 0, fmt.Errorf("failed to get share count: %w", err)
	}

	return count, nil
}

// GetContentShareStats returns share statistics with platform breakdown
func (r *ShareRepository) GetContentShareStats(ctx context.Context, contentID uuid.UUID) (*models.ShareStats, error) {
	// Get total count
	totalQuery := `SELECT COUNT(*) FROM content_shares WHERE content_id = $1`
	var total int64
	if err := r.db.GetContext(ctx, &total, totalQuery, contentID); err != nil {
		return nil, fmt.Errorf("failed to get total share count: %w", err)
	}

	// Get platform breakdown
	breakdownQuery := `
		SELECT platform, COUNT(*) as count 
		FROM content_shares 
		WHERE content_id = $1 
		GROUP BY platform
	`

	type platformCount struct {
		Platform string `db:"platform"`
		Count    int64  `db:"count"`
	}

	var breakdown []platformCount
	if err := r.db.SelectContext(ctx, &breakdown, breakdownQuery, contentID); err != nil {
		return nil, fmt.Errorf("failed to get platform breakdown: %w", err)
	}

	platformMap := make(map[string]int64)
	for _, pc := range breakdown {
		platformMap[pc.Platform] = pc.Count
	}

	return &models.ShareStats{
		TotalShares:       total,
		PlatformBreakdown: platformMap,
	}, nil
}

// GetUserShareHistory returns a user's recent shares
func (r *ShareRepository) GetUserShareHistory(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.ContentShare, error) {
	query := `
		SELECT id, user_id, content_id, platform, recipient_user_id, created_at
		FROM content_shares 
		WHERE user_id = $1 
		ORDER BY created_at DESC 
		LIMIT $2 OFFSET $3
	`

	var shares []*models.ContentShare
	if err := r.db.SelectContext(ctx, &shares, query, userID, limit, offset); err != nil {
		return nil, fmt.Errorf("failed to get user shares: %w", err)
	}

	return shares, nil
}

// GetRecentContentShares returns recent shares for a video
func (r *ShareRepository) GetRecentContentShares(ctx context.Context, contentID uuid.UUID, limit int) ([]*models.ContentShare, error) {
	query := `
		SELECT id, user_id, content_id, platform, recipient_user_id, created_at
		FROM content_shares 
		WHERE content_id = $1 
		ORDER BY created_at DESC 
		LIMIT $2
	`

	var shares []*models.ContentShare
	if err := r.db.SelectContext(ctx, &shares, query, contentID, limit); err != nil {
		return nil, fmt.Errorf("failed to get video shares: %w", err)
	}

	return shares, nil
}
