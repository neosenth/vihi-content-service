package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"git.xsenth.com/neosenth/vihi-content-service/internal/video/models"
)

// SoundRepository handles sound database operations
type SoundRepository struct {
	db *sqlx.DB
}

// NewSoundRepository creates a new sound repository
func NewSoundRepository(db *sqlx.DB) *SoundRepository {
	return &SoundRepository{db: db}
}

const soundSelectColumns = "id, title, artist, original_video_id, s3_bucket, s3_key, duration_ms, use_count, is_original, cover_url, created_at, updated_at"

// Create inserts a new sound into the database
func (r *SoundRepository) Create(ctx context.Context, sound *models.Sound) error {
	query := `
		INSERT INTO sounds (
			id, title, artist, original_video_id, s3_bucket, s3_key,
			duration_ms, use_count, is_original, cover_url, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12
		)
	`

	now := time.Now()
	if sound.ID == uuid.Nil {
		sound.ID = uuid.New()
	}
	sound.CreatedAt = now
	sound.UpdatedAt = now

	_, err := r.db.ExecContext(ctx, query,
		sound.ID, sound.Title, sound.Artist, sound.OriginalVideoID, sound.S3Bucket, sound.S3Key,
		sound.DurationMs, sound.UseCount, sound.IsOriginal, sound.CoverURL, sound.CreatedAt, sound.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("failed to create sound: %w", err)
	}

	return nil
}

// GetByID retrieves a sound by its ID
func (r *SoundRepository) GetByID(ctx context.Context, id uuid.UUID) (*models.Sound, error) {
	query := fmt.Sprintf(`SELECT %s FROM sounds WHERE id = $1`, soundSelectColumns)

	var sound models.Sound
	if err := r.db.GetContext(ctx, &sound, query, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get sound: %w", err)
	}

	return &sound, nil
}

// GetByOriginalVideoID retrieves a sound by its original video ID
func (r *SoundRepository) GetByOriginalVideoID(ctx context.Context, videoID uuid.UUID) (*models.Sound, error) {
	query := fmt.Sprintf(`SELECT %s FROM sounds WHERE original_video_id = $1 LIMIT 1`, soundSelectColumns)

	var sound models.Sound
	if err := r.db.GetContext(ctx, &sound, query, videoID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get sound by video: %w", err)
	}

	return &sound, nil
}

// Update updates a sound in the database
func (r *SoundRepository) Update(ctx context.Context, sound *models.Sound) error {
	query := `
		UPDATE sounds SET
			title = $2,
			artist = $3,
			original_video_id = $4,
			s3_bucket = $5,
			s3_key = $6,
			duration_ms = $7,
			use_count = $8,
			is_original = $9,
			cover_url = $10,
			updated_at = $11
		WHERE id = $1
	`

	sound.UpdatedAt = time.Now()

	_, err := r.db.ExecContext(ctx, query,
		sound.ID, sound.Title, sound.Artist, sound.OriginalVideoID, sound.S3Bucket, sound.S3Key,
		sound.DurationMs, sound.UseCount, sound.IsOriginal, sound.CoverURL, sound.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("failed to update sound: %w", err)
	}

	return nil
}

// Delete deletes a sound from the database
func (r *SoundRepository) Delete(ctx context.Context, id uuid.UUID) error {
	query := `DELETE FROM sounds WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, id)
	return err
}

// GetTrending retrieves the most used sounds
func (r *SoundRepository) GetTrending(ctx context.Context, limit int) ([]*models.Sound, error) {
	if limit <= 0 {
		limit = 20
	}

	query := fmt.Sprintf(`
		SELECT %s FROM sounds 
		WHERE use_count > 0
		ORDER BY use_count DESC
		LIMIT $1
	`, soundSelectColumns)

	var sounds []*models.Sound
	if err := r.db.SelectContext(ctx, &sounds, query, limit); err != nil {
		return nil, fmt.Errorf("failed to get trending sounds: %w", err)
	}

	return sounds, nil
}

// Search performs full-text search on sound titles
func (r *SoundRepository) Search(ctx context.Context, query string, limit, offset int) ([]*models.Sound, int64, error) {
	// Prepare search query
	searchQuery := strings.Join(strings.Fields(query), " & ")

	// Get total count
	countSQL := `
		SELECT COUNT(*) FROM sounds 
		WHERE to_tsvector('english', title) @@ to_tsquery('english', $1)
	`
	var total int64
	if err := r.db.GetContext(ctx, &total, countSQL, searchQuery); err != nil {
		return nil, 0, fmt.Errorf("failed to count search results: %w", err)
	}

	// Get sounds
	sql := fmt.Sprintf(`
		SELECT %s FROM sounds 
		WHERE to_tsvector('english', title) @@ to_tsquery('english', $1)
		ORDER BY use_count DESC
		LIMIT $2 OFFSET $3
	`, soundSelectColumns)

	var sounds []*models.Sound
	if err := r.db.SelectContext(ctx, &sounds, sql, searchQuery, limit, offset); err != nil {
		return nil, 0, fmt.Errorf("failed to search sounds: %w", err)
	}

	return sounds, total, nil
}

// IncrementUseCount increments the use count for a sound
func (r *SoundRepository) IncrementUseCount(ctx context.Context, id uuid.UUID) error {
	query := `UPDATE sounds SET use_count = use_count + 1, updated_at = $2 WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, id, time.Now())
	return err
}

// DecrementUseCount decrements the use count for a sound
func (r *SoundRepository) DecrementUseCount(ctx context.Context, id uuid.UUID) error {
	query := `UPDATE sounds SET use_count = GREATEST(use_count - 1, 0), updated_at = $2 WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, id, time.Now())
	return err
}

// ListByIDs retrieves multiple sounds by their IDs
func (r *SoundRepository) ListByIDs(ctx context.Context, ids []uuid.UUID) ([]*models.Sound, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	query, args, err := sqlx.In(fmt.Sprintf(`SELECT %s FROM sounds WHERE id IN (?)`, soundSelectColumns), ids)
	if err != nil {
		return nil, fmt.Errorf("failed to build query: %w", err)
	}

	query = r.db.Rebind(query)

	var sounds []*models.Sound
	if err := r.db.SelectContext(ctx, &sounds, query, args...); err != nil {
		return nil, fmt.Errorf("failed to get sounds: %w", err)
	}

	return sounds, nil
}
