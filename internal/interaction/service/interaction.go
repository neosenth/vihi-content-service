package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/redis/go-redis/v9"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/client"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/models"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/pkg/errutil"
	natspkg "git.xsenth.com/neosenth/vihi-content-service/internal/interaction/pkg/nats"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/repository"
)

var usernameMentionRegex = regexp.MustCompile(`(?:^|[^a-zA-Z0-9._])@([a-zA-Z0-9._]{3,30})`)

const maxMentionsPerComment = 10

type MentionResolver interface {
	ResolveMentionedUserIDs(ctx context.Context, usernames []string) ([]uuid.UUID, error)
}

type userSummaryResolver interface {
	BatchGetUserSummaries(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]*models.UserSummary, error)
}

type blockStatusResolver interface {
	GetBlockedUserIDs(ctx context.Context, requesterID uuid.UUID, targetIDs []uuid.UUID) (map[uuid.UUID]bool, error)
}

// Config holds service configuration
type Config struct {
	MaxCommentLength  int
	ViewSessionWindow time.Duration
	DefaultPageSize   int
	MaxPageSize       int
	RedisKeyPrefix    string
	LikeRateLimit     int // per user per minute (0 = disabled)
	CommentRateLimit  int // per user per minute (0 = disabled)
}

// DefaultConfig returns default configuration
func DefaultConfig() Config {
	return Config{
		MaxCommentLength:  1000,
		ViewSessionWindow: 30 * time.Minute,
		DefaultPageSize:   20,
		MaxPageSize:       100,
		LikeRateLimit:     100,
		CommentRateLimit:  30,
	}
}

// InteractionService handles all interaction business logic
type InteractionService struct {
	db              *sqlx.DB
	config          Config
	redis           *redis.Client
	natsPublisher   *natspkg.Publisher
	mentionResolver MentionResolver
	contentClient   *client.ContentClient
	blockResolver   blockStatusResolver

	likeRepo     *repository.LikeRepository
	commentRepo  *repository.CommentRepository
	shareRepo    *repository.ShareRepository
	bookmarkRepo *repository.BookmarkRepository
	viewRepo     *repository.ViewRepository
	eventRepo    *repository.EventRepository
	eventLogRepo *repository.InteractionEventLogRepository
	outboxRepo   *repository.InteractionOutboxRepository
	reportRepo   *repository.ReportRepository
	statsRepo    *repository.StatsRepository
	flagsRepo    *repository.InteractionFlagsRepository
	funnelRepo   *repository.FunnelRepository
}

// NewInteractionService creates a new interaction service
func NewInteractionService(
	db *sqlx.DB,
	config Config,
	redis *redis.Client,
	natsPublisher *natspkg.Publisher,
	likeRepo *repository.LikeRepository,
	commentRepo *repository.CommentRepository,
	shareRepo *repository.ShareRepository,
	bookmarkRepo *repository.BookmarkRepository,
	viewRepo *repository.ViewRepository,
	eventRepo *repository.EventRepository,
	eventLogRepo *repository.InteractionEventLogRepository,
	outboxRepo *repository.InteractionOutboxRepository,
	reportRepo *repository.ReportRepository,
	statsRepo *repository.StatsRepository,
	flagsRepo *repository.InteractionFlagsRepository,
) *InteractionService {
	return &InteractionService{
		db:            db,
		config:        config,
		redis:         redis,
		natsPublisher: natsPublisher,
		likeRepo:      likeRepo,
		commentRepo:   commentRepo,
		shareRepo:     shareRepo,
		bookmarkRepo:  bookmarkRepo,
		viewRepo:      viewRepo,
		eventRepo:     eventRepo,
		eventLogRepo:  eventLogRepo,
		outboxRepo:    outboxRepo,
		reportRepo:    reportRepo,
		statsRepo:     statsRepo,
		flagsRepo:     flagsRepo,
		// Built from db here rather than threaded through the constructor: the
		// funnel repo has no dependencies beyond the pool, so wiring it inline
		// keeps main.go and every caller of NewInteractionService unchanged.
		funnelRepo: repository.NewFunnelRepository(db),
	}
}

func (s *InteractionService) SetMentionResolver(resolver MentionResolver) {
	s.mentionResolver = resolver
}

func (s *InteractionService) SetBlockResolver(resolver blockStatusResolver) {
	s.blockResolver = resolver
}

// SetContentClient registers InternalContentService for canonical content ownership lookups.
func (s *InteractionService) SetContentClient(c *client.ContentClient) {
	s.contentClient = c
}

func (s *InteractionService) resolveContentCreatorID(ctx context.Context, contentID uuid.UUID) (uuid.UUID, error) {
	if contentID == uuid.Nil || s.contentClient == nil {
		return uuid.Nil, nil
	}
	items, err := s.contentClient.BatchGetContentsByIDs(ctx, []string{contentID.String()})
	if err != nil {
		return uuid.Nil, fmt.Errorf("load content creator: %w", err)
	}
	item := items[contentID.String()]
	if item == nil || strings.TrimSpace(item.GetCreatorId()) == "" {
		return uuid.Nil, errutil.ErrVideoNotFound
	}
	creatorID, err := uuid.Parse(strings.TrimSpace(item.GetCreatorId()))
	if err != nil {
		return uuid.Nil, errutil.ErrVideoNotFound
	}
	return creatorID, nil
}

func (s *InteractionService) ensureUsersNotBlocked(ctx context.Context, requesterID uuid.UUID, targetIDs ...uuid.UUID) error {
	if requesterID == uuid.Nil || s.blockResolver == nil || len(targetIDs) == 0 {
		return nil
	}
	blockedMap, err := s.blockResolver.GetBlockedUserIDs(ctx, requesterID, targetIDs)
	if err != nil {
		return fmt.Errorf("resolve block status: %w", err)
	}
	for _, targetID := range targetIDs {
		if targetID == uuid.Nil || targetID == requesterID {
			continue
		}
		if blockedMap[targetID] {
			return fmt.Errorf("%w: blocked user relationship", errutil.ErrForbidden)
		}
	}
	return nil
}

func (s *InteractionService) ensureContentInteractionAllowed(ctx context.Context, requesterID, contentID uuid.UUID) error {
	creatorID, err := s.resolveContentCreatorID(ctx, contentID)
	if err != nil {
		return err
	}
	return s.ensureUsersNotBlocked(ctx, requesterID, creatorID)
}

// ==================== LIKE OPERATIONS ====================

// LikeVideo likes a video (toggle behavior)
func (s *InteractionService) LikeVideo(ctx context.Context, userID, contentID uuid.UUID) (bool, int64, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return false, 0, fmt.Errorf("begin like transaction: %w", err)
	}
	defer tx.Rollback()

	isLiked, err := s.likeRepo.IsContentLikedTx(ctx, tx, userID, contentID)
	if err != nil {
		return false, 0, fmt.Errorf("failed to check like status: %w", err)
	}

	var ownerID uuid.UUID
	newIsLiked := false
	if isLiked {
		if err := s.likeRepo.DeleteContentLikeTx(ctx, tx, userID, contentID); err != nil {
			return false, 0, fmt.Errorf("failed to unlike content: %w", err)
		}
	} else {
		ownerID, err = s.resolveInteractionOwner(ctx, userID, contentID)
		if err != nil {
			return false, 0, err
		}
		if err := s.checkLikeRateLimit(ctx, userID); err != nil {
			return false, 0, err
		}
		if _, err := s.likeRepo.CreateContentLikeTx(ctx, tx, userID, contentID); err != nil {
			return false, 0, fmt.Errorf("failed to like content: %w", err)
		}
		newIsLiked = true
	}

	count, err := s.likeRepo.GetContentLikeCountTx(ctx, tx, contentID)
	if err != nil {
		return false, 0, fmt.Errorf("failed to count likes: %w", err)
	}

	if newIsLiked || isLiked {
		eventType := natspkg.EventTypeLikeCreated
		if !newIsLiked {
			eventType = natspkg.EventTypeLikeDeleted
		}
		if _, err := s.enqueueOutboxEventTx(ctx, tx, eventType, contentID, uuidPtr(userID), nil, interactionLikePayload{
			EventType: eventType,
			UserID:    userID.String(),
			ContentID: contentID.String(),
			OwnerID:   ownerID.String(),
			IsLiked:   newIsLiked,
			LikeCount: count,
		}); err != nil {
			return false, 0, fmt.Errorf("enqueue like event: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return false, 0, fmt.Errorf("commit like transaction: %w", err)
	}
	if s.flagsRepo != nil {
		_ = s.flagsRepo.SetLiked(context.Background(), userID, contentID, newIsLiked)
	}
	return newIsLiked, count, nil
}

// UnlikeVideo explicitly unlikes a video
func (s *InteractionService) UnlikeVideo(ctx context.Context, userID, contentID uuid.UUID) (int64, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin unlike transaction: %w", err)
	}
	defer tx.Rollback()
	if err := s.likeRepo.DeleteContentLikeTx(ctx, tx, userID, contentID); err != nil {
		return 0, fmt.Errorf("failed to unlike content: %w", err)
	}
	count, err := s.likeRepo.GetContentLikeCountTx(ctx, tx, contentID)
	if err != nil {
		return 0, fmt.Errorf("failed to count likes: %w", err)
	}
	if _, err := s.enqueueOutboxEventTx(ctx, tx, natspkg.EventTypeLikeDeleted, contentID, uuidPtr(userID), nil, interactionLikePayload{
		EventType: natspkg.EventTypeLikeDeleted,
		UserID:    userID.String(),
		ContentID: contentID.String(),
		IsLiked:   false,
		LikeCount: count,
	}); err != nil {
		return 0, fmt.Errorf("enqueue unlike event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit unlike transaction: %w", err)
	}
	if s.flagsRepo != nil {
		_ = s.flagsRepo.SetLiked(context.Background(), userID, contentID, false)
	}
	return count, nil
}

// IsContentLiked checks if a user has liked a video
func (s *InteractionService) IsContentLiked(ctx context.Context, userID, contentID uuid.UUID) (bool, error) {
	return s.likeRepo.IsContentLiked(ctx, userID, contentID)
}

// GetContentLikers returns users who liked a video
func (s *InteractionService) GetContentLikers(ctx context.Context, contentID uuid.UUID, limit, offset int) ([]uuid.UUID, int64, error) {
	limit, offset = s.normalizePagination(limit, offset)
	return s.likeRepo.GetContentLikers(ctx, contentID, limit, offset)
}

// GetUserLikes returns videos liked by a user
func (s *InteractionService) GetUserLikes(ctx context.Context, userID uuid.UUID, limit, offset int) ([]models.LikedContent, int64, error) {
	limit, offset = s.normalizePagination(limit, offset)
	return s.likeRepo.GetUserLikedContents(ctx, userID, limit, offset)
}

// ==================== COMMENT OPERATIONS ====================

// CreateComment creates a new comment
func (s *InteractionService) CreateComment(ctx context.Context, userID, contentID uuid.UUID, content string, parentID *uuid.UUID) (*models.Comment, error) {
	ownerID, err := s.resolveInteractionOwner(ctx, userID, contentID)
	if err != nil {
		return nil, err
	}
	if err := s.checkCommentRateLimit(ctx, userID); err != nil {
		return nil, err
	}
	// Validate content
	if err := ValidateCommentContent(content, s.config.MaxCommentLength); err != nil {
		return nil, err
	}

	// Sanitize content
	content = SanitizeCommentContent(content)

	var parentUserID string
	// If this is a reply, verify parent exists
	if parentID != nil {
		parent, err := s.commentRepo.GetByID(ctx, *parentID)
		if err != nil {
			return nil, fmt.Errorf("failed to verify parent comment: %w", err)
		}
		if parent == nil {
			return nil, errutil.ErrCommentNotFound
		}
		if err := s.ensureUsersNotBlocked(ctx, userID, parent.UserID); err != nil {
			return nil, err
		}
		parentUserID = parent.UserID.String()
	}

	comment := &models.Comment{
		ContentID: contentID,
		UserID:    userID,
		ParentID:  parentID,
		Content:   content,
	}

	mentionedUserIDs := s.resolveMentionedUserIDs(ctx, content, userID)
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin comment transaction: %w", err)
	}
	defer tx.Rollback()
	if err := s.commentRepo.CreateTx(ctx, tx, comment); err != nil {
		return nil, fmt.Errorf("failed to create comment: %w", err)
	}
	count, err := s.commentRepo.GetContentCommentCountTx(ctx, tx, contentID)
	if err != nil {
		return nil, fmt.Errorf("failed to count comments: %w", err)
	}
	basePayload := interactionCommentPayload{
		EventType:        natspkg.EventTypeCommentCreated,
		UserID:           userID.String(),
		ContentID:        contentID.String(),
		CommentID:        comment.ID.String(),
		OwnerID:          ownerID.String(),
		ParentUserID:     parentUserID,
		Content:          content,
		CommentCount:     count,
		CountDelta:       1,
		MentionedUserIDs: mentionedUserIDs,
	}
	if parentID != nil {
		basePayload.ParentID = parentID.String()
	}
	if _, err := s.enqueueOutboxEventTx(ctx, tx, natspkg.EventTypeCommentCreated, contentID, uuidPtr(userID), uuidPtr(comment.ID), basePayload); err != nil {
		return nil, fmt.Errorf("enqueue comment event: %w", err)
	}
	if parentID != nil {
		replyPayload := basePayload
		replyPayload.EventType = natspkg.EventTypeReplyCreated
		if _, err := s.enqueueOutboxEventTx(ctx, tx, natspkg.EventTypeReplyCreated, contentID, uuidPtr(userID), uuidPtr(comment.ID), replyPayload); err != nil {
			return nil, fmt.Errorf("enqueue reply event: %w", err)
		}
	}
	if len(mentionedUserIDs) > 0 {
		mentionPayload := basePayload
		mentionPayload.EventType = natspkg.EventTypeMentionCreated
		if _, err := s.enqueueOutboxEventTx(ctx, tx, natspkg.EventTypeMentionCreated, contentID, uuidPtr(userID), uuidPtr(comment.ID), mentionPayload); err != nil {
			return nil, fmt.Errorf("enqueue mention event: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit comment transaction: %w", err)
	}
	if s.flagsRepo != nil {
		_ = s.flagsRepo.SetCommented(context.Background(), userID, contentID, true)
	}
	return comment, nil
}

func extractMentionedUsernames(content string) []string {
	matches := usernameMentionRegex.FindAllStringSubmatch(content, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	usernames := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		username := strings.TrimSpace(m[1])
		if username == "" {
			continue
		}
		key := strings.ToLower(username)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		usernames = append(usernames, username)
		if len(usernames) >= maxMentionsPerComment {
			break
		}
	}
	return usernames
}

func (s *InteractionService) resolveMentionedUserIDs(
	ctx context.Context,
	content string,
	authorID uuid.UUID,
) []string {
	if s.mentionResolver == nil {
		return nil
	}
	usernames := extractMentionedUsernames(content)
	if len(usernames) == 0 {
		return nil
	}
	ids, err := s.mentionResolver.ResolveMentionedUserIDs(ctx, usernames)
	if err != nil || len(ids) == 0 {
		return nil
	}
	result := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id == uuid.Nil || id == authorID {
			continue
		}
		key := id.String()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, key)
	}
	return result
}

// UpdateComment updates a comment
func (s *InteractionService) UpdateComment(ctx context.Context, userID, commentID uuid.UUID, content string) (*models.Comment, error) {
	// Get comment
	comment, err := s.commentRepo.GetByID(ctx, commentID)
	if err != nil {
		return nil, fmt.Errorf("failed to get comment: %w", err)
	}
	if comment == nil {
		return nil, errutil.ErrCommentNotFound
	}

	// Verify ownership
	if comment.UserID != userID {
		return nil, errutil.ErrNotOwner
	}

	// Check if deleted
	if comment.IsDeleted {
		return nil, errutil.ErrCommentDeleted
	}

	// Validate content
	if err := ValidateCommentContent(content, s.config.MaxCommentLength); err != nil {
		return nil, err
	}

	// Sanitize and update
	content = SanitizeCommentContent(content)
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin comment update transaction: %w", err)
	}
	defer tx.Rollback()
	if err := s.commentRepo.UpdateTx(ctx, tx, commentID, content); err != nil {
		return nil, fmt.Errorf("failed to update comment: %w", err)
	}
	if _, err := s.enqueueOutboxEventTx(ctx, tx, natspkg.EventTypeCommentUpdated, comment.ContentID, uuidPtr(userID), uuidPtr(commentID), interactionCommentPayload{
		EventType: natspkg.EventTypeCommentUpdated,
		UserID:    userID.String(),
		ContentID: comment.ContentID.String(),
		CommentID: commentID.String(),
		Content:   content,
	}); err != nil {
		return nil, fmt.Errorf("enqueue comment update event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit comment update transaction: %w", err)
	}
	comment.Content = content
	return comment, nil
}

// DeleteComment deletes/tombstones a comment and returns authoritative counters.
func (s *InteractionService) DeleteComment(ctx context.Context, userID, commentID uuid.UUID) (int64, int64, error) {
	// Get comment
	comment, err := s.commentRepo.GetByID(ctx, commentID)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to get comment: %w", err)
	}
	if comment == nil {
		return 0, 0, errutil.ErrCommentNotFound
	}

	// Verify ownership
	if comment.UserID != userID {
		return 0, 0, errutil.ErrNotOwner
	}

	if comment.IsDeleted {
		return 0, 0, errutil.ErrCommentDeleted
	}

	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("begin comment delete transaction: %w", err)
	}
	defer tx.Rollback()
	afterCount, countDelta, err := s.commentRepo.DeleteAndReconcileCountsTx(ctx, tx, commentID, comment.ContentID, false)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to delete/reconcile comment counts: %w", err)
	}
	if _, err := s.enqueueOutboxEventTx(ctx, tx, natspkg.EventTypeCommentDeleted, comment.ContentID, uuidPtr(userID), uuidPtr(commentID), interactionCommentPayload{
		EventType:    natspkg.EventTypeCommentDeleted,
		UserID:       userID.String(),
		ContentID:    comment.ContentID.String(),
		CommentID:    commentID.String(),
		CommentCount: afterCount,
		CountDelta:   countDelta,
	}); err != nil {
		return 0, 0, fmt.Errorf("enqueue comment delete event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("commit comment delete transaction: %w", err)
	}
	if s.flagsRepo != nil {
		hasOther, _ := s.commentRepo.HasUserCommented(ctx, userID, comment.ContentID)
		if !hasOther {
			_ = s.flagsRepo.SetCommented(context.Background(), userID, comment.ContentID, false)
		}
	}
	return afterCount, countDelta, nil
}

// GetContentComments returns comments for a content item.
func (s *InteractionService) GetContentComments(ctx context.Context, contentID uuid.UUID, sortBy string, limit, offset int) ([]*models.Comment, int64, error) {
	limit, offset = s.normalizePagination(limit, offset)
	sort := models.ValidateCommentSortBy(sortBy)
	return s.commentRepo.GetContentComments(ctx, contentID, sort, limit, offset)
}

// GetCommentReplies returns replies to a comment
func (s *InteractionService) GetCommentReplies(ctx context.Context, commentID uuid.UUID, limit, offset int) ([]*models.Comment, int64, error) {
	limit, offset = s.normalizePagination(limit, offset)
	return s.commentRepo.GetCommentReplies(ctx, commentID, limit, offset)
}

// HydrateCommentLikeState stamps viewer-specific like state onto comment models.
func (s *InteractionService) HydrateCommentLikeState(ctx context.Context, userID uuid.UUID, comments []*models.Comment) error {
	if userID == uuid.Nil || len(comments) == 0 {
		return nil
	}

	commentIDs := make([]uuid.UUID, 0, len(comments))
	seen := make(map[uuid.UUID]struct{}, len(comments))
	for _, comment := range comments {
		if comment == nil || comment.ID == uuid.Nil {
			continue
		}
		if _, ok := seen[comment.ID]; ok {
			continue
		}
		seen[comment.ID] = struct{}{}
		commentIDs = append(commentIDs, comment.ID)
	}
	if len(commentIDs) == 0 {
		return nil
	}

	likedByCommentID, err := s.likeRepo.BatchCheckCommentLikes(ctx, userID, commentIDs)
	if err != nil {
		return fmt.Errorf("failed to batch check comment likes: %w", err)
	}

	for _, comment := range comments {
		if comment == nil {
			continue
		}
		comment.IsLiked = likedByCommentID[comment.ID]
	}
	return nil
}

// GetContentCommentCount returns visible comment count (top-level + replies).
func (s *InteractionService) GetContentCommentCount(ctx context.Context, contentID uuid.UUID) (int64, error) {
	return s.commentRepo.GetContentCommentCount(ctx, contentID)
}

// LikeComment likes a comment (toggle behavior)
func (s *InteractionService) LikeComment(ctx context.Context, userID, commentID uuid.UUID) (bool, int64, error) {
	// Check if already liked
	isLiked, err := s.likeRepo.IsCommentLiked(ctx, userID, commentID)
	if err != nil {
		return false, 0, fmt.Errorf("failed to check like status: %w", err)
	}

	if isLiked {
		// Unlike
		if err := s.likeRepo.DeleteCommentLike(ctx, userID, commentID); err != nil {
			return false, 0, fmt.Errorf("failed to unlike comment: %w", err)
		}
	} else {
		comment, err := s.commentRepo.GetByID(ctx, commentID)
		if err != nil {
			return false, 0, fmt.Errorf("failed to load comment: %w", err)
		}
		if comment == nil {
			return false, 0, errutil.ErrCommentNotFound
		}
		if err := s.ensureContentInteractionAllowed(ctx, userID, comment.ContentID); err != nil {
			return false, 0, err
		}
		if err := s.ensureUsersNotBlocked(ctx, userID, comment.UserID); err != nil {
			return false, 0, err
		}
		// Like
		if _, err := s.likeRepo.CreateCommentLike(ctx, userID, commentID); err != nil {
			return false, 0, fmt.Errorf("failed to like comment: %w", err)
		}
	}

	// Get updated count
	count, _ := s.commentRepo.GetCommentLikeCount(ctx, commentID)

	return !isLiked, count, nil
}

// UnlikeComment unlikes a comment
func (s *InteractionService) UnlikeComment(ctx context.Context, userID, commentID uuid.UUID) (int64, error) {
	if err := s.likeRepo.DeleteCommentLike(ctx, userID, commentID); err != nil {
		return 0, fmt.Errorf("failed to unlike comment: %w", err)
	}

	count, _ := s.commentRepo.GetCommentLikeCount(ctx, commentID)
	return count, nil
}

// ==================== SHARE OPERATIONS ====================

// ShareVideo records a share
func (s *InteractionService) ShareVideo(ctx context.Context, userID, contentID uuid.UUID, platform string, recipientUserID *uuid.UUID) (int64, error) {
	// Validate platform
	if err := ValidateSharePlatform(platform); err != nil {
		return 0, err
	}
	ownerID, err := s.resolveInteractionOwner(ctx, userID, contentID)
	if err != nil {
		return 0, err
	}
	if recipientUserID != nil {
		if err := s.ensureUsersNotBlocked(ctx, userID, *recipientUserID); err != nil {
			return 0, err
		}
	}

	share := &models.ContentShare{
		UserID:          userID,
		ContentID:       contentID,
		Platform:        platform,
		RecipientUserID: recipientUserID,
	}

	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin share transaction: %w", err)
	}
	defer tx.Rollback()
	if err := s.shareRepo.CreateTx(ctx, tx, share); err != nil {
		return 0, fmt.Errorf("failed to create share: %w", err)
	}
	count, err := s.shareRepo.GetContentShareCountTx(ctx, tx, contentID)
	if err != nil {
		return 0, fmt.Errorf("failed to count shares: %w", err)
	}
	payload := interactionSharePayload{
		EventType:  natspkg.EventTypeShareCreated,
		UserID:     userID.String(),
		ContentID:  contentID.String(),
		OwnerID:    ownerID.String(),
		Platform:   platform,
		ShareCount: count,
	}
	if recipientUserID != nil {
		payload.RecipientID = recipientUserID.String()
	}
	if _, err := s.enqueueOutboxEventTx(ctx, tx, natspkg.EventTypeShareCreated, contentID, uuidPtr(userID), nil, payload); err != nil {
		return 0, fmt.Errorf("enqueue share event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit share transaction: %w", err)
	}
	return count, nil
}

// GetContentShares returns share statistics for a video
func (s *InteractionService) GetContentShares(ctx context.Context, contentID uuid.UUID) (*models.ShareStats, error) {
	return s.shareRepo.GetContentShareStats(ctx, contentID)
}

// ==================== BOOKMARK OPERATIONS ====================

// BookmarkVideo bookmarks a video (toggle behavior)
func (s *InteractionService) BookmarkVideo(ctx context.Context, userID, contentID uuid.UUID, collectionID *uuid.UUID) (bool, int64, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return false, 0, fmt.Errorf("begin bookmark transaction: %w", err)
	}
	defer tx.Rollback()
	isBookmarked, err := s.bookmarkRepo.IsBookmarkedTx(ctx, tx, userID, contentID)
	if err != nil {
		return false, 0, fmt.Errorf("failed to check bookmark status: %w", err)
	}

	var newIsBookmarked bool
	if isBookmarked {
		if err := s.bookmarkRepo.DeleteTx(ctx, tx, userID, contentID); err != nil {
			return false, 0, fmt.Errorf("failed to remove bookmark: %w", err)
		}
		newIsBookmarked = false
	} else {
		if _, err := s.resolveInteractionOwner(ctx, userID, contentID); err != nil {
			return false, 0, err
		}
		bookmark := &models.Bookmark{
			UserID:       userID,
			ContentID:    contentID,
			CollectionID: collectionID,
		}
		if err := s.bookmarkRepo.CreateTx(ctx, tx, bookmark); err != nil {
			return false, 0, fmt.Errorf("failed to create bookmark: %w", err)
		}
		newIsBookmarked = true
	}
	count, err := s.bookmarkRepo.GetContentBookmarkCountTx(ctx, tx, contentID)
	if err != nil {
		return false, 0, fmt.Errorf("failed to count bookmarks: %w", err)
	}
	eventType := natspkg.EventTypeBookmarkCreated
	if !newIsBookmarked {
		eventType = natspkg.EventTypeBookmarkDeleted
	}
	if _, err := s.enqueueOutboxEventTx(ctx, tx, eventType, contentID, uuidPtr(userID), nil, interactionBookmarkPayload{
		EventType:     eventType,
		UserID:        userID.String(),
		ContentID:     contentID.String(),
		IsBookmarked:  newIsBookmarked,
		BookmarkCount: count,
	}); err != nil {
		return false, 0, fmt.Errorf("enqueue bookmark event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, 0, fmt.Errorf("commit bookmark transaction: %w", err)
	}
	if s.flagsRepo != nil {
		_ = s.flagsRepo.SetBookmarked(context.Background(), userID, contentID, newIsBookmarked)
	}
	return newIsBookmarked, count, nil
}

// RemoveBookmark removes a bookmark
func (s *InteractionService) RemoveBookmark(ctx context.Context, userID, contentID uuid.UUID) (int64, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin remove bookmark transaction: %w", err)
	}
	defer tx.Rollback()
	if err := s.bookmarkRepo.DeleteTx(ctx, tx, userID, contentID); err != nil {
		return 0, fmt.Errorf("failed to remove bookmark: %w", err)
	}
	count, err := s.bookmarkRepo.GetContentBookmarkCountTx(ctx, tx, contentID)
	if err != nil {
		return 0, fmt.Errorf("failed to count bookmarks: %w", err)
	}
	if _, err := s.enqueueOutboxEventTx(ctx, tx, natspkg.EventTypeBookmarkDeleted, contentID, uuidPtr(userID), nil, interactionBookmarkPayload{
		EventType:     natspkg.EventTypeBookmarkDeleted,
		UserID:        userID.String(),
		ContentID:     contentID.String(),
		IsBookmarked:  false,
		BookmarkCount: count,
	}); err != nil {
		return 0, fmt.Errorf("enqueue remove bookmark event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit remove bookmark transaction: %w", err)
	}
	if s.flagsRepo != nil {
		_ = s.flagsRepo.SetBookmarked(context.Background(), userID, contentID, false)
	}
	return count, nil
}

// IsContentBookmarked checks if a content item is bookmarked.
func (s *InteractionService) IsContentBookmarked(ctx context.Context, userID, contentID uuid.UUID) (bool, error) {
	return s.bookmarkRepo.IsBookmarked(ctx, userID, contentID)
}

// GetUserBookmarks returns a user's bookmarked content items.
func (s *InteractionService) GetUserBookmarks(ctx context.Context, userID uuid.UUID, collectionID *uuid.UUID, limit, offset int) ([]models.BookmarkedContent, int64, error) {
	limit, offset = s.normalizePagination(limit, offset)
	return s.bookmarkRepo.GetUserBookmarks(ctx, userID, collectionID, limit, offset)
}

// ==================== REPORT OPERATIONS ====================

// ReportVideo reports a video
func (s *InteractionService) ReportVideo(ctx context.Context, userID, contentID uuid.UUID, reason string, details string) (string, error) {
	if err := ValidateContentReportReason(reason); err != nil {
		return "", err
	}

	details = ValidateReportDetails(details)

	// Check if already reported
	alreadyReported, _ := s.reportRepo.HasUserReported(ctx, userID, string(models.ContentTypeVideo), contentID)
	if alreadyReported {
		return "", errutil.ErrAlreadyReported
	}

	var detailsPtr *string
	if details != "" {
		detailsPtr = &details
	}

	report := &models.Report{
		ReporterUserID: userID,
		ContentType:    string(models.ContentTypeVideo),
		ContentID:      contentID,
		Reason:         reason,
		Details:        detailsPtr,
	}

	if err := s.reportRepo.Create(ctx, report); err != nil {
		return "", fmt.Errorf("failed to create report: %w", err)
	}

	return report.ID.String(), nil
}

// ReportComment reports a comment
func (s *InteractionService) ReportComment(ctx context.Context, userID, commentID uuid.UUID, reason string, details string) (string, error) {
	if err := ValidateContentReportReason(reason); err != nil {
		return "", err
	}

	details = ValidateReportDetails(details)

	// Check if already reported
	alreadyReported, _ := s.reportRepo.HasUserReported(ctx, userID, string(models.ContentTypeComment), commentID)
	if alreadyReported {
		return "", errutil.ErrAlreadyReported
	}

	var detailsPtr *string
	if details != "" {
		detailsPtr = &details
	}

	report := &models.Report{
		ReporterUserID: userID,
		ContentType:    string(models.ContentTypeComment),
		ContentID:      commentID,
		Reason:         reason,
		Details:        detailsPtr,
	}

	if err := s.reportRepo.Create(ctx, report); err != nil {
		return "", fmt.Errorf("failed to create report: %w", err)
	}

	return report.ID.String(), nil
}

// ReportUser reports a user
func (s *InteractionService) ReportUser(ctx context.Context, userID, reportedUserID uuid.UUID, reason string, details string) (string, error) {
	if err := ValidateUserReportReason(reason); err != nil {
		return "", err
	}

	details = ValidateReportDetails(details)

	// Check if already reported
	alreadyReported, _ := s.reportRepo.HasUserReported(ctx, userID, string(models.ContentTypeUser), reportedUserID)
	if alreadyReported {
		return "", errutil.ErrAlreadyReported
	}

	var detailsPtr *string
	if details != "" {
		detailsPtr = &details
	}

	report := &models.Report{
		ReporterUserID: userID,
		ContentType:    string(models.ContentTypeUser),
		ContentID:      reportedUserID,
		Reason:         reason,
		Details:        detailsPtr,
	}

	if err := s.reportRepo.Create(ctx, report); err != nil {
		return "", fmt.Errorf("failed to create report: %w", err)
	}

	return report.ID.String(), nil
}

// ReportRating reports a rating/review.
func (s *InteractionService) ReportRating(ctx context.Context, userID, ratingID uuid.UUID, reason string, details string) (string, error) {
	if err := ValidateContentReportReason(reason); err != nil {
		return "", err
	}

	details = ValidateReportDetails(details)

	alreadyReported, _ := s.reportRepo.HasUserReported(ctx, userID, string(models.ContentTypeRating), ratingID)
	if alreadyReported {
		return "", errutil.ErrAlreadyReported
	}

	var detailsPtr *string
	if details != "" {
		detailsPtr = &details
	}

	report := &models.Report{
		ReporterUserID: userID,
		ContentType:    string(models.ContentTypeRating),
		ContentID:      ratingID,
		Reason:         reason,
		Details:        detailsPtr,
	}

	if err := s.reportRepo.Create(ctx, report); err != nil {
		return "", fmt.Errorf("failed to create report: %w", err)
	}

	return report.ID.String(), nil
}

// ==================== HELPER METHODS ====================

const rateLimitWindow = 60 * time.Second

func (s *InteractionService) checkLikeRateLimit(ctx context.Context, userID uuid.UUID) error {
	if s.config.LikeRateLimit <= 0 {
		return nil
	}
	if s.redis == nil {
		slog.Warn("like rate limit skipped because redis is unavailable", "user_id", userID)
		return nil
	}
	key := fmt.Sprintf("%s:ratelimit:like:%s", s.config.RedisKeyPrefix, userID.String())
	n, err := s.redis.Incr(ctx, key).Result()
	if err != nil {
		slog.Warn("like rate limit skipped because redis increment failed", "user_id", userID, "error", err)
		return nil // allow on Redis failure to avoid blocking likes
	}
	if n == 1 {
		if err := s.redis.Expire(ctx, key, rateLimitWindow).Err(); err != nil {
			slog.Warn("failed to set like rate-limit ttl", "user_id", userID, "error", err)
		}
	}
	if n > int64(s.config.LikeRateLimit) {
		return errutil.ErrRateLimitExceeded
	}
	return nil
}

func (s *InteractionService) checkCommentRateLimit(ctx context.Context, userID uuid.UUID) error {
	if s.config.CommentRateLimit <= 0 {
		return nil
	}
	if s.redis == nil {
		slog.Error("comment rate limit unavailable because redis is nil", "user_id", userID)
		return fmt.Errorf("%w: comment rate limiter unavailable", errutil.ErrInternalError)
	}
	key := fmt.Sprintf("%s:ratelimit:comment:%s", s.config.RedisKeyPrefix, userID.String())
	n, err := s.redis.Incr(ctx, key).Result()
	if err != nil {
		slog.Error("comment rate limit check failed", "user_id", userID, "error", err)
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return fmt.Errorf("%w: comment rate limiter unavailable", errutil.ErrInternalError)
	}
	if n == 1 {
		if err := s.redis.Expire(ctx, key, rateLimitWindow).Err(); err != nil {
			slog.Error("comment rate limit ttl failed", "user_id", userID, "error", err)
			return fmt.Errorf("%w: comment rate limiter ttl unavailable", errutil.ErrInternalError)
		}
	}
	if n > int64(s.config.CommentRateLimit) {
		return errutil.ErrRateLimitExceeded
	}
	return nil
}

func (s *InteractionService) normalizePagination(limit, offset int) (int, int) {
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
