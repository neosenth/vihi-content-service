package repository

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"git.xsenth.com/neosenth/vihi-content-service/internal/models"
	"github.com/jmoiron/sqlx"
)

type ContentRepository struct {
	db *sqlx.DB
}

type namedContentExecutor interface {
	GetContext(ctx context.Context, dest any, query string, args ...any) error
}

func NewContentRepository(db *sqlx.DB) *ContentRepository {
	return &ContentRepository{db: db}
}

func (r *ContentRepository) DB() *sqlx.DB {
	return r.db
}

const contentSelectColumns = `
content_id, creator_id, content_type, state, visibility, moderation_state, COALESCE(hero_media_asset_id::text, '') AS hero_media_asset_id,
hls_url, thumbnail_url, body_text, body_locale, ai_analysis_job_id, audio_locale_hint, audio_locale_confidence,
audio_speech_present, audio_is_mixed_language, audio_locale_alternatives,
processing_status, hashtags, mentions, location_lat, location_lng, place_name, place_id,
gig_id, gig_title, currency, estimated_price, accepted_price, gig_status, quote_count, urgency, location_name,
created_at, updated_at, archived_at, tombstoned_at`

func (r *ContentRepository) CreateDraft(ctx context.Context, item *models.Content) (*models.Content, error) {
	query := `
INSERT INTO contents (
  content_id, creator_id, content_type, state, visibility, body_text, body_locale,
  client_request_id,
  ai_analysis_job_id, audio_locale_hint, audio_locale_confidence, audio_speech_present,
  audio_is_mixed_language, audio_locale_alternatives, hashtags, mentions,
  location_lat, location_lng, place_name, place_id, created_at, updated_at
) VALUES (
  :content_id, :creator_id, :content_type, :state, :visibility, :body_text, :body_locale,
  :client_request_id,
  :ai_analysis_job_id, :audio_locale_hint, :audio_locale_confidence, :audio_speech_present,
  :audio_is_mixed_language, :audio_locale_alternatives, :hashtags, :mentions,
  :location_lat, :location_lng, :place_name, :place_id, NOW(), NOW()
)
RETURNING ` + contentSelectColumns
	return queryNamedContent(ctx, r.db, query, item)
}

func (r *ContentRepository) CreateDraftTx(ctx context.Context, tx *sqlx.Tx, item *models.Content) (*models.Content, error) {
	query := `
INSERT INTO contents (
  content_id, creator_id, content_type, state, visibility, body_text, body_locale,
  client_request_id,
  ai_analysis_job_id, audio_locale_hint, audio_locale_confidence, audio_speech_present,
  audio_is_mixed_language, audio_locale_alternatives, hashtags, mentions,
  location_lat, location_lng, place_name, place_id, created_at, updated_at
) VALUES (
  :content_id, :creator_id, :content_type, :state, :visibility, :body_text, :body_locale,
  :client_request_id,
  :ai_analysis_job_id, :audio_locale_hint, :audio_locale_confidence, :audio_speech_present,
  :audio_is_mixed_language, :audio_locale_alternatives, :hashtags, :mentions,
  :location_lat, :location_lng, :place_name, :place_id, NOW(), NOW()
)
RETURNING ` + contentSelectColumns
	return queryNamedContent(ctx, tx, query, item)
}

func (r *ContentRepository) GetByIDTx(ctx context.Context, tx *sqlx.Tx, contentID string) (*models.Content, error) {
	var item models.Content
	if err := tx.GetContext(ctx, &item, fmt.Sprintf(`SELECT %s FROM contents WHERE content_id = $1`, contentSelectColumns), contentID); err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *ContentRepository) GetByID(ctx context.Context, contentID string) (*models.Content, error) {
	var item models.Content
	if err := r.db.GetContext(ctx, &item, fmt.Sprintf(`SELECT %s FROM contents WHERE content_id = $1`, contentSelectColumns), contentID); err != nil {
		return nil, err
	}
	return &item, nil
}

// GetDraftByClientRequestID returns the content previously created by this
// creator under the given idempotency key, or sql.ErrNoRows if none exists.
func (r *ContentRepository) GetDraftByClientRequestID(ctx context.Context, creatorID, clientRequestID string) (*models.Content, error) {
	var item models.Content
	query := fmt.Sprintf(`SELECT %s FROM contents WHERE creator_id = $1 AND client_request_id = $2 LIMIT 1`, contentSelectColumns)
	if err := r.db.GetContext(ctx, &item, query, creatorID, clientRequestID); err != nil {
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

func (r *ContentRepository) ListByCreator(ctx context.Context, creatorID, requestingUserID, contentType string, limit, offset int) ([]*models.Content, int64, error) {
	where := []string{"creator_id = $1"}
	args := []any{creatorID}
	isOwnerView := strings.TrimSpace(requestingUserID) != "" && strings.TrimSpace(requestingUserID) == strings.TrimSpace(creatorID)
	if isOwnerView {
		where = append(where, "state IN ('live', 'draft')")
	} else {
		where = append(where, "state = 'live'", "visibility = 'public'")
	}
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

func (r *ContentRepository) ListForReview(ctx context.Context, creatorID, searchQuery, contentType, moderationState string, limit, offset int) ([]*models.Content, int64, error) {
	where := make([]string, 0, 4)
	args := make([]any, 0, 6)
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if strings.TrimSpace(creatorID) != "" {
		where = append(where, "creator_id = "+addArg(strings.TrimSpace(creatorID)))
	}
	if strings.TrimSpace(searchQuery) != "" {
		p := addArg("%" + strings.TrimSpace(searchQuery) + "%")
		where = append(where, "(content_id ILIKE "+p+" OR creator_id ILIKE "+p+" OR body_text ILIKE "+p+")")
	}
	if strings.TrimSpace(contentType) != "" {
		where = append(where, "content_type = "+addArg(strings.TrimSpace(contentType)))
	}
	if strings.TrimSpace(moderationState) != "" {
		where = append(where, "moderation_state = "+addArg(strings.TrimSpace(moderationState)))
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}
	var total int64
	if err := r.db.GetContext(ctx, &total, "SELECT COUNT(*) FROM contents"+whereSQL, args...); err != nil {
		return nil, 0, err
	}
	limitParam := addArg(limit)
	offsetParam := addArg(offset)
	query := fmt.Sprintf(`SELECT %s FROM contents%s ORDER BY updated_at DESC LIMIT %s OFFSET %s`,
		contentSelectColumns, whereSQL, limitParam, offsetParam)
	items := []*models.Content{}
	if err := r.db.SelectContext(ctx, &items, query, args...); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *ContentRepository) SetModerationState(ctx context.Context, contentID, moderationState, actorID, reasonCode, reason string) (*models.Content, error) {
	query := fmt.Sprintf(`
UPDATE contents
SET
  moderation_state = $2,
  moderation_reason_code = NULLIF($4, ''),
  moderation_reason = NULLIF($5, ''),
  moderated_by = NULLIF($3, '')::uuid,
  moderated_at = NOW(),
  visibility = CASE
    WHEN $2 IN ('hidden', 'policy_tombstoned') THEN 'hidden'
    WHEN $2 = 'restored' THEN 'public'
    ELSE visibility
  END,
  state = CASE
    WHEN $2 = 'policy_tombstoned' THEN 'tombstoned'
    WHEN $2 = 'restored' AND state = 'tombstoned' THEN 'live'
    ELSE state
  END,
  tombstoned_at = CASE
    WHEN $2 = 'policy_tombstoned' THEN NOW()
    WHEN $2 = 'restored' THEN NULL
    ELSE tombstoned_at
  END,
  updated_at = NOW()
WHERE content_id = $1
RETURNING %s`, contentSelectColumns)
	var out models.Content
	if err := r.db.GetContext(ctx, &out, query, contentID, moderationState, actorID, reasonCode, reason); err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *ContentRepository) CountCreatedSince(ctx context.Context, since time.Time) (int64, error) {
	var count int64
	if err := r.db.GetContext(ctx, &count, `SELECT COUNT(*) FROM contents WHERE created_at >= $1`, since); err != nil {
		return 0, err
	}
	return count, nil
}

func (r *ContentRepository) UpsertHeroMedia(ctx context.Context, item *models.Content) (*models.Content, error) {
	query := `
UPDATE contents
SET
  hero_media_asset_id = :hero_media_asset_id,
  hls_url = :hls_url,
  thumbnail_url = :thumbnail_url,
  processing_status = :processing_status,
  updated_at = NOW()
WHERE content_id = :content_id AND creator_id = :creator_id
RETURNING ` + contentSelectColumns
	return queryNamedContent(ctx, r.db, query, item)
}

func (r *ContentRepository) UpsertHeroMediaTx(ctx context.Context, tx *sqlx.Tx, item *models.Content) (*models.Content, error) {
	query := `
UPDATE contents
SET
  hero_media_asset_id = :hero_media_asset_id,
  hls_url = :hls_url,
  thumbnail_url = :thumbnail_url,
  processing_status = :processing_status,
  updated_at = NOW()
WHERE content_id = :content_id AND creator_id = :creator_id
RETURNING ` + contentSelectColumns
	return queryNamedContent(ctx, tx, query, item)
}

func (r *ContentRepository) UpdateContent(ctx context.Context, item *models.Content, clearLocation bool) (*models.Content, error) {
	query := `
UPDATE contents
SET
  visibility = COALESCE(:visibility, visibility),
  body_text = :body_text,
  body_locale = COALESCE(NULLIF(:body_locale, ''), body_locale),
  ai_analysis_job_id = COALESCE(NULLIF(:ai_analysis_job_id, ''), ai_analysis_job_id),
  audio_locale_hint = COALESCE(NULLIF(:audio_locale_hint, ''), audio_locale_hint),
  audio_locale_confidence = CASE
    WHEN :audio_locale_confidence > 0 THEN :audio_locale_confidence
    ELSE audio_locale_confidence
  END,
  audio_speech_present = CASE
    WHEN :update_audio_speech_present THEN :audio_speech_present
    ELSE audio_speech_present
  END,
  audio_is_mixed_language = CASE
    WHEN :update_audio_is_mixed_language THEN :audio_is_mixed_language
    ELSE audio_is_mixed_language
  END,
  audio_locale_alternatives = CASE
    WHEN :update_audio_locale_alternatives THEN :audio_locale_alternatives
    ELSE audio_locale_alternatives
  END,
  hashtags = :hashtags,
  mentions = :mentions,
  location_lat = CASE
    WHEN :clear_location THEN NULL
    ELSE CAST(:location_lat AS double precision)
  END,
  location_lng = CASE
    WHEN :clear_location THEN NULL
    ELSE CAST(:location_lng AS double precision)
  END,
  place_name = CASE WHEN :clear_location THEN NULL ELSE :place_name END,
  place_id = CASE WHEN :clear_location THEN NULL ELSE :place_id END,
  updated_at = NOW()
WHERE content_id = :content_id AND creator_id = :creator_id AND state IN ('draft', 'live')
RETURNING ` + contentSelectColumns
	args := map[string]any{
		"content_id":                       item.ContentID,
		"creator_id":                       item.CreatorID,
		"visibility":                       nullableStringValue(item.Visibility),
		"body_text":                        item.BodyText,
		"body_locale":                      item.BodyLocale,
		"ai_analysis_job_id":               item.AIAnalysisJobID,
		"audio_locale_hint":                item.AudioLocaleHint,
		"audio_locale_confidence":          item.AudioLocaleConfidence,
		"audio_speech_present":             item.AudioSpeechPresent,
		"audio_is_mixed_language":          item.AudioIsMixedLanguage,
		"audio_locale_alternatives":        item.AudioLocaleAlternatives,
		"update_audio_speech_present":      item.AudioSpeechPresentSet,
		"update_audio_is_mixed_language":   item.AudioIsMixedLanguageSet,
		"update_audio_locale_alternatives": item.AudioLocaleAlternativesSet,
		"hashtags":                         item.Hashtags,
		"mentions":                         item.Mentions,
		"location_lat":                     item.LocationLat,
		"location_lng":                     item.LocationLng,
		"place_name":                       item.PlaceName,
		"place_id":                         item.PlaceID,
		"clear_location":                   clearLocation,
	}
	return queryNamedContent(ctx, r.db, query, args)
}

func (r *ContentRepository) UpdateContentTx(ctx context.Context, tx *sqlx.Tx, item *models.Content, clearLocation bool) (*models.Content, error) {
	query := `
UPDATE contents
SET
  visibility = COALESCE(:visibility, visibility),
  body_text = :body_text,
  body_locale = COALESCE(NULLIF(:body_locale, ''), body_locale),
  ai_analysis_job_id = COALESCE(NULLIF(:ai_analysis_job_id, ''), ai_analysis_job_id),
  audio_locale_hint = COALESCE(NULLIF(:audio_locale_hint, ''), audio_locale_hint),
  audio_locale_confidence = CASE
    WHEN :audio_locale_confidence > 0 THEN :audio_locale_confidence
    ELSE audio_locale_confidence
  END,
  audio_speech_present = CASE
    WHEN :update_audio_speech_present THEN :audio_speech_present
    ELSE audio_speech_present
  END,
  audio_is_mixed_language = CASE
    WHEN :update_audio_is_mixed_language THEN :audio_is_mixed_language
    ELSE audio_is_mixed_language
  END,
  audio_locale_alternatives = CASE
    WHEN :update_audio_locale_alternatives THEN :audio_locale_alternatives
    ELSE audio_locale_alternatives
  END,
  hashtags = :hashtags,
  mentions = :mentions,
  location_lat = CASE
    WHEN :clear_location THEN NULL
    ELSE CAST(:location_lat AS double precision)
  END,
  location_lng = CASE
    WHEN :clear_location THEN NULL
    ELSE CAST(:location_lng AS double precision)
  END,
  place_name = CASE WHEN :clear_location THEN NULL ELSE :place_name END,
  place_id = CASE WHEN :clear_location THEN NULL ELSE :place_id END,
  updated_at = NOW()
WHERE content_id = :content_id AND creator_id = :creator_id AND state IN ('draft', 'live')
RETURNING ` + contentSelectColumns
	args := map[string]any{
		"content_id":                       item.ContentID,
		"creator_id":                       item.CreatorID,
		"visibility":                       nullableStringValue(item.Visibility),
		"body_text":                        item.BodyText,
		"body_locale":                      item.BodyLocale,
		"ai_analysis_job_id":               item.AIAnalysisJobID,
		"audio_locale_hint":                item.AudioLocaleHint,
		"audio_locale_confidence":          item.AudioLocaleConfidence,
		"audio_speech_present":             item.AudioSpeechPresent,
		"audio_is_mixed_language":          item.AudioIsMixedLanguage,
		"audio_locale_alternatives":        item.AudioLocaleAlternatives,
		"update_audio_speech_present":      item.AudioSpeechPresentSet,
		"update_audio_is_mixed_language":   item.AudioIsMixedLanguageSet,
		"update_audio_locale_alternatives": item.AudioLocaleAlternativesSet,
		"hashtags":                         item.Hashtags,
		"mentions":                         item.Mentions,
		"location_lat":                     item.LocationLat,
		"location_lng":                     item.LocationLng,
		"place_name":                       item.PlaceName,
		"place_id":                         item.PlaceID,
		"clear_location":                   clearLocation,
	}
	return queryNamedContent(ctx, tx, query, args)
}

func (r *ContentRepository) Publish(ctx context.Context, contentID, creatorID string) (*models.Content, error) {
	var out models.Content
	if err := r.db.GetContext(ctx, &out, fmt.Sprintf(`
UPDATE contents
SET
  state = CASE WHEN state = 'draft' THEN 'live' ELSE state END,
  updated_at = CASE WHEN state = 'draft' THEN NOW() ELSE updated_at END
WHERE content_id = $1 AND creator_id = $2 AND state IN ('draft', 'live')
RETURNING %s`, contentSelectColumns), contentID, creatorID); err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *ContentRepository) PublishTx(ctx context.Context, tx *sqlx.Tx, contentID, creatorID string) (*models.Content, error) {
	var out models.Content
	if err := tx.GetContext(ctx, &out, fmt.Sprintf(`
UPDATE contents
SET
  state = CASE WHEN state = 'draft' THEN 'live' ELSE state END,
  updated_at = CASE WHEN state = 'draft' THEN NOW() ELSE updated_at END
WHERE content_id = $1 AND creator_id = $2 AND state IN ('draft', 'live')
RETURNING %s`, contentSelectColumns), contentID, creatorID); err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *ContentRepository) AttachGigExtension(ctx context.Context, item *models.Content) (*models.Content, error) {
	query := `
UPDATE contents
SET
  content_type = :content_type,
  gig_id = :gig_id,
  gig_title = :gig_title,
  currency = :currency,
  estimated_price = :estimated_price,
  accepted_price = :accepted_price,
  gig_status = :gig_status,
  quote_count = :quote_count,
  urgency = :urgency,
  location_name = :location_name,
  updated_at = NOW()
WHERE content_id = :content_id
RETURNING ` + contentSelectColumns
	return queryNamedContent(ctx, r.db, query, item)
}

func (r *ContentRepository) AttachGigExtensionTx(ctx context.Context, tx *sqlx.Tx, item *models.Content) (*models.Content, error) {
	query := `
UPDATE contents
SET
  content_type = :content_type,
  gig_id = :gig_id,
  gig_title = :gig_title,
  currency = :currency,
  estimated_price = :estimated_price,
  accepted_price = :accepted_price,
  gig_status = :gig_status,
  quote_count = :quote_count,
  urgency = :urgency,
  location_name = :location_name,
  updated_at = NOW()
WHERE content_id = :content_id
RETURNING ` + contentSelectColumns
	return queryNamedContent(ctx, tx, query, item)
}

func (r *ContentRepository) SearchPublic(ctx context.Context, query string, limit, offset int) ([]*models.Content, int64, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []*models.Content{}, 0, nil
	}

	// $1 = prefix tsquery built from the user terms (e.g. "plumb:*" / "plumbing:* & job:*")
	// so a partial word matches "plumbing" — the old websearch_to_tsquery('simple', q)
	// only matched the exact lexeme, so "plumb" returned nothing.
	// $2 = the raw query, used by a pg_trgm fuzzy fallback (body_text/gig_title % q) so
	// near-misses like "plummbing" still surface. Both are OR'd; lexical ranks first.
	prefixTS := buildPrefixTSQuery(query)
	if prefixTS == "" && len([]rune(query)) < 3 {
		// Nothing indexable (e.g. punctuation only) and too short for the fuzzy path.
		return []*models.Content{}, 0, nil
	}

	const matchClause = `state = 'live' AND visibility = 'public' AND (
    ($1 <> '' AND search_document @@ to_tsquery('simple', $1))
    OR (char_length($2) >= 3 AND (body_text % $2 OR gig_title % $2))
)`

	var total int64
	if err := r.db.GetContext(ctx, &total,
		`SELECT COUNT(*) FROM contents WHERE `+matchClause, prefixTS, query); err != nil {
		return nil, 0, err
	}

	items := []*models.Content{}
	searchSQL := fmt.Sprintf(`
SELECT %s FROM contents
WHERE %s
ORDER BY
  ts_rank(search_document, to_tsquery('simple', $1)) DESC,
  GREATEST(similarity(body_text, $2), similarity(COALESCE(gig_title, ''), $2)) DESC,
  updated_at DESC
LIMIT $3 OFFSET $4`, contentSelectColumns, matchClause)
	if err := r.db.SelectContext(ctx, &items, searchSQL, prefixTS, query, limit, offset); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// buildPrefixTSQuery turns a free-text query into a 'simple'-config prefix tsquery
// string: each term is stripped to letters/digits, lowercased, suffixed with ":*"
// (prefix match), and AND-joined — e.g. "Plumbing job!" -> "plumbing:* & job:*".
// Returns "" when no usable term remains (caller falls back to the fuzzy path).
func buildPrefixTSQuery(query string) string {
	fields := strings.Fields(strings.ToLower(query))
	terms := make([]string, 0, len(fields))
	for _, field := range fields {
		var b strings.Builder
		for _, r := range field {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				b.WriteRune(r)
			}
		}
		if term := b.String(); term != "" {
			terms = append(terms, term+":*")
		}
	}
	return strings.Join(terms, " & ")
}

func (r *ContentRepository) ListByHashtag(ctx context.Context, hashtag string, limit, offset int) ([]*models.Content, int64, error) {
	hashtag = strings.TrimSpace(strings.TrimPrefix(hashtag, "#"))
	if hashtag == "" {
		return []*models.Content{}, 0, nil
	}
	hashtag = strings.ToLower(hashtag)
	where := "state = 'live' AND visibility = 'public' AND EXISTS (SELECT 1 FROM unnest(hashtags) tag WHERE lower(tag) = $1)"
	var total int64
	if err := r.db.GetContext(ctx, &total, `SELECT COUNT(*) FROM contents WHERE `+where, hashtag); err != nil {
		return nil, 0, err
	}
	items := []*models.Content{}
	listSQL := fmt.Sprintf(`
SELECT %s FROM contents
WHERE %s
ORDER BY updated_at DESC
LIMIT $2 OFFSET $3`, contentSelectColumns, where)
	if err := r.db.SelectContext(ctx, &items, listSQL, hashtag, limit, offset); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *ContentRepository) ListByLocation(ctx context.Context, lat, lng, radiusKm float64, limit, offset int) ([]*models.Content, int64, error) {
	if radiusKm <= 0 {
		return []*models.Content{}, 0, nil
	}
	where := `
state = 'live'
AND visibility = 'public'
AND location_lat IS NOT NULL
AND location_lng IS NOT NULL
AND (
  6371 * acos(
    least(1, greatest(-1,
      cos(radians($1)) * cos(radians(location_lat)) * cos(radians(location_lng) - radians($2)) +
      sin(radians($1)) * sin(radians(location_lat))
    ))
  )
) <= $3`
	var total int64
	if err := r.db.GetContext(ctx, &total, `SELECT COUNT(*) FROM contents WHERE `+where, lat, lng, radiusKm); err != nil {
		return nil, 0, err
	}
	items := []*models.Content{}
	listSQL := fmt.Sprintf(`
SELECT %s FROM contents
WHERE %s
ORDER BY updated_at DESC
LIMIT $4 OFFSET $5`, contentSelectColumns, where)
	if err := r.db.SelectContext(ctx, &items, listSQL, lat, lng, radiusKm, limit, offset); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *ContentRepository) SearchHashtags(ctx context.Context, query string, limit int) ([]*models.HashtagCount, int64, error) {
	query = strings.TrimSpace(strings.TrimPrefix(query, "#"))
	if query == "" {
		return []*models.HashtagCount{}, 0, nil
	}
	if limit <= 0 {
		limit = 20
	}

	const countSQL = `
SELECT COUNT(DISTINCT lower(tag))
FROM contents c,
LATERAL unnest(c.hashtags) AS tag
WHERE c.state = 'live'
  AND c.visibility = 'public'
  AND lower(tag) LIKE lower($1) || '%'`

	var total int64
	if err := r.db.GetContext(ctx, &total, countSQL, query); err != nil {
		return nil, 0, err
	}

	items := []*models.HashtagCount{}
	searchSQL := `
SELECT lower(tag) AS name, COUNT(*) AS use_count
FROM contents c,
LATERAL unnest(c.hashtags) AS tag
WHERE c.state = 'live'
  AND c.visibility = 'public'
  AND lower(tag) LIKE lower($1) || '%'
GROUP BY lower(tag)
ORDER BY use_count DESC, name ASC
LIMIT $2`
	if err := r.db.SelectContext(ctx, &items, searchSQL, query, limit); err != nil {
		return nil, 0, err
	}
	return items, total, nil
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

func (r *ContentRepository) ArchiveTx(ctx context.Context, tx *sqlx.Tx, contentID string) (*models.Content, error) {
	var out models.Content
	if err := tx.GetContext(ctx, &out, fmt.Sprintf(`
UPDATE contents
SET state = 'archived', archived_at = NOW(), tombstoned_at = NULL, updated_at = NOW()
WHERE content_id = $1
RETURNING %s`, contentSelectColumns), contentID); err != nil {
		return nil, err
	}
	return &out, nil
}

func queryNamedContent(ctx context.Context, exec namedContentExecutor, query string, arg any) (*models.Content, error) {
	escapedQuery := escapePostgresCasts(query)
	bound, args, err := sqlx.BindNamed(sqlx.DOLLAR, escapedQuery, arg)
	if err != nil {
		return nil, err
	}
	bound = restorePostgresCasts(bound)
	if hasUnboundNamedParams(bound) {
		return nil, fmt.Errorf("named parameter binding incomplete")
	}
	var out models.Content
	if err := exec.GetContext(ctx, &out, bound, args...); err != nil {
		return nil, err
	}
	return &out, nil
}

const postgresCastSentinel = "__POSTGRES_CAST__"

func escapePostgresCasts(query string) string {
	return strings.ReplaceAll(query, "::", postgresCastSentinel)
}

func restorePostgresCasts(query string) string {
	return strings.ReplaceAll(query, postgresCastSentinel, "::")
}

func hasUnboundNamedParams(query string) bool {
	inSingleQuote := false
	inDoubleQuote := false
	inLineComment := false
	inBlockComment := false
	for i := 0; i < len(query); i++ {
		if inLineComment {
			if query[i] == '\n' {
				inLineComment = false
			}
			continue
		}
		if inBlockComment {
			if query[i] == '*' && i+1 < len(query) && query[i+1] == '/' {
				inBlockComment = false
				i++
			}
			continue
		}
		if inSingleQuote {
			if query[i] == '\'' {
				if i+1 < len(query) && query[i+1] == '\'' {
					i++
					continue
				}
				inSingleQuote = false
			}
			continue
		}
		if inDoubleQuote {
			if query[i] == '"' {
				if i+1 < len(query) && query[i+1] == '"' {
					i++
					continue
				}
				inDoubleQuote = false
			}
			continue
		}
		if query[i] == '-' && i+1 < len(query) && query[i+1] == '-' {
			inLineComment = true
			i++
			continue
		}
		if query[i] == '/' && i+1 < len(query) && query[i+1] == '*' {
			inBlockComment = true
			i++
			continue
		}
		if query[i] == '\'' {
			inSingleQuote = true
			continue
		}
		if query[i] == '"' {
			inDoubleQuote = true
			continue
		}
		if query[i] != ':' || i+1 >= len(query) {
			continue
		}
		if query[i+1] == ':' {
			i++
			continue
		}
		if isNamedParamChar(query[i+1], true) {
			return true
		}
	}
	return false
}

func isNamedParamChar(ch byte, first bool) bool {
	if ch == '_' {
		return true
	}
	if ch >= 'a' && ch <= 'z' {
		return true
	}
	if ch >= 'A' && ch <= 'Z' {
		return true
	}
	return !first && ch >= '0' && ch <= '9'
}

func nullableStringValue(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return &value
}
