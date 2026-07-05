package handler

import (
	"context"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/pkg/errutil"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/service"

	interactionv1 "git.xsenth.com/neosenth/vihi-gen-go/interaction/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/interaction/v1/interactionv1connect"
)

// InternalInteractionServiceHandler implements the InternalInteractionService RPC handlers.
type InternalInteractionServiceHandler struct {
	svc *service.InteractionService
}

// NewInternalInteractionServiceHandler creates a new internal interaction service handler.
func NewInternalInteractionServiceHandler(svc *service.InteractionService) *InternalInteractionServiceHandler {
	return &InternalInteractionServiceHandler{svc: svc}
}

// Ensure we implement the interface.
var _ interactionv1connect.InternalInteractionServiceHandler = (*InternalInteractionServiceHandler)(nil)

// GetUserEngagementProfile returns the engagement profile for a user (internal only).
// User ID comes from the request.
func (h *InternalInteractionServiceHandler) GetUserEngagementProfile(
	ctx context.Context,
	req *connect.Request[interactionv1.GetUserEngagementProfileRequest],
) (*connect.Response[interactionv1.GetUserEngagementProfileResponse], error) {
	if req.Msg.GetUserId() == "" {
		return nil, errutil.NewInvalidArgumentError("user_id is required")
	}

	userID, err := uuid.Parse(req.Msg.GetUserId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid user_id")
	}

	profile, err := h.svc.GetUserEngagementProfile(ctx, userID)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	if profile == nil {
		return connect.NewResponse(&interactionv1.GetUserEngagementProfileResponse{}), nil
	}

	contentPrefs := make([]*interactionv1.ContentPreference, len(profile.ContentPreferences))
	for i, p := range profile.ContentPreferences {
		contentPrefs[i] = &interactionv1.ContentPreference{
			Category:      p.Category,
			AffinityScore: p.AffinityScore,
		}
	}

	return connect.NewResponse(&interactionv1.GetUserEngagementProfileResponse{
		ContentPreferences:        contentPrefs,
		PreferredHashtags:         profile.PreferredHashtags,
		PreferredSounds:           profile.PreferredSounds,
		PreferredCreators:         profile.PreferredCreators,
		AvgWatchTimeSeconds:       profile.AvgWatchTimeSeconds,
		AvgSessionDurationMinutes: profile.AvgSessionDurationMinutes,
		AvgContentsPerSession:     profile.AvgVideosPerSession,
		LikeRate:                  profile.LikeRate,
		CommentRate:               profile.CommentRate,
		ShareRate:                 profile.ShareRate,
		TotalWatchTimeMs:          profile.TotalWatchTimeMs,
		TotalContentsWatched:      profile.TotalVideosWatched,
		TotalLikes:                profile.TotalLikes,
		TotalComments:             profile.TotalComments,
		TotalShares:               profile.TotalShares,
	}), nil
}

// BatchGetContentInteractionStates returns interaction states for multiple content items (internal only).
// Target user ID is passed via X-Target-User-ID header by the calling service (e.g. search-service).
// We use X-Target-User-ID to avoid conflicting with gateway auth header X-User-ID.
func (h *InternalInteractionServiceHandler) BatchGetContentInteractionStates(
	ctx context.Context,
	req *connect.Request[interactionv1.BatchGetContentInteractionStatesRequest],
) (*connect.Response[interactionv1.BatchGetContentInteractionStatesResponse], error) {
	userIDStr := req.Header().Get("X-Target-User-ID")
	if userIDStr == "" {
		return nil, errutil.NewInvalidArgumentError("X-Target-User-ID header is required for internal BatchGetContentInteractionStates")
	}

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid X-Target-User-ID")
	}

	contentIDs := make([]uuid.UUID, 0, len(req.Msg.GetContentIds()))
	for _, id := range req.Msg.GetContentIds() {
		if parsed, err := uuid.Parse(id); err == nil {
			contentIDs = append(contentIDs, parsed)
		}
	}

	states, err := h.svc.BatchGetContentInteractionStates(ctx, userID, contentIDs)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	protoStates := make(map[string]*interactionv1.ContentInteractionState)
	for contentID, state := range states {
		protoStates[contentID.String()] = &interactionv1.ContentInteractionState{
			IsLiked:            state.IsLiked,
			IsBookmarked:       state.IsBookmarked,
			IsFollowingCreator: state.IsFollowingCreator,
			IsCommented:        state.HasCommented,
		}
	}

	return connect.NewResponse(&interactionv1.BatchGetContentInteractionStatesResponse{
		States: protoStates,
	}), nil
}

// BatchGetContentEngagementStats returns aggregate engagement counts for multiple
// content items (internal only). Invalid content IDs are skipped so list callers
// can tolerate partial data issues without failing the entire response.
func (h *InternalInteractionServiceHandler) BatchGetContentEngagementStats(
	ctx context.Context,
	req *connect.Request[interactionv1.BatchGetContentEngagementStatsRequest],
) (*connect.Response[interactionv1.BatchGetContentEngagementStatsResponse], error) {
	contentIDs := make([]uuid.UUID, 0, len(req.Msg.GetContentIds()))
	for _, id := range req.Msg.GetContentIds() {
		if parsed, err := uuid.Parse(id); err == nil {
			contentIDs = append(contentIDs, parsed)
		}
	}

	stats, err := h.svc.BatchGetContentEngagementStats(ctx, contentIDs)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	protoStats := make(map[string]*interactionv1.ContentEngagementCounts, len(stats))
	for contentID, stat := range stats {
		if stat == nil {
			continue
		}
		protoStats[contentID.String()] = &interactionv1.ContentEngagementCounts{
			ViewCount:     stat.ViewCount,
			LikeCount:     stat.LikeCount,
			CommentCount:  stat.CommentCount,
			ShareCount:    stat.ShareCount,
			BookmarkCount: stat.BookmarkCount,
		}
	}

	return connect.NewResponse(&interactionv1.BatchGetContentEngagementStatsResponse{
		Stats: protoStats,
	}), nil
}

// GetUserBookmarks returns bookmarks for a user (internal only). user_id comes from the request.
// Called by feed-service for GetBookmarkFeed.
func (h *InternalInteractionServiceHandler) GetUserBookmarks(
	ctx context.Context,
	req *connect.Request[interactionv1.GetUserBookmarksInternalRequest],
) (*connect.Response[interactionv1.GetUserBookmarksResponse], error) {
	if req.Msg.GetUserId() == "" {
		return nil, errutil.NewInvalidArgumentError("user_id is required")
	}

	userID, err := uuid.Parse(req.Msg.GetUserId())
	if err != nil {
		return nil, errutil.NewInvalidArgumentError("invalid user_id")
	}

	var collectionID *uuid.UUID
	if req.Msg.GetCollectionId() != "" {
		id, parseErr := uuid.Parse(req.Msg.GetCollectionId())
		if parseErr == nil {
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
