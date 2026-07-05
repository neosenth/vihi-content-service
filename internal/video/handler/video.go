package handler

import (
	"context"
	"encoding/json"
	"fmt"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"git.xsenth.com/neosenth/vihi-content-service/internal/video/models"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/pkg/errutil"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/service"

	commonv1 "git.xsenth.com/neosenth/vihi-gen-go/common/v1"
	videov1 "git.xsenth.com/neosenth/vihi-gen-go/video/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/video/v1/videov1connect"
)

// VideoServiceHandler implements the VideoService RPC handlers
type VideoServiceHandler struct {
	videoService *service.VideoService
	cdnDomain    string
	cookieDomain string
}

// NewVideoServiceHandler creates a new video service handler
func NewVideoServiceHandler(videoService *service.VideoService) *VideoServiceHandler {
	return &VideoServiceHandler{
		videoService: videoService,
		cdnDomain:    videoService.GetMediaCDNDomain(),
		cookieDomain: videoService.GetMediaCookieDomain(),
	}
}

// Ensure we implement the interface
var _ videov1connect.VideoServiceHandler = (*VideoServiceHandler)(nil)

// getUserIDFromContext extracts the user ID from the request context
// This should be set by the auth middleware
func getUserIDFromContext(ctx context.Context) (uuid.UUID, error) {
	// The auth middleware should set this header
	userIDStr := ""
	if md, ok := ctx.Value("user_id").(string); ok {
		userIDStr = md
	}

	if userIDStr == "" {
		return uuid.Nil, errutil.ErrUnauthorized
	}

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return uuid.Nil, errutil.ErrUnauthorized
	}

	return userID, nil
}

// optionalUserIDFromContext extracts the user ID if present, but doesn't require it
func optionalUserIDFromContext(ctx context.Context) *uuid.UUID {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil
	}
	return &userID
}

// InitiateVideoUpload initiates a video upload and returns presigned URLs
func (h *VideoServiceHandler) InitiateVideoUpload(
	ctx context.Context,
	req *connect.Request[videov1.InitiateVideoUploadRequest],
) (*connect.Response[videov1.InitiateVideoUploadResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	// Build input
	input := service.InitiateVideoUploadInput{
		UserID:      userID,
		Filename:    req.Msg.GetFilename(),
		FileSize:    req.Msg.GetFileSize(),
		ContentType: req.Msg.GetContentType(),
	}
	if req.Msg.GetContentId() == "" {
		return nil, errutil.NewInvalidArgumentError("content_id is required")
	}
	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}
	input.ContentID = contentID
	if req.Msg.SoundId != nil {
		soundID, err := uuid.Parse(*req.Msg.SoundId)
		if err == nil {
			input.SoundID = &soundID
		}
	}
	if req.Msg.SoundStartMs != nil {
		input.SoundStartMs = req.Msg.SoundStartMs
	}

	output, err := h.videoService.InitiateVideoUpload(ctx, input)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	// Build response
	resp := &videov1.InitiateVideoUploadResponse{
		VideoId:     output.VideoID.String(),
		ContentId:   output.ContentID.String(),
		UploadUrl:   output.UploadURL,
		UploadId:    output.UploadID,
		Headers:     output.Headers,
		ExpiresAt:   output.ExpiresAt.Unix(),
		IsMultipart: output.IsMultipart,
	}

	if output.IsMultipart {
		resp.Parts = make([]*videov1.UploadPart, len(output.Parts))
		for i, p := range output.Parts {
			resp.Parts[i] = &videov1.UploadPart{
				PartNumber: p.PartNumber,
				UploadUrl:  p.UploadURL,
				StartByte:  p.StartByte,
				EndByte:    p.EndByte,
			}
		}
	}

	return connect.NewResponse(resp), nil
}

// ConfirmVideoUpload confirms that a video was uploaded
func (h *VideoServiceHandler) ConfirmVideoUpload(
	ctx context.Context,
	req *connect.Request[videov1.ConfirmVideoUploadRequest],
) (*connect.Response[videov1.ConfirmVideoUploadResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	videoID, err := uuid.Parse(req.Msg.GetVideoId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid video_id")
	}

	// Build parts
	parts := make([]service.CompletedPart, len(req.Msg.GetParts()))
	for i, p := range req.Msg.GetParts() {
		parts[i] = service.CompletedPart{
			PartNumber: p.GetPartNumber(),
			ETag:       p.GetEtag(),
		}
	}

	input := service.ConfirmVideoUploadInput{
		VideoID: videoID,
		UserID:  userID,
		ETag:    req.Msg.GetEtag(),
		Parts:   parts,
	}

	output, err := h.videoService.ConfirmVideoUpload(ctx, input)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	resp := &videov1.ConfirmVideoUploadResponse{
		Video:           videoToProto(output.Video, h.cdnDomain),
		ProcessingJobId: output.ProcessingJobID,
	}

	return connect.NewResponse(resp), nil
}

// CancelUpload cancels an in-progress upload
func (h *VideoServiceHandler) CancelUpload(
	ctx context.Context,
	req *connect.Request[videov1.CancelUploadRequest],
) (*connect.Response[videov1.CancelUploadResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	videoID, err := uuid.Parse(req.Msg.GetVideoId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid video_id")
	}

	if err := h.videoService.CancelUpload(ctx, videoID, userID); err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&videov1.CancelUploadResponse{
		Success: true,
	}), nil
}

// UploadVideoDirect handles direct video upload (fallback)
func (h *VideoServiceHandler) UploadVideoDirect(
	ctx context.Context,
	req *connect.Request[videov1.UploadVideoDirectRequest],
) (*connect.Response[videov1.UploadVideoDirectResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	input := service.UploadVideoDirectInput{
		UserID:      userID,
		VideoData:   req.Msg.GetVideoData(),
		Filename:    req.Msg.GetFilename(),
		ContentType: req.Msg.GetContentType(),
	}
	if req.Msg.GetContentId() == "" {
		return nil, errutil.NewInvalidArgumentError("content_id is required")
	}
	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}
	input.ContentID = contentID
	if req.Msg.SoundId != nil {
		soundID, err := uuid.Parse(*req.Msg.SoundId)
		if err == nil {
			input.SoundID = &soundID
		}
	}
	if req.Msg.SoundStartMs != nil {
		input.SoundStartMs = req.Msg.SoundStartMs
	}

	output, err := h.videoService.UploadVideoDirect(ctx, input)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	resp := &videov1.UploadVideoDirectResponse{
		Video:           videoToProto(output.Video, h.cdnDomain),
		ProcessingJobId: output.ProcessingJobID,
	}

	return connect.NewResponse(resp), nil
}

// InitiateThumbnailUpload initiates a thumbnail upload
func (h *VideoServiceHandler) InitiateThumbnailUpload(
	ctx context.Context,
	req *connect.Request[videov1.InitiateThumbnailUploadRequest],
) (*connect.Response[videov1.InitiateThumbnailUploadResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	videoID, err := uuid.Parse(req.Msg.GetVideoId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid video_id")
	}

	input := service.InitiateThumbnailUploadInput{
		VideoID:     videoID,
		UserID:      userID,
		Filename:    req.Msg.GetFilename(),
		FileSize:    req.Msg.GetFileSize(),
		ContentType: req.Msg.GetContentType(),
	}

	output, err := h.videoService.InitiateThumbnailUpload(ctx, input)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	resp := &videov1.InitiateThumbnailUploadResponse{
		UploadUrl: output.UploadURL,
		Headers:   output.Headers,
		ExpiresAt: output.ExpiresAt.Unix(),
	}

	return connect.NewResponse(resp), nil
}

// ConfirmThumbnailUpload confirms a thumbnail upload
func (h *VideoServiceHandler) ConfirmThumbnailUpload(
	ctx context.Context,
	req *connect.Request[videov1.ConfirmThumbnailUploadRequest],
) (*connect.Response[videov1.ConfirmThumbnailUploadResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	videoID, err := uuid.Parse(req.Msg.GetVideoId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid video_id")
	}

	input := service.ConfirmThumbnailUploadInput{
		VideoID: videoID,
		UserID:  userID,
		ETag:    req.Msg.GetEtag(),
	}

	video, err := h.videoService.ConfirmThumbnailUpload(ctx, input)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	resp := &videov1.ConfirmThumbnailUploadResponse{
		Video: videoToProto(video, h.cdnDomain),
	}

	return connect.NewResponse(resp), nil
}

// UploadThumbnailDirect handles direct thumbnail upload (fallback)
func (h *VideoServiceHandler) UploadThumbnailDirect(
	ctx context.Context,
	req *connect.Request[videov1.UploadThumbnailDirectRequest],
) (*connect.Response[videov1.UploadThumbnailDirectResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	videoID, err := uuid.Parse(req.Msg.GetVideoId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid video_id")
	}

	input := service.UploadThumbnailDirectInput{
		VideoID:       videoID,
		UserID:        userID,
		ThumbnailData: req.Msg.GetThumbnailData(),
		Filename:      req.Msg.GetFilename(),
		ContentType:   req.Msg.GetContentType(),
	}

	video, err := h.videoService.UploadThumbnailDirect(ctx, input)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	resp := &videov1.UploadThumbnailDirectResponse{
		Video: videoToProto(video, h.cdnDomain),
	}

	return connect.NewResponse(resp), nil
}

// GetVideo retrieves a video by ID
func (h *VideoServiceHandler) GetVideo(
	ctx context.Context,
	req *connect.Request[videov1.GetVideoRequest],
) (*connect.Response[videov1.GetVideoResponse], error) {
	videoID, err := uuid.Parse(req.Msg.GetId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid video id")
	}

	userID := optionalUserIDFromContext(ctx)

	video, err := h.videoService.GetVideoByID(ctx, videoID, userID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	resp := &videov1.GetVideoResponse{
		Video: videoToProto(video, h.cdnDomain),
	}

	return connect.NewResponse(resp), nil
}

// GetSound retrieves a sound by ID
func (h *VideoServiceHandler) GetSound(
	ctx context.Context,
	req *connect.Request[videov1.GetSoundRequest],
) (*connect.Response[videov1.GetSoundResponse], error) {
	soundID, err := uuid.Parse(req.Msg.GetId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid sound id")
	}

	sound, err := h.videoService.GetSound(ctx, soundID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	resp := &videov1.GetSoundResponse{
		Sound: soundToProto(sound),
	}

	return connect.NewResponse(resp), nil
}

// GetVideosBySound retrieves videos using a specific sound
func (h *VideoServiceHandler) GetVideosBySound(
	ctx context.Context,
	req *connect.Request[videov1.GetVideosBySoundRequest],
) (*connect.Response[videov1.GetVideosBySoundResponse], error) {
	soundID, err := uuid.Parse(req.Msg.GetSoundId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid sound_id")
	}

	limit, offset := paginationFromRequest(req.Msg.GetPagination())

	sound, videos, total, err := h.videoService.GetVideosBySound(ctx, soundID, limit, offset)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	resp := &videov1.GetVideosBySoundResponse{
		Sound:      soundToProto(sound),
		Videos:     videosToProto(videos, h.cdnDomain),
		Pagination: paginationResponse(limit, offset, total),
	}

	return connect.NewResponse(resp), nil
}

// GetTrendingSounds retrieves trending sounds
func (h *VideoServiceHandler) GetTrendingSounds(
	ctx context.Context,
	req *connect.Request[videov1.GetTrendingSoundsRequest],
) (*connect.Response[videov1.GetTrendingSoundsResponse], error) {
	sounds, err := h.videoService.GetTrendingSounds(ctx, int(req.Msg.GetLimit()))
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	resp := &videov1.GetTrendingSoundsResponse{
		Sounds: soundsToProto(sounds),
	}

	return connect.NewResponse(resp), nil
}

// SearchSounds searches sounds
func (h *VideoServiceHandler) SearchSounds(
	ctx context.Context,
	req *connect.Request[videov1.SearchSoundsRequest],
) (*connect.Response[videov1.SearchSoundsResponse], error) {
	limit, offset := paginationFromRequest(req.Msg.GetPagination())

	sounds, total, err := h.videoService.SearchSounds(ctx, req.Msg.GetQuery(), limit, offset)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	resp := &videov1.SearchSoundsResponse{
		Sounds:     soundsToProto(sounds),
		Pagination: paginationResponse(limit, offset, total),
	}

	return connect.NewResponse(resp), nil
}

// GetProcessingStatus retrieves processing status
func (h *VideoServiceHandler) GetProcessingStatus(
	ctx context.Context,
	req *connect.Request[videov1.GetProcessingStatusRequest],
) (*connect.Response[videov1.GetProcessingStatusResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	videoID, err := uuid.Parse(req.Msg.GetVideoId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid video_id")
	}

	status, err := h.videoService.GetProcessingStatus(ctx, videoID, userID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	resp := &videov1.GetProcessingStatusResponse{
		VideoId:      status.VideoID.String(),
		Status:       processingStatusToProto(status.Status),
		Progress:     status.Progress,
		ErrorMessage: status.ErrorMessage,
		Files:        videoFilesToProto(status.Files),
		StartedAt:    status.StartedAt.Unix(),
	}

	if status.CompletedAt != nil {
		resp.CompletedAt = status.CompletedAt.Unix()
	}

	return connect.NewResponse(resp), nil
}

// GetPlaybackURLs retrieves playback URLs
func (h *VideoServiceHandler) GetPlaybackURLs(
	ctx context.Context,
	req *connect.Request[videov1.GetPlaybackURLsRequest],
) (*connect.Response[videov1.GetPlaybackURLsResponse], error) {
	videoID, err := uuid.Parse(req.Msg.GetVideoId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid video_id")
	}

	userID := optionalUserIDFromContext(ctx)

	urls, err := h.videoService.GetPlaybackURLs(ctx, videoID, userID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	resp := &videov1.GetPlaybackURLsResponse{
		VideoId:             urls.VideoID.String(),
		HlsUrl:              urls.HlsUrl,
		ThumbnailUrl:        urls.ThumbnailUrl,
		SourceCaptionLocale: urls.SourceCaptionLocale,
	}
	for _, track := range urls.CaptionTracks {
		resp.CaptionTracks = append(resp.CaptionTracks, &videov1.CaptionTrack{
			Locale:   track.Locale,
			IsSource: track.IsSource,
			Url:      track.URL,
			Format:   track.Format,
			Status:   track.Status,
		})
	}

	// Set cookie for HLS playback if token is present (auth via Cookie; no token in URL)
	if urls.Token != "" {
		res := connect.NewResponse(resp)
		// Domain for cross-subdomain (e.g. media.vihi.now)
		cookie := fmt.Sprintf("vihi_media_token=%s; Path=/; Max-Age=21600; Secure; SameSite=None; Domain=%s", urls.Token, h.cookieDomain)
		res.Header().Set("Set-Cookie", cookie)
		return res, nil
	}

	return connect.NewResponse(resp), nil
}

// Helper functions for proto conversion

func videoToProto(v *models.Video, cdnDomain string) *videov1.Video {
	if v == nil {
		return nil
	}

	// Engagement stats (view_count, like_count, etc.) moved to interaction service; not set on Video proto.
	proto := &videov1.Video{
		Id:        v.ID.String(),
		ContentId: v.ContentID.String(),
		UserId:    v.UserID.String(),
		Status:    statusToProto(v.Status),
		CreatedAt: v.CreatedAt.Unix(),
		UpdatedAt: v.UpdatedAt.Unix(),
	}

	// Add metadata_json if metadata is present
	if len(v.Metadata) > 0 {
		if jsonData, err := json.Marshal(v.Metadata); err == nil {
			proto.MetadataJson = string(jsonData)
		}
	}

	if v.DurationMs != nil {
		proto.DurationMs = *v.DurationMs
	}
	if v.PublishedAt != nil {
		proto.PublishedAt = v.PublishedAt.Unix()
	}

	// Set URLs from files
	// Use CDN domain for URLs
	baseURL := fmt.Sprintf("https://%s", cdnDomain)
	if cdnDomain == "" {
		// Fallback for local development or if not configured
		baseURL = ""
	}

	// Helper to generate URL
	generateURL := func(key string) string {
		if baseURL == "" {
			// Fallback logic if needed, but ideally we should always have a CDN domain or use a local S3 endpoint
			return fmt.Sprintf("https://s3.amazonaws.com/%s", key) // Broken fallback but compatible with old behavior
		}
		return fmt.Sprintf("%s/%s", baseURL, key)
	}

	// Find thumbnail
	for _, f := range v.Files {
		if f.FileType == models.FileTypeThumbnail {
			proto.ThumbnailUrl = generateURL(f.S3Key)
			break
		}
	}

	// Set sound if available
	if v.Sound != nil {
		proto.Sound = soundToProto(v.Sound)
	}

	return proto
}

func videosToProto(videos []*models.Video, cdnDomain string) []*videov1.Video {
	result := make([]*videov1.Video, len(videos))
	for i, v := range videos {
		result[i] = videoToProto(v, cdnDomain)
	}
	return result
}

func soundToProto(s *models.Sound) *videov1.Sound {
	if s == nil {
		return nil
	}

	proto := &videov1.Sound{
		Id:         s.ID.String(),
		Title:      s.Title,
		AudioUrl:   s.GetAudioURL(),
		UseCount:   s.UseCount,
		IsOriginal: s.IsOriginal,
		CoverUrl:   s.GetCoverURL(),
		CreatedAt:  s.CreatedAt.Unix(),
	}

	if s.Artist != nil {
		proto.Artist = *s.Artist
	}
	if s.OriginalVideoID != nil {
		proto.OriginalVideoId = s.OriginalVideoID.String()
	}
	if s.DurationMs != nil {
		proto.DurationMs = *s.DurationMs
	}

	return proto
}

func soundsToProto(sounds []*models.Sound) []*videov1.Sound {
	result := make([]*videov1.Sound, len(sounds))
	for i, s := range sounds {
		result[i] = soundToProto(s)
	}
	return result
}

func videoFilesToProto(files []*models.VideoFile) []*videov1.VideoFile {
	result := make([]*videov1.VideoFile, len(files))
	for i, f := range files {
		result[i] = &videov1.VideoFile{
			Id:               f.ID.String(),
			VideoId:          f.VideoID.String(),
			FileType:         f.FileType,
			S3Bucket:         f.S3Bucket,
			S3Key:            f.S3Key,
			ProcessingStatus: f.ProcessingStatus,
			CreatedAt:        f.CreatedAt.Unix(),
		}
		if f.Quality != nil {
			result[i].Quality = *f.Quality
		}
		if f.FileSize != nil {
			result[i].FileSize = *f.FileSize
		}
		if f.MimeType != nil {
			result[i].MimeType = *f.MimeType
		}
		if f.Width != nil {
			result[i].Width = *f.Width
		}
		if f.Height != nil {
			result[i].Height = *f.Height
		}
	}
	return result
}

func statusToProto(status string) videov1.VideoStatus {
	switch status {
	case models.VideoStatusPending:
		return videov1.VideoStatus_VIDEO_STATUS_PENDING
	case models.VideoStatusUploading:
		return videov1.VideoStatus_VIDEO_STATUS_UPLOADING
	case models.VideoStatusProcessing:
		return videov1.VideoStatus_VIDEO_STATUS_PROCESSING
	case models.VideoStatusReady:
		return videov1.VideoStatus_VIDEO_STATUS_READY
	case models.VideoStatusFailed:
		return videov1.VideoStatus_VIDEO_STATUS_FAILED
	case models.VideoStatusDeleted:
		return videov1.VideoStatus_VIDEO_STATUS_DELETED
	default:
		return videov1.VideoStatus_VIDEO_STATUS_UNSPECIFIED
	}
}

func statusFromProto(status videov1.VideoStatus) string {
	switch status {
	case videov1.VideoStatus_VIDEO_STATUS_PENDING:
		return models.VideoStatusPending
	case videov1.VideoStatus_VIDEO_STATUS_UPLOADING:
		return models.VideoStatusUploading
	case videov1.VideoStatus_VIDEO_STATUS_PROCESSING:
		return models.VideoStatusProcessing
	case videov1.VideoStatus_VIDEO_STATUS_READY:
		return models.VideoStatusReady
	case videov1.VideoStatus_VIDEO_STATUS_FAILED:
		return models.VideoStatusFailed
	case videov1.VideoStatus_VIDEO_STATUS_DELETED:
		return models.VideoStatusDeleted
	default:
		return ""
	}
}

func processingStatusToProto(status string) videov1.ProcessingStatus {
	switch status {
	case "queued":
		return videov1.ProcessingStatus_PROCESSING_STATUS_QUEUED
	case "processing":
		return videov1.ProcessingStatus_PROCESSING_STATUS_PROCESSING
	case "completed":
		return videov1.ProcessingStatus_PROCESSING_STATUS_COMPLETED
	case "failed":
		return videov1.ProcessingStatus_PROCESSING_STATUS_FAILED
	default:
		return videov1.ProcessingStatus_PROCESSING_STATUS_UNSPECIFIED
	}
}

func paginationFromRequest(p *commonv1.PaginationRequest) (int, int) {
	if p == nil {
		return 20, 0
	}
	limit := int(p.GetPageSize())
	if limit <= 0 {
		limit = 20
	}
	offset := int((p.GetPage() - 1) * int32(limit))
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func paginationResponse(limit, offset int, total int64) *commonv1.PaginationResponse {
	page := int32(1)
	if limit > 0 {
		page = int32(offset/limit) + 1
	}
	totalPages := int32(1)
	if limit > 0 && total > 0 {
		totalPages = int32((total + int64(limit) - 1) / int64(limit))
	}

	return &commonv1.PaginationResponse{
		TotalItems:  total,
		Page:        page,
		PageSize:    int32(limit),
		TotalPages:  totalPages,
		HasNext:     int64(page) < int64(totalPages),
		HasPrevious: page > 1,
	}
}

// Suppress unused import warning
var _ = fmt.Sprintf
