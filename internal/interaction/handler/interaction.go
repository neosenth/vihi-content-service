package handler

import (
	"context"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/middleware"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/models"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/pkg/errutil"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/service"

	commonv1 "git.xsenth.com/neosenth/vihi-gen-go/common/v1"
	interactionv1 "git.xsenth.com/neosenth/vihi-gen-go/interaction/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/interaction/v1/interactionv1connect"
)

// InteractionServiceHandler implements the InteractionService RPC handlers
type InteractionServiceHandler struct {
	svc        *service.InteractionService
	userClient UserResolver
}

// UserResolver resolves user IDs to summaries (e.g. for GetContentLikes and Comment.User). May be nil.
type UserResolver interface {
	BatchGetUserSummaries(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]*models.UserSummary, error)
	GetBlockedUserIDs(ctx context.Context, requesterID uuid.UUID, targetIDs []uuid.UUID) (map[uuid.UUID]bool, error)
}

// NewInteractionServiceHandler creates a new interaction service handler.
// userClient is optional; if nil, GetContentLikes and comments will return user_id only (no UserSummary).
func NewInteractionServiceHandler(svc *service.InteractionService, userClient UserResolver) *InteractionServiceHandler {
	return &InteractionServiceHandler{svc: svc, userClient: userClient}
}

// Ensure we implement the interface
var _ interactionv1connect.InteractionServiceHandler = (*InteractionServiceHandler)(nil)

// getUserIDFromContext extracts and validates user ID from context
func getUserIDFromContext(ctx context.Context) (uuid.UUID, error) {
	userIDStr := middleware.GetUserIDFromContext(ctx)
	if userIDStr == "" {
		return uuid.Nil, errutil.ErrUnauthorized
	}

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return uuid.Nil, errutil.ErrUnauthorized
	}

	return userID, nil
}

func getOptionalUserIDFromContext(ctx context.Context) (uuid.UUID, bool) {
	userIDStr := middleware.GetUserIDFromContext(ctx)
	if userIDStr == "" {
		return uuid.Nil, false
	}
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return uuid.Nil, false
	}
	return userID, true
}

// ==================== LIKE OPERATIONS ====================

func (h *InteractionServiceHandler) LikeContent(
	ctx context.Context,
	req *connect.Request[interactionv1.LikeContentRequest],
) (*connect.Response[interactionv1.LikeContentResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}

	isLiked, likeCount, err := h.svc.LikeVideo(ctx, userID, contentID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.LikeContentResponse{
		IsLiked:   isLiked,
		LikeCount: likeCount,
	}), nil
}

func (h *InteractionServiceHandler) UnlikeContent(
	ctx context.Context,
	req *connect.Request[interactionv1.UnlikeContentRequest],
) (*connect.Response[interactionv1.UnlikeContentResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}

	likeCount, err := h.svc.UnlikeVideo(ctx, userID, contentID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.UnlikeContentResponse{
		Success:   true,
		LikeCount: likeCount,
	}), nil
}

func (h *InteractionServiceHandler) IsContentLiked(
	ctx context.Context,
	req *connect.Request[interactionv1.IsContentLikedRequest],
) (*connect.Response[interactionv1.IsContentLikedResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}

	isLiked, err := h.svc.IsContentLiked(ctx, userID, contentID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.IsContentLikedResponse{
		IsLiked: isLiked,
	}), nil
}

func (h *InteractionServiceHandler) GetContentLikes(
	ctx context.Context,
	req *connect.Request[interactionv1.GetContentLikesRequest],
) (*connect.Response[interactionv1.GetContentLikesResponse], error) {
	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}

	limit, offset := paginationFromRequest(req.Msg.GetPagination())

	userIDs, total, err := h.svc.GetContentLikers(ctx, contentID, limit, offset)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}
	if viewerID, ok := getOptionalUserIDFromContext(ctx); ok {
		userIDs, err = h.filterBlockedUserIDs(ctx, viewerID, userIDs)
		if err != nil {
			return nil, errutil.NewInternalError("failed to resolve blocked users")
		}
		total = int64(len(userIDs))
	}

	users := make([]*interactionv1.UserSummary, len(userIDs))
	if h.userClient != nil && len(userIDs) > 0 {
		summaries, _ := h.userClient.BatchGetUserSummaries(ctx, userIDs)
		for i, id := range userIDs {
			if s, ok := summaries[id]; ok {
				users[i] = userSummaryToProto(s)
			} else {
				users[i] = &interactionv1.UserSummary{Id: id.String()}
			}
		}
	} else {
		for i, id := range userIDs {
			users[i] = &interactionv1.UserSummary{Id: id.String()}
		}
	}

	return connect.NewResponse(&interactionv1.GetContentLikesResponse{
		Users:      users,
		TotalCount: total,
		Pagination: paginationResponse(limit, offset, total),
	}), nil
}

func (h *InteractionServiceHandler) GetUserLikedContent(
	ctx context.Context,
	req *connect.Request[interactionv1.GetUserLikedContentRequest],
) (*connect.Response[interactionv1.GetUserLikedContentResponse], error) {
	var userID uuid.UUID
	var err error

	if req.Msg.GetUserId() != "" {
		userID, err = uuid.Parse(req.Msg.GetUserId())
		if err != nil {
			return nil, errutil.NewInvalidArgumentError("invalid user_id")
		}
	} else {
		userID, err = getUserIDFromContext(ctx)
		if err != nil {
			return nil, errutil.ToConnectError(err)
		}
	}

	limit, offset := paginationFromRequest(req.Msg.GetPagination())

	videos, total, err := h.svc.GetUserLikes(ctx, userID, limit, offset)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	likedContents := make([]*interactionv1.LikedContent, len(videos))
	for i, v := range videos {
		likedContents[i] = &interactionv1.LikedContent{
			ContentId: v.ContentID.String(),
			LikedAt:   v.LikedAt.Unix(),
		}
	}

	return connect.NewResponse(&interactionv1.GetUserLikedContentResponse{
		Contents:   likedContents,
		Pagination: paginationResponse(limit, offset, total),
	}), nil
}

// ==================== COMMENT OPERATIONS ====================

func (h *InteractionServiceHandler) CreateComment(
	ctx context.Context,
	req *connect.Request[interactionv1.CreateCommentRequest],
) (*connect.Response[interactionv1.CreateCommentResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}

	var parentID *uuid.UUID
	if req.Msg.GetParentId() != "" {
		id, err := uuid.Parse(req.Msg.GetParentId())
		if err != nil {
			return nil, errutil.NewInvalidArgumentError("invalid parent_id")
		}
		parentID = &id
	}

	comment, err := h.svc.CreateComment(ctx, userID, contentID, req.Msg.GetContent(), parentID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.CreateCommentResponse{
		Comment: commentToProto(comment),
	}), nil
}

func (h *InteractionServiceHandler) UpdateComment(
	ctx context.Context,
	req *connect.Request[interactionv1.UpdateCommentRequest],
) (*connect.Response[interactionv1.UpdateCommentResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	commentID, err := uuid.Parse(req.Msg.GetCommentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid comment_id")
	}

	comment, err := h.svc.UpdateComment(ctx, userID, commentID, req.Msg.GetContent())
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.UpdateCommentResponse{
		Comment: commentToProto(comment),
	}), nil
}

func (h *InteractionServiceHandler) DeleteComment(
	ctx context.Context,
	req *connect.Request[interactionv1.DeleteCommentRequest],
) (*connect.Response[interactionv1.DeleteCommentResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	commentID, err := uuid.Parse(req.Msg.GetCommentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid comment_id")
	}

	commentCount, countDelta, err := h.svc.DeleteComment(ctx, userID, commentID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.DeleteCommentResponse{
		Success:      true,
		CommentCount: commentCount,
		CountDelta:   countDelta,
	}), nil
}

func (h *InteractionServiceHandler) GetContentComments(
	ctx context.Context,
	req *connect.Request[interactionv1.GetContentCommentsRequest],
) (*connect.Response[interactionv1.GetContentCommentsResponse], error) {
	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}

	limit, offset := paginationFromRequest(req.Msg.GetPagination())

	comments, total, err := h.svc.GetContentComments(ctx, contentID, req.Msg.GetSortBy(), limit, offset)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}
	totalVisibleCount, err := h.svc.GetContentCommentCount(ctx, contentID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	if viewerID, ok := getOptionalUserIDFromContext(ctx); ok {
		comments, err = h.filterBlockedComments(ctx, viewerID, comments)
		if err != nil {
			return nil, errutil.NewInternalError("failed to resolve blocked users")
		}
		if err := h.svc.HydrateCommentLikeState(ctx, viewerID, comments); err != nil {
			return nil, errutil.NewInternalError("failed to resolve comment likes")
		}
		total = int64(len(comments))
		totalVisibleCount = int64(len(comments))
	}
	h.attachCommentUsers(ctx, comments)

	protoComments := make([]*interactionv1.Comment, len(comments))
	for i, c := range comments {
		protoComments[i] = commentToProto(c)
	}

	return connect.NewResponse(&interactionv1.GetContentCommentsResponse{
		Comments:          protoComments,
		TotalCount:        total,
		TotalVisibleCount: totalVisibleCount,
		Pagination:        paginationResponse(limit, offset, total),
	}), nil
}

func (h *InteractionServiceHandler) GetCommentReplies(
	ctx context.Context,
	req *connect.Request[interactionv1.GetCommentRepliesRequest],
) (*connect.Response[interactionv1.GetCommentRepliesResponse], error) {
	commentID, err := uuid.Parse(req.Msg.GetCommentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid comment_id")
	}

	limit, offset := paginationFromRequest(req.Msg.GetPagination())

	replies, total, err := h.svc.GetCommentReplies(ctx, commentID, limit, offset)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}
	if viewerID, ok := getOptionalUserIDFromContext(ctx); ok {
		replies, err = h.filterBlockedComments(ctx, viewerID, replies)
		if err != nil {
			return nil, errutil.NewInternalError("failed to resolve blocked users")
		}
		if err := h.svc.HydrateCommentLikeState(ctx, viewerID, replies); err != nil {
			return nil, errutil.NewInternalError("failed to resolve comment likes")
		}
		total = int64(len(replies))
	}

	h.attachCommentUsers(ctx, replies)

	protoReplies := make([]*interactionv1.Comment, len(replies))
	for i, r := range replies {
		protoReplies[i] = commentToProto(r)
	}

	return connect.NewResponse(&interactionv1.GetCommentRepliesResponse{
		Replies:    protoReplies,
		TotalCount: total,
		Pagination: paginationResponse(limit, offset, total),
	}), nil
}

func (h *InteractionServiceHandler) LikeComment(
	ctx context.Context,
	req *connect.Request[interactionv1.LikeCommentRequest],
) (*connect.Response[interactionv1.LikeCommentResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	commentID, err := uuid.Parse(req.Msg.GetCommentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid comment_id")
	}

	isLiked, likeCount, err := h.svc.LikeComment(ctx, userID, commentID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.LikeCommentResponse{
		IsLiked:   isLiked,
		LikeCount: likeCount,
	}), nil
}

func (h *InteractionServiceHandler) UnlikeComment(
	ctx context.Context,
	req *connect.Request[interactionv1.UnlikeCommentRequest],
) (*connect.Response[interactionv1.UnlikeCommentResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	commentID, err := uuid.Parse(req.Msg.GetCommentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid comment_id")
	}

	likeCount, err := h.svc.UnlikeComment(ctx, userID, commentID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.UnlikeCommentResponse{
		Success:   true,
		LikeCount: likeCount,
	}), nil
}

// ==================== SHARE OPERATIONS ====================

func (h *InteractionServiceHandler) ShareContent(
	ctx context.Context,
	req *connect.Request[interactionv1.ShareContentRequest],
) (*connect.Response[interactionv1.ShareContentResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}

	platform := platformToString(req.Msg.GetPlatform())

	var recipientID *uuid.UUID
	if req.Msg.GetRecipientUserId() != "" {
		id, err := uuid.Parse(req.Msg.GetRecipientUserId())
		if err == nil {
			recipientID = &id
		}
	}

	shareCount, err := h.svc.ShareVideo(ctx, userID, contentID, platform, recipientID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	// Generate share URL (would be configured)
	shareURL := "https://vihi.app/v/" + contentID.String()

	return connect.NewResponse(&interactionv1.ShareContentResponse{
		Success:    true,
		ShareCount: shareCount,
		ShareUrl:   shareURL,
	}), nil
}

func (h *InteractionServiceHandler) GetContentShares(
	ctx context.Context,
	req *connect.Request[interactionv1.GetContentSharesRequest],
) (*connect.Response[interactionv1.GetContentSharesResponse], error) {
	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}

	stats, err := h.svc.GetContentShares(ctx, contentID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.GetContentSharesResponse{
		TotalShares:       stats.TotalShares,
		PlatformBreakdown: stats.PlatformBreakdown,
	}), nil
}

// ==================== BOOKMARK OPERATIONS ====================

func (h *InteractionServiceHandler) BookmarkContent(
	ctx context.Context,
	req *connect.Request[interactionv1.BookmarkContentRequest],
) (*connect.Response[interactionv1.BookmarkContentResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}

	var collectionID *uuid.UUID
	if req.Msg.GetCollectionId() != "" {
		id, err := uuid.Parse(req.Msg.GetCollectionId())
		if err == nil {
			collectionID = &id
		}
	}

	isBookmarked, bookmarkCount, err := h.svc.BookmarkVideo(ctx, userID, contentID, collectionID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.BookmarkContentResponse{
		IsBookmarked:  isBookmarked,
		BookmarkCount: bookmarkCount,
	}), nil
}

func (h *InteractionServiceHandler) RemoveBookmark(
	ctx context.Context,
	req *connect.Request[interactionv1.RemoveBookmarkRequest],
) (*connect.Response[interactionv1.RemoveBookmarkResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}

	bookmarkCount, err := h.svc.RemoveBookmark(ctx, userID, contentID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.RemoveBookmarkResponse{
		Success:       true,
		BookmarkCount: bookmarkCount,
	}), nil
}

func (h *InteractionServiceHandler) IsContentBookmarked(
	ctx context.Context,
	req *connect.Request[interactionv1.IsContentBookmarkedRequest],
) (*connect.Response[interactionv1.IsContentBookmarkedResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}

	isBookmarked, err := h.svc.IsContentBookmarked(ctx, userID, contentID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.IsContentBookmarkedResponse{
		IsBookmarked: isBookmarked,
	}), nil
}

func (h *InteractionServiceHandler) GetUserBookmarks(
	ctx context.Context,
	req *connect.Request[interactionv1.GetUserBookmarksRequest],
) (*connect.Response[interactionv1.GetUserBookmarksResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	var collectionID *uuid.UUID
	if req.Msg.GetCollectionId() != "" {
		id, err := uuid.Parse(req.Msg.GetCollectionId())
		if err == nil {
			collectionID = &id
		}
	}

	limit, offset := paginationFromRequest(req.Msg.GetPagination())

	bookmarks, total, err := h.svc.GetUserBookmarks(ctx, userID, collectionID, limit, offset)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	protoBookmarks := make([]*interactionv1.BookmarkedContent, len(bookmarks))
	for i, b := range bookmarks {
		pb := &interactionv1.BookmarkedContent{
			ContentId:    b.ContentID.String(),
			BookmarkedAt: b.BookmarkedAt.Unix(),
		}
		if b.CollectionID != nil {
			pb.CollectionId = b.CollectionID.String()
		}
		protoBookmarks[i] = pb
	}

	return connect.NewResponse(&interactionv1.GetUserBookmarksResponse{
		Contents:   protoBookmarks,
		Pagination: paginationResponse(limit, offset, total),
	}), nil
}

// ==================== REPORT OPERATIONS ====================

func (h *InteractionServiceHandler) ReportContent(
	ctx context.Context,
	req *connect.Request[interactionv1.ReportContentRequest],
) (*connect.Response[interactionv1.ReportContentResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}

	reason := contentReportReasonToString(req.Msg.GetReason())

	reportID, err := h.svc.ReportVideo(ctx, userID, contentID, reason, req.Msg.GetDetails())
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.ReportContentResponse{
		Success:  true,
		ReportId: reportID,
	}), nil
}

func (h *InteractionServiceHandler) ReportComment(
	ctx context.Context,
	req *connect.Request[interactionv1.ReportCommentRequest],
) (*connect.Response[interactionv1.ReportCommentResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	commentID, err := uuid.Parse(req.Msg.GetCommentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid comment_id")
	}

	reason := contentReportReasonToString(req.Msg.GetReason())

	reportID, err := h.svc.ReportComment(ctx, userID, commentID, reason, req.Msg.GetDetails())
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.ReportCommentResponse{
		Success:  true,
		ReportId: reportID,
	}), nil
}

func (h *InteractionServiceHandler) ReportUser(
	ctx context.Context,
	req *connect.Request[interactionv1.ReportUserRequest],
) (*connect.Response[interactionv1.ReportUserResponse], error) {

	// Get reporter from auth context
	reporterID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	// Parse reported user ID
	targetID, err := uuid.Parse(req.Msg.GetUserId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid user_id")
	}

	// Convert enum reason -> string
	reason := userReportReasonToString(req.Msg.GetReason())

	// Call service (service will check duplicate + insert)
	reportID, err := h.svc.ReportUser(
		ctx,
		reporterID,
		targetID,
		reason,
		req.Msg.GetDetails(),
	)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	resp := &interactionv1.ReportUserResponse{
		Success:  true,
		ReportId: reportID,
	}

	return connect.NewResponse(resp), nil
}

func (h *InteractionServiceHandler) ReportRating(
	ctx context.Context,
	req *connect.Request[interactionv1.ReportRatingRequest],
) (*connect.Response[interactionv1.ReportRatingResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	ratingID, err := uuid.Parse(req.Msg.GetRatingId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid rating_id")
	}

	reason := contentReportReasonToString(req.Msg.GetReason())
	reportID, err := h.svc.ReportRating(ctx, userID, ratingID, reason, req.Msg.GetDetails())
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.ReportRatingResponse{
		Success:  true,
		ReportId: reportID,
	}), nil
}

// ==================== VIEW TRACKING ====================

func (h *InteractionServiceHandler) TrackContentView(
	ctx context.Context,
	req *connect.Request[interactionv1.TrackContentViewRequest],
) (*connect.Response[interactionv1.TrackContentViewResponse], error) {
	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}

	var userID *uuid.UUID
	if id, err := getUserIDFromContext(ctx); err == nil {
		userID = &id
	}

	var referrerContentID *uuid.UUID
	if req.Msg.GetReferrerContentId() != "" {
		id, err := uuid.Parse(req.Msg.GetReferrerContentId())
		if err == nil {
			referrerContentID = &id
		}
	}

	input := service.TrackContentViewInput{
		ContentID:         contentID,
		UserID:            userID,
		SessionID:         req.Msg.GetSessionId(),
		Source:            req.Msg.GetSource(),
		ReferrerContentID: referrerContentID,
	}

	output, err := h.svc.TrackContentView(ctx, input)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.TrackContentViewResponse{
		ViewId:    output.ViewID.String(),
		IsNewView: output.IsNewView,
	}), nil
}

func (h *InteractionServiceHandler) UpdateViewProgress(
	ctx context.Context,
	req *connect.Request[interactionv1.UpdateViewProgressRequest],
) (*connect.Response[interactionv1.UpdateViewProgressResponse], error) {
	viewID, err := uuid.Parse(req.Msg.GetViewId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid view_id")
	}

	input := service.UpdateViewProgressInput{
		ViewID:          viewID,
		WatchTimeMs:     req.Msg.GetWatchTimeMs(),
		MediaDurationMs: req.Msg.GetMediaDurationMs(),
		WatchPercentage: req.Msg.GetWatchPercentage(),
		IsSoundOn:       req.Msg.GetIsSoundOn(),
		IsFullscreen:    req.Msg.GetIsFullscreen(),
	}

	if err := h.svc.UpdateViewProgress(ctx, input); err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.UpdateViewProgressResponse{
		Success: true,
	}), nil
}

func (h *InteractionServiceHandler) CompleteViewSession(
	ctx context.Context,
	req *connect.Request[interactionv1.CompleteViewSessionRequest],
) (*connect.Response[interactionv1.CompleteViewSessionResponse], error) {
	viewID, err := uuid.Parse(req.Msg.GetViewId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid view_id")
	}

	input := service.CompleteViewSessionInput{
		ViewID:            viewID,
		FinalWatchTimeMs:  req.Msg.GetFinalWatchTimeMs(),
		FinalWatchPercent: req.Msg.GetFinalWatchPercentage(),
		ReplayCount:       req.Msg.GetReplayCount(),
		LoopCount:         req.Msg.GetLoopCount(),
		ExitReason:        exitReasonToString(req.Msg.GetExitReason()),
	}

	if err := h.svc.CompleteViewSession(ctx, input); err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.CompleteViewSessionResponse{
		Success: true,
	}), nil
}

// ==================== BEHAVIORAL EVENT TRACKING ====================

func (h *InteractionServiceHandler) TrackContentEvent(
	ctx context.Context,
	req *connect.Request[interactionv1.TrackContentEventRequest],
) (*connect.Response[interactionv1.TrackContentEventResponse], error) {
	event := req.Msg.GetEvent()
	if event == nil {
		return nil, errutil.NewInvalidArgumentError("event is required")
	}

	contentID, err := uuid.Parse(event.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}

	var userID *uuid.UUID
	if id, err := getUserIDFromContext(ctx); err == nil {
		userID = &id
	}
	var viewID *uuid.UUID
	if rawViewID := strings.TrimSpace(event.GetViewId()); rawViewID != "" {
		parsedViewID, err := uuid.Parse(rawViewID)
		if err != nil {
			return nil, errutil.NewInvalidArgumentError("invalid view_id")
		}
		viewID = &parsedViewID
	}

	input := service.TrackContentEventInput{
		ContentID:          contentID,
		UserID:             userID,
		SessionID:          req.Msg.GetSessionId(),
		ViewID:             viewID,
		EventType:          eventTypeToString(event.GetEventType()),
		PlaybackPositionMs: event.GetPlaybackPositionMs(),
		ClientTimestamp:    time.UnixMilli(event.GetTimestamp()),
		Metadata:           event.GetMetadata(),
	}

	if err := h.svc.TrackContentEvent(ctx, input); err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.TrackContentEventResponse{
		Success: true,
	}), nil
}

func (h *InteractionServiceHandler) BatchTrackEvents(
	ctx context.Context,
	req *connect.Request[interactionv1.BatchTrackEventsRequest],
) (*connect.Response[interactionv1.BatchTrackEventsResponse], error) {
	var userID *uuid.UUID
	if id, err := getUserIDFromContext(ctx); err == nil {
		userID = &id
	}

	events := make([]service.TrackContentEventInput, 0, len(req.Msg.GetEvents()))
	preRejected := 0
	for _, e := range req.Msg.GetEvents() {
		contentID, err := uuid.Parse(e.GetContentId())
		if err != nil {
			preRejected++
			continue
		}
		var viewID *uuid.UUID
		if rawViewID := strings.TrimSpace(e.GetViewId()); rawViewID != "" {
			parsedViewID, err := uuid.Parse(rawViewID)
			if err != nil {
				preRejected++
				continue
			}
			viewID = &parsedViewID
		}

		events = append(events, service.TrackContentEventInput{
			ContentID:          contentID,
			UserID:             userID,
			SessionID:          req.Msg.GetSessionId(),
			ViewID:             viewID,
			EventType:          eventTypeToString(e.GetEventType()),
			PlaybackPositionMs: e.GetPlaybackPositionMs(),
			ClientTimestamp:    time.UnixMilli(e.GetTimestamp()),
			Metadata:           e.GetMetadata(),
		})
	}

	input := service.BatchTrackEventsInput{
		Events:    events,
		SessionID: req.Msg.GetSessionId(),
	}

	accepted, rejected, err := h.svc.BatchTrackEvents(ctx, input)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}
	rejected += preRejected

	return connect.NewResponse(&interactionv1.BatchTrackEventsResponse{
		AcceptedCount: int32(accepted),
		RejectedCount: int32(rejected),
	}), nil
}

// ==================== ANALYTICS ====================

func (h *InteractionServiceHandler) GetContentInteractionState(
	ctx context.Context,
	req *connect.Request[interactionv1.GetContentInteractionStateRequest],
) (*connect.Response[interactionv1.GetContentInteractionStateResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}

	state, err := h.svc.GetContentInteractionState(ctx, userID, contentID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.GetContentInteractionStateResponse{
		IsLiked:            state.IsLiked,
		IsBookmarked:       state.IsBookmarked,
		IsFollowingCreator: state.IsFollowingCreator,
		HasCommented:       state.HasCommented,
		IsCommented:        state.HasCommented,
		LikeCount:          state.LikeCount,
		CommentCount:       state.CommentCount,
		ShareCount:         state.ShareCount,
		BookmarkCount:      state.BookmarkCount,
		ViewCount:          state.ViewCount,
	}), nil
}

func (h *InteractionServiceHandler) GetContentEngagementStats(
	ctx context.Context,
	req *connect.Request[interactionv1.GetContentEngagementStatsRequest],
) (*connect.Response[interactionv1.GetContentEngagementStatsResponse], error) {
	contentID, err := uuid.Parse(req.Msg.GetContentId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid content_id")
	}

	stats, err := h.svc.GetContentEngagementStats(ctx, contentID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	return connect.NewResponse(&interactionv1.GetContentEngagementStatsResponse{
		ViewCount:          stats.ViewCount,
		UniqueViewers:      stats.UniqueViewers,
		AvgWatchPercentage: stats.AvgWatchPercentage,
		CompletionRate:     stats.CompletionRate,
		TotalWatchTimeMs:   stats.TotalWatchTimeMs,
		ReplayCount:        stats.ReplayCount,
		SkipCount:          stats.SkipCount,
		LikeCount:          stats.LikeCount,
		CommentCount:       stats.CommentCount,
		ShareCount:         stats.ShareCount,
		BookmarkCount:      stats.BookmarkCount,
		EngagementRate:     stats.EngagementRate,
	}), nil
}

// ==================== HELPER FUNCTIONS ====================

func commentToProto(c *models.Comment) *interactionv1.Comment {
	if c == nil {
		return nil
	}

	proto := &interactionv1.Comment{
		Id:             c.ID.String(),
		ContentId:      c.ContentID.String(),
		UserId:         c.UserID.String(),
		Content:        c.Content,
		LikeCount:      c.LikeCount,
		ReplyCount:     c.ReplyCount,
		IsLiked:        c.IsLiked,
		IsPinned:       c.IsPinned,
		IsCreatorLiked: c.IsCreatorLiked,
		IsDeleted:      c.IsDeleted,
		CreatedAt:      c.CreatedAt.Unix(),
		UpdatedAt:      c.UpdatedAt.Unix(),
	}

	if c.ParentID != nil {
		proto.ParentId = c.ParentID.String()
	}

	if c.User != nil {
		proto.User = userSummaryToProto(c.User)
	}

	return proto
}

func userSummaryToProto(s *models.UserSummary) *interactionv1.UserSummary {
	if s == nil {
		return nil
	}
	return &interactionv1.UserSummary{
		Id:          s.ID.String(),
		Username:    s.Username,
		DisplayName: s.DisplayName,
		AvatarUrl:   s.AvatarURL,
	}
}

// attachCommentUsers resolves User for each comment via user service when userClient is set.
func (h *InteractionServiceHandler) attachCommentUsers(ctx context.Context, comments []*models.Comment) {
	if h.userClient == nil || len(comments) == 0 {
		return
	}
	ids := make([]uuid.UUID, 0, len(comments))
	seen := make(map[uuid.UUID]bool)
	for _, c := range comments {
		if !seen[c.UserID] {
			seen[c.UserID] = true
			ids = append(ids, c.UserID)
		}
	}
	summaries, err := h.userClient.BatchGetUserSummaries(ctx, ids)
	if err != nil {
		return
	}
	for _, c := range comments {
		if s, ok := summaries[c.UserID]; ok {
			c.User = s
		}
	}
}

func (h *InteractionServiceHandler) filterBlockedUserIDs(ctx context.Context, viewerID uuid.UUID, userIDs []uuid.UUID) ([]uuid.UUID, error) {
	if h.userClient == nil || viewerID == uuid.Nil || len(userIDs) == 0 {
		return userIDs, nil
	}
	blockedMap, err := h.userClient.GetBlockedUserIDs(ctx, viewerID, userIDs)
	if err != nil {
		return nil, err
	}
	if len(blockedMap) == 0 {
		return userIDs, nil
	}
	filtered := make([]uuid.UUID, 0, len(userIDs))
	for _, userID := range userIDs {
		if blockedMap[userID] {
			continue
		}
		filtered = append(filtered, userID)
	}
	return filtered, nil
}

func (h *InteractionServiceHandler) filterBlockedComments(ctx context.Context, viewerID uuid.UUID, comments []*models.Comment) ([]*models.Comment, error) {
	if h.userClient == nil || viewerID == uuid.Nil || len(comments) == 0 {
		return comments, nil
	}
	userIDs := make([]uuid.UUID, 0, len(comments))
	for _, comment := range comments {
		if comment == nil || comment.UserID == uuid.Nil {
			continue
		}
		userIDs = append(userIDs, comment.UserID)
	}
	blockedMap, err := h.userClient.GetBlockedUserIDs(ctx, viewerID, userIDs)
	if err != nil {
		return nil, err
	}
	if len(blockedMap) == 0 {
		return comments, nil
	}
	filtered := make([]*models.Comment, 0, len(comments))
	for _, comment := range comments {
		if comment == nil {
			continue
		}
		if blockedMap[comment.UserID] {
			continue
		}
		filtered = append(filtered, comment)
	}
	return filtered, nil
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

func platformToString(p interactionv1.SharePlatform) string {
	switch p {
	case interactionv1.SharePlatform_SHARE_PLATFORM_INTERNAL:
		return "internal"
	case interactionv1.SharePlatform_SHARE_PLATFORM_COPY_LINK:
		return "copy_link"
	case interactionv1.SharePlatform_SHARE_PLATFORM_WHATSAPP:
		return "whatsapp"
	case interactionv1.SharePlatform_SHARE_PLATFORM_INSTAGRAM:
		return "instagram"
	case interactionv1.SharePlatform_SHARE_PLATFORM_TWITTER:
		return "twitter"
	case interactionv1.SharePlatform_SHARE_PLATFORM_FACEBOOK:
		return "facebook"
	case interactionv1.SharePlatform_SHARE_PLATFORM_TELEGRAM:
		return "telegram"
	case interactionv1.SharePlatform_SHARE_PLATFORM_SNAPCHAT:
		return "snapchat"
	case interactionv1.SharePlatform_SHARE_PLATFORM_SMS:
		return "sms"
	case interactionv1.SharePlatform_SHARE_PLATFORM_EMAIL:
		return "email"
	default:
		return "other"
	}
}

func contentReportReasonToString(r interactionv1.ContentReportReason) string {
	switch r {
	case interactionv1.ContentReportReason_CONTENT_REPORT_REASON_FAKE_OR_MISLEADING:
		return "fake_or_misleading"
	case interactionv1.ContentReportReason_CONTENT_REPORT_REASON_SCAM_OR_FRAUD_ATTEMPT:
		return "scam_or_fraud_attempt"
	case interactionv1.ContentReportReason_CONTENT_REPORT_REASON_INAPPROPRIATE_OR_OFFENSIVE_CONTENT:
		return "inappropriate_or_offensive_content"
	case interactionv1.ContentReportReason_CONTENT_REPORT_REASON_DANGEROUS_OR_ILLEGAL_ACTIVITY:
		return "dangerous_or_illegal_activity"
	case interactionv1.ContentReportReason_CONTENT_REPORT_REASON_HARASSMENT_OR_ABUSIVE_LANGUAGE:
		return "harassment_or_abusive_language"
	case interactionv1.ContentReportReason_CONTENT_REPORT_REASON_NUDITY_OR_SEXUAL_ACTIVITY:
		return "nudity_or_sexual_activity"
	case interactionv1.ContentReportReason_CONTENT_REPORT_REASON_PRIVACY_VIOLATION:
		return "privacy_violation"
	case interactionv1.ContentReportReason_CONTENT_REPORT_REASON_OTHER:
		return "other"
	case interactionv1.ContentReportReason_CONTENT_REPORT_REASON_REVIEW_EXTORTION:
		return "review_extortion"
	default:
		return ""
	}
}

func userReportReasonToString(r interactionv1.UserReportReason) string {
	switch r {
	case interactionv1.UserReportReason_USER_REPORT_REASON_FAKE:
		return "fake"
	case interactionv1.UserReportReason_USER_REPORT_REASON_SCAM:
		return "scam"
	case interactionv1.UserReportReason_USER_REPORT_REASON_MISLEADING:
		return "misleading"
	case interactionv1.UserReportReason_USER_REPORT_REASON_HARASSMENT:
		return "harassment"
	case interactionv1.UserReportReason_USER_REPORT_REASON_SPAM:
		return "spam"
	case interactionv1.UserReportReason_USER_REPORT_REASON_ILLEGAL:
		return "illegal"
	case interactionv1.UserReportReason_USER_REPORT_REASON_SUSPICIOUS:
		return "suspicious"
	case interactionv1.UserReportReason_USER_REPORT_REASON_OTHER:
		return "other"
	default:
		return ""
	}
}

func exitReasonToString(r interactionv1.ContentExitReason) string {
	switch r {
	case interactionv1.ContentExitReason_CONTENT_EXIT_REASON_SCROLL_NEXT:
		return "scroll_next"
	case interactionv1.ContentExitReason_CONTENT_EXIT_REASON_SCROLL_PREV:
		return "scroll_prev"
	case interactionv1.ContentExitReason_CONTENT_EXIT_REASON_BACK:
		return "back"
	case interactionv1.ContentExitReason_CONTENT_EXIT_REASON_PROFILE_TAP:
		return "profile_tap"
	case interactionv1.ContentExitReason_CONTENT_EXIT_REASON_EXTERNAL:
		return "external"
	case interactionv1.ContentExitReason_CONTENT_EXIT_REASON_APP_BACKGROUND:
		return "app_background"
	default:
		return "other"
	}
}

func eventTypeToString(e interactionv1.ContentEventType) string {
	switch e {
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_PLAY:
		return "play"
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_PAUSE:
		return "pause"
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_RESUME:
		return "resume"
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_SEEK:
		return "seek"
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_REPLAY:
		return "replay"
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_SKIP:
		return "skip"
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_COMPLETE:
		return "complete"
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_SOUND_ON:
		return "sound_on"
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_SOUND_OFF:
		return "sound_off"
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_FULLSCREEN_ENTER:
		return "fullscreen_enter"
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_FULLSCREEN_EXIT:
		return "fullscreen_exit"
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_SHARE_INTENT:
		return "share_intent"
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_COMMENT_OPEN:
		return "comment_open"
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_PROFILE_TAP:
		return "profile_tap"
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_HASHTAG_TAP:
		return "hashtag_tap"
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_SOUND_TAP:
		return "sound_tap"
	case interactionv1.ContentEventType_CONTENT_EVENT_TYPE_LOOP:
		return "loop"
	default:
		return "unknown"
	}
}
