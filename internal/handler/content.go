package handler

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"

	"connectrpc.com/connect"
	"git.xsenth.com/neosenth/vihi-content-service/internal/client"
	"git.xsenth.com/neosenth/vihi-content-service/internal/middleware"
	"git.xsenth.com/neosenth/vihi-content-service/internal/models"
	"git.xsenth.com/neosenth/vihi-content-service/internal/service"
	commonv1 "git.xsenth.com/neosenth/vihi-gen-go/common/v1"
	contentv1 "git.xsenth.com/neosenth/vihi-gen-go/content/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/content/v1/contentv1connect"
	gigv1 "git.xsenth.com/neosenth/vihi-gen-go/gig/v1"
)

const (
	ContentServiceName         = "content.v1.ContentService"
	InternalContentServiceName = "content.v1.InternalContentService"
)

type Handler struct {
	svc                *service.ContentService
	localizationClient *client.LocalizationClient
}

func NewHandler(svc *service.ContentService, localizationClient *client.LocalizationClient) *Handler {
	return &Handler{svc: svc, localizationClient: localizationClient}
}

var _ contentv1connect.ContentServiceHandler = (*Handler)(nil)
var _ contentv1connect.InternalContentServiceHandler = (*Handler)(nil)

func toContentMutationError(err error) error {
	var policyErr *service.PolicyError
	if errors.As(err, &policyErr) {
		if policyErr.ReasonCode == "not_owner" {
			return connect.NewError(connect.CodePermissionDenied, err)
		}
		if policyErr.ReasonCode == "not_found" {
			return connect.NewError(connect.CodeNotFound, err)
		}
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewError(connect.CodeInternal, err)
}

func (h *Handler) GetContent(ctx context.Context, req *connect.Request[contentv1.GetContentRequest]) (*connect.Response[contentv1.GetContentResponse], error) {
	item, err := h.svc.GetContent(ctx, req.Msg.GetContentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	requestingUserID := middleware.MustGetUserID(ctx)
	if blocked, blockErr := h.svc.IsBlocked(ctx, requestingUserID, item.CreatorID); blockErr != nil {
		return nil, connect.NewError(connect.CodeInternal, blockErr)
	} else if blocked {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("content not found"))
	}
	if item.State != "live" || item.Visibility != "public" {
		if requestingUserID == "" || requestingUserID != item.CreatorID {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("content not found"))
		}
	}
	return connect.NewResponse(&contentv1.GetContentResponse{Content: h.contentToProto(ctx, req.Msg.GetLocaleContext().GetLocale(), item)}), nil
}

func (h *Handler) BatchGetNotificationContentViews(
	ctx context.Context,
	req *connect.Request[contentv1.BatchGetNotificationContentViewsRequest],
) (*connect.Response[contentv1.BatchGetNotificationContentViewsResponse], error) {
	requestingUserID := middleware.MustGetUserID(ctx)
	items, err := h.svc.BatchGetNotificationContentViews(ctx, requestingUserID, req.Msg.GetContentIds())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&contentv1.BatchGetNotificationContentViewsResponse{
		Items: items,
	}), nil
}

func (h *Handler) CreateContentDraft(ctx context.Context, req *connect.Request[contentv1.CreateContentDraftRequest]) (*connect.Response[contentv1.CreateContentDraftResponse], error) {
	creatorID := middleware.MustGetUserID(ctx)
	if creatorID == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	item, err := h.svc.CreateContentDraft(ctx, creatorID, req.Msg)
	if err != nil {
		return nil, toContentMutationError(err)
	}
	return connect.NewResponse(&contentv1.CreateContentDraftResponse{Content: h.contentToProto(ctx, "", item)}), nil
}

func (h *Handler) UpdateContent(ctx context.Context, req *connect.Request[contentv1.UpdateContentRequest]) (*connect.Response[contentv1.UpdateContentResponse], error) {
	creatorID := middleware.MustGetUserID(ctx)
	if creatorID == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	item, err := h.svc.UpdateContent(ctx, creatorID, req.Msg)
	if err != nil {
		return nil, toContentMutationError(err)
	}
	return connect.NewResponse(&contentv1.UpdateContentResponse{Content: h.contentToProto(ctx, "", item)}), nil
}

func (h *Handler) PublishContent(ctx context.Context, req *connect.Request[contentv1.PublishContentRequest]) (*connect.Response[contentv1.PublishContentResponse], error) {
	creatorID := middleware.MustGetUserID(ctx)
	if creatorID == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	item, err := h.svc.PublishContent(ctx, req.Msg.GetContentId(), creatorID, middleware.TrustedGatewayPassiveRankGeo(req.Header()))
	if err != nil {
		return nil, toContentMutationError(err)
	}
	return connect.NewResponse(&contentv1.PublishContentResponse{Content: h.contentToProto(ctx, "", item)}), nil
}

func (h *Handler) ListCreatorContent(ctx context.Context, req *connect.Request[contentv1.ListCreatorContentRequest]) (*connect.Response[contentv1.ListCreatorContentResponse], error) {
	page := int(req.Msg.GetPagination().GetPage())
	pageSize := int(req.Msg.GetPagination().GetPageSize())
	contentType := ""
	if req.Msg.ContentTypeFilter != nil {
		switch *req.Msg.ContentTypeFilter {
		case contentv1.ContentType_CONTENT_TYPE_GIG_POST:
			contentType = "gig_post"
		case contentv1.ContentType_CONTENT_TYPE_VIDEO_POST:
			contentType = "video_post"
		}
	}
	requestingUserID := middleware.MustGetUserID(ctx)
	items, total, err := h.svc.ListCreatorContent(ctx, req.Msg.GetCreatorId(), requestingUserID, contentType, page, pageSize)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	respItems := h.contentsToProto(ctx, req.Msg.GetLocaleContext().GetLocale(), items)
	return connect.NewResponse(&contentv1.ListCreatorContentResponse{
		Items:      respItems,
		Pagination: paginationResponse(page, pageSize, total),
	}), nil
}

func (h *Handler) ArchiveContent(ctx context.Context, req *connect.Request[contentv1.ArchiveContentRequest]) (*connect.Response[contentv1.ArchiveContentResponse], error) {
	actorID := middleware.MustGetUserID(ctx)
	if actorID == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	item, err := h.svc.ArchiveContent(ctx, req.Msg.GetContentId(), actorID)
	if err != nil {
		return nil, toContentMutationError(err)
	}
	return connect.NewResponse(&contentv1.ArchiveContentResponse{Content: h.contentToProto(ctx, "", item)}), nil
}

func (h *Handler) UpsertHeroMedia(ctx context.Context, req *connect.Request[contentv1.UpsertHeroMediaRequest]) (*connect.Response[contentv1.UpsertHeroMediaResponse], error) {
	item, err := h.svc.UpsertHeroMedia(ctx, req.Msg)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&contentv1.UpsertHeroMediaResponse{Content: h.contentToProto(ctx, "", item)}), nil
}

func (h *Handler) AttachGigExtension(ctx context.Context, req *connect.Request[contentv1.AttachGigExtensionRequest]) (*connect.Response[contentv1.AttachGigExtensionResponse], error) {
	item, err := h.svc.AttachGigExtension(ctx, req.Msg)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&contentv1.AttachGigExtensionResponse{Content: h.contentToProto(ctx, "", item)}), nil
}

func (h *Handler) BatchGetContentsByIds(ctx context.Context, req *connect.Request[contentv1.BatchGetContentsByIdsRequest]) (*connect.Response[contentv1.BatchGetContentsByIdsResponse], error) {
	items, err := h.svc.BatchGetContentsByIDs(ctx, req.Msg.GetContentIds())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	out := h.contentsToProto(ctx, req.Msg.GetLocaleContext().GetLocale(), items)
	return connect.NewResponse(&contentv1.BatchGetContentsByIdsResponse{Items: out}), nil
}

func (h *Handler) BatchGetContentsByHeroMediaAssetIds(ctx context.Context, req *connect.Request[contentv1.BatchGetContentsByHeroMediaAssetIdsRequest]) (*connect.Response[contentv1.BatchGetContentsByHeroMediaAssetIdsResponse], error) {
	items, err := h.svc.BatchGetContentsByHeroMediaAssetIDs(ctx, req.Msg.GetMediaAssetIds())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	out := h.contentsToProto(ctx, req.Msg.GetLocaleContext().GetLocale(), items)
	return connect.NewResponse(&contentv1.BatchGetContentsByHeroMediaAssetIdsResponse{Items: out}), nil
}

func (h *Handler) ListCreatorContentInternal(ctx context.Context, req *connect.Request[contentv1.ListCreatorContentInternalRequest]) (*connect.Response[contentv1.ListCreatorContentInternalResponse], error) {
	page := int(req.Msg.GetPagination().GetPage())
	pageSize := int(req.Msg.GetPagination().GetPageSize())
	contentType := ""
	if req.Msg.ContentTypeFilter != nil {
		switch *req.Msg.ContentTypeFilter {
		case contentv1.ContentType_CONTENT_TYPE_GIG_POST:
			contentType = "gig_post"
		case contentv1.ContentType_CONTENT_TYPE_VIDEO_POST:
			contentType = "video_post"
		}
	}
	requestingUserID := req.Msg.GetRequestingUserId()
	items, total, err := h.svc.ListCreatorContent(ctx, req.Msg.GetCreatorId(), requestingUserID, contentType, page, pageSize)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	respItems := h.contentsToProto(ctx, req.Msg.GetLocaleContext().GetLocale(), items)
	return connect.NewResponse(&contentv1.ListCreatorContentInternalResponse{
		Items:      respItems,
		Pagination: paginationResponse(page, pageSize, total),
	}), nil
}

func (h *Handler) SearchContents(ctx context.Context, req *connect.Request[contentv1.SearchContentsRequest]) (*connect.Response[contentv1.SearchContentsResponse], error) {
	page := int(req.Msg.GetPagination().GetPage())
	pageSize := int(req.Msg.GetPagination().GetPageSize())
	items, total, err := h.svc.SearchContents(ctx, req.Msg.GetQuery(), page, pageSize)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	respItems := h.contentsToProto(ctx, req.Msg.GetLocaleContext().GetLocale(), items)
	return connect.NewResponse(&contentv1.SearchContentsResponse{
		Items:      respItems,
		Pagination: paginationResponse(page, pageSize, total),
	}), nil
}

func (h *Handler) GetContentsByHashtag(ctx context.Context, req *connect.Request[contentv1.GetContentsByHashtagRequest]) (*connect.Response[contentv1.GetContentsByHashtagResponse], error) {
	page := int(req.Msg.GetPagination().GetPage())
	pageSize := int(req.Msg.GetPagination().GetPageSize())
	items, total, err := h.svc.GetContentsByHashtag(ctx, req.Msg.GetHashtag(), page, pageSize)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	respItems := h.contentsToProto(ctx, req.Msg.GetLocaleContext().GetLocale(), items)
	return connect.NewResponse(&contentv1.GetContentsByHashtagResponse{
		Items:      respItems,
		Pagination: paginationResponse(page, pageSize, total),
	}), nil
}

func (h *Handler) GetContentsByLocation(ctx context.Context, req *connect.Request[contentv1.GetContentsByLocationRequest]) (*connect.Response[contentv1.GetContentsByLocationResponse], error) {
	page := int(req.Msg.GetPagination().GetPage())
	pageSize := int(req.Msg.GetPagination().GetPageSize())
	items, total, err := h.svc.GetContentsByLocation(ctx, req.Msg.GetLatitude(), req.Msg.GetLongitude(), req.Msg.GetRadiusKm(), page, pageSize)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	respItems := h.contentsToProto(ctx, req.Msg.GetLocaleContext().GetLocale(), items)
	return connect.NewResponse(&contentv1.GetContentsByLocationResponse{
		Items:      respItems,
		Pagination: paginationResponse(page, pageSize, total),
	}), nil
}

func (h *Handler) SearchHashtags(ctx context.Context, req *connect.Request[contentv1.SearchHashtagsRequest]) (*connect.Response[contentv1.SearchHashtagsResponse], error) {
	items, total, err := h.svc.SearchHashtags(ctx, req.Msg.GetQuery(), int(req.Msg.GetLimit()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	out := make([]*contentv1.HashtagSummary, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		out = append(out, &contentv1.HashtagSummary{
			Name:     item.Name,
			UseCount: item.UseCount,
		})
	}
	return connect.NewResponse(&contentv1.SearchHashtagsResponse{
		Hashtags:   out,
		TotalCount: total,
	}), nil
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

func (h *Handler) ListContentForReview(ctx context.Context, req *connect.Request[contentv1.ListContentForReviewRequest]) (*connect.Response[contentv1.ListContentForReviewResponse], error) {
	page := int(req.Msg.GetPagination().GetPage())
	pageSize := int(req.Msg.GetPagination().GetPageSize())
	contentType := ""
	if req.Msg.ContentType != nil {
		contentType = storageContentTypeFromProto(req.Msg.GetContentType())
	}
	moderationState := ""
	if req.Msg.ModerationState != nil {
		moderationState = storageModerationStateFromProto(req.Msg.GetModerationState())
	}
	items, total, err := h.svc.ListContentForReview(ctx, req.Msg.GetCreatorId(), req.Msg.GetQuery(), contentType, moderationState, page, pageSize)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	out := make([]*contentv1.ContentForReview, 0, len(items))
	for _, item := range items {
		out = append(out, contentForReviewToProto(item))
	}
	return connect.NewResponse(&contentv1.ListContentForReviewResponse{
		Items:      out,
		Pagination: paginationResponse(page, pageSize, total),
	}), nil
}

func (h *Handler) GetContentForReview(ctx context.Context, req *connect.Request[contentv1.GetContentForReviewRequest]) (*connect.Response[contentv1.GetContentForReviewResponse], error) {
	item, err := h.svc.GetContent(ctx, req.Msg.GetContentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	return connect.NewResponse(&contentv1.GetContentForReviewResponse{Content: contentForReviewToProto(item)}), nil
}

func (h *Handler) SetContentModerationState(ctx context.Context, req *connect.Request[contentv1.SetContentModerationStateRequest]) (*connect.Response[contentv1.SetContentModerationStateResponse], error) {
	staffCtx := req.Msg.GetContext()
	actorID := staffCtx.GetActorStaffId()
	if actorID == "" {
		actorID = staffCtx.GetActorUserId()
	}
	item, err := h.svc.SetContentModerationState(
		ctx,
		req.Msg.GetContentId(),
		storageModerationStateFromProto(req.Msg.GetModerationState()),
		actorID,
		staffCtx.GetReasonCode(),
		staffCtx.GetReason(),
	)
	if err != nil {
		return nil, toContentMutationError(err)
	}
	return connect.NewResponse(&contentv1.SetContentModerationStateResponse{Content: contentForReviewToProto(item)}), nil
}

func (h *Handler) GetContentStatsForStaff(ctx context.Context, req *connect.Request[contentv1.GetContentStatsForStaffRequest]) (*connect.Response[contentv1.GetContentStatsForStaffResponse], error) {
	count, err := h.svc.ContentStatsForStaff(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&contentv1.GetContentStatsForStaffResponse{ContentPosts_24H: count}), nil
}

func (h *Handler) contentToProto(ctx context.Context, locale string, item *models.Content) *contentv1.Content {
	items := h.contentsToProto(ctx, locale, []*models.Content{item})
	if len(items) == 0 {
		return nil
	}
	return items[0]
}

func (h *Handler) contentsToProto(ctx context.Context, locale string, items []*models.Content) []*contentv1.Content {
	out := make([]*contentv1.Content, 0, len(items))
	for _, item := range items {
		out = append(out, modelToProto(item))
	}
	h.applyLocalizedText(ctx, locale, out)
	return out
}

func (h *Handler) applyLocalizedText(ctx context.Context, locale string, items []*contentv1.Content) {
	if h.localizationClient == nil || strings.TrimSpace(locale) == "" || len(items) == 0 {
		return
	}
	keys := make([]client.LocalizationResourceKey, 0, len(items))
	for _, item := range items {
		if item == nil || item.GetContentId() == "" {
			continue
		}
		keys = append(keys, client.LocalizationResourceKey{
			ResourceType: "content",
			ResourceID:   item.GetContentId(),
			FieldName:    "body",
		})
	}
	resolved, err := h.localizationClient.BatchResolveText(ctx, locale, keys)
	if err != nil {
		log.Printf("content localization resolution failed for locale %q: %v", locale, err)
		return
	}
	for _, item := range items {
		if item == nil {
			continue
		}
		key := client.LocalizationResourceKey{ResourceType: "content", ResourceID: item.GetContentId(), FieldName: "body"}
		if text := resolved[key]; hasLocalizedText(text) {
			item.Body = text
		}
	}
}

func hasLocalizedText(text *commonv1.LocalizedText) bool {
	return text != nil && (strings.TrimSpace(text.GetSourceText()) != "" || strings.TrimSpace(text.GetDisplayText()) != "")
}

func modelToProto(item *models.Content) *contentv1.Content {
	if item == nil {
		return nil
	}
	resp := &contentv1.Content{
		ContentId:   item.ContentID,
		CreatorId:   item.CreatorID,
		ContentType: protoContentType(item.ContentType),
		State:       protoContentState(item.State),
		Visibility:  protoContentVisibility(item.Visibility),
		HeroMedia: &contentv1.HeroMedia{
			MediaAssetId:     item.HeroMediaAssetID,
			HlsUrl:           item.HLSURL,
			ThumbnailUrl:     item.ThumbnailURL,
			ProcessingStatus: item.ProcessingStatus,
		},
		Body: &commonv1.LocalizedText{
			SourceLocale:  item.BodyLocale,
			DisplayLocale: item.BodyLocale,
			SourceText:    item.BodyText,
			DisplayText:   item.BodyText,
			Availability:  commonv1.TranslationAvailability_TRANSLATION_AVAILABILITY_SOURCE,
		},
		AiAnalysisJobId:       item.AIAnalysisJobID,
		AudioLocaleHint:       item.AudioLocaleHint,
		AudioLocaleConfidence: float32(item.AudioLocaleConfidence),
		AudioSpeechPresent:    item.AudioSpeechPresent,
		AudioIsMixedLanguage:  item.AudioIsMixedLanguage,
		CreatedAt:             item.CreatedAt.Unix(),
		UpdatedAt:             item.UpdatedAt.Unix(),
	}
	resp.AudioLocaleAlternatives = append(resp.AudioLocaleAlternatives, item.AudioLocaleAlternatives...)
	resp.Hashtags = append(resp.Hashtags, item.Hashtags...)
	resp.Mentions = append(resp.Mentions, item.Mentions...)
	if item.LocationLat != nil || item.LocationLng != nil || item.PlaceName != nil || item.PlaceID != nil {
		resp.Location = &contentv1.ContentLocation{
			Latitude:  derefFloat64(item.LocationLat),
			Longitude: derefFloat64(item.LocationLng),
			PlaceName: deref(item.PlaceName),
			PlaceId:   deref(item.PlaceID),
		}
	}
	if item.ArchivedAt != nil {
		resp.ArchivedAt = item.ArchivedAt.Unix()
	}
	if item.TombstonedAt != nil {
		resp.TombstonedAt = item.TombstonedAt.Unix()
	}
	if item.GigID != nil {
		gig := &contentv1.GigExtensionSummary{
			GigId: *item.GigID,
			Title: &commonv1.LocalizedText{
				SourceText:   deref(item.GigTitle),
				DisplayText:  deref(item.GigTitle),
				Availability: commonv1.TranslationAvailability_TRANSLATION_AVAILABILITY_SOURCE,
			},
			Currency:       deref(item.Currency),
			EstimatedPrice: derefInt64(item.EstimatedPrice),
			AcceptedPrice:  derefInt64(item.AcceptedPrice),
			GigStatus:      deref(item.GigStatus),
			QuoteCount:     derefInt32(item.QuoteCount),
			Urgency:        storageUrgencyToProto(deref(item.Urgency)),
			LocationName:   deref(item.LocationName),
		}
		resp.Gig = gig
	}
	return resp
}

func protoContentType(value string) contentv1.ContentType {
	switch value {
	case "gig_post":
		return contentv1.ContentType_CONTENT_TYPE_GIG_POST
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

func storageContentTypeFromProto(value contentv1.ContentType) string {
	switch value {
	case contentv1.ContentType_CONTENT_TYPE_GIG_POST:
		return "gig_post"
	case contentv1.ContentType_CONTENT_TYPE_VIDEO_POST:
		return "video_post"
	default:
		return ""
	}
}

func protoContentModerationState(value string) contentv1.ContentModerationState {
	switch value {
	case "under_review":
		return contentv1.ContentModerationState_CONTENT_MODERATION_STATE_UNDER_REVIEW
	case "hidden":
		return contentv1.ContentModerationState_CONTENT_MODERATION_STATE_HIDDEN
	case "policy_tombstoned":
		return contentv1.ContentModerationState_CONTENT_MODERATION_STATE_POLICY_TOMBSTONED
	case "restored":
		return contentv1.ContentModerationState_CONTENT_MODERATION_STATE_RESTORED
	case "none", "":
		return contentv1.ContentModerationState_CONTENT_MODERATION_STATE_NONE
	default:
		return contentv1.ContentModerationState_CONTENT_MODERATION_STATE_UNSPECIFIED
	}
}

func storageModerationStateFromProto(value contentv1.ContentModerationState) string {
	switch value {
	case contentv1.ContentModerationState_CONTENT_MODERATION_STATE_UNDER_REVIEW:
		return "under_review"
	case contentv1.ContentModerationState_CONTENT_MODERATION_STATE_HIDDEN:
		return "hidden"
	case contentv1.ContentModerationState_CONTENT_MODERATION_STATE_POLICY_TOMBSTONED:
		return "policy_tombstoned"
	case contentv1.ContentModerationState_CONTENT_MODERATION_STATE_RESTORED:
		return "restored"
	case contentv1.ContentModerationState_CONTENT_MODERATION_STATE_NONE:
		return "none"
	default:
		return ""
	}
}

func contentForReviewToProto(item *models.Content) *contentv1.ContentForReview {
	if item == nil {
		return nil
	}
	return &contentv1.ContentForReview{
		ContentId:       item.ContentID,
		CreatorId:       item.CreatorID,
		ContentType:     protoContentType(item.ContentType),
		State:           protoContentState(item.State),
		Visibility:      protoContentVisibility(item.Visibility),
		ModerationState: protoContentModerationState(item.ModerationState),
		HeroMedia: &contentv1.HeroMedia{
			MediaAssetId:     item.HeroMediaAssetID,
			HlsUrl:           item.HLSURL,
			ThumbnailUrl:     item.ThumbnailURL,
			ProcessingStatus: item.ProcessingStatus,
		},
		BodyText:  item.BodyText,
		CreatedAt: item.CreatedAt.Unix(),
		UpdatedAt: item.UpdatedAt.Unix(),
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

func derefFloat64(value *float64) float64 {
	if value == nil {
		return 0
	}
	return *value
}

func storageUrgencyToProto(value string) gigv1.GigUrgency {
	switch value {
	case "regular":
		return gigv1.GigUrgency_GIG_URGENCY_REGULAR
	case "high_priority":
		return gigv1.GigUrgency_GIG_URGENCY_HIGH_PRIORITY
	case "urgent":
		return gigv1.GigUrgency_GIG_URGENCY_URGENT
	default:
		return gigv1.GigUrgency_GIG_URGENCY_UNSPECIFIED
	}
}

func paginationResponse(page, pageSize int, total int64) *commonv1.PaginationResponse {
	return &commonv1.PaginationResponse{
		Page:       int32(page),
		PageSize:   int32(pageSize),
		TotalItems: total,
	}
}

func NewContentServiceHandler(handler *Handler, opts ...connect.HandlerOption) (string, http.Handler) {
	return contentv1connect.NewContentServiceHandler(handler, opts...)
}

func NewInternalContentServiceHandler(handler *Handler, opts ...connect.HandlerOption) (string, http.Handler) {
	return contentv1connect.NewInternalContentServiceHandler(handler, opts...)
}
