package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	contentv1 "git.xsenth.com/neosenth/vihi-gen-go/content/v1"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"git.xsenth.com/neosenth/vihi-content-service/internal/video/client"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/locale"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/models"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/pkg/errutil"
	natspkg "git.xsenth.com/neosenth/vihi-content-service/internal/video/pkg/nats"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/pkg/s3"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/repository"
)

// AllowedVideoContentTypes defines allowed video MIME types
var AllowedVideoContentTypes = map[string]bool{
	"video/mp4":       true,
	"video/webm":      true,
	"video/quicktime": true,
	"video/x-m4v":     true,
}

// AllowedImageContentTypes defines allowed image MIME types for thumbnails
var AllowedImageContentTypes = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
	"image/gif":  true,
}

// DefaultQualities are the quality levels to request for processing
var DefaultQualities = []string{"1080p", "720p", "480p"}

const subtitleAudioLocaleConfidenceThreshold = 0.65

// Config holds service configuration
type Config struct {
	MaxVideoSize      int64         // Maximum video file size in bytes (500MB default)
	MaxThumbnailSize  int64         // Maximum thumbnail file size in bytes (5MB default)
	UploadExpiry      time.Duration // How long presigned URLs are valid
	DefaultPageSize   int           // Default pagination page size
	MaxPageSize       int           // Maximum pagination page size
	TrendingSoundsMin int64         // Minimum use count to be considered trending
	RedisKeyPrefix    string        // Prefix for Redis keys
	MediaAuthSecret   string        // Secret for signing media tokens
	MediaCDNDomain    string        // Domain for media CDN
	MediaCookieDomain string        // Cookie domain for cross-subdomain (e.g. .vihi.now)
}

// DefaultConfig returns default configuration
func DefaultConfig() Config {
	return Config{
		MaxVideoSize:      500 * 1024 * 1024, // 500MB
		MaxThumbnailSize:  5 * 1024 * 1024,   // 5MB
		UploadExpiry:      15 * time.Minute,
		DefaultPageSize:   20,
		MaxPageSize:       100,
		TrendingSoundsMin: 10,
	}
}

// VideoService handles video business logic
type VideoService struct {
	config            Config
	s3Client          *s3.Client
	natsPublisher     *natspkg.Publisher
	redis             *redis.Client
	contentClient     *client.ContentClient
	videoRepo         *repository.VideoRepository
	videoFileRepo     *repository.VideoFileRepository
	captionTrackRepo  *repository.CaptionTrackRepository
	uploadSessionRepo *repository.UploadSessionRepository
	soundRepo         *repository.SoundRepository
}

// NewVideoService creates a new video service
func NewVideoService(
	config Config,
	s3Client *s3.Client,
	natsPublisher *natspkg.Publisher,
	redis *redis.Client,
	contentClient *client.ContentClient,
	videoRepo *repository.VideoRepository,
	videoFileRepo *repository.VideoFileRepository,
	captionTrackRepo *repository.CaptionTrackRepository,
	uploadSessionRepo *repository.UploadSessionRepository,
	soundRepo *repository.SoundRepository,
) *VideoService {
	return &VideoService{
		config:            config,
		s3Client:          s3Client,
		natsPublisher:     natsPublisher,
		redis:             redis,
		contentClient:     contentClient,
		videoRepo:         videoRepo,
		videoFileRepo:     videoFileRepo,
		captionTrackRepo:  captionTrackRepo,
		uploadSessionRepo: uploadSessionRepo,
		soundRepo:         soundRepo,
	}
}

// InitiateVideoUploadInput holds input for initiating an upload
type InitiateVideoUploadInput struct {
	UserID       uuid.UUID
	Filename     string
	FileSize     int64
	ContentType  string
	ContentID    uuid.UUID
	SoundID      *uuid.UUID
	SoundStartMs *int32
}

// InitiateVideoUploadOutput holds output from initiating an upload
type InitiateVideoUploadOutput struct {
	VideoID     uuid.UUID
	ContentID   uuid.UUID
	UploadURL   string
	UploadID    string
	Headers     map[string]string
	ExpiresAt   time.Time
	IsMultipart bool
	Parts       []UploadPart
}

// UploadPart represents a part in a multipart upload
type UploadPart struct {
	PartNumber int32
	UploadURL  string
	StartByte  int64
	EndByte    int64
}

// InitiateVideoUpload starts a new video upload and returns presigned URLs
func (s *VideoService) InitiateVideoUpload(ctx context.Context, input InitiateVideoUploadInput) (*InitiateVideoUploadOutput, error) {
	// Validate all input parameters
	if err := ValidateUploadInput(
		input.Filename,
		input.FileSize,
		input.ContentType,
		s.config.MaxVideoSize,
	); err != nil {
		return nil, err
	}
	if input.ContentID == uuid.Nil {
		return nil, errutil.NewInvalidArgumentError("content_id is required")
	}
	if err := s.ensureContentOwnership(ctx, input.ContentID, input.UserID); err != nil {
		return nil, err
	}

	// Create video record
	video := &models.Video{
		ID:           uuid.New(),
		ContentID:    input.ContentID,
		UserID:       input.UserID,
		Status:       models.VideoStatusPending,
		SoundID:      input.SoundID,
		SoundStartMs: input.SoundStartMs,
	}

	// Save video to database
	if err := s.videoRepo.Create(ctx, video); err != nil {
		return nil, fmt.Errorf("failed to create video: %w", err)
	}
	if err := s.syncContentProjection(ctx, video); err != nil {
		s.videoRepo.HardDelete(ctx, video.ID)
		return nil, fmt.Errorf("failed to initialize content projection: %w", err)
	}

	// Generate presigned upload URL
	uploadResult, err := s.s3Client.GenerateVideoUploadURL(ctx, input.UserID, video.ID, input.Filename, input.ContentType, input.FileSize)
	if err != nil {
		// Cleanup: delete video record since we can't provide upload URL
		s.videoRepo.HardDelete(ctx, video.ID)
		return nil, fmt.Errorf("failed to generate upload URL: %w", err)
	}

	// Create upload session
	session := &models.UploadSession{
		ID:          uuid.New(),
		VideoID:     video.ID,
		UploadID:    uploadResult.UploadID,
		S3Bucket:    uploadResult.S3Bucket,
		S3Key:       uploadResult.S3Key,
		FileSize:    input.FileSize,
		ContentType: input.ContentType,
		Status:      models.UploadSessionStatusPending,
		ExpiresAt:   uploadResult.ExpiresAt,
	}

	if uploadResult.IsMultipart {
		numParts := int32(len(uploadResult.Parts))
		session.TotalParts = &numParts
	}

	if err := s.uploadSessionRepo.Create(ctx, session); err != nil {
		// Cleanup: delete video record since we can't track upload session
		s.videoRepo.HardDelete(ctx, video.ID)
		return nil, fmt.Errorf("failed to create upload session: %w", err)
	}

	// Convert parts
	parts := make([]UploadPart, len(uploadResult.Parts))
	for i, p := range uploadResult.Parts {
		parts[i] = UploadPart{
			PartNumber: p.PartNumber,
			UploadURL:  p.UploadURL,
			StartByte:  p.StartByte,
			EndByte:    p.EndByte,
		}
	}

	return &InitiateVideoUploadOutput{
		VideoID:     video.ID,
		ContentID:   video.ContentID,
		UploadURL:   uploadResult.UploadURL,
		UploadID:    uploadResult.UploadID,
		Headers:     uploadResult.Headers,
		ExpiresAt:   uploadResult.ExpiresAt,
		IsMultipart: uploadResult.IsMultipart,
		Parts:       parts,
	}, nil
}

// ConfirmVideoUploadInput holds input for confirming an upload
type ConfirmVideoUploadInput struct {
	VideoID uuid.UUID
	UserID  uuid.UUID
	ETag    string
	Parts   []CompletedPart
}

// CompletedPart represents a completed multipart upload part
type CompletedPart struct {
	PartNumber int32
	ETag       string
}

// ConfirmVideoUploadOutput holds output from confirming an upload
type ConfirmVideoUploadOutput struct {
	Video           *models.Video
	ProcessingJobID string
}

// ConfirmVideoUpload confirms that the video was uploaded and starts processing
func (s *VideoService) ConfirmVideoUpload(ctx context.Context, input ConfirmVideoUploadInput) (*ConfirmVideoUploadOutput, error) {
	// Get video
	video, err := s.videoRepo.GetByID(ctx, input.VideoID)
	if err != nil {
		return nil, fmt.Errorf("failed to get video: %w", err)
	}
	if video == nil {
		return nil, errutil.ErrVideoNotFound
	}

	// Verify ownership
	if video.UserID != input.UserID {
		return nil, errutil.ErrVideoAccessDenied
	}

	// Check status
	if video.Status != models.VideoStatusPending {
		return nil, errutil.ErrUploadAlreadyConfirmed
	}

	// Get upload session
	session, err := s.uploadSessionRepo.GetByVideoID(ctx, input.VideoID)
	if err != nil {
		return nil, fmt.Errorf("failed to get upload session: %w", err)
	}
	if session == nil {
		return nil, errutil.ErrUploadNotFound
	}

	// Check expiry
	if session.IsExpired() {
		return nil, errutil.ErrUploadExpired
	}

	// For multipart uploads, complete the upload
	if session.UploadID != "" && len(input.Parts) > 0 {
		completedParts := make([]s3.CompletedPart, len(input.Parts))
		for i, p := range input.Parts {
			completedParts[i] = s3.CompletedPart{
				PartNumber: p.PartNumber,
				ETag:       p.ETag,
			}
		}

		if err := s.s3Client.CompleteMultipartUpload(ctx, session.S3Bucket, session.S3Key, session.UploadID, completedParts); err != nil {
			return nil, fmt.Errorf("failed to complete multipart upload: %w", err)
		}
	}

	// Verify the file exists in S3
	headResult, err := s.s3Client.HeadObject(ctx, session.S3Bucket, session.S3Key)
	if err != nil {
		return nil, fmt.Errorf("failed to verify upload: %w", err)
	}

	// Create video file record
	var fileSize int64
	if headResult.ContentLength != nil {
		fileSize = *headResult.ContentLength
	}
	var mimeType string
	if headResult.ContentType != nil {
		mimeType = *headResult.ContentType
	}

	videoFile := &models.VideoFile{
		ID:               uuid.New(),
		VideoID:          video.ID,
		FileType:         models.FileTypeSource,
		Quality:          strPtr(models.QualityOriginal),
		S3Bucket:         session.S3Bucket,
		S3Key:            session.S3Key,
		FileSize:         &fileSize,
		MimeType:         &mimeType,
		ProcessingStatus: models.ProcessingStatusPending,
	}

	// Create video file record
	if err := s.videoFileRepo.Create(ctx, videoFile); err != nil {
		return nil, fmt.Errorf("failed to create video file record: %w", err)
	}

	// Update video status to processing
	video.Status = models.VideoStatusProcessing
	if err := s.videoRepo.UpdateStatus(ctx, video.ID, models.VideoStatusProcessing); err != nil {
		// Cleanup: delete video file record since status update failed
		s.videoFileRepo.Delete(ctx, videoFile.ID)
		return nil, fmt.Errorf("failed to update video status: %w", err)
	}

	// Update upload session status (non-critical, log but don't fail)
	if err := s.uploadSessionRepo.UpdateStatus(ctx, session.ID, models.UploadSessionStatusCompleted); err != nil {
		slog.Warn("Failed to update upload session status",
			"session_id", session.ID,
			"error", err)
	}

	// Publish processing event to NATS
	processingJobID := uuid.New().String()
	event := natspkg.VideoUploadCompletedEvent{
		VideoID: video.ID,
		UserID:  video.UserID,
		SourceFile: natspkg.FileReference{
			Bucket: session.S3Bucket,
			Key:    session.S3Key,
		},
		RequestedQualities: DefaultQualities,
		ExtractAudio:       true,
	}

	if err := s.natsPublisher.PublishVideoUploadCompleted(ctx, event); err != nil {
		slog.Error("Failed to publish NATS event",
			"video_id", video.ID,
			"event_type", "video.upload.completed",
			"error", err)
		// Log but don't fail - video can still be processed later
	} else {
		slog.Info("Published processing event",
			"video_id", video.ID,
			"subject", "video-processing")
	}
	if err := s.syncContentProjection(ctx, video); err != nil {
		slog.Warn("Failed to sync content after upload confirmation",
			"video_id", video.ID,
			"error", err)
	}

	return &ConfirmVideoUploadOutput{
		Video:           video,
		ProcessingJobID: processingJobID,
	}, nil
}

// CancelUpload cancels an in-progress upload
func (s *VideoService) CancelUpload(ctx context.Context, videoID, userID uuid.UUID) error {
	// Get video
	video, err := s.videoRepo.GetByID(ctx, videoID)
	if err != nil {
		return fmt.Errorf("failed to get video: %w", err)
	}
	if video == nil {
		return errutil.ErrVideoNotFound
	}

	// Verify ownership
	if video.UserID != userID {
		return errutil.ErrVideoAccessDenied
	}

	// Can only cancel pending uploads
	if video.Status != models.VideoStatusPending {
		return errutil.ErrUploadAlreadyConfirmed
	}

	// Get upload session
	session, err := s.uploadSessionRepo.GetByVideoID(ctx, videoID)
	if err != nil {
		return fmt.Errorf("failed to get upload session: %w", err)
	}

	// Abort multipart upload if exists
	if session != nil && session.UploadID != "" {
		if err := s.s3Client.AbortMultipartUpload(ctx, session.S3Bucket, session.S3Key, session.UploadID); err != nil {
			// Log but continue cleanup
			slog.Warn("Failed to abort multipart upload",
				"video_id", videoID,
				"upload_id", session.UploadID,
				"error", err)
		}

		// Update session status
		s.uploadSessionRepo.UpdateStatus(ctx, session.ID, models.UploadSessionStatusCancelled)
	}

	// Delete the video record
	if err := s.videoRepo.HardDelete(ctx, videoID); err != nil {
		return fmt.Errorf("failed to delete video: %w", err)
	}

	return nil
}

// UploadVideoDirectInput holds input for direct video upload
type UploadVideoDirectInput struct {
	UserID       uuid.UUID
	VideoData    []byte
	Filename     string
	ContentType  string
	ContentID    uuid.UUID
	SoundID      *uuid.UUID
	SoundStartMs *int32
}

// UploadVideoDirect handles server-side video upload (fallback method)
func (s *VideoService) UploadVideoDirect(ctx context.Context, input UploadVideoDirectInput) (*ConfirmVideoUploadOutput, error) {
	// Validate all input parameters
	if err := ValidateUploadInput(
		input.Filename,
		int64(len(input.VideoData)),
		input.ContentType,
		s.config.MaxVideoSize,
	); err != nil {
		return nil, err
	}
	if input.ContentID == uuid.Nil {
		return nil, errutil.NewInvalidArgumentError("content_id is required")
	}
	if err := s.ensureContentOwnership(ctx, input.ContentID, input.UserID); err != nil {
		return nil, err
	}

	// Create video record
	video := &models.Video{
		ID:           uuid.New(),
		ContentID:    input.ContentID,
		UserID:       input.UserID,
		Status:       models.VideoStatusProcessing,
		SoundID:      input.SoundID,
		SoundStartMs: input.SoundStartMs,
	}

	// Save video to database
	if err := s.videoRepo.Create(ctx, video); err != nil {
		return nil, fmt.Errorf("failed to create video: %w", err)
	}
	if err := s.syncContentProjection(ctx, video); err != nil {
		s.videoRepo.HardDelete(ctx, video.ID)
		return nil, fmt.Errorf("failed to initialize content projection: %w", err)
	}

	// Upload to S3 - use standardized path with userID
	ext := ".mp4"
	if idx := strings.LastIndex(input.Filename, "."); idx != -1 {
		ext = input.Filename[idx:]
	}
	s3Key := fmt.Sprintf("videos/%s/%s/source%s", video.UserID.String(), video.ID.String(), ext)
	s3Bucket := s.s3Client.GetInputBucket()

	reader := bytes.NewReader(input.VideoData)
	etag, err := s.s3Client.UploadObject(ctx, s3Bucket, s3Key, input.ContentType, reader, int64(len(input.VideoData)))
	if err != nil {
		// Cleanup: delete video record since upload failed
		s.videoRepo.HardDelete(ctx, video.ID)
		return nil, fmt.Errorf("failed to upload video: %w", err)
	}

	// Create video file record
	fileSize := int64(len(input.VideoData))
	videoFile := &models.VideoFile{
		ID:               uuid.New(),
		VideoID:          video.ID,
		FileType:         models.FileTypeSource,
		Quality:          strPtr(models.QualityOriginal),
		S3Bucket:         s3Bucket,
		S3Key:            s3Key,
		FileSize:         &fileSize,
		MimeType:         &input.ContentType,
		ProcessingStatus: models.ProcessingStatusPending,
	}

	if err := s.videoFileRepo.Create(ctx, videoFile); err != nil {
		// Cleanup: delete video record since we can't track the uploaded file
		s.videoRepo.HardDelete(ctx, video.ID)
		// Note: S3 cleanup will be handled by periodic orphaned file cleanup job
		return nil, fmt.Errorf("failed to create video file record: %w", err)
	}

	// Publish processing event to NATS
	processingJobID := uuid.New().String()
	event := natspkg.VideoUploadCompletedEvent{
		VideoID: video.ID,
		UserID:  video.UserID,
		SourceFile: natspkg.FileReference{
			Bucket: s3Bucket,
			Key:    s3Key,
		},
		RequestedQualities: DefaultQualities,
		ExtractAudio:       true,
		Metadata:           map[string]string{"etag": etag},
	}

	if err := s.natsPublisher.PublishVideoUploadCompleted(ctx, event); err != nil {
		slog.Error("Failed to publish NATS event",
			"video_id", video.ID,
			"event_type", "video.upload.completed",
			"error", err)
		// Log but don't fail - video can still be processed later
	} else {
		slog.Info("Published processing event",
			"video_id", video.ID,
			"subject", "video-processing")
	}
	if err := s.syncContentProjection(ctx, video); err != nil {
		slog.Warn("Failed to sync content after direct upload",
			"video_id", video.ID,
			"error", err)
	}

	return &ConfirmVideoUploadOutput{
		Video:           video,
		ProcessingJobID: processingJobID,
	}, nil
}

// InitiateThumbnailUploadInput holds input for initiating a thumbnail upload
type InitiateThumbnailUploadInput struct {
	VideoID     uuid.UUID
	UserID      uuid.UUID
	Filename    string
	FileSize    int64
	ContentType string
}

// InitiateThumbnailUploadOutput holds output from initiating a thumbnail upload
type InitiateThumbnailUploadOutput struct {
	UploadURL string
	Headers   map[string]string
	ExpiresAt time.Time
}

// InitiateThumbnailUpload starts a thumbnail upload and returns presigned URL
func (s *VideoService) InitiateThumbnailUpload(ctx context.Context, input InitiateThumbnailUploadInput) (*InitiateThumbnailUploadOutput, error) {
	// Validate input parameters
	if err := ValidateThumbnailInput(
		input.Filename,
		input.FileSize,
		input.ContentType,
		s.config.MaxThumbnailSize,
	); err != nil {
		return nil, err
	}

	// Get video and verify ownership
	video, err := s.videoRepo.GetByID(ctx, input.VideoID)
	if err != nil {
		return nil, fmt.Errorf("failed to get video: %w", err)
	}
	if video == nil {
		return nil, errutil.ErrVideoNotFound
	}
	if video.UserID != input.UserID {
		return nil, errutil.ErrVideoAccessDenied
	}

	// Generate presigned upload URL
	uploadResult, err := s.s3Client.GenerateThumbnailUploadURL(ctx, video.UserID, input.VideoID, input.Filename, input.ContentType)
	if err != nil {
		return nil, fmt.Errorf("failed to generate upload URL: %w", err)
	}

	return &InitiateThumbnailUploadOutput{
		UploadURL: uploadResult.UploadURL,
		Headers:   uploadResult.Headers,
		ExpiresAt: uploadResult.ExpiresAt,
	}, nil
}

// ConfirmThumbnailUploadInput holds input for confirming a thumbnail upload
type ConfirmThumbnailUploadInput struct {
	VideoID uuid.UUID
	UserID  uuid.UUID
	ETag    string
}

// ConfirmThumbnailUpload confirms that the thumbnail was uploaded
func (s *VideoService) ConfirmThumbnailUpload(ctx context.Context, input ConfirmThumbnailUploadInput) (*models.Video, error) {
	// Get video and verify ownership
	video, err := s.videoRepo.GetByID(ctx, input.VideoID)
	if err != nil {
		return nil, fmt.Errorf("failed to get video: %w", err)
	}
	if video == nil {
		return nil, errutil.ErrVideoNotFound
	}
	if video.UserID != input.UserID {
		return nil, errutil.ErrVideoAccessDenied
	}

	// Find the thumbnail file in the expected location
	s3Bucket := s.s3Client.GetMediaBucket()
	// Look for the uploaded thumbnail under the video prefix.
	// We list the narrow prefix to discover the exact object key (extension may vary).
	prefix := fmt.Sprintf("videos/%s/%s/thumbnail/", video.UserID.String(), input.VideoID.String())
	keys, err := s.s3Client.ListObjectKeys(ctx, s3Bucket, prefix, 50)
	if err != nil {
		return nil, fmt.Errorf("failed to list thumbnail objects: %w", err)
	}
	if len(keys) == 0 {
		return nil, errutil.NewInvalidArgumentError("thumbnail not found in storage")
	}

	// Prefer the conventional default key if present.
	s3Key := keys[0]
	for _, k := range keys {
		if strings.Contains(k, "/thumbnail/default.") {
			s3Key = k
			break
		}
	}

	// Delete any existing thumbnail
	existingThumbnail, _ := s.videoFileRepo.GetThumbnail(ctx, input.VideoID)
	if existingThumbnail != nil {
		s.videoFileRepo.Delete(ctx, existingThumbnail.ID)
	}

	// Create thumbnail file record
	thumbnailFile := &models.VideoFile{
		ID:               uuid.New(),
		VideoID:          input.VideoID,
		FileType:         models.FileTypeThumbnail,
		S3Bucket:         s3Bucket,
		S3Key:            s3Key,
		ProcessingStatus: models.ProcessingStatusCompleted,
	}

	if err := s.videoFileRepo.Create(ctx, thumbnailFile); err != nil {
		return nil, fmt.Errorf("failed to create thumbnail record: %w", err)
	}

	// Publish thumbnail event
	event := natspkg.ThumbnailUploadedEvent{
		VideoID: input.VideoID,
		ThumbnailFile: natspkg.FileReference{
			Bucket: s3Bucket,
			Key:    s3Key,
		},
	}

	if err := s.natsPublisher.PublishThumbnailUploaded(ctx, event); err != nil {
		slog.Error("Failed to publish NATS event",
			"video_id", input.VideoID,
			"event_type", "thumbnail.upload.completed",
			"error", err)
		// Log but don't fail - thumbnail is already uploaded
	} else {
		slog.Info("Published thumbnail upload event",
			"video_id", input.VideoID,
			"subject", "video-processing")
	}

	// Reload video with files
	updatedVideo, err := s.GetVideoByID(ctx, input.VideoID, &input.UserID)
	if err != nil {
		return nil, err
	}
	if err := s.syncContentProjection(ctx, updatedVideo); err != nil {
		slog.Warn("Failed to sync content after thumbnail confirmation",
			"video_id", input.VideoID,
			"error", err)
	}
	return updatedVideo, nil
}

// UploadThumbnailDirectInput holds input for direct thumbnail upload
type UploadThumbnailDirectInput struct {
	VideoID       uuid.UUID
	UserID        uuid.UUID
	ThumbnailData []byte
	Filename      string
	ContentType   string
}

// UploadThumbnailDirect handles server-side thumbnail upload (fallback method)
func (s *VideoService) UploadThumbnailDirect(ctx context.Context, input UploadThumbnailDirectInput) (*models.Video, error) {
	// Validate input parameters
	if err := ValidateThumbnailInput(
		input.Filename,
		int64(len(input.ThumbnailData)),
		input.ContentType,
		s.config.MaxThumbnailSize,
	); err != nil {
		return nil, err
	}

	// Get video and verify ownership
	video, err := s.videoRepo.GetByID(ctx, input.VideoID)
	if err != nil {
		return nil, fmt.Errorf("failed to get video: %w", err)
	}
	if video == nil {
		return nil, errutil.ErrVideoNotFound
	}
	if video.UserID != input.UserID {
		return nil, errutil.ErrVideoAccessDenied
	}

	// Upload to S3 - store thumbnail under the same video prefix
	ext := ".jpg"
	if idx := strings.LastIndex(input.Filename, "."); idx != -1 {
		ext = input.Filename[idx:]
	}
	s3Key := fmt.Sprintf("videos/%s/%s/thumbnail/default%s", video.UserID.String(), video.ID.String(), ext)
	s3Bucket := s.s3Client.GetMediaBucket()

	reader := bytes.NewReader(input.ThumbnailData)
	_, err = s.s3Client.UploadObject(ctx, s3Bucket, s3Key, input.ContentType, reader, int64(len(input.ThumbnailData)))
	if err != nil {
		return nil, fmt.Errorf("failed to upload thumbnail: %w", err)
	}

	// Delete any existing thumbnail
	existingThumbnail, _ := s.videoFileRepo.GetThumbnail(ctx, input.VideoID)
	if existingThumbnail != nil {
		s.videoFileRepo.Delete(ctx, existingThumbnail.ID)
	}

	// Create thumbnail file record
	fileSize := int64(len(input.ThumbnailData))
	thumbnailFile := &models.VideoFile{
		ID:               uuid.New(),
		VideoID:          input.VideoID,
		FileType:         models.FileTypeThumbnail,
		S3Bucket:         s3Bucket,
		S3Key:            s3Key,
		FileSize:         &fileSize,
		MimeType:         &input.ContentType,
		ProcessingStatus: models.ProcessingStatusCompleted,
	}

	if err := s.videoFileRepo.Create(ctx, thumbnailFile); err != nil {
		return nil, fmt.Errorf("failed to create thumbnail record: %w", err)
	}

	// Reload video with files
	updatedVideo, err := s.GetVideoByID(ctx, input.VideoID, &input.UserID)
	if err != nil {
		return nil, err
	}
	if err := s.syncContentProjection(ctx, updatedVideo); err != nil {
		slog.Warn("Failed to sync content after direct thumbnail upload",
			"video_id", input.VideoID,
			"error", err)
	}
	return updatedVideo, nil
}

// GetVideoByID retrieves a video by ID
func (s *VideoService) GetVideoByID(ctx context.Context, id uuid.UUID, requestingUserID *uuid.UUID) (*models.Video, error) {
	// Try cache first
	cacheKey := fmt.Sprintf("%s:video:%s", s.config.RedisKeyPrefix, id)
	cached, err := s.redis.Get(ctx, cacheKey).Result()
	if err == nil {
		var video models.Video
		if err := json.Unmarshal([]byte(cached), &video); err == nil {
			if !s.canAccessVideo(ctx, &video, requestingUserID) {
				return nil, errutil.ErrVideoAccessDenied
			}
			return &video, nil
		}
		slog.Warn("Failed to unmarshal cached video", "error", err)
	}

	video, err := s.videoRepo.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to get video: %w", err)
	}
	if video == nil {
		return nil, errutil.ErrVideoNotFound
	}

	// Check access
	if !s.canAccessVideo(ctx, video, requestingUserID) {
		return nil, errutil.ErrVideoAccessDenied
	}

	// Load related data
	if err := s.loadVideoRelations(ctx, video); err != nil {
		return nil, fmt.Errorf("failed to load video relations: %w", err)
	}

	// Cache the result
	if encoded, err := json.Marshal(video); err == nil {
		if err := s.redis.Set(ctx, cacheKey, encoded, 10*time.Minute).Err(); err != nil {
			slog.Warn("Failed to cache video", "error", err)
		}
	}

	return video, nil
}

func (s *VideoService) ensureContentOwnership(ctx context.Context, contentID, userID uuid.UUID) error {
	if s.contentClient == nil {
		return errutil.ErrInternalError
	}
	item, err := s.contentClient.GetContentByID(ctx, contentID.String())
	if err != nil {
		return fmt.Errorf("load content: %w", err)
	}
	if item == nil {
		return errutil.NewInvalidArgumentError("content not found")
	}
	if strings.TrimSpace(item.GetCreatorId()) != userID.String() {
		return errutil.ErrVideoAccessDenied
	}
	return nil
}

func (s *VideoService) canAccessVideo(ctx context.Context, video *models.Video, requestingUserID *uuid.UUID) bool {
	if video == nil {
		return false
	}
	if requestingUserID != nil && *requestingUserID == video.UserID {
		return true
	}
	if s.contentClient == nil {
		return false
	}
	item, err := s.contentClient.GetContentByID(ctx, video.ContentID.String())
	if err != nil || item == nil {
		return false
	}
	return item.GetState() == contentv1.ContentState_CONTENT_STATE_LIVE &&
		item.GetVisibility() == contentv1.ContentVisibility_CONTENT_VISIBILITY_PUBLIC
}

func (s *VideoService) filterLivePublicVideos(ctx context.Context, videos []*models.Video) ([]*models.Video, error) {
	if len(videos) == 0 {
		return nil, nil
	}
	if s.contentClient == nil {
		return nil, errutil.ErrInternalError
	}

	contentIDs := make([]string, 0, len(videos))
	for _, video := range videos {
		if video == nil || video.ContentID == uuid.Nil {
			continue
		}
		contentIDs = append(contentIDs, video.ContentID.String())
	}

	contentsByID, err := s.contentClient.BatchGetContentsByIDs(ctx, contentIDs)
	if err != nil {
		return nil, fmt.Errorf("batch get content visibility: %w", err)
	}

	filtered := make([]*models.Video, 0, len(videos))
	for _, video := range videos {
		if video == nil {
			continue
		}
		item := contentsByID[video.ContentID.String()]
		if item == nil {
			continue
		}
		if item.GetState() != contentv1.ContentState_CONTENT_STATE_LIVE {
			continue
		}
		if item.GetVisibility() != contentv1.ContentVisibility_CONTENT_VISIBILITY_PUBLIC {
			continue
		}
		filtered = append(filtered, video)
	}

	return filtered, nil
}

// GetSound retrieves a sound by ID
func (s *VideoService) GetSound(ctx context.Context, id uuid.UUID) (*models.Sound, error) {
	sound, err := s.soundRepo.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to get sound: %w", err)
	}
	if sound == nil {
		return nil, errutil.ErrSoundNotFound
	}
	return sound, nil
}

// GetVideosBySound retrieves videos using a specific sound
func (s *VideoService) GetVideosBySound(ctx context.Context, soundID uuid.UUID, limit, offset int) (*models.Sound, []*models.Video, int64, error) {
	// Get sound
	sound, err := s.GetSound(ctx, soundID)
	if err != nil {
		return nil, nil, 0, err
	}

	limit, offset = s.normalizePagination(limit, offset)

	candidateVideos, err := s.videoRepo.ListBySoundID(ctx, soundID)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("failed to get videos by sound: %w", err)
	}

	videos, err := s.filterLivePublicVideos(ctx, candidateVideos)
	if err != nil {
		return nil, nil, 0, err
	}

	total := int64(len(videos))
	if offset >= len(videos) {
		return sound, []*models.Video{}, total, nil
	}
	end := offset + limit
	if end > len(videos) {
		end = len(videos)
	}
	videos = videos[offset:end]

	// Batch load relations for all videos
	if err := s.loadMultipleVideoRelations(ctx, videos); err != nil {
		slog.Warn("Failed to batch load relations",
			"video_count", len(videos),
			"error", err)
	}

	return sound, videos, total, nil
}

// GetTrendingSounds retrieves trending sounds
func (s *VideoService) GetTrendingSounds(ctx context.Context, limit int) ([]*models.Sound, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	return s.soundRepo.GetTrending(ctx, limit)
}

// SearchSounds searches sounds by title
func (s *VideoService) SearchSounds(ctx context.Context, query string, limit, offset int) ([]*models.Sound, int64, error) {
	limit, offset = s.normalizePagination(limit, offset)
	return s.soundRepo.Search(ctx, query, limit, offset)
}

// GetProcessingStatus retrieves the processing status for a video
func (s *VideoService) GetProcessingStatus(ctx context.Context, videoID, userID uuid.UUID) (*ProcessingStatusOutput, error) {
	// Get video
	video, err := s.videoRepo.GetByID(ctx, videoID)
	if err != nil {
		return nil, fmt.Errorf("failed to get video: %w", err)
	}
	if video == nil {
		return nil, errutil.ErrVideoNotFound
	}

	// Verify ownership
	if video.UserID != userID {
		return nil, errutil.ErrVideoAccessDenied
	}

	// Get files
	files, err := s.videoFileRepo.GetByVideoID(ctx, videoID)
	if err != nil {
		return nil, fmt.Errorf("failed to get video files: %w", err)
	}

	// Calculate progress based on status and files
	var progress int32
	var processingStatus string

	switch video.Status {
	case models.VideoStatusPending:
		processingStatus = "queued"
		progress = 0
	case models.VideoStatusUploading:
		processingStatus = "queued"
		progress = 10
	case models.VideoStatusProcessing:
		processingStatus = "processing"
		// Calculate progress based on completed files
		completedFiles := 0
		for _, f := range files {
			if f.ProcessingStatus == models.ProcessingStatusCompleted {
				completedFiles++
			}
		}
		// Source + thumbnail + 3 qualities = 5 expected files
		progress = int32(20 + (completedFiles * 16))
		if progress > 95 {
			progress = 95
		}
	case models.VideoStatusReady:
		processingStatus = "completed"
		progress = 100
	case models.VideoStatusFailed:
		processingStatus = "failed"
		progress = 0
	default:
		processingStatus = "unknown"
		progress = 0
	}

	return &ProcessingStatusOutput{
		VideoID:   videoID,
		Status:    processingStatus,
		Progress:  progress,
		Files:     files,
		StartedAt: video.CreatedAt,
	}, nil
}

// ProcessingStatusOutput holds processing status information
type ProcessingStatusOutput struct {
	VideoID      uuid.UUID
	Status       string
	Progress     int32
	ErrorMessage string
	Files        []*models.VideoFile
	StartedAt    time.Time
	CompletedAt  *time.Time
}

// GetPlaybackURLs retrieves playback URLs for a video
func (s *VideoService) GetPlaybackURLs(ctx context.Context, videoID uuid.UUID, userID *uuid.UUID) (*PlaybackURLsOutput, error) {
	// Get video
	video, err := s.videoRepo.GetByID(ctx, videoID)
	if err != nil {
		return nil, fmt.Errorf("failed to get video: %w", err)
	}
	if video == nil {
		return nil, errutil.ErrVideoNotFound
	}

	// Check access against canonical content state/visibility.
	if !s.canAccessVideo(ctx, video, userID) {
		return nil, errutil.ErrVideoAccessDenied
	}

	// Check if ready
	if !video.IsReady() {
		return nil, errutil.ErrVideoNotReady
	}

	// Get ready files
	files, err := s.videoFileRepo.GetReadyFiles(ctx, videoID)
	if err != nil {
		return nil, fmt.Errorf("failed to get video files: %w", err)
	}

	// Generate auth token
	token, err := s.GenerateMediaToken()
	if err != nil {
		slog.Warn("Failed to generate media token", "error", err)
		// Continue without token (might fail if CDN requires it)
	}

	output := &PlaybackURLsOutput{
		VideoID: videoID,
		Token:   token,
	}

	// URLs without token (auth via Set-Cookie; media_kit uses httpHeaders for Cookie)
	urlToken := ""

	for _, f := range files {
		urlStr := s.GetCDNURL(f.S3Key, urlToken)

		switch f.FileType {
		case models.FileTypeThumbnail:
			output.ThumbnailUrl = urlStr
		case models.FileTypeHLS:
			// Prefer master playlist; fallback to first HLS for videos processed before orchestrator change
			lower := strings.ToLower(f.S3Key)
			isMaster := strings.HasSuffix(lower, "master.m3u8") || strings.HasSuffix(lower, "main.m3u8")
			if isMaster || output.HlsUrl == "" {
				output.HlsUrl = urlStr
			}
		}
	}
	if s.captionTrackRepo != nil {
		tracks, err := s.captionTrackRepo.ListByVideoID(ctx, videoID)
		if err != nil {
			return nil, err
		}
		for _, track := range tracks {
			if track.ProcessingStatus != models.ProcessingStatusCompleted && track.ProcessingStatus != "ready" {
				continue
			}
			output.CaptionTracks = append(output.CaptionTracks, CaptionTrackOutput{
				ID:       track.ID,
				Locale:   track.Locale,
				IsSource: track.IsSource,
				URL:      s.GetCDNURL(track.S3Key, urlToken),
				Format:   track.FileFormat,
				Status:   track.ProcessingStatus,
			})
			if track.IsSource && output.SourceCaptionLocale == "" {
				output.SourceCaptionLocale = track.Locale
			}
		}
	}

	return output, nil
}

// VideoPlaybackInfoOutput is the batch item for BatchGetPlaybackURLs (no token).
type VideoPlaybackInfoOutput struct {
	VideoID      uuid.UUID
	HlsUrl       string
	ThumbnailUrl string
}

// BatchGetPlaybackURLs returns playback URLs for multiple media assets.
func (s *VideoService) BatchGetPlaybackURLs(ctx context.Context, videoIDs []uuid.UUID) ([]VideoPlaybackInfoOutput, error) {
	if len(videoIDs) == 0 {
		return nil, nil
	}
	// Cap batch size
	const maxBatch = 100
	if len(videoIDs) > maxBatch {
		videoIDs = videoIDs[:maxBatch]
	}
	// URLs without token (auth via Set-Cookie)
	urlToken := ""
	out := make([]VideoPlaybackInfoOutput, 0, len(videoIDs))
	for _, videoID := range videoIDs {
		video, err := s.videoRepo.GetByID(ctx, videoID)
		if err != nil || video == nil || !video.IsReady() {
			continue
		}
		if !s.canAccessVideo(ctx, video, nil) {
			continue
		}
		files, err := s.videoFileRepo.GetReadyFiles(ctx, videoID)
		if err != nil || len(files) == 0 {
			continue
		}
		info := VideoPlaybackInfoOutput{VideoID: videoID}
		for _, f := range files {
			urlStr := s.GetCDNURL(f.S3Key, urlToken)
			switch f.FileType {
			case models.FileTypeThumbnail:
				info.ThumbnailUrl = urlStr
			case models.FileTypeHLS:
				lower := strings.ToLower(f.S3Key)
				isMaster := strings.HasSuffix(lower, "master.m3u8") || strings.HasSuffix(lower, "main.m3u8")
				if isMaster || info.HlsUrl == "" {
					info.HlsUrl = urlStr
				}
			}
		}
		out = append(out, info)
	}
	return out, nil
}

// PlaybackURLsOutput holds playback URL information
type PlaybackURLsOutput struct {
	VideoID             uuid.UUID
	HlsUrl              string
	ThumbnailUrl        string
	CaptionTracks       []CaptionTrackOutput
	SourceCaptionLocale string
	Token               string // Auth token for the CDN (Set-Cookie)
}

type CaptionTrackOutput struct {
	ID       uuid.UUID
	Locale   string
	IsSource bool
	URL      string
	Format   string
	Status   string
}

type RegisterCaptionTrackInput struct {
	VideoID    uuid.UUID
	Locale     string
	IsSource   bool
	FileFormat string
	S3Bucket   string
	S3Key      string
	Status     string
}

func (s *VideoService) RegisterCaptionTrack(ctx context.Context, input RegisterCaptionTrackInput) (uuid.UUID, error) {
	if s.captionTrackRepo == nil {
		return uuid.Nil, fmt.Errorf("caption track repository unavailable")
	}
	trackLocale := locale.Normalize(input.Locale, "")
	if trackLocale == "" {
		return uuid.Nil, errutil.ErrInvalidInput
	}
	fileFormat := strings.TrimSpace(strings.ToLower(input.FileFormat))
	if fileFormat == "" {
		fileFormat = "vtt"
	}
	status := strings.TrimSpace(input.Status)
	if status == "" {
		status = "ready"
	}
	track, err := s.captionTrackRepo.Upsert(ctx, &models.CaptionTrack{
		VideoID:          input.VideoID,
		Locale:           trackLocale,
		IsSource:         input.IsSource,
		FileFormat:       fileFormat,
		S3Bucket:         input.S3Bucket,
		S3Key:            input.S3Key,
		ProcessingStatus: status,
	})
	if err != nil {
		return uuid.Nil, err
	}
	return track.ID, nil
}

func (s *VideoService) publishSubtitleRequest(ctx context.Context, video *models.Video, sourceBucket, sourceKey string) {
	if s == nil || s.natsPublisher == nil || video == nil {
		return
	}
	sourceLocale := s.resolveSubtitleSourceLocale(ctx, video)
	if err := s.natsPublisher.PublishSubtitleRequested(ctx, natspkg.SubtitleRequestedEvent{
		VideoID:      video.ID.String(),
		UserID:       video.UserID.String(),
		SourceBucket: sourceBucket,
		SourceKey:    sourceKey,
		SourceLocale: sourceLocale,
	}); err != nil {
		slog.Warn("Failed to publish subtitle request",
			"video_id", video.ID,
			"error", err)
	}
}

func (s *VideoService) resolveSubtitleSourceLocale(ctx context.Context, video *models.Video) string {
	if s == nil || s.contentClient == nil || video == nil || video.ContentID == uuid.Nil {
		return ""
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	item, err := s.contentClient.GetContentByID(lookupCtx, video.ContentID.String())
	if err != nil {
		slog.Warn("Failed to resolve subtitle source locale",
			"video_id", video.ID,
			"content_id", video.ContentID,
			"error", err)
		return ""
	}
	if item == nil {
		return ""
	}
	audioLocaleHint := locale.Normalize(item.GetAudioLocaleHint(), "")
	if audioLocaleHint != "" && item.GetAudioLocaleConfidence() >= subtitleAudioLocaleConfidenceThreshold {
		return audioLocaleHint
	}
	if item.GetBody() == nil {
		return ""
	}
	return locale.Normalize(item.GetBody().GetSourceLocale(), "")
}

// IncrementViewCount increments the view count for a video with deduplication
func (s *VideoService) IncrementViewCount(ctx context.Context, videoID uuid.UUID, viewerID *uuid.UUID) (int64, error) {
	// Create deduplication key using videoID and viewerID
	var dedupKey string
	if viewerID != nil {
		dedupKey = fmt.Sprintf("%s:view:%s:%s", s.config.RedisKeyPrefix, videoID.String(), viewerID.String())
	} else {
		// For anonymous viewers, you'd use IP address or session ID
		// For now, skip anonymous deduplication (less critical)
		dedupKey = ""
	}

	// Check if this view was already counted recently (1 hour window)
	if dedupKey != "" {
		exists, err := s.redis.Exists(ctx, dedupKey).Result()
		if err == nil && exists > 0 {
			// View already counted, return current count without incrementing
			video, err := s.videoRepo.GetByID(ctx, videoID)
			if err != nil {
				return 0, err
			}
			return video.ViewCount, nil
		}
	}

	// Increment the view count in database
	newCount, err := s.videoRepo.IncrementViewCount(ctx, videoID)
	if err != nil {
		return 0, err
	}

	// Set deduplication marker (expires in 1 hour)
	if dedupKey != "" {
		err = s.redis.Set(ctx, dedupKey, "1", 1*time.Hour).Err()
		if err != nil {
			// Log but don't fail - view was already incremented
			slog.Warn("Failed to set view deduplication marker",
				"video_id", videoID,
				"viewer_id", viewerID,
				"error", err)
		}
	}

	return newCount, nil
}

// Helper methods

func (s *VideoService) loadVideoRelations(ctx context.Context, video *models.Video) error {
	// Load files
	files, err := s.videoFileRepo.GetByVideoID(ctx, video.ID)
	if err != nil {
		return err
	}
	video.Files = files

	// Load sound if present
	if video.SoundID != nil {
		sound, err := s.soundRepo.GetByID(ctx, *video.SoundID)
		if err != nil {
			return err
		}
		video.Sound = sound
	}

	// Load stats from VideoStats table (latest counts)
	stats, err := s.videoRepo.GetStats(ctx, video.ID)
	if err == nil && stats != nil {
		video.ViewCount = stats.ViewCount
		video.LikeCount = stats.LikeCount
		video.CommentCount = stats.CommentCount
		video.ShareCount = stats.ShareCount
		video.SaveCount = stats.SaveCount
	}

	return nil
}

// loadMultipleVideoRelations loads relations for multiple videos using batch queries
// This eliminates N+1 query problem by using a single query per relation type
func (s *VideoService) loadMultipleVideoRelations(ctx context.Context, videos []*models.Video) error {
	if len(videos) == 0 {
		return nil
	}

	// Collect all video IDs
	videoIDs := make([]uuid.UUID, len(videos))
	for i, v := range videos {
		videoIDs[i] = v.ID
	}

	// Batch load files
	filesMap, err := s.videoFileRepo.GetByVideoIDs(ctx, videoIDs)
	if err != nil {
		return fmt.Errorf("failed to batch load files: %w", err)
	}

	// Batch load stats from VideoStats table
	statsMap, err := s.videoRepo.GetStatsByVideoIDs(ctx, videoIDs)
	if err != nil {
		slog.Warn("Failed to batch load video stats", "error", err)
		// Don't fail the whole request
	}

	// Collect unique sound IDs
	soundIDsMap := make(map[uuid.UUID]bool)
	for _, v := range videos {
		if v.SoundID != nil {
			soundIDsMap[*v.SoundID] = true
		}
	}
	soundIDs := make([]uuid.UUID, 0, len(soundIDsMap))
	for id := range soundIDsMap {
		soundIDs = append(soundIDs, id)
	}

	// Batch load sounds
	var soundsMap map[uuid.UUID]*models.Sound
	if len(soundIDs) > 0 {
		sounds, err := s.soundRepo.ListByIDs(ctx, soundIDs)
		if err != nil {
			return fmt.Errorf("failed to batch load sounds: %w", err)
		}
		soundsMap = make(map[uuid.UUID]*models.Sound)
		for _, sound := range sounds {
			soundsMap[sound.ID] = sound
		}
	}

	// Map loaded data back to videos
	for _, video := range videos {
		// Assign files
		if files, ok := filesMap[video.ID]; ok {
			video.Files = files
		}

		// Assign sound
		if video.SoundID != nil {
			if sound, ok := soundsMap[*video.SoundID]; ok {
				video.Sound = sound
			}
		}

		// Assign stats
		if stats, ok := statsMap[video.ID]; ok {
			video.ViewCount = stats.ViewCount
			video.LikeCount = stats.LikeCount
			video.CommentCount = stats.CommentCount
			video.ShareCount = stats.ShareCount
			video.SaveCount = stats.SaveCount
		}
	}

	return nil
}

func (s *VideoService) normalizePagination(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = s.config.DefaultPageSize
	}
	if limit > s.config.MaxPageSize {
		limit = s.config.MaxPageSize
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func strPtr(s string) *string {
	return &s
}

// UpdateVideoStatusInput holds input for updating video status
type UpdateVideoStatusInput struct {
	VideoID      uuid.UUID
	Status       string
	ErrorMessage *string
}

// UpdateVideoStatus updates the processing status of a video (called by processing orchestrator)
func (s *VideoService) UpdateVideoStatus(ctx context.Context, input UpdateVideoStatusInput) error {
	// Get video
	video, err := s.videoRepo.GetByID(ctx, input.VideoID)
	if err != nil {
		return fmt.Errorf("failed to get video: %w", err)
	}
	if video == nil {
		return errutil.ErrVideoNotFound
	}
	if video.Status == input.Status {
		if input.Status == models.VideoStatusReady {
			if err := s.ensureReadyOutputsRegistered(ctx, input.VideoID); err != nil {
				return err
			}
		}
		return nil
	}

	// Update status (ready transition also sets published_at for feed ordering)
	if input.Status == models.VideoStatusReady {
		if err := s.ensureReadyOutputsRegistered(ctx, input.VideoID); err != nil {
			return err
		}
		if err := s.videoRepo.UpdateStatusAndPublish(ctx, input.VideoID); err != nil {
			return fmt.Errorf("failed to publish video status: %w", err)
		}
	} else {
		if err := s.videoRepo.UpdateStatus(ctx, input.VideoID, input.Status); err != nil {
			return fmt.Errorf("failed to update video status: %w", err)
		}
	}

	// If there's an error message, log it (could also store in a processing_errors table)
	s.afterVideoStatusPersisted(ctx, video, input.Status, input.ErrorMessage, true)
	return nil
}

func (s *VideoService) syncContentProjection(ctx context.Context, video *models.Video) error {
	if s.contentClient == nil || video == nil {
		return nil
	}

	heroMedia := s.buildHeroMediaSnapshot(ctx, video)
	req := &contentv1.UpsertHeroMediaRequest{
		ContentId: video.ContentID.String(),
		CreatorId: video.UserID.String(),
		HeroMedia: heroMedia,
	}
	return s.contentClient.UpsertHeroMedia(ctx, req)
}

func (s *VideoService) buildHeroMediaSnapshot(ctx context.Context, video *models.Video) *contentv1.HeroMedia {
	hero := &contentv1.HeroMedia{
		MediaAssetId:     video.ID.String(),
		ProcessingStatus: video.Status,
	}

	files, err := s.videoFileRepo.GetByVideoID(ctx, video.ID)
	if err != nil {
		return hero
	}
	for _, file := range files {
		if file == nil || file.ProcessingStatus != models.ProcessingStatusCompleted {
			continue
		}
		url := s.GetCDNURL(file.S3Key, "")
		switch file.FileType {
		case models.FileTypeThumbnail:
			if hero.ThumbnailUrl == "" {
				hero.ThumbnailUrl = url
			}
		case models.FileTypeHLS:
			lower := strings.ToLower(file.S3Key)
			isMaster := strings.HasSuffix(lower, "master.m3u8") || strings.HasSuffix(lower, "main.m3u8")
			if isMaster || hero.HlsUrl == "" {
				hero.HlsUrl = url
			}
		}
	}
	return hero
}

// AddVideoFileInput holds input for adding a video file
type AddVideoFileInput struct {
	VideoID    uuid.UUID
	FileType   string
	Quality    *string
	S3Bucket   string
	S3Key      string
	FileSize   int64
	DurationMs *int32
	Width      *int32
	Height     *int32
	Bitrate    *int64
}

// AddVideoFile registers a processed video file (called by vihi-video-worker)
func (s *VideoService) AddVideoFile(ctx context.Context, input AddVideoFileInput) (uuid.UUID, error) {
	// Verify video exists
	video, err := s.videoRepo.GetByID(ctx, input.VideoID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("failed to get video: %w", err)
	}
	if video == nil {
		return uuid.Nil, errutil.ErrVideoNotFound
	}

	// Create video file record
	videoFile := &models.VideoFile{
		ID:               uuid.New(),
		VideoID:          input.VideoID,
		FileType:         input.FileType,
		Quality:          input.Quality,
		S3Bucket:         input.S3Bucket,
		S3Key:            input.S3Key,
		ProcessingStatus: models.ProcessingStatusCompleted,
	}

	if input.FileSize > 0 {
		videoFile.FileSize = &input.FileSize
	}
	// Note: VideoFile model doesn't have DurationMs field
	// Duration is stored at video level, not file level
	if input.Width != nil {
		videoFile.Width = input.Width
	}
	if input.Height != nil {
		videoFile.Height = input.Height
	}
	if input.Bitrate != nil {
		videoFile.Bitrate = input.Bitrate
	}

	// Save to database
	if err := s.videoFileRepo.CreateOrUpdate(ctx, videoFile); err != nil {
		return uuid.Nil, fmt.Errorf("failed to create video file: %w", err)
	}

	slog.Info("Video file registered",
		"video_id", input.VideoID,
		"file_type", input.FileType,
		"quality", input.Quality,
		"file_id", videoFile.ID)

	return videoFile.ID, nil
}

// BatchAddVideoFilesInput holds input for batch adding video files
type BatchAddVideoFilesInput struct {
	VideoID uuid.UUID
	Files   []AddVideoFileInput
}

// BatchAddVideoFiles registers multiple processed video files in a transaction
func (s *VideoService) BatchAddVideoFiles(ctx context.Context, input BatchAddVideoFilesInput) (int, error) {
	// Verify video exists
	video, err := s.videoRepo.GetByID(ctx, input.VideoID)
	if err != nil {
		return 0, fmt.Errorf("failed to get video: %w", err)
	}
	if video == nil {
		return 0, errutil.ErrVideoNotFound
	}
	if len(input.Files) == 0 {
		return 0, errutil.NewInvalidArgumentError("files are required")
	}
	if !addVideoInputsContainMasterManifest(input.Files) {
		return 0, errutil.NewFailedPreconditionError("ready outputs missing required hls manifest")
	}
	subtitleAudio, hasSubtitleAudio := findSubtitleAudioInput(input.Files, video.UserID.String(), input.VideoID.String())

	tx, err := s.videoRepo.DB().BeginTxx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin batch add files transaction: %w", err)
	}
	defer tx.Rollback()

	filesAdded := 0
	for _, fileInput := range input.Files {
		fileInput.VideoID = input.VideoID
		videoFile := buildVideoFileFromInput(fileInput)
		if err := s.videoFileRepo.CreateOrUpdateTx(ctx, tx, videoFile); err != nil {
			return filesAdded, fmt.Errorf("upsert video file %s/%s: %w", fileInput.FileType, fileInput.S3Key, err)
		}
		filesAdded++
	}
	transitionedToReady := video.Status != models.VideoStatusReady
	if transitionedToReady {
		if err := s.videoRepo.UpdateStatusAndPublishTx(ctx, tx, input.VideoID); err != nil {
			return filesAdded, fmt.Errorf("mark video ready: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return filesAdded, fmt.Errorf("commit batch add files transaction: %w", err)
	}

	if transitionedToReady {
		s.afterVideoStatusPersisted(ctx, video, models.VideoStatusReady, nil, true)
	} else {
		s.afterVideoStatusPersisted(ctx, video, models.VideoStatusReady, nil, false)
	}
	if hasSubtitleAudio {
		s.publishSubtitleRequest(ctx, video, subtitleAudio.S3Bucket, subtitleAudio.S3Key)
	}

	slog.Info("Batch video files registered",
		"video_id", input.VideoID,
		"files_added", filesAdded,
		"files_total", len(input.Files))

	return filesAdded, nil
}

func buildVideoFileFromInput(input AddVideoFileInput) *models.VideoFile {
	videoFile := &models.VideoFile{
		ID:               uuid.New(),
		VideoID:          input.VideoID,
		FileType:         input.FileType,
		Quality:          input.Quality,
		S3Bucket:         input.S3Bucket,
		S3Key:            input.S3Key,
		ProcessingStatus: models.ProcessingStatusCompleted,
	}
	if input.FileSize > 0 {
		videoFile.FileSize = &input.FileSize
	}
	if input.Width != nil {
		videoFile.Width = input.Width
	}
	if input.Height != nil {
		videoFile.Height = input.Height
	}
	if input.Bitrate != nil {
		videoFile.Bitrate = input.Bitrate
	}
	return videoFile
}

func addVideoInputsContainMasterManifest(files []AddVideoFileInput) bool {
	for _, file := range files {
		if file.FileType != models.FileTypeHLS {
			continue
		}
		lowerKey := strings.ToLower(strings.TrimSpace(file.S3Key))
		if strings.HasSuffix(lowerKey, "/master.m3u8") || strings.HasSuffix(lowerKey, "/main.m3u8") {
			return true
		}
	}
	return false
}

func findSubtitleAudioInput(files []AddVideoFileInput, userID, videoID string) (AddVideoFileInput, bool) {
	for _, file := range files {
		if file.FileType != models.FileTypeAudio {
			continue
		}
		if strings.TrimSpace(file.S3Bucket) == "" {
			continue
		}
		if isSubtitleSpeechAudioKey(file.S3Key, userID, videoID) {
			return file, true
		}
	}
	return AddVideoFileInput{}, false
}

func isSubtitleSpeechAudioKey(key, userID, videoID string) bool {
	parts := strings.Split(strings.TrimSpace(key), "/")
	if len(parts) != 5 {
		return false
	}
	return strings.EqualFold(parts[0], "videos") &&
		strings.EqualFold(parts[1], strings.TrimSpace(userID)) &&
		strings.EqualFold(parts[2], strings.TrimSpace(videoID)) &&
		strings.EqualFold(parts[3], "audio") &&
		strings.EqualFold(parts[4], "speech.flac")
}

func (s *VideoService) ensureReadyOutputsRegistered(ctx context.Context, videoID uuid.UUID) error {
	files, err := s.videoFileRepo.GetReadyFiles(ctx, videoID)
	if err != nil {
		return fmt.Errorf("load ready files: %w", err)
	}
	if !readyFilesContainMasterManifest(files) {
		return errutil.NewFailedPreconditionError("ready outputs missing required hls manifest")
	}
	return nil
}

func readyFilesContainMasterManifest(files []*models.VideoFile) bool {
	for _, file := range files {
		if file == nil || file.FileType != models.FileTypeHLS || file.ProcessingStatus != models.ProcessingStatusCompleted {
			continue
		}
		lowerKey := strings.ToLower(strings.TrimSpace(file.S3Key))
		if strings.HasSuffix(lowerKey, "/master.m3u8") || strings.HasSuffix(lowerKey, "/main.m3u8") {
			return true
		}
	}
	return false
}

func (s *VideoService) afterVideoStatusPersisted(
	ctx context.Context,
	video *models.Video,
	newStatus string,
	errorMessage *string,
	statusChanged bool,
) {
	if video == nil {
		return
	}

	if errorMessage != nil {
		slog.Error("Video processing failed",
			"video_id", video.ID,
			"error", *errorMessage)
	}

	cacheKey := fmt.Sprintf("%s:video:%s", s.config.RedisKeyPrefix, video.ID.String())
	if err := s.redis.Del(ctx, cacheKey).Err(); err != nil {
		slog.Warn("Failed to invalidate video cache",
			"video_id", video.ID,
			"error", err)
	}

	if statusChanged {
		switch newStatus {
		case models.VideoStatusReady:
			if err := s.natsPublisher.PublishVideoProcessingCompleted(ctx, natspkg.VideoProcessingCompletedEvent{
				VideoID: video.ID,
				UserID:  video.UserID,
				JobID:   uuid.Nil,
			}); err != nil {
				slog.Warn("Failed to publish processing completed event",
					"video_id", video.ID,
					"error", err)
			}
		case models.VideoStatusFailed:
			errorMsg := ""
			if errorMessage != nil {
				errorMsg = *errorMessage
			}
			if err := s.natsPublisher.PublishVideoProcessingFailed(ctx, natspkg.VideoProcessingFailedEvent{
				VideoID:    video.ID,
				UserID:     video.UserID,
				JobID:      uuid.Nil,
				Error:      errorMsg,
				RetryCount: 0,
			}); err != nil {
				slog.Warn("Failed to publish processing failed event",
					"video_id", video.ID,
					"error", err)
			}
		}
	}

	video.Status = newStatus
	if err := s.syncContentProjection(ctx, video); err != nil {
		slog.Warn("Failed to sync content after status update",
			"video_id", video.ID,
			"status", newStatus,
			"error", err)
	}
}

// GetMediaCDNDomain returns the configured media CDN domain
func (s *VideoService) GetMediaCDNDomain() string {
	return s.config.MediaCDNDomain
}

// GetMediaCookieDomain returns the cookie domain for cross-subdomain auth (e.g. .vihi.now)
func (s *VideoService) GetMediaCookieDomain() string {
	return s.config.MediaCookieDomain
}

// Ensure io.Reader is used (for compile-time check)
var _ io.Reader = (*bytes.Reader)(nil)

// Ensure strings is used
var _ = strings.Join
