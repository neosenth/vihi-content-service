package service

import (
	"context"
	"strings"

	"git.xsenth.com/neosenth/vihi-content-service/internal/client"
	"git.xsenth.com/neosenth/vihi-content-service/internal/models"
	"git.xsenth.com/neosenth/vihi-content-service/internal/repository"
	contentv1 "git.xsenth.com/neosenth/vihi-gen-go/content/v1"
	"github.com/lib/pq"
)

type ContentService struct {
	repo       *repository.ContentRepository
	jobClient  *client.JobClient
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

func NewContentService(repo *repository.ContentRepository, jobClient *client.JobClient, userClient *client.UserClient) *ContentService {
	return &ContentService{repo: repo, jobClient: jobClient, userClient: userClient}
}

func (s *ContentService) GetContent(ctx context.Context, contentID string) (*models.Content, error) {
	item, err := s.repo.GetByID(ctx, contentID)
	if err != nil || item == nil {
		return item, err
	}
	return item, nil
}

func (s *ContentService) IsBlocked(ctx context.Context, requesterID, creatorID string) (bool, error) {
	if s.userClient == nil || strings.TrimSpace(requesterID) == "" || strings.TrimSpace(creatorID) == "" || requesterID == creatorID {
		return false, nil
	}
	return s.userClient.GetBlockStatus(ctx, requesterID, creatorID)
}

func (s *ContentService) CreateContentDraft(ctx context.Context, creatorID string, msg *contentv1.CreateContentDraftRequest) (*models.Content, error) {
	item := &models.Content{
		ContentID:   models.NewContentID(),
		CreatorID:   creatorID,
		ContentType: contentTypeFromProto(msg.GetContentType()),
		State:       "draft",
		Visibility:  contentVisibilityFromProto(msg.GetVisibility()),
		Caption:     strings.TrimSpace(msg.GetCaption()),
		Hashtags:    sanitizeHashtags(msg.GetHashtags()),
		Mentions:    sanitizeMentions(msg.GetMentions()),
	}
	applyLocation(item, msg.GetLocation())
	return s.repo.CreateDraft(ctx, item)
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

	item := &models.Content{
		ContentID:  msg.GetContentId(),
		CreatorID:  creatorID,
		Visibility: visibilityFromOptionalProto(msg.Visibility),
		Caption:    strings.TrimSpace(msg.GetCaption()),
		Hashtags:   sanitizeHashtags(msg.GetHashtags()),
		Mentions:   sanitizeMentions(msg.GetMentions()),
	}
	if !msg.GetClearLocation() {
		applyLocation(item, msg.GetLocation())
	}
	return s.repo.UpdateContent(ctx, item, msg.GetClearLocation())
}

func (s *ContentService) PublishContent(ctx context.Context, contentID, creatorID string) (*models.Content, error) {
	item, err := s.repo.GetByID(ctx, contentID)
	if err != nil {
		return nil, err
	}
	if item.CreatorID != creatorID {
		return nil, newPolicyError("not_owner", "only the creator can publish this content")
	}
	if strings.TrimSpace(item.HeroMediaAssetID) == "" {
		return nil, newPolicyError("hero_media_required", "hero media is required before publishing")
	}
	if strings.TrimSpace(item.HLSURL) == "" {
		return nil, newPolicyError("hero_media_not_ready", "hero media playback is not ready yet")
	}
	if !strings.EqualFold(strings.TrimSpace(item.ProcessingStatus), "ready") {
		return nil, newPolicyError("hero_media_processing", "hero media processing is not complete yet")
	}
	if item.State == "archived" || item.State == "tombstoned" {
		return nil, newPolicyError("content_terminal", "content is not publishable in its current state")
	}
	return s.repo.Publish(ctx, contentID, creatorID)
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
	return s.repo.UpsertHeroMedia(ctx, item)
}

func (s *ContentService) AttachJobExtension(ctx context.Context, msg *contentv1.AttachJobExtensionRequest) (*models.Content, error) {
	job := msg.GetJob()
	bidCount := job.GetBidCount()
	estimatedPrice := job.GetEstimatedPrice()
	acceptedPrice := job.GetAcceptedPrice()
	item := &models.Content{
		ContentID:      msg.GetContentId(),
		ContentType:    "job_post",
		JobID:          stringPtr(job.GetJobId()),
		JobTitle:       stringPtr(job.GetTitle()),
		Currency:       stringPtr(job.GetCurrency()),
		EstimatedPrice: &estimatedPrice,
		AcceptedPrice:  &acceptedPrice,
		JobStatus:      stringPtr(job.GetJobStatus()),
		BidCount:       &bidCount,
		Urgency:        stringPtr(job.GetUrgency()),
		LocationName:   stringPtr(job.GetLocationName()),
	}
	return s.repo.AttachJobExtension(ctx, item)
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

func (s *ContentService) SearchHashtags(ctx context.Context, query string, limit int) ([]*models.HashtagCount, error) {
	return s.repo.SearchHashtags(ctx, query, limit)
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
	if s.jobClient != nil && actorID != "" {
		resp, err := s.jobClient.CanArchiveContent(ctx, contentID, actorID)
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
	return s.repo.Archive(ctx, contentID)
}

func contentTypeFromProto(v contentv1.ContentType) string {
	switch v {
	case contentv1.ContentType_CONTENT_TYPE_JOB_POST:
		return "job_post"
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

func sanitizeHashtags(values []string) pq.StringArray {
	if len(values) == 0 {
		return pq.StringArray{}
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
		seen[tag] = struct{}{}
		out = append(out, tag)
	}
	return out
}

func sanitizeMentions(values []string) pq.StringArray {
	if len(values) == 0 {
		return pq.StringArray{}
	}
	seen := make(map[string]struct{}, len(values))
	out := make(pq.StringArray, 0, len(values))
	for _, value := range values {
		mention := strings.TrimSpace(strings.TrimPrefix(value, "@"))
		if mention == "" {
			continue
		}
		mention = strings.ToLower(mention)
		if _, ok := seen[mention]; ok {
			continue
		}
		seen[mention] = struct{}{}
		out = append(out, mention)
	}
	return out
}

func applyLocation(item *models.Content, location *contentv1.ContentLocation) {
	if item == nil || location == nil {
		return
	}
	if location.GetLatitude() != 0 || location.GetLongitude() != 0 {
		lat := location.GetLatitude()
		lng := location.GetLongitude()
		item.LocationLat = &lat
		item.LocationLng = &lng
	}
	if placeName := strings.TrimSpace(location.GetPlaceName()); placeName != "" {
		item.PlaceName = &placeName
	}
	if placeID := strings.TrimSpace(location.GetPlaceId()); placeID != "" {
		item.PlaceID = &placeID
	}
}
