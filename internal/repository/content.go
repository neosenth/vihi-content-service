package repository

import (
	"context"
	"fmt"
	"strings"

	"git.xsenth.com/neosenth/vihi-content-service/internal/models"
	"github.com/jmoiron/sqlx"
)

type ContentRepository struct {
	db *sqlx.DB
}

func NewContentRepository(db *sqlx.DB) *ContentRepository {
	return &ContentRepository{db: db}
}

const contentSelectColumns = `
content_id, creator_id, content_type, state, visibility, hero_media_asset_id,
hls_url, thumbnail_url, caption, processing_status,
job_id, job_title, currency, estimated_price, accepted_price, job_status, bid_count, urgency, location_name,
created_at, updated_at, archived_at, tombstoned_at`

func (r *ContentRepository) GetByID(ctx context.Context, contentID string) (*models.Content, error) {
	var item models.Content
	if err := r.db.GetContext(ctx, &item, fmt.Sprintf(`SELECT %s FROM contents WHERE content_id = $1`, contentSelectColumns), contentID); err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *ContentRepository) BatchGetByIDs(ctx context.Context, contentIDs []string) ([]*models.Content, error) {
	if len(contentIDs) == 0 {
		return nil, nil
	}
	query, args, err := sqlx.In(fmt.Sprintf(`SELECT %s FROM contents WHERE content_id IN (?) ORDER BY updated_at DESC`, contentSelectColumns), contentIDs)
	if err != nil {
		return nil, err
	}
	query = r.db.Rebind(query)
	items := []*models.Content{}
	if err := r.db.SelectContext(ctx, &items, query, args...); err != nil {
		return nil, err
	}
	return items, nil
}

func (r *ContentRepository) BatchGetByHeroMediaAssetIDs(ctx context.Context, mediaAssetIDs []string) ([]*models.Content, error) {
	if len(mediaAssetIDs) == 0 {
		return nil, nil
	}
	query, args, err := sqlx.In(
		fmt.Sprintf(`SELECT %s FROM contents WHERE hero_media_asset_id IN (?) ORDER BY updated_at DESC`, contentSelectColumns),
		mediaAssetIDs,
	)
	if err != nil {
		return nil, err
	}
	query = r.db.Rebind(query)
	items := []*models.Content{}
	if err := r.db.SelectContext(ctx, &items, query, args...); err != nil {
		return nil, err
	}
	return items, nil
}

func (r *ContentRepository) ListByCreator(ctx context.Context, creatorID, contentType string, limit, offset int) ([]*models.Content, int64, error) {
	where := []string{"creator_id = $1", "state = 'live'"}
	args := []any{creatorID}
	if contentType != "" {
		where = append(where, fmt.Sprintf("content_type = $%d", len(args)+1))
		args = append(args, contentType)
	}
	var total int64
	countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM contents WHERE %s`, strings.Join(where, " AND "))
	if err := r.db.GetContext(ctx, &total, countQuery, args...); err != nil {
		return nil, 0, err
	}
	args = append(args, limit, offset)
	query := fmt.Sprintf(`SELECT %s FROM contents WHERE %s ORDER BY updated_at DESC LIMIT $%d OFFSET $%d`,
		contentSelectColumns, strings.Join(where, " AND "), len(args)-1, len(args))
	items := []*models.Content{}
	if err := r.db.SelectContext(ctx, &items, query, args...); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *ContentRepository) UpsertMediaBackedContent(ctx context.Context, item *models.Content) (*models.Content, error) {
	query := `
INSERT INTO contents (
  content_id, creator_id, content_type, state, visibility, hero_media_asset_id,
  hls_url, thumbnail_url, caption, processing_status, created_at, updated_at
) VALUES (
  :content_id, :creator_id, :content_type, :state, :visibility, :hero_media_asset_id,
  :hls_url, :thumbnail_url, :caption, :processing_status, NOW(), NOW()
)
ON CONFLICT (content_id) DO UPDATE SET
  creator_id = EXCLUDED.creator_id,
  content_type = EXCLUDED.content_type,
  state = EXCLUDED.state,
  visibility = EXCLUDED.visibility,
  hero_media_asset_id = EXCLUDED.hero_media_asset_id,
  hls_url = EXCLUDED.hls_url,
  thumbnail_url = EXCLUDED.thumbnail_url,
  caption = EXCLUDED.caption,
  processing_status = EXCLUDED.processing_status,
  archived_at = CASE
    WHEN EXCLUDED.state = 'archived' THEN COALESCE(contents.archived_at, NOW())
    ELSE NULL
  END,
  tombstoned_at = CASE
    WHEN EXCLUDED.state = 'tombstoned' THEN COALESCE(contents.tombstoned_at, NOW())
    ELSE NULL
  END,
  updated_at = NOW()
RETURNING ` + contentSelectColumns
	rows, err := r.db.NamedQueryContext(ctx, query, item)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if rows.Next() {
		var out models.Content
		if err := rows.StructScan(&out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	return nil, fmt.Errorf("upsert media content returned no row")
}

func (r *ContentRepository) AttachJobExtension(ctx context.Context, item *models.Content) (*models.Content, error) {
	query := `
UPDATE contents
SET
  content_type = :content_type,
  state = CASE
    WHEN state IN ('archived', 'tombstoned') THEN state
    ELSE 'live'
  END,
  job_id = :job_id,
  job_title = :job_title,
  currency = :currency,
  estimated_price = :estimated_price,
  accepted_price = :accepted_price,
  job_status = :job_status,
  bid_count = :bid_count,
  urgency = :urgency,
  location_name = :location_name,
  updated_at = NOW()
WHERE content_id = :content_id
RETURNING ` + contentSelectColumns
	rows, err := r.db.NamedQueryContext(ctx, query, item)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if rows.Next() {
		var out models.Content
		if err := rows.StructScan(&out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	return nil, fmt.Errorf("attach job extension returned no row")
}

func (r *ContentRepository) Archive(ctx context.Context, contentID string) (*models.Content, error) {
	var out models.Content
	if err := r.db.GetContext(ctx, &out, fmt.Sprintf(`
UPDATE contents
SET state = 'archived', archived_at = NOW(), tombstoned_at = NULL, updated_at = NOW()
WHERE content_id = $1
RETURNING %s`, contentSelectColumns), contentID); err != nil {
		return nil, err
	}
	return &out, nil
}
