package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"git.xsenth.com/neosenth/vihi-content-service/internal/client"
	"git.xsenth.com/neosenth/vihi-content-service/internal/locale"
	"git.xsenth.com/neosenth/vihi-content-service/internal/models"
	"git.xsenth.com/neosenth/vihi-content-service/internal/repository"
	contentv1 "git.xsenth.com/neosenth/vihi-gen-go/content/v1"
	gigv1 "git.xsenth.com/neosenth/vihi-gen-go/gig/v1"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

const (
	maxContentBodyLength    = 5000
	maxContentHashtagCount  = 20
	maxContentHashtagLength = 50
	maxContentMentionCount  = 20
)

type ContentService struct {
	repo       *repository.ContentRepository
	outboxRepo *repository.ContentOutboxRepository
	gigClient  *client.GigClient
	userClient *client.UserClient
}

type PolicyError struct {
	ReasonCode string
	Message    string
}

func (e *PolicyError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func newPolicyError(reasonCode, message string) error {
	return &PolicyError{
		ReasonCode: reasonCode,
		Message:    message,
	}
}

func NewContentService(repo *repository.ContentRepository, outboxRepo *repository.ContentOutboxRepository, gigClient *client.GigClient, userClient *client.UserClient) *ContentService {
	return &ContentService{repo: repo, outboxRepo: outboxRepo, gigClient: gigClient, userClient: userClient}
}

func (s *ContentService) GetContent(ctx context.Context, contentID string) (*models.Content, error) {
	item, err := s.repo.GetByID(ctx, contentID)
	if err != nil || item == nil {
		return item, err
	}
	return item, nil
}

func (s *ContentService) BatchGetNotificationContentViews(
	ctx context.Context,
	requestingUserID string,
	contentIDs []string,
) ([]*contentv1.NotificationContentView, error) {
	items, err := s.repo.BatchGetByIDs(ctx, contentIDs)
	if err != nil {
		return nil, err
	}
	return notificationContentViewsForRequester(requestingUserID, contentIDs, items), nil
}

func notificationContentViewsForRequester(
	requestingUserID string,
	contentIDs []string,
	items []*models.Content,
) []*contentv1.NotificationContentView {
	requestingUserID = strings.TrimSpace(requestingUserID)
	if len(contentIDs) == 0 || len(items) == 0 {
		return nil
	}

	byID := make(map[string]*models.Content, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		contentID := strings.TrimSpace(item.ContentID)
		if contentID == "" {
			continue
		}
		if _, exists := byID[contentID]; exists {
			continue
		}
		byID[contentID] = item
	}

	views := make([]*contentv1.NotificationContentView, 0, len(items))
	seen := make(map[string]struct{}, len(contentIDs))
	for _, rawID := range contentIDs {
		contentID := strings.TrimSpace(rawID)
		if contentID == "" {
			continue
		}
		if _, ok := seen[contentID]; ok {
			continue
		}
		item := byID[contentID]
		if item == nil {
			continue
		}
		thumbnailURL := strings.TrimSpace(item.ThumbnailURL)
		if thumbnailURL == "" {
			continue
		}
		isOwner := requestingUserID != "" && requestingUserID == strings.TrimSpace(item.CreatorID)
		if !isOwner && (item.State != "live" || item.Visibility != "public") {
			continue
		}
		seen[contentID] = struct{}{}
		views = append(views, &contentv1.NotificationContentView{
			ContentId:    contentID,
			ThumbnailUrl: thumbnailURL,
		})
	}
	return views
}

func (s *ContentService) IsBlocked(ctx context.Context, requesterID, creatorID string) (bool, error) {
	if s.userClient == nil || strings.TrimSpace(requesterID) == "" || strings.TrimSpace(creatorID) == "" || requesterID == creatorID {
		return false, nil
	}
	return s.userClient.GetBlockStatus(ctx, requesterID, creatorID)
}

func (s *ContentService) CreateContentDraft(ctx context.Context, creatorID string, msg *contentv1.CreateContentDraftRequest) (*models.Content, error) {
	hashtags, err := sanitizeHashtags(msg.GetHashtags())
	if err != nil {
		return nil, err
	}
	mentions, err := sanitizeMentions(msg.GetMentions())
	if err != nil {
		return nil, err
	}
	bodyText := strings.TrimSpace(msg.GetBodyText())
	if len(bodyText) > maxContentBodyLength {
		return nil, newPolicyError("invalid_content", "body text is too long")
	}
	clientRequestID := strings.TrimSpace(msg.GetClientRequestId())
	item := &models.Content{
		ContentID:             models.NewContentID(),
		CreatorID:             creatorID,
		ContentType:           contentTypeFromProto(msg.GetContentType()),
		State:                 "draft",
		Visibility:            contentVisibilityFromProto(msg.GetVisibility()),
		BodyText:              bodyText,
		BodyLocale:            normalizeLocale(msg.GetSourceLocale()),
		ClientRequestID:       clientRequestID,
		AIAnalysisJobID:       strings.TrimSpace(msg.GetAiAnalysisJobId()),
		AudioLocaleHint:       normalizeLocale(msg.GetAudioLocaleHint()),
		AudioLocaleConfidence: normalizeConfidence(float64(msg.GetAudioLocaleConfidence())),
		AudioSpeechPresent:    msg.GetAudioSpeechPresent(),
		AudioIsMixedLanguage:  msg.GetAudioIsMixedLanguage(),
		AudioLocaleAlternatives: sanitizeAudioLocaleAlternatives(
			msg.GetAudioLocaleAlternatives(),
		),
		Hashtags: hashtags,
		Mentions: mentions,
	}
	applyLocation(item, msg.GetLocation())

	// Idempotency: a repeated client_request_id (e.g. a retried CreateContentDraft
	// after a dropped response) returns the existing draft instead of creating a
	// duplicate.
	if clientRequestID != "" {
		if existing, err := s.repo.GetDraftByClientRequestID(ctx, creatorID, clientRequestID); err == nil && existing != nil {
			return existing, nil
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("lookup draft by client_request_id: %w", err)
		}
	}

	tx, err := s.repo.DB().BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin create content tx: %w", err)
	}
	defer tx.Rollback()
	created, err := s.repo.CreateDraftTx(ctx, tx, item)
	if err != nil {
		// A concurrent identical request may have won the race; return the winner
		// rather than surfacing the unique-violation.
		if clientRequestID != "" && isUniqueViolation(err) {
			if existing, gerr := s.repo.GetDraftByClientRequestID(ctx, creatorID, clientRequestID); gerr == nil && existing != nil {
				return existing, nil
			}
		}
		return nil, err
	}
	if err := s.enqueueLocalizationUpsertTx(ctx, tx, created); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit create content tx: %w", err)
	}
	return created, nil
}

// isUniqueViolation reports whether err is a Postgres unique-constraint
// violation (SQLSTATE 23505).
func isUniqueViolation(err error) bool {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		return pqErr.Code == "23505"
	}
	return false
}

func (s *ContentService) ListCreatorContent(ctx context.Context, creatorID, requestingUserID, contentType string, page, pageSize int) ([]*models.Content, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if strings.TrimSpace(requestingUserID) != "" && requestingUserID != creatorID && s.userClient != nil {
		blocked, err := s.userClient.GetBlockStatus(ctx, requestingUserID, creatorID)
		if err != nil {
			return nil, 0, err
		}
		if blocked {
			return []*models.Content{}, 0, nil
		}
	}
	offset := (page - 1) * pageSize
	return s.repo.ListByCreator(ctx, creatorID, requestingUserID, contentType, pageSize, offset)
}

func (s *ContentService) UpdateContent(ctx context.Context, creatorID string, msg *contentv1.UpdateContentRequest) (*models.Content, error) {
	existing, err := s.repo.GetByID(ctx, msg.GetContentId())
	if err != nil {
		return nil, err
	}
	if existing.CreatorID != creatorID {
		return nil, newPolicyError("not_owner", "only the creator can update this content")
	}
	if existing.State != "draft" && existing.State != "live" {
		return nil, newPolicyError("content_terminal", "content is not editable in its current state")
	}
	hashtags, err := sanitizeHashtags(msg.GetHashtags())
	if err != nil {
		return nil, err
	}
	mentions, err := sanitizeMentions(msg.GetMentions())
	if err != nil {
		return nil, err
	}
	bodyText := strings.TrimSpace(msg.GetBodyText())
	if len(bodyText) > maxContentBodyLength {
		return nil, newPolicyError("invalid_content", "body text is too long")
	}

	item := &models.Content{
		ContentID:  msg.GetContentId(),
		CreatorID:  creatorID,
		Visibility: visibilityFromOptionalProto(msg.Visibility),
		BodyText:   bodyText,
		BodyLocale: normalizeLocale(msg.GetSourceLocale()),
		Hashtags:   hashtags,
		Mentions:   mentions,
	}
	if msg.AiAnalysisJobId != nil {
		item.AIAnalysisJobID = strings.TrimSpace(msg.GetAiAnalysisJobId())
	}
	if msg.AudioLocaleHint != nil {
		item.AudioLocaleHint = normalizeLocale(msg.GetAudioLocaleHint())
	}
	if msg.AudioLocaleConfidence != nil {
		item.AudioLocaleConfidence = normalizeConfidence(float64(msg.GetAudioLocaleConfidence()))
	}
	if msg.AudioSpeechPresent != nil {
		item.AudioSpeechPresent = msg.GetAudioSpeechPresent()
		item.AudioSpeechPresentSet = true
	}
	if msg.AudioIsMixedLanguage != nil {
		item.AudioIsMixedLanguage = msg.GetAudioIsMixedLanguage()
		item.AudioIsMixedLanguageSet = true
	}
	if len(msg.GetAudioLocaleAlternatives()) > 0 {
		item.AudioLocaleAlternatives = sanitizeAudioLocaleAlternatives(
			msg.GetAudioLocaleAlternatives(),
		)
		item.AudioLocaleAlternativesSet = true
	}
	if !msg.GetClearLocation() {
		applyLocation(item, msg.GetLocation())
	}
	tx, err := s.repo.DB().BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin update content tx: %w", err)
	}
	defer tx.Rollback()
	updated, err := s.repo.UpdateContentTx(ctx, tx, item, msg.GetClearLocation())
	if err != nil {
		return nil, err
	}
	if err := s.enqueueLifecycleTx(ctx, tx, models.ContentEventUpdated, updated); err != nil {
		return nil, err
	}
	if err := s.enqueueLocalizationUpsertTx(ctx, tx, updated); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit update content tx: %w", err)
	}
	return updated, nil
}

func (s *ContentService) PublishContent(
	ctx context.Context,
	contentID, creatorID string,
	passiveRankGeo *models.ContentLifecyclePassiveRankGeoPayload,
) (*models.Content, error) {
	item, err := s.repo.GetByID(ctx, contentID)
	if err != nil {
		return nil, normalizeContentLookupError(err)
	}
	if item.CreatorID != creatorID {
		return nil, newPolicyError("not_owner", "only the creator can publish this content")
	}
	if item.State == "archived" || item.State == "tombstoned" {
		return nil, newPolicyError("content_terminal", "content is not publishable in its current state")
	}
	if err := validatePublishReady(item); err != nil {
		return nil, err
	}
	tx, err := s.repo.DB().BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin publish content tx: %w", err)
	}
	defer tx.Rollback()
	published := item
	if item.State != "live" {
		published, err = s.repo.PublishTx(ctx, tx, contentID, creatorID)
		if err != nil {
			return nil, normalizeContentLookupError(err)
		}
	}
	if err := s.enqueuePublishedLifecycleOnceTx(ctx, tx, published, passiveRankGeo); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit publish content tx: %w", err)
	}
	return published, nil
}

func validatePublishReady(item *models.Content) error {
	if strings.TrimSpace(item.HeroMediaAssetID) == "" {
		return newPolicyError("hero_media_required", "hero media is required before publishing")
	}
	if strings.TrimSpace(item.HLSURL) == "" {
		return newPolicyError("hero_media_not_ready", "hero media playback is not ready yet")
	}
	if !strings.EqualFold(strings.TrimSpace(item.ProcessingStatus), "ready") {
		return newPolicyError("hero_media_processing", "hero media processing is not complete yet")
	}
	return nil
}

func (s *ContentService) UpsertHeroMedia(ctx context.Context, msg *contentv1.UpsertHeroMediaRequest) (*models.Content, error) {
	item := &models.Content{
		ContentID:        msg.GetContentId(),
		CreatorID:        msg.GetCreatorId(),
		HeroMediaAssetID: msg.GetHeroMedia().GetMediaAssetId(),
		HLSURL:           msg.GetHeroMedia().GetHlsUrl(),
		ThumbnailURL:     msg.GetHeroMedia().GetThumbnailUrl(),
		ProcessingStatus: msg.GetHeroMedia().GetProcessingStatus(),
	}
	tx, err := s.repo.DB().BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin upsert hero tx: %w", err)
	}
	defer tx.Rollback()
	updated, err := s.repo.UpsertHeroMediaTx(ctx, tx, item)
	if err != nil {
		return nil, err
	}
	if err := s.enqueueLifecycleTx(ctx, tx, models.ContentEventHeroMediaChanged, updated); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit upsert hero tx: %w", err)
	}
	return updated, nil
}

func (s *ContentService) AttachGigExtension(ctx context.Context, msg *contentv1.AttachGigExtensionRequest) (*models.Content, error) {
	gig := msg.GetGig()
	quoteCount := gig.GetQuoteCount()
	estimatedPrice := gig.GetEstimatedPrice()
	acceptedPrice := gig.GetAcceptedPrice()
	item := &models.Content{
		ContentID:      msg.GetContentId(),
		ContentType:    "gig_post",
		GigID:          stringPtr(gig.GetGigId()),
		GigTitle:       stringPtr(gig.GetTitle().GetSourceText()),
		Currency:       stringPtr(gig.GetCurrency()),
		EstimatedPrice: &estimatedPrice,
		AcceptedPrice:  &acceptedPrice,
		GigStatus:      stringPtr(gig.GetGigStatus()),
		QuoteCount:     &quoteCount,
		Urgency:        stringPtr(gigUrgencyToStorage(gig.GetUrgency())),
		LocationName:   stringPtr(gig.GetLocationName()),
	}
	tx, err := s.repo.DB().BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin attach gig extension tx: %w", err)
	}
	defer tx.Rollback()
	updated, err := s.repo.AttachGigExtensionTx(ctx, tx, item)
	if err != nil {
		return nil, err
	}
	if err := s.enqueueLifecycleTx(ctx, tx, models.ContentEventGigExtensionUpdate, updated); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit attach gig extension tx: %w", err)
	}
	return updated, nil
}

func (s *ContentService) BatchGetContentsByIDs(ctx context.Context, contentIDs []string) ([]*models.Content, error) {
	return s.repo.BatchGetByIDs(ctx, contentIDs)
}

func (s *ContentService) BatchGetContentsByHeroMediaAssetIDs(ctx context.Context, mediaAssetIDs []string) ([]*models.Content, error) {
	return s.repo.BatchGetByHeroMediaAssetIDs(ctx, mediaAssetIDs)
}

func (s *ContentService) SearchContents(ctx context.Context, query string, page, pageSize int) ([]*models.Content, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize
	return s.repo.SearchPublic(ctx, query, pageSize, offset)
}

func (s *ContentService) GetContentsByHashtag(ctx context.Context, hashtag string, page, pageSize int) ([]*models.Content, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize
	return s.repo.ListByHashtag(ctx, hashtag, pageSize, offset)
}

func (s *ContentService) GetContentsByLocation(ctx context.Context, lat, lng, radiusKm float64, page, pageSize int) ([]*models.Content, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize
	return s.repo.ListByLocation(ctx, lat, lng, radiusKm, pageSize, offset)
}

func (s *ContentService) SearchHashtags(ctx context.Context, query string, limit int) ([]*models.HashtagCount, int64, error) {
	return s.repo.SearchHashtags(ctx, query, limit)
}

func (s *ContentService) ListContentForReview(ctx context.Context, creatorID, query, contentType, moderationState string, page, pageSize int) ([]*models.Content, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 50
	}
	if pageSize > 100 {
		pageSize = 100
	}
	offset := (page - 1) * pageSize
	return s.repo.ListForReview(ctx, creatorID, query, contentType, moderationState, pageSize, offset)
}

func (s *ContentService) SetContentModerationState(ctx context.Context, contentID, moderationState, actorID, reasonCode, reason string) (*models.Content, error) {
	switch moderationState {
	case "none", "under_review", "hidden", "policy_tombstoned", "restored":
	default:
		return nil, newPolicyError("invalid_moderation_state", "unsupported moderation state")
	}
	return s.repo.SetModerationState(ctx, contentID, moderationState, actorID, reasonCode, reason)
}

func (s *ContentService) ContentStatsForStaff(ctx context.Context) (int64, error) {
	return s.repo.CountCreatedSince(ctx, time.Now().Add(-24*time.Hour))
}

func (s *ContentService) CanArchiveContent(ctx context.Context, contentID, actorID string) (bool, string, string, error) {
	item, err := s.repo.GetByID(ctx, contentID)
	if err != nil {
		return false, "", "", err
	}
	if item.CreatorID != actorID {
		return false, "not_owner", "only the creator can archive this content", nil
	}
	if item.State == "tombstoned" {
		return false, "content_terminal", "content is already tombstoned", nil
	}
	if s.gigClient != nil && actorID != "" {
		resp, err := s.gigClient.CanArchiveContent(ctx, contentID, actorID)
		if err != nil {
			return false, "", "", err
		}
		return resp.GetAllowed(), resp.GetReasonCode(), resp.GetMessage(), nil
	}
	return true, "ok", "content can be archived", nil
}

func (s *ContentService) ArchiveContent(ctx context.Context, contentID, actorID string) (*models.Content, error) {
	allowed, reasonCode, message, err := s.CanArchiveContent(ctx, contentID, actorID)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, newPolicyError(reasonCode, message)
	}
	tx, err := s.repo.DB().BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin archive content tx: %w", err)
	}
	defer tx.Rollback()
	archived, err := s.repo.ArchiveTx(ctx, tx, contentID)
	if err != nil {
		return nil, err
	}
	if err := s.enqueueLifecycleTx(ctx, tx, models.ContentEventArchived, archived); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit archive content tx: %w", err)
	}
	return archived, nil
}

func normalizeContentLookupError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return newPolicyError("not_found", "content not found")
	}
	return err
}

func (s *ContentService) enqueueLifecycleTx(ctx context.Context, tx *sqlx.Tx, eventType string, item *models.Content) error {
	if s.outboxRepo == nil || item == nil {
		return nil
	}
	payload := contentLifecyclePayload(eventType, item)
	if _, err := s.outboxRepo.EnqueueTx(ctx, tx, eventType, item.ContentID, payload); err != nil {
		return fmt.Errorf("enqueue content lifecycle event: %w", err)
	}
	return nil
}

func (s *ContentService) enqueuePublishedLifecycleOnceTx(
	ctx context.Context,
	tx *sqlx.Tx,
	item *models.Content,
	passiveRankGeo *models.ContentLifecyclePassiveRankGeoPayload,
) error {
	if s.outboxRepo == nil || item == nil {
		return nil
	}
	payload := publishedContentLifecyclePayload(item, passiveRankGeo)
	if _, _, err := s.outboxRepo.EnqueueContentPublishedOnceTx(ctx, tx, item.ContentID, payload); err != nil {
		return fmt.Errorf("enqueue content.published lifecycle event: %w", err)
	}
	return nil
}

func contentLifecyclePayload(eventType string, item *models.Content) models.ContentLifecyclePayload {
	return models.ContentLifecyclePayload{
		EventType:               eventType,
		ContentID:               item.ContentID,
		CreatorID:               item.CreatorID,
		ContentType:             item.ContentType,
		State:                   item.State,
		Visibility:              item.Visibility,
		HeroMediaAssetID:        item.HeroMediaAssetID,
		HLSURL:                  item.HLSURL,
		ThumbnailURL:            item.ThumbnailURL,
		ProcessingStatus:        item.ProcessingStatus,
		BodyText:                item.BodyText,
		BodyLocale:              item.BodyLocale,
		AIAnalysisJobID:         item.AIAnalysisJobID,
		AudioLocaleHint:         item.AudioLocaleHint,
		AudioLocaleConfidence:   item.AudioLocaleConfidence,
		AudioSpeechPresent:      item.AudioSpeechPresent,
		AudioIsMixedLanguage:    item.AudioIsMixedLanguage,
		AudioLocaleAlternatives: []string(item.AudioLocaleAlternatives),
		GigID:                   item.GigID,
		GigStatus:               item.GigStatus,
		SelectedLocation:        selectedLocationPayload(item),
		UpdatedAtUnixMs:         item.UpdatedAt.UnixMilli(),
	}
}

func publishedContentLifecyclePayload(
	item *models.Content,
	passiveRankGeo *models.ContentLifecyclePassiveRankGeoPayload,
) models.ContentLifecyclePayload {
	payload := contentLifecyclePayload(models.ContentEventPublished, item)
	if payload.SelectedLocation == nil && isNormalPost(item) {
		payload.PassiveRankGeo = sanitizePassiveRankGeo(passiveRankGeo)
	}
	return payload
}

func selectedLocationPayload(item *models.Content) *models.ContentLifecycleSelectedLocationPayload {
	if item == nil || item.LocationLat == nil || item.LocationLng == nil {
		return nil
	}
	return &models.ContentLifecycleSelectedLocationPayload{
		Latitude:  *item.LocationLat,
		Longitude: *item.LocationLng,
		PlaceName: strings.TrimSpace(stringValue(item.PlaceName)),
		PlaceID:   strings.TrimSpace(stringValue(item.PlaceID)),
	}
}

func sanitizePassiveRankGeo(geo *models.ContentLifecyclePassiveRankGeoPayload) *models.ContentLifecyclePassiveRankGeoPayload {
	if geo == nil || !isValidLatitude(geo.Latitude) || !isValidLongitude(geo.Longitude) {
		return nil
	}
	return &models.ContentLifecyclePassiveRankGeoPayload{
		Latitude:    geo.Latitude,
		Longitude:   geo.Longitude,
		City:        strings.TrimSpace(geo.City),
		Country:     strings.TrimSpace(geo.Country),
		CountryCode: strings.TrimSpace(geo.CountryCode),
	}
}

func isNormalPost(item *models.Content) bool {
	return item != nil && !strings.EqualFold(strings.TrimSpace(item.ContentType), "gig_post")
}

func isValidLatitude(value float64) bool {
	return isFiniteCoordinate(value) && value >= -90 && value <= 90
}

func isValidLongitude(value float64) bool {
	return isFiniteCoordinate(value) && value >= -180 && value <= 180
}

func isFiniteCoordinate(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func (s *ContentService) enqueueLocalizationUpsertTx(ctx context.Context, tx *sqlx.Tx, item *models.Content) error {
	if s.outboxRepo == nil || item == nil || strings.TrimSpace(item.BodyText) == "" {
		return nil
	}
	payload := models.LocalizationTextUpsertPayload{
		ResourceType: "content",
		ResourceID:   item.ContentID,
		FieldName:    "body",
		OwnerService: "content-service",
		SourceLocale: item.BodyLocale,
		SourceText:   item.BodyText,
	}
	if _, err := s.outboxRepo.EnqueueTx(ctx, tx, models.ContentEventLocalizationUpsert, item.ContentID, payload); err != nil {
		return fmt.Errorf("enqueue content localization upsert: %w", err)
	}
	return nil
}

func contentTypeFromProto(v contentv1.ContentType) string {
	switch v {
	case contentv1.ContentType_CONTENT_TYPE_GIG_POST:
		return "gig_post"
	case contentv1.ContentType_CONTENT_TYPE_VIDEO_POST:
		return "video_post"
	default:
		return "video_post"
	}
}

func contentStateFromProto(v contentv1.ContentState) string {
	switch v {
	case contentv1.ContentState_CONTENT_STATE_DRAFT:
		return "draft"
	case contentv1.ContentState_CONTENT_STATE_ARCHIVED:
		return "archived"
	case contentv1.ContentState_CONTENT_STATE_TOMBSTONED:
		return "tombstoned"
	case contentv1.ContentState_CONTENT_STATE_LIVE:
		return "live"
	default:
		return "draft"
	}
}

func contentVisibilityFromProto(v contentv1.ContentVisibility) string {
	switch v {
	case contentv1.ContentVisibility_CONTENT_VISIBILITY_PRIVATE:
		return "private"
	case contentv1.ContentVisibility_CONTENT_VISIBILITY_HIDDEN:
		return "hidden"
	case contentv1.ContentVisibility_CONTENT_VISIBILITY_PUBLIC:
		return "public"
	default:
		return "public"
	}
}

func visibilityFromOptionalProto(v *contentv1.ContentVisibility) string {
	if v == nil {
		return ""
	}
	return contentVisibilityFromProto(*v)
}

func stringPtr(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func normalizeLocale(value string) string {
	return locale.Normalize(value, "")
}

func normalizeConfidence(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}

func sanitizeAudioLocaleAlternatives(values []string) pq.StringArray {
	if len(values) == 0 {
		return pq.StringArray{}
	}
	seen := make(map[string]struct{}, len(values))
	out := make(pq.StringArray, 0, len(values))
	for _, value := range values {
		localeCode := normalizeLocale(value)
		if localeCode == "" {
			continue
		}
		if _, ok := seen[localeCode]; ok {
			continue
		}
		seen[localeCode] = struct{}{}
		out = append(out, localeCode)
		if len(out) >= 8 {
			break
		}
	}
	return out
}

func gigUrgencyToStorage(value gigv1.GigUrgency) string {
	switch value {
	case gigv1.GigUrgency_GIG_URGENCY_REGULAR:
		return "regular"
	case gigv1.GigUrgency_GIG_URGENCY_HIGH_PRIORITY:
		return "high_priority"
	case gigv1.GigUrgency_GIG_URGENCY_URGENT:
		return "urgent"
	default:
		return ""
	}
}

func sanitizeHashtags(values []string) (pq.StringArray, error) {
	if len(values) == 0 {
		return pq.StringArray{}, nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make(pq.StringArray, 0, len(values))
	for _, value := range values {
		tag := strings.TrimSpace(strings.TrimPrefix(value, "#"))
		if tag == "" {
			continue
		}
		tag = strings.ToLower(tag)
		if _, ok := seen[tag]; ok {
			continue
		}
		if len(tag) > maxContentHashtagLength {
			return nil, newPolicyError("invalid_hashtag", "hashtag is too long")
		}
		seen[tag] = struct{}{}
		out = append(out, tag)
		if len(out) > maxContentHashtagCount {
			return nil, newPolicyError("invalid_hashtag", "too many hashtags")
		}
	}
	return out, nil
}

func sanitizeMentions(values []string) (pq.StringArray, error) {
	if len(values) == 0 {
		return pq.StringArray{}, nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make(pq.StringArray, 0, len(values))
	for _, value := range values {
		mention := strings.TrimSpace(value)
		if mention == "" {
			continue
		}
		parsed, err := uuid.Parse(mention)
		if err != nil {
			return nil, newPolicyError("invalid_mentions", "mentions must be canonical user IDs")
		}
		mention = parsed.String()
		if _, ok := seen[mention]; ok {
			continue
		}
		seen[mention] = struct{}{}
		out = append(out, mention)
		if len(out) > maxContentMentionCount {
			return nil, newPolicyError("invalid_mentions", "too many mentions")
		}
	}
	return out, nil
}

func applyLocation(item *models.Content, location *contentv1.ContentLocation) {
	if item == nil || location == nil {
		return
	}
	placeName := strings.TrimSpace(location.GetPlaceName())
	placeID := strings.TrimSpace(location.GetPlaceId())
	if location.GetLatitude() != 0 || location.GetLongitude() != 0 || placeName != "" || placeID != "" {
		lat := location.GetLatitude()
		lng := location.GetLongitude()
		item.LocationLat = &lat
		item.LocationLng = &lng
	}
	if placeName != "" {
		item.PlaceName = &placeName
	}
	if placeID != "" {
		item.PlaceID = &placeID
	}
}
