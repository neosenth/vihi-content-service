package nats

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
)

// PublisherConfig holds NATS publisher configuration
type PublisherConfig struct {
	Servers       []string
	AuthToken     string
	SubjectEvents string
	WriteTimeout  time.Duration
	RequiredAcks  int
}

// Publisher handles NATS message publishing
type Publisher struct {
	nc     *nats.Conn
	js     nats.JetStreamContext
	config PublisherConfig
}

// NewPublisher creates a new NATS publisher
func NewPublisher(config PublisherConfig) (*Publisher, error) {
	if len(config.Servers) == 0 {
		return nil, fmt.Errorf("no NATS servers configured")
	}
	natsServers := strings.Join(config.Servers, ",")
	if strings.TrimSpace(natsServers) == "" {
		return nil, fmt.Errorf("NATS server URL is empty")
	}
	if strings.TrimSpace(config.AuthToken) == "" {
		return nil, fmt.Errorf("NATS auth token is empty")
	}

	nc, err := nats.Connect(natsServers, nats.Token(config.AuthToken), nats.Name("vihi-interaction-service-publisher"))
	if err != nil {
		return nil, fmt.Errorf("failed to connect to NATS: %w", err)
	}
	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("failed to create JetStream context: %w", err)
	}

	return &Publisher{
		nc:     nc,
		js:     js,
		config: config,
	}, nil
}

// Close closes all writers
func (p *Publisher) Close() error {
	if p == nil || p.nc == nil {
		return nil
	}
	p.nc.Close()
	return nil
}

func (p *Publisher) SubjectEvents() string {
	if p == nil {
		return ""
	}
	return p.config.SubjectEvents
}

// Event types
const (
	EventTypeLikeCreated     = "interaction.like.created"
	EventTypeLikeDeleted     = "interaction.like.deleted"
	EventTypeCommentCreated  = "interaction.comment.created"
	EventTypeMentionCreated  = "interaction.mention.created"
	EventTypeReplyCreated    = "interaction.reply.created"
	EventTypeCommentUpdated  = "interaction.comment.updated"
	EventTypeCommentDeleted  = "interaction.comment.deleted"
	EventTypeShareCreated    = "interaction.share.created"
	EventTypeBookmarkCreated = "interaction.bookmark.created"
	EventTypeBookmarkDeleted = "interaction.bookmark.deleted"
	EventTypeViewStarted     = "interaction.view.started"
	EventTypeViewCounted     = "interaction.view.counted"
	EventTypeViewCompleted   = "interaction.view.completed"
	EventTypeBehavioral      = "interaction.behavioral"
)

// BaseEvent contains common event fields
type BaseEvent struct {
	EventID   string    `json:"event_id"`
	EventType string    `json:"event_type"`
	UserID    string    `json:"user_id,omitempty"`
	ContentID string    `json:"content_id"`
	Timestamp time.Time `json:"timestamp"`
}

// LikeEvent represents a like/unlike event
type LikeEvent struct {
	BaseEvent
	IsLiked      bool   `json:"is_liked"`
	LikeCount    int64  `json:"like_count"`
	DisplayName  string `json:"display_name,omitempty"`
	Username     string `json:"username,omitempty"`
	AvatarURL    string `json:"avatar_url,omitempty"`
	ThumbnailURL string `json:"thumbnail_url,omitempty"`
}

// CommentEvent represents a comment event
type CommentEvent struct {
	BaseEvent
	CommentID        string   `json:"comment_id"`
	ParentID         string   `json:"parent_id,omitempty"`
	ParentUserID     string   `json:"parent_user_id,omitempty"`
	Content          string   `json:"content,omitempty"` // Only for created events
	CommentCount     int64    `json:"comment_count"`
	CountDelta       int64    `json:"count_delta,omitempty"`
	MentionedUserIDs []string `json:"mentioned_user_ids,omitempty"`
	DisplayName      string   `json:"display_name,omitempty"`
	Username         string   `json:"username,omitempty"`
	AvatarURL        string   `json:"avatar_url,omitempty"`
	ThumbnailURL     string   `json:"thumbnail_url,omitempty"`
}

// ShareEvent represents a share event
type ShareEvent struct {
	BaseEvent
	Platform     string `json:"platform"`
	RecipientID  string `json:"recipient_id,omitempty"`
	ShareCount   int64  `json:"share_count"`
	DisplayName  string `json:"display_name,omitempty"`
	Username     string `json:"username,omitempty"`
	AvatarURL    string `json:"avatar_url,omitempty"`
	ThumbnailURL string `json:"thumbnail_url,omitempty"`
}

// BookmarkEvent represents a bookmark add/remove event.
type BookmarkEvent struct {
	BaseEvent
	IsBookmarked  bool   `json:"is_bookmarked"`
	BookmarkCount int64  `json:"bookmark_count"`
	DisplayName   string `json:"display_name,omitempty"`
	Username      string `json:"username,omitempty"`
	AvatarURL     string `json:"avatar_url,omitempty"`
	ThumbnailURL  string `json:"thumbnail_url,omitempty"`
}

// ViewEvent represents a view event
type ViewEvent struct {
	BaseEvent
	ViewID            string  `json:"view_id"`
	SessionID         string  `json:"session_id"`
	Source            string  `json:"source,omitempty"`
	ReferrerContentID string  `json:"referrer_content_id,omitempty"`
	WatchTimeMs       int32   `json:"watch_time_ms"`
	WatchPercentage   float32 `json:"watch_percentage"`
	ReplayCount       int32   `json:"replay_count"`
	LoopCount         int32   `json:"loop_count"`
	ExitReason        string  `json:"exit_reason,omitempty"`
	IsNewView         bool    `json:"is_new_view"`
}

// BehavioralEvent represents a behavioral tracking event
type BehavioralEvent struct {
	BaseEvent
	SessionID          string            `json:"session_id"`
	ViewID             string            `json:"view_id,omitempty"`
	BehaviorType       string            `json:"behavior_type"`
	PlaybackPositionMs int32             `json:"playback_position_ms"`
	Metadata           map[string]string `json:"metadata,omitempty"`
}

// PublishLikeEvent publishes a like event
func (p *Publisher) PublishLikeEvent(ctx context.Context, event LikeEvent) error {
	if strings.TrimSpace(event.EventID) == "" {
		event.EventID = uuid.New().String()
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	// Ensure EventType is set if not already
	if event.EventType == "" {
		event.EventType = EventTypeLikeCreated // Defaulting to created, logic might need check based on IsLiked
		if !event.IsLiked {
			event.EventType = EventTypeLikeDeleted
		}
	}
	return p.publish(ctx, p.config.SubjectEvents, event.ContentID, event.EventType, event.EventID, event)
}

// PublishCommentEvent publishes a comment event
func (p *Publisher) PublishCommentEvent(ctx context.Context, event CommentEvent) error {
	if strings.TrimSpace(event.EventID) == "" {
		event.EventID = uuid.New().String()
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	if event.EventType == "" {
		event.EventType = EventTypeCommentCreated
	}
	return p.publish(ctx, p.config.SubjectEvents, event.ContentID, event.EventType, event.EventID, event)
}

// PublishShareEvent publishes a share event
func (p *Publisher) PublishShareEvent(ctx context.Context, event ShareEvent) error {
	if strings.TrimSpace(event.EventID) == "" {
		event.EventID = uuid.New().String()
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	if event.EventType == "" {
		event.EventType = EventTypeShareCreated
	}
	return p.publish(ctx, p.config.SubjectEvents, event.ContentID, event.EventType, event.EventID, event)
}

// PublishBookmarkEvent publishes a bookmark event.
func (p *Publisher) PublishBookmarkEvent(ctx context.Context, event BookmarkEvent) error {
	if strings.TrimSpace(event.EventID) == "" {
		event.EventID = uuid.New().String()
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	if event.EventType == "" {
		event.EventType = EventTypeBookmarkCreated
		if !event.IsBookmarked {
			event.EventType = EventTypeBookmarkDeleted
		}
	}
	return p.publish(ctx, p.config.SubjectEvents, event.ContentID, event.EventType, event.EventID, event)
}

// PublishViewEvent publishes a view event
func (p *Publisher) PublishViewEvent(ctx context.Context, event ViewEvent) error {
	if strings.TrimSpace(event.EventID) == "" {
		event.EventID = uuid.New().String()
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	if event.EventType == "" {
		event.EventType = EventTypeViewStarted // Default
		if event.WatchPercentage >= 100 {
			event.EventType = EventTypeViewCompleted
		}
	}
	return p.publish(ctx, p.config.SubjectEvents, event.ContentID, event.EventType, event.EventID, event)
}

// PublishBehavioralEvent publishes a behavioral event
func (p *Publisher) PublishBehavioralEvent(ctx context.Context, event BehavioralEvent) error {
	if strings.TrimSpace(event.EventID) == "" {
		event.EventID = uuid.New().String()
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	if event.EventType == "" {
		event.EventType = EventTypeBehavioral
	}
	return p.publish(ctx, p.config.SubjectEvents, event.ContentID, event.EventType, event.EventID, event)
}

// PublishBehavioralEvents publishes multiple behavioral events
func (p *Publisher) PublishBehavioralEvents(ctx context.Context, events []BehavioralEvent) error {
	if len(events) == 0 {
		return nil
	}

	for _, event := range events {
		if strings.TrimSpace(event.EventID) == "" {
			event.EventID = uuid.New().String()
		}
		if event.Timestamp.IsZero() {
			event.Timestamp = time.Now()
		}
		if event.EventType == "" {
			event.EventType = EventTypeBehavioral
		}

		dataBytes, err := json.Marshal(event)
		if err != nil {
			continue
		}

		ce := CloudEventEnvelope{
			SpecVersion: "1.0",
			Type:        event.EventType,
			Source:      "/services/interaction-service",
			ID:          event.EventID,
			Time:        event.Timestamp,
			Data:        json.RawMessage(dataBytes),
		}

		ceBytes, err := json.Marshal(ce)
		if err != nil {
			continue
		}

		if err := p.PublishRaw(ctx, p.config.SubjectEvents, event.ContentID, event.EventID, ceBytes); err != nil {
			slog.Error("Failed to publish batch event",
				"subject", p.config.SubjectEvents,
				"event_id", event.EventID,
				"error", err)
			return err
		}
	}

	return nil
}

func (p *Publisher) PublishRaw(ctx context.Context, subject, key, eventID string, payload []byte) error {
	msg := &nats.Msg{
		Subject: subject,
		Data:    payload,
		Header: nats.Header{
			"X-Message-Key": []string{key},
			"Nats-Msg-Id":   []string{eventID},
		},
	}
	if _, err := p.js.PublishMsg(msg, nats.Context(ctx)); err != nil {
		slog.Error("Failed to publish raw event",
			"subject", subject,
			"key", key,
			"error", err)
		return err
	}
	return nil
}

// publish sends a message to the specified subject
func (p *Publisher) publish(ctx context.Context, subject, key, eventType, eventID string, event interface{}) error {
	dataBytes, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("failed to marshal event: %w", err)
	}

	ce := CloudEventEnvelope{
		SpecVersion: "1.0",
		Type:        eventType,
		Source:      "/services/interaction-service",
		ID:          eventID,
		Time:        time.Now(),
		Data:        json.RawMessage(dataBytes),
	}

	value, err := json.Marshal(ce)
	if err != nil {
		return fmt.Errorf("failed to marshal CloudEvent: %w", err)
	}

	msg := &nats.Msg{
		Subject: subject,
		Data:    value,
		Header: nats.Header{
			"X-Message-Key": []string{key},
			"Nats-Msg-Id":   []string{eventID},
		},
	}

	if _, err := p.js.PublishMsg(msg, nats.Context(ctx)); err != nil {
		slog.Error("Failed to publish event",
			"subject", subject,
			"key", key,
			"error", err)
		return err
	}

	return nil
}

// CloudEventEnvelope represents the CloudEvents v1.0 structure
type CloudEventEnvelope struct {
	SpecVersion string          `json:"specversion"`
	Type        string          `json:"type"`
	Source      string          `json:"source"`
	ID          string          `json:"id"`
	Time        time.Time       `json:"time"`
	Data        json.RawMessage `json:"data"`
}
