package service

import (
	"context"
	"fmt"

	contentv1 "git.xsenth.com/neosenth/vihi-gen-go/content/v1"
	"git.xsenth.com/neosenth/vihi-content-service/internal/client"
	"git.xsenth.com/neosenth/vihi-content-service/internal/models"
	"git.xsenth.com/neosenth/vihi-content-service/internal/repository"
)

type ContentService struct {
	repo      *repository.ContentRepository
	jobClient *client.JobClient
}

func NewContentService(repo *repository.ContentRepository, jobClient *client.JobClient) *ContentService {
	return &ContentService{repo: repo, jobClient: jobClient}
}

func (s *ContentService) GetContent(ctx context.Context, contentID string) (*models.Content, error) {
	return s.repo.GetByID(ctx, contentID)
}

func (s *ContentService) ListCreatorContent(ctx context.Context, creatorID, contentType string, page, pageSize int) ([]*models.Content, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize
	return s.repo.ListByCreator(ctx, creatorID, contentType, pageSize, offset)
}

func (s *ContentService) UpsertMediaBackedContent(ctx context.Context, msg *contentv1.UpsertMediaBackedContentRequest) (*models.Content, error) {
	item := &models.Content{
		ContentID:        msg.GetContentId(),
		CreatorID:        msg.GetCreatorId(),
		ContentType:      contentTypeFromProto(msg.GetContentType()),
		State:            contentStateFromProto(msg.GetState()),
		Visibility:       contentVisibilityFromProto(msg.GetVisibility()),
		HeroMediaAssetID: msg.GetHeroMedia().GetMediaAssetId(),
		HLSURL:           msg.GetHeroMedia().GetHlsUrl(),
		ThumbnailURL:     msg.GetHeroMedia().GetThumbnailUrl(),
		Caption:          msg.GetHeroMedia().GetCaption(),
		ProcessingStatus: msg.GetHeroMedia().GetProcessingStatus(),
	}
	return s.repo.UpsertMediaBackedContent(ctx, item)
}

func (s *ContentService) AttachJobExtension(ctx context.Context, msg *contentv1.AttachJobExtensionRequest) (*models.Content, error) {
	job := msg.GetJob()
	bidCount := job.GetBidCount()
	estimatedPrice := job.GetEstimatedPrice()
	acceptedPrice := job.GetAcceptedPrice()
	item := &models.Content{
		ContentID:    msg.GetContentId(),
		ContentType:  "job_post",
		JobID:        stringPtr(job.GetJobId()),
		JobTitle:     stringPtr(job.GetTitle()),
		Currency:     stringPtr(job.GetCurrency()),
		EstimatedPrice: &estimatedPrice,
		AcceptedPrice:  &acceptedPrice,
		JobStatus:    stringPtr(job.GetJobStatus()),
		BidCount:     &bidCount,
		Urgency:      stringPtr(job.GetUrgency()),
		LocationName: stringPtr(job.GetLocationName()),
	}
	return s.repo.AttachJobExtension(ctx, item)
}

func (s *ContentService) BatchGetContentsByIDs(ctx context.Context, contentIDs []string) ([]*models.Content, error) {
	return s.repo.BatchGetByIDs(ctx, contentIDs)
}

func (s *ContentService) BatchGetContentsByHeroMediaAssetIDs(ctx context.Context, mediaAssetIDs []string) ([]*models.Content, error) {
	return s.repo.BatchGetByHeroMediaAssetIDs(ctx, mediaAssetIDs)
}

func (s *ContentService) CanArchiveContent(ctx context.Context, contentID, actorID string) (bool, string, string, error) {
	item, err := s.repo.GetByID(ctx, contentID)
	if err != nil {
		return false, "", "", err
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
	allowed, _, message, err := s.CanArchiveContent(ctx, contentID, actorID)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, fmt.Errorf("%s", message)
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

func stringPtr(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
