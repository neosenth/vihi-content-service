package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/models"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/pkg/errutil"
	natspkg "git.xsenth.com/neosenth/vihi-content-service/internal/interaction/pkg/nats"
)

// View deduplication key format
const viewDedupeKeyFormat = "view:%s:%s" // view:{user_id}:{content_id}

// ==================== VIEW TRACKING ====================

// TrackContentViewInput holds input for tracking a view
type TrackContentViewInput struct {
	ContentID         uuid.UUID
	UserID            *uuid.UUID
	SessionID         string
	Source            string
	ReferrerContentID *uuid.UUID
	DeviceType        string
	AppVersion        string
	CountryCode       string
}

// TrackContentViewOutput holds output from tracking a view
type TrackContentViewOutput struct {
	ViewID    uuid.UUID
	IsNewView bool
}

// TrackContentView tracks a video view session
func (s *InteractionService) TrackContentView(ctx context.Context, input TrackContentViewInput) (*TrackContentViewOutput, error) {
	if input.SessionID == "" {
		return nil, errutil.ErrInvalidSessionID
	}

	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin view transaction: %w", err)
	}
	defer tx.Rollback()

	var existingView *models.ContentView

	if input.UserID != nil {
		lockKey := fmt.Sprintf("view:%s:%s", input.UserID.String(), input.ContentID.String())
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, lockKey); err != nil {
			return nil, fmt.Errorf("acquire view lock: %w", err)
		}

		if s.redis != nil {
			dedupeKey := fmt.Sprintf(viewDedupeKeyFormat, input.UserID.String(), input.ContentID.String())
			viewIDStr, err := s.redis.Get(ctx, dedupeKey).Result()
			if err == nil && viewIDStr != "" {
				if viewID, parseErr := uuid.Parse(viewIDStr); parseErr == nil {
					existingView, _ = s.viewRepo.GetByIDTx(ctx, tx, viewID)
				}
			}
		}

		if existingView == nil {
			existingView, _ = s.viewRepo.GetRecentViewByUserAndContentTx(ctx, tx, *input.UserID, input.ContentID, s.config.ViewSessionWindow)
		}
	}

	if existingView != nil {
		return &TrackContentViewOutput{
			ViewID:    existingView.ID,
			IsNewView: false,
		}, nil
	}

	view := &models.ContentView{
		ContentID:         input.ContentID,
		UserID:            input.UserID,
		SessionID:         input.SessionID,
		ReferrerContentID: input.ReferrerContentID,
		IsSoundOn:         true, // Default
	}

	if input.Source != "" {
		view.ViewSource = &input.Source
	}
	if input.DeviceType != "" {
		view.DeviceType = &input.DeviceType
	}
	if input.AppVersion != "" {
		view.AppVersion = &input.AppVersion
	}
	if input.CountryCode != "" {
		view.CountryCode = &input.CountryCode
	}

	if err := s.viewRepo.CreateTx(ctx, tx, view); err != nil {
		return nil, fmt.Errorf("failed to create view: %w", err)
	}

	startPayload := interactionViewPayload{
		EventType: natspkg.EventTypeViewStarted,
		ContentID: input.ContentID.String(),
		ViewID:    view.ID.String(),
		SessionID: input.SessionID,
		Source:    input.Source,
		IsNewView: true,
	}
	if input.UserID != nil {
		startPayload.UserID = input.UserID.String()
	}
	if input.ReferrerContentID != nil {
		startPayload.ReferrerContentID = input.ReferrerContentID.String()
	}
	if _, err := s.enqueueOutboxEventTx(ctx, tx, natspkg.EventTypeViewStarted, input.ContentID, input.UserID, uuidPtr(view.ID), startPayload); err != nil {
		return nil, fmt.Errorf("enqueue view started event: %w", err)
	}
	countedPayload := startPayload
	countedPayload.EventType = natspkg.EventTypeViewCounted
	if _, err := s.enqueueOutboxEventTx(ctx, tx, natspkg.EventTypeViewCounted, input.ContentID, input.UserID, uuidPtr(view.ID), countedPayload); err != nil {
		return nil, fmt.Errorf("enqueue view counted event: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit view transaction: %w", err)
	}
	if input.UserID != nil && s.redis != nil {
		dedupeKey := fmt.Sprintf(viewDedupeKeyFormat, input.UserID.String(), input.ContentID.String())
		_ = s.redis.Set(ctx, dedupeKey, view.ID.String(), s.config.ViewSessionWindow).Err()
	}

	return &TrackContentViewOutput{
		ViewID:    view.ID,
		IsNewView: true,
	}, nil
}

// UpdateViewProgressInput holds input for updating view progress
type UpdateViewProgressInput struct {
	ViewID          uuid.UUID
	WatchTimeMs     int32
	MediaDurationMs int32
	WatchPercentage float32
	IsSoundOn       bool
	IsFullscreen    bool
}

// UpdateViewProgress updates the watch progress for a view
func (s *InteractionService) UpdateViewProgress(ctx context.Context, input UpdateViewProgressInput) error {
	// Calculate percentage if not provided
	watchPercentage := input.WatchPercentage
	if watchPercentage == 0 && input.MediaDurationMs > 0 {
		watchPercentage = float32(input.WatchTimeMs) / float32(input.MediaDurationMs)
	}

	return s.viewRepo.UpdateProgress(ctx, input.ViewID, input.WatchTimeMs, watchPercentage, input.IsSoundOn, input.IsFullscreen)
}

// CompleteViewSessionInput holds input for completing a view session
type CompleteViewSessionInput struct {
	ViewID            uuid.UUID
	FinalWatchTimeMs  int32
	FinalWatchPercent float32
	ReplayCount       int32
	LoopCount         int32
	ExitReason        string
}

// CompleteViewSession completes a view session
func (s *InteractionService) CompleteViewSession(ctx context.Context, input CompleteViewSessionInput) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin complete view transaction: %w", err)
	}
	defer tx.Rollback()
	view, err := s.viewRepo.GetByIDTx(ctx, tx, input.ViewID)
	if err != nil {
		return fmt.Errorf("failed to get view: %w", err)
	}
	if view == nil {
		return errutil.ErrViewNotFound
	}

	// Complete the view
	if err := s.viewRepo.CompleteTx(ctx, tx, input.ViewID, input.FinalWatchTimeMs, input.FinalWatchPercent, input.ReplayCount, input.LoopCount, input.ExitReason); err != nil {
		return fmt.Errorf("failed to complete view: %w", err)
	}
	payload := interactionViewPayload{
		EventType:       natspkg.EventTypeViewCompleted,
		ContentID:       view.ContentID.String(),
		ViewID:          input.ViewID.String(),
		SessionID:       view.SessionID,
		WatchTimeMs:     input.FinalWatchTimeMs,
		WatchPercentage: input.FinalWatchPercent,
		ReplayCount:     input.ReplayCount,
		LoopCount:       input.LoopCount,
		ExitReason:      input.ExitReason,
	}
	if view.UserID != nil {
		payload.UserID = view.UserID.String()
	}
	if view.ViewSource != nil {
		payload.Source = *view.ViewSource
	}
	if _, err := s.enqueueOutboxEventTx(ctx, tx, natspkg.EventTypeViewCompleted, view.ContentID, view.UserID, uuidPtr(view.ID), payload); err != nil {
		return fmt.Errorf("enqueue view completed event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit complete view transaction: %w", err)
	}
	return nil
}

// ==================== BEHAVIORAL EVENT TRACKING ====================

// TrackContentEventInput holds input for tracking a video event
type TrackContentEventInput struct {
	ContentID          uuid.UUID
	UserID             *uuid.UUID
	SessionID          string
	ViewID             *uuid.UUID
	EventType          string
	PlaybackPositionMs int32
	ClientTimestamp    time.Time
	Metadata           map[string]string
}

// TrackContentEvent tracks a single video event
func (s *InteractionService) TrackContentEvent(ctx context.Context, input TrackContentEventInput) error {
	// Validate event type
	if err := ValidateEventType(input.EventType); err != nil {
		return err
	}

	event := &models.ContentEvent{
		ContentID:       input.ContentID,
		UserID:          input.UserID,
		SessionID:       input.SessionID,
		ViewID:          input.ViewID,
		EventType:       input.EventType,
		ClientTimestamp: input.ClientTimestamp,
	}

	if input.PlaybackPositionMs > 0 {
		event.PlaybackPositionMs = &input.PlaybackPositionMs
	}

	if len(input.Metadata) > 0 {
		event.Metadata = make(models.JSONMap)
		for k, v := range input.Metadata {
			event.Metadata[k] = v
		}
	}

	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin behavioral event transaction: %w", err)
	}
	defer tx.Rollback()
	if err := s.eventRepo.CreateTx(ctx, tx, event); err != nil {
		return fmt.Errorf("failed to create event: %w", err)
	}
	payload := interactionBehavioralPayload{
		EventType:          natspkg.EventTypeBehavioral,
		ContentID:          input.ContentID.String(),
		SessionID:          input.SessionID,
		BehaviorType:       input.EventType,
		PlaybackPositionMs: input.PlaybackPositionMs,
		Metadata:           input.Metadata,
	}
	if input.UserID != nil {
		payload.UserID = input.UserID.String()
	}
	if input.ViewID != nil {
		payload.ViewID = input.ViewID.String()
	}
	if _, err := s.enqueueOutboxEventTx(ctx, tx, natspkg.EventTypeBehavioral, input.ContentID, input.UserID, input.ViewID, payload); err != nil {
		return fmt.Errorf("enqueue behavioral event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit behavioral event transaction: %w", err)
	}
	return nil
}

// BatchTrackEventsInput holds input for batch event tracking
type BatchTrackEventsInput struct {
	Events    []TrackContentEventInput
	SessionID string
}

// BatchTrackEvents tracks multiple events in a batch
func (s *InteractionService) BatchTrackEvents(ctx context.Context, input BatchTrackEventsInput) (int, int, error) {
	if len(input.Events) == 0 {
		return 0, 0, nil
	}

	events := make([]*models.ContentEvent, 0, len(input.Events))
	rejected := 0

	for _, e := range input.Events {
		// Validate event type
		if err := ValidateEventType(e.EventType); err != nil {
			rejected++
			continue
		}

		event := &models.ContentEvent{
			ContentID:       e.ContentID,
			UserID:          e.UserID,
			SessionID:       input.SessionID,
			ViewID:          e.ViewID,
			EventType:       e.EventType,
			ClientTimestamp: e.ClientTimestamp,
		}

		if e.PlaybackPositionMs > 0 {
			event.PlaybackPositionMs = &e.PlaybackPositionMs
		}

		if len(e.Metadata) > 0 {
			event.Metadata = make(models.JSONMap)
			for k, v := range e.Metadata {
				event.Metadata[k] = v
			}
		}

		events = append(events, event)
	}

	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, len(input.Events), fmt.Errorf("begin batch event transaction: %w", err)
	}
	defer tx.Rollback()
	inserted, err := s.eventRepo.BatchCreateTx(ctx, tx, events)
	if err != nil {
		return 0, len(input.Events), fmt.Errorf("failed to batch create events: %w", err)
	}
	for idx, event := range events {
		userIDPtr := event.UserID
		viewIDPtr := event.ViewID
		var payloadMetadata map[string]string
		if len(input.Events[idx].Metadata) > 0 {
			payloadMetadata = make(map[string]string, len(input.Events[idx].Metadata))
			for key, value := range input.Events[idx].Metadata {
				payloadMetadata[key] = value
			}
		}
		payload := interactionBehavioralPayload{
			EventType:    natspkg.EventTypeBehavioral,
			ContentID:    event.ContentID.String(),
			SessionID:    event.SessionID,
			BehaviorType: event.EventType,
			Metadata:     payloadMetadata,
		}
		if userIDPtr != nil {
			payload.UserID = userIDPtr.String()
		}
		if viewIDPtr != nil {
			payload.ViewID = viewIDPtr.String()
		}
		if event.PlaybackPositionMs != nil {
			payload.PlaybackPositionMs = *event.PlaybackPositionMs
		}
		if _, err := s.enqueueOutboxEventTx(ctx, tx, natspkg.EventTypeBehavioral, event.ContentID, userIDPtr, viewIDPtr, payload); err != nil {
			return inserted, rejected, fmt.Errorf("enqueue batch behavioral event: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return inserted, rejected, fmt.Errorf("commit batch event transaction: %w", err)
	}
	return inserted, rejected, nil
}

// ==================== ANALYTICS ====================

// GetContentInteractionState returns all interaction states for a video
func (s *InteractionService) GetContentInteractionState(ctx context.Context, userID, contentID uuid.UUID) (*models.ContentInteractionState, error) {
	state := &models.ContentInteractionState{}
	if s.flagsRepo != nil {
		m, _ := s.flagsRepo.GetBatch(ctx, userID, []uuid.UUID{contentID})
		if st := m[contentID]; st != nil {
			state.IsLiked = st.IsLiked
			state.IsBookmarked = st.IsBookmarked
			state.HasCommented = st.HasCommented
		}
	} else {
		isLiked, _ := s.likeRepo.IsContentLiked(ctx, userID, contentID)
		state.IsLiked = isLiked
		isBookmarked, _ := s.bookmarkRepo.IsBookmarked(ctx, userID, contentID)
		state.IsBookmarked = isBookmarked
		hasCommented, _ := s.commentRepo.HasUserCommented(ctx, userID, contentID)
		state.HasCommented = hasCommented
	}

	// Get counts
	likeCount, _ := s.likeRepo.GetContentLikeCount(ctx, contentID)
	state.LikeCount = likeCount

	commentCount, _ := s.commentRepo.GetContentCommentCount(ctx, contentID)
	state.CommentCount = commentCount

	shareCount, _ := s.shareRepo.GetContentShareCount(ctx, contentID)
	state.ShareCount = shareCount

	bookmarkCount, _ := s.bookmarkRepo.GetContentBookmarkCount(ctx, contentID)
	state.BookmarkCount = bookmarkCount

	viewCount, _ := s.viewRepo.GetContentViewCount(ctx, contentID)
	state.ViewCount = viewCount

	return state, nil
}

// BatchGetContentInteractionStates returns interaction states for multiple videos (single read from user_content_interaction_flags).
func (s *InteractionService) BatchGetContentInteractionStates(ctx context.Context, userID uuid.UUID, contentIDs []uuid.UUID) (map[uuid.UUID]*models.ContentInteractionState, error) {
	if len(contentIDs) == 0 {
		return make(map[uuid.UUID]*models.ContentInteractionState), nil
	}
	if s.flagsRepo != nil {
		return s.flagsRepo.GetBatch(ctx, userID, contentIDs)
	}
	// Fallback: no flags table (e.g. before migration)
	result := make(map[uuid.UUID]*models.ContentInteractionState)
	for _, contentID := range contentIDs {
		result[contentID] = &models.ContentInteractionState{}
	}
	return result, nil
}

// GetContentEngagementStats returns engagement statistics for a video
func (s *InteractionService) GetContentEngagementStats(ctx context.Context, contentID uuid.UUID) (*models.ContentEngagementStats, error) {
	// Try to get from stats table first
	var stats *models.ContentEngagementStats
	if s.statsRepo != nil {
		var err error
		stats, err = s.statsRepo.GetContentEngagementStats(ctx, contentID)
		if err != nil {
			return nil, fmt.Errorf("failed to get video stats: %w", err)
		}

		if stats != nil {
			return stats, nil
		}
	}

	// Calculate stats on the fly if not cached
	viewStats, _ := s.viewRepo.GetContentViewStats(ctx, contentID)
	likeCount, _ := s.likeRepo.GetContentLikeCount(ctx, contentID)
	commentCount, _ := s.commentRepo.GetContentCommentCount(ctx, contentID)
	shareCount, _ := s.shareRepo.GetContentShareCount(ctx, contentID)
	bookmarkCount, _ := s.bookmarkRepo.GetContentBookmarkCount(ctx, contentID)

	stats = &models.ContentEngagementStats{
		ContentID:     contentID,
		LikeCount:     likeCount,
		CommentCount:  commentCount,
		ShareCount:    shareCount,
		BookmarkCount: bookmarkCount,
	}

	if viewStats != nil {
		stats.ViewCount = viewStats.ViewCount
		stats.UniqueViewers = viewStats.UniqueViewers
		stats.TotalWatchTimeMs = viewStats.TotalWatchTimeMs
		stats.AvgWatchPercentage = viewStats.AvgWatchPercentage
		stats.ReplayCount = viewStats.TotalReplays
		stats.SkipCount = viewStats.SkipCount

		if viewStats.ViewCount > 0 {
			stats.CompletionRate = float32(viewStats.CompletionCount) / float32(viewStats.ViewCount)
			stats.EngagementRate = float32(likeCount+commentCount+shareCount) / float32(viewStats.ViewCount)
		}
	}

	return stats, nil
}

// BatchGetContentEngagementStats returns engagement stats for multiple videos (for discovery).
// Missing stats-table rows are computed on the fly so list callers can recover
// when projections are delayed or absent.
func (s *InteractionService) BatchGetContentEngagementStats(ctx context.Context, contentIDs []uuid.UUID) (map[uuid.UUID]*models.ContentEngagementStats, error) {
	result := make(map[uuid.UUID]*models.ContentEngagementStats)
	if len(contentIDs) == 0 {
		return result, nil
	}

	uniqueContentIDs := make([]uuid.UUID, 0, len(contentIDs))
	seen := make(map[uuid.UUID]struct{}, len(contentIDs))
	for _, contentID := range contentIDs {
		if contentID == uuid.Nil {
			continue
		}
		if _, exists := seen[contentID]; exists {
			continue
		}
		seen[contentID] = struct{}{}
		uniqueContentIDs = append(uniqueContentIDs, contentID)
	}

	if len(uniqueContentIDs) == 0 {
		return result, nil
	}

	if s.statsRepo != nil {
		cached, err := s.statsRepo.GetContentEngagementStatsBatch(ctx, uniqueContentIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to get video stats batch: %w", err)
		}
		for contentID, stats := range cached {
			if stats != nil {
				result[contentID] = stats
			}
		}
	}

	for _, contentID := range uniqueContentIDs {
		if _, exists := result[contentID]; exists {
			continue
		}
		stats, err := s.GetContentEngagementStats(ctx, contentID)
		if err != nil {
			return nil, fmt.Errorf("failed to compute engagement stats for %s: %w", contentID, err)
		}
		if stats != nil {
			result[contentID] = stats
		}
	}

	return result, nil
}

// GetUserEngagementProfile returns the engagement profile for a user
func (s *InteractionService) GetUserEngagementProfile(ctx context.Context, userID uuid.UUID) (*models.UserEngagementProfile, error) {
	return s.statsRepo.GetUserEngagementProfile(ctx, userID)
}
