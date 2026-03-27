package handler

import (
	"context"
	"errors"
	"net/http"

	"connectrpc.com/connect"
	commonv1 "git.xsenth.com/neosenth/vihi-gen-go/common/v1"
	contentv1 "git.xsenth.com/neosenth/vihi-gen-go/content/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/content/v1/contentv1connect"
	"git.xsenth.com/neosenth/vihi-content-service/internal/middleware"
	"git.xsenth.com/neosenth/vihi-content-service/internal/models"
	"git.xsenth.com/neosenth/vihi-content-service/internal/service"
)

const (
	ContentServiceName         = "content.v1.ContentService"
	InternalContentServiceName = "content.v1.InternalContentService"
)

type Handler struct {
	svc *service.ContentService
}

func NewHandler(svc *service.ContentService) *Handler {
	return &Handler{svc: svc}
}

var _ contentv1connect.ContentServiceHandler = (*Handler)(nil)
var _ contentv1connect.InternalContentServiceHandler = (*Handler)(nil)

func (h *Handler) GetContent(ctx context.Context, req *connect.Request[contentv1.GetContentRequest]) (*connect.Response[contentv1.GetContentResponse], error) {
	item, err := h.svc.GetContent(ctx, req.Msg.GetContentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	if item.State != "live" {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("content not found"))
	}
	return connect.NewResponse(&contentv1.GetContentResponse{Content: modelToProto(item)}), nil
}

func (h *Handler) ListCreatorContent(ctx context.Context, req *connect.Request[contentv1.ListCreatorContentRequest]) (*connect.Response[contentv1.ListCreatorContentResponse], error) {
	page := int(req.Msg.GetPagination().GetPage())
	pageSize := int(req.Msg.GetPagination().GetPageSize())
	contentType := ""
	if req.Msg.ContentTypeFilter != nil {
		switch *req.Msg.ContentTypeFilter {
		case contentv1.ContentType_CONTENT_TYPE_JOB_POST:
			contentType = "job_post"
		case contentv1.ContentType_CONTENT_TYPE_VIDEO_POST:
			contentType = "video_post"
		}
	}
	items, total, err := h.svc.ListCreatorContent(ctx, req.Msg.GetCreatorId(), contentType, page, pageSize)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	respItems := make([]*contentv1.Content, 0, len(items))
	for _, item := range items {
		respItems = append(respItems, modelToProto(item))
	}
	return connect.NewResponse(&contentv1.ListCreatorContentResponse{
		Items: respItems,
		Pagination: &commonv1.PaginationResponse{
			Page:       int32(page),
			PageSize:   int32(pageSize),
			TotalItems: total,
		},
	}), nil
}

func (h *Handler) ArchiveContent(ctx context.Context, req *connect.Request[contentv1.ArchiveContentRequest]) (*connect.Response[contentv1.ArchiveContentResponse], error) {
	actorID := middleware.MustGetUserID(ctx)
	if actorID == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	item, err := h.svc.ArchiveContent(ctx, req.Msg.GetContentId(), actorID)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewResponse(&contentv1.ArchiveContentResponse{Content: modelToProto(item)}), nil
}

func (h *Handler) UpsertMediaBackedContent(ctx context.Context, req *connect.Request[contentv1.UpsertMediaBackedContentRequest]) (*connect.Response[contentv1.UpsertMediaBackedContentResponse], error) {
	item, err := h.svc.UpsertMediaBackedContent(ctx, req.Msg)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&contentv1.UpsertMediaBackedContentResponse{Content: modelToProto(item)}), nil
}

func (h *Handler) AttachJobExtension(ctx context.Context, req *connect.Request[contentv1.AttachJobExtensionRequest]) (*connect.Response[contentv1.AttachJobExtensionResponse], error) {
	item, err := h.svc.AttachJobExtension(ctx, req.Msg)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&contentv1.AttachJobExtensionResponse{Content: modelToProto(item)}), nil
}

func (h *Handler) BatchGetContentsByIds(ctx context.Context, req *connect.Request[contentv1.BatchGetContentsByIdsRequest]) (*connect.Response[contentv1.BatchGetContentsByIdsResponse], error) {
	items, err := h.svc.BatchGetContentsByIDs(ctx, req.Msg.GetContentIds())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	out := make([]*contentv1.Content, 0, len(items))
	for _, item := range items {
		out = append(out, modelToProto(item))
	}
	return connect.NewResponse(&contentv1.BatchGetContentsByIdsResponse{Items: out}), nil
}

func (h *Handler) BatchGetContentsByHeroMediaAssetIds(ctx context.Context, req *connect.Request[contentv1.BatchGetContentsByHeroMediaAssetIdsRequest]) (*connect.Response[contentv1.BatchGetContentsByHeroMediaAssetIdsResponse], error) {
	items, err := h.svc.BatchGetContentsByHeroMediaAssetIDs(ctx, req.Msg.GetMediaAssetIds())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	out := make([]*contentv1.Content, 0, len(items))
	for _, item := range items {
		out = append(out, modelToProto(item))
	}
	return connect.NewResponse(&contentv1.BatchGetContentsByHeroMediaAssetIdsResponse{Items: out}), nil
}

func (h *Handler) CanArchiveContent(ctx context.Context, req *connect.Request[contentv1.CanArchiveContentRequest]) (*connect.Response[contentv1.CanArchiveContentResponse], error) {
	allowed, reasonCode, message, err := h.svc.CanArchiveContent(ctx, req.Msg.GetContentId(), req.Msg.GetActorId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&contentv1.CanArchiveContentResponse{
		Allowed:    allowed,
		ReasonCode: reasonCode,
		Message:    message,
	}), nil
}

func modelToProto(item *models.Content) *contentv1.Content {
	if item == nil {
		return nil
	}
	resp := &contentv1.Content{
		ContentId:  item.ContentID,
		CreatorId:  item.CreatorID,
		ContentType: protoContentType(item.ContentType),
		State:      protoContentState(item.State),
		Visibility: protoContentVisibility(item.Visibility),
		HeroMedia: &contentv1.HeroMedia{
			MediaAssetId:    item.HeroMediaAssetID,
			HlsUrl:          item.HLSURL,
			ThumbnailUrl:    item.ThumbnailURL,
			Caption:         item.Caption,
			ProcessingStatus: item.ProcessingStatus,
		},
		CreatedAt: item.CreatedAt.Unix(),
		UpdatedAt: item.UpdatedAt.Unix(),
	}
	if item.ArchivedAt != nil {
		resp.ArchivedAt = item.ArchivedAt.Unix()
	}
	if item.TombstonedAt != nil {
		resp.TombstonedAt = item.TombstonedAt.Unix()
	}
	if item.JobID != nil {
		job := &contentv1.JobExtensionSummary{
			JobId:        *item.JobID,
			Title:        deref(item.JobTitle),
			Currency:     deref(item.Currency),
			EstimatedPrice: derefInt64(item.EstimatedPrice),
			AcceptedPrice:  derefInt64(item.AcceptedPrice),
			JobStatus:    deref(item.JobStatus),
			BidCount:     derefInt32(item.BidCount),
			Urgency:      deref(item.Urgency),
			LocationName: deref(item.LocationName),
		}
		resp.Job = job
	}
	return resp
}

func protoContentType(value string) contentv1.ContentType {
	switch value {
	case "job_post":
		return contentv1.ContentType_CONTENT_TYPE_JOB_POST
	default:
		return contentv1.ContentType_CONTENT_TYPE_VIDEO_POST
	}
}

func protoContentState(value string) contentv1.ContentState {
	switch value {
	case "live":
		return contentv1.ContentState_CONTENT_STATE_LIVE
	case "archived":
		return contentv1.ContentState_CONTENT_STATE_ARCHIVED
	case "tombstoned":
		return contentv1.ContentState_CONTENT_STATE_TOMBSTONED
	default:
		return contentv1.ContentState_CONTENT_STATE_DRAFT
	}
}

func protoContentVisibility(value string) contentv1.ContentVisibility {
	switch value {
	case "private":
		return contentv1.ContentVisibility_CONTENT_VISIBILITY_PRIVATE
	case "hidden":
		return contentv1.ContentVisibility_CONTENT_VISIBILITY_HIDDEN
	default:
		return contentv1.ContentVisibility_CONTENT_VISIBILITY_PUBLIC
	}
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func derefInt64(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func derefInt32(value *int32) int32 {
	if value == nil {
		return 0
	}
	return *value
}

func NewContentServiceHandler(handler *Handler, opts ...connect.HandlerOption) (string, http.Handler) {
	return contentv1connect.NewContentServiceHandler(handler, opts...)
}

func NewInternalContentServiceHandler(handler *Handler, opts ...connect.HandlerOption) (string, http.Handler) {
	return contentv1connect.NewInternalContentServiceHandler(handler, opts...)
}
