package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/models"
	natspkg "git.xsenth.com/neosenth/vihi-content-service/internal/interaction/pkg/nats"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/repository"
)

const (
	interactionOutboxBatchSize     = 50
	interactionOutboxLeaseDuration = 30 * time.Second
	interactionOutboxPollInterval  = 250 * time.Millisecond
	interactionOutboxMinRetryDelay = 2 * time.Second
	interactionOutboxMaxRetryDelay = 5 * time.Minute
	interactionOutboxMaxAttempts   = 25
)

type interactionCloudEventEnvelope struct {
	SpecVersion string          `json:"specversion"`
	Type        string          `json:"type"`
	Source      string          `json:"source"`
	ID          string          `json:"id"`
	Time        time.Time       `json:"time"`
	Data        json.RawMessage `json:"data"`
}

func toJSONMap(value interface{}) (models.JSONMap, error) {
	if value == nil {
		return models.JSONMap{}, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var out models.JSONMap
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func newCloudEventEnvelope(eventID, eventType string, payload interface{}) (models.JSONMap, error) {
	dataBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal cloud event payload: %w", err)
	}
	env := interactionCloudEventEnvelope{
		SpecVersion: "1.0",
		Type:        eventType,
		Source:      "/services/interaction-service",
		ID:          eventID,
		Time:        time.Now().UTC(),
		Data:        dataBytes,
	}
	return toJSONMap(env)
}

func (s *InteractionService) enqueueOutboxEventTx(
	ctx context.Context,
	tx *sqlx.Tx,
	eventType string,
	contentID uuid.UUID,
	userID *uuid.UUID,
	aggregateID *uuid.UUID,
	payload interface{},
) (string, error) {
	if tx == nil || s.outboxRepo == nil || s.eventLogRepo == nil || s.natsPublisher == nil {
		return "", nil
	}
	payloadMap, err := toJSONMap(payload)
	if err != nil {
		return "", err
	}
	event := &models.InteractionEventLog{
		ID:          uuid.New(),
		EventType:   eventType,
		ContentID:   contentID,
		UserID:      userID,
		AggregateID: aggregateID,
		Payload:     payloadMap,
	}
	created, err := s.eventLogRepo.CreateTx(ctx, tx, event)
	if err != nil {
		return "", err
	}
	envelope, err := newCloudEventEnvelope(created.ID.String(), eventType, payload)
	if err != nil {
		return "", err
	}
	if _, err := s.outboxRepo.EnqueueTx(ctx, tx, &models.InteractionOutboxEvent{
		InteractionEventID: created.ID,
		Subject:            s.natsPublisher.SubjectEvents(),
		MessageKey:         contentID.String(),
		IdempotencyKey:     created.ID.String(),
		Payload:            envelope,
	}); err != nil {
		return "", err
	}
	return created.ID.String(), nil
}

type InteractionOutboxDispatcher struct {
	repo      *repository.InteractionOutboxRepository
	publisher *natspkg.Publisher
	workerID  string
	stopOnce  sync.Once
	stopCh    chan struct{}
}

func NewInteractionOutboxDispatcher(repo *repository.InteractionOutboxRepository, publisher *natspkg.Publisher) *InteractionOutboxDispatcher {
	return &InteractionOutboxDispatcher{
		repo:      repo,
		publisher: publisher,
		workerID:  fmt.Sprintf("interaction-outbox-%s", uuid.NewString()),
		stopCh:    make(chan struct{}),
	}
}

func (d *InteractionOutboxDispatcher) Start() {
	if d == nil || d.repo == nil || d.publisher == nil {
		return
	}
	go d.loop()
}

func (d *InteractionOutboxDispatcher) Stop() {
	if d == nil {
		return
	}
	d.stopOnce.Do(func() {
		close(d.stopCh)
	})
}

func (d *InteractionOutboxDispatcher) loop() {
	ticker := time.NewTicker(interactionOutboxPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-d.stopCh:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			if err := d.dispatchOnce(ctx); err != nil {
				slog.Warn("interaction outbox dispatch failed", "error", err)
			}
			cancel()
		}
	}
}

func (d *InteractionOutboxDispatcher) dispatchOnce(ctx context.Context) error {
	rows, err := d.repo.LeasePending(ctx, d.workerID, interactionOutboxBatchSize, interactionOutboxLeaseDuration)
	if err != nil || len(rows) == 0 {
		return err
	}
	for _, row := range rows {
		if err := d.dispatchRow(ctx, row); err != nil {
			slog.Warn("interaction outbox row dispatch failed", "outbox_id", row.ID, "error", err)
		}
	}
	return nil
}

func (d *InteractionOutboxDispatcher) dispatchRow(ctx context.Context, row *models.InteractionOutboxEvent) error {
	if row == nil {
		return nil
	}
	payloadBytes, err := json.Marshal(row.Payload)
	if err != nil {
		_ = d.repo.MarkRetry(ctx, row.ID, time.Now().Add(interactionOutboxMinRetryDelay), err.Error(), row.AttemptCount >= interactionOutboxMaxAttempts)
		return fmt.Errorf("marshal outbox payload: %w", err)
	}
	if err := d.publisher.PublishRaw(ctx, row.Subject, row.MessageKey, row.IdempotencyKey, payloadBytes); err != nil {
		next := nextInteractionRetry(row.AttemptCount)
		_ = d.repo.MarkRetry(ctx, row.ID, next, err.Error(), row.AttemptCount >= interactionOutboxMaxAttempts)
		return err
	}
	return d.repo.MarkDispatched(ctx, row.ID)
}

func nextInteractionRetry(attempt int) time.Time {
	if attempt < 1 {
		attempt = 1
	}
	delay := interactionOutboxMinRetryDelay * time.Duration(1<<(attempt-1))
	if delay > interactionOutboxMaxRetryDelay {
		delay = interactionOutboxMaxRetryDelay
	}
	jitter := time.Duration(rand.Int63n(int64(delay / 4)))
	return time.Now().Add(delay + jitter)
}

func uuidPtr(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

func (s *InteractionService) resolveInteractionOwner(ctx context.Context, requesterID, contentID uuid.UUID) (uuid.UUID, error) {
	creatorID, err := s.resolveContentCreatorID(ctx, contentID)
	if err != nil {
		return uuid.Nil, err
	}
	if err := s.ensureUsersNotBlocked(ctx, requesterID, creatorID); err != nil {
		return uuid.Nil, err
	}
	return creatorID, nil
}

func trimmedStringPtr(v string) *string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return &v
}

type interactionLikePayload struct {
	EventID   string `json:"event_id,omitempty"`
	EventType string `json:"event_type"`
	UserID    string `json:"user_id"`
	ContentID string `json:"content_id"`
	OwnerID   string `json:"owner_id,omitempty"`
	IsLiked   bool   `json:"is_liked"`
	LikeCount int64  `json:"like_count"`
}

type interactionCommentPayload struct {
	EventID          string   `json:"event_id,omitempty"`
	EventType        string   `json:"event_type"`
	UserID           string   `json:"user_id"`
	ContentID        string   `json:"content_id"`
	CommentID        string   `json:"comment_id"`
	ParentID         string   `json:"parent_id,omitempty"`
	ParentUserID     string   `json:"parent_user_id,omitempty"`
	OwnerID          string   `json:"owner_id,omitempty"`
	Content          string   `json:"content,omitempty"`
	CommentCount     int64    `json:"comment_count,omitempty"`
	CountDelta       int64    `json:"count_delta,omitempty"`
	MentionedUserIDs []string `json:"mentioned_user_ids,omitempty"`
}

type interactionSharePayload struct {
	EventID     string `json:"event_id,omitempty"`
	EventType   string `json:"event_type"`
	UserID      string `json:"user_id"`
	ContentID   string `json:"content_id"`
	OwnerID     string `json:"owner_id,omitempty"`
	Platform    string `json:"platform"`
	RecipientID string `json:"recipient_id,omitempty"`
	ShareCount  int64  `json:"share_count"`
}

type interactionBookmarkPayload struct {
	EventID       string `json:"event_id,omitempty"`
	EventType     string `json:"event_type"`
	UserID        string `json:"user_id"`
	ContentID     string `json:"content_id"`
	IsBookmarked  bool   `json:"is_bookmarked"`
	BookmarkCount int64  `json:"bookmark_count"`
}

type interactionViewPayload struct {
	EventID           string  `json:"event_id,omitempty"`
	EventType         string  `json:"event_type"`
	UserID            string  `json:"user_id,omitempty"`
	ContentID         string  `json:"content_id"`
	ViewID            string  `json:"view_id"`
	SessionID         string  `json:"session_id"`
	Source            string  `json:"source,omitempty"`
	ReferrerContentID string  `json:"referrer_content_id,omitempty"`
	WatchTimeMs       int32   `json:"watch_time_ms,omitempty"`
	WatchPercentage   float32 `json:"watch_percentage,omitempty"`
	ReplayCount       int32   `json:"replay_count,omitempty"`
	LoopCount         int32   `json:"loop_count,omitempty"`
	ExitReason        string  `json:"exit_reason,omitempty"`
	IsNewView         bool    `json:"is_new_view,omitempty"`
}

type interactionBehavioralPayload struct {
	EventID            string            `json:"event_id,omitempty"`
	EventType          string            `json:"event_type"`
	UserID             string            `json:"user_id,omitempty"`
	ContentID          string            `json:"content_id"`
	SessionID          string            `json:"session_id"`
	ViewID             string            `json:"view_id,omitempty"`
	BehaviorType       string            `json:"behavior_type"`
	PlaybackPositionMs int32             `json:"playback_position_ms,omitempty"`
	Metadata           map[string]string `json:"metadata,omitempty"`
}
