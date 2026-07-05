package handler

import (
	"context"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"git.xsenth.com/neosenth/vihi-content-service/internal/video/pkg/errutil"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/service"

	videov1 "git.xsenth.com/neosenth/vihi-gen-go/video/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/video/v1/videov1connect"
)

// InternalVideoServiceHandler implements the InternalVideoService RPC handlers
type InternalVideoServiceHandler struct {
	videoService *service.VideoService
}

// NewInternalVideoServiceHandler creates a new internal video service handler
func NewInternalVideoServiceHandler(videoService *service.VideoService) *InternalVideoServiceHandler {
	return &InternalVideoServiceHandler{
		videoService: videoService,
	}
}

// Ensure we implement the interface
var _ videov1connect.InternalVideoServiceHandler = (*InternalVideoServiceHandler)(nil)

// UpdateVideoStatus updates the processing status of a video (called by vihi-video-worker)
func (h *InternalVideoServiceHandler) UpdateVideoStatus(
	ctx context.Context,
	req *connect.Request[videov1.UpdateVideoStatusRequest],
) (*connect.Response[videov1.UpdateVideoStatusResponse], error) {
	// TODO: Add service-to-service authentication check
	// For now, we trust that this is only called by vihi-video-worker

	videoID, err := uuid.Parse(req.Msg.GetVideoId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid video_id")
	}

	// Convert proto status to string
	status := statusFromProto(req.Msg.GetStatus())
	if status == "" {
		return nil, errutil.NewInvalidArgumentError("invalid status")
	}

	input := service.UpdateVideoStatusInput{
		VideoID: videoID,
		Status:  status,
	}

	if req.Msg.ErrorMessage != nil {
		input.ErrorMessage = req.Msg.ErrorMessage
	}

	err = h.videoService.UpdateVideoStatus(ctx, input)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&videov1.UpdateVideoStatusResponse{
		Success: true,
	}), nil
}

// AddVideoFile registers a processed video file (called by vihi-video-worker)
func (h *InternalVideoServiceHandler) AddVideoFile(
	ctx context.Context,
	req *connect.Request[videov1.AddVideoFileRequest],
) (*connect.Response[videov1.AddVideoFileResponse], error) {
	// TODO: Add service-to-service authentication check

	videoID, err := uuid.Parse(req.Msg.GetVideoId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid video_id")
	}

	input := service.AddVideoFileInput{
		VideoID:  videoID,
		FileType: req.Msg.GetFileType(),
		S3Bucket: req.Msg.GetS3Bucket(),
		S3Key:    req.Msg.GetS3Key(),
		FileSize: req.Msg.GetFileSize(),
	}

	if req.Msg.Quality != nil {
		input.Quality = req.Msg.Quality
	}
	if req.Msg.DurationMs != nil {
		input.DurationMs = req.Msg.DurationMs
	}
	if req.Msg.Width != nil {
		input.Width = req.Msg.Width
	}
	if req.Msg.Height != nil {
		input.Height = req.Msg.Height
	}
	if req.Msg.Bitrate != nil {
		input.Bitrate = req.Msg.Bitrate
	}

	fileID, err := h.videoService.AddVideoFile(ctx, input)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&videov1.AddVideoFileResponse{
		Success: true,
		FileId:  fileID.String(),
	}), nil
}

// BatchAddVideoFiles finalizes processed outputs for a video in one atomic step.
// It upserts the processed files and marks the media asset ready only if the required
// playback manifest is present.
func (h *InternalVideoServiceHandler) BatchAddVideoFiles(
	ctx context.Context,
	req *connect.Request[videov1.BatchAddVideoFilesRequest],
) (*connect.Response[videov1.BatchAddVideoFilesResponse], error) {
	// TODO: Add service-to-service authentication check

	videoID, err := uuid.Parse(req.Msg.GetVideoId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid video_id")
	}

	// Convert proto files to service input
	files := make([]service.AddVideoFileInput, len(req.Msg.GetFiles()))
	for i, f := range req.Msg.GetFiles() {
		files[i] = service.AddVideoFileInput{
			VideoID:  videoID,
			FileType: f.GetFileType(),
			S3Bucket: f.GetS3Bucket(),
			S3Key:    f.GetS3Key(),
			FileSize: f.GetFileSize(),
		}
		if f.Quality != nil {
			files[i].Quality = f.Quality
		}
		if f.DurationMs != nil {
			files[i].DurationMs = f.DurationMs
		}
		if f.Width != nil {
			files[i].Width = f.Width
		}
		if f.Height != nil {
			files[i].Height = f.Height
		}
		if f.Bitrate != nil {
			files[i].Bitrate = f.Bitrate
		}
	}

	input := service.BatchAddVideoFilesInput{
		VideoID: videoID,
		Files:   files,
	}

	filesAdded, err := h.videoService.BatchAddVideoFiles(ctx, input)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&videov1.BatchAddVideoFilesResponse{
		Success:    true,
		FilesAdded: int32(filesAdded),
	}), nil
}

func (h *InternalVideoServiceHandler) RegisterCaptionTrack(
	ctx context.Context,
	req *connect.Request[videov1.RegisterCaptionTrackRequest],
) (*connect.Response[videov1.RegisterCaptionTrackResponse], error) {
	videoID, err := uuid.Parse(req.Msg.GetVideoId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid video_id")
	}
	trackID, err := h.videoService.RegisterCaptionTrack(ctx, service.RegisterCaptionTrackInput{
		VideoID:    videoID,
		Locale:     req.Msg.GetLocale(),
		IsSource:   req.Msg.GetIsSource(),
		FileFormat: req.Msg.GetFileFormat(),
		S3Bucket:   req.Msg.GetS3Bucket(),
		S3Key:      req.Msg.GetS3Key(),
		Status:     req.Msg.GetStatus(),
	})
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}
	return connect.NewResponse(&videov1.RegisterCaptionTrackResponse{
		Success:        true,
		CaptionTrackId: trackID.String(),
	}), nil
}
