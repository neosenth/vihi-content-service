package nats

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
)

// PublisherConfig holds the NATS publisher configuration
type PublisherConfig struct {
	Servers           []string
	AuthToken         string
	ProcessingSubject string
	StatusSubject     string
	SubtitleSubject   string
	WriteTimeout      time.Duration
	RequiredAcks      int
	MaxRetries        int
	BatchSize         int
	BatchTimeout      time.Duration
}

// Publisher handles publishing video processing events to NATS
type Publisher struct {
	nc                *nats.Conn
	js                nats.JetStreamContext
	processingSubject string
	statusSubject     string
	subtitleSubject   string
}

// NewPublisher creates a new NATS publisher
func NewPublisher(cfg PublisherConfig) (*Publisher, error) {
	if len(cfg.Servers) == 0 {
		return nil, fmt.Errorf("no NATS servers configured")
	}
	natsServers := strings.Join(cfg.Servers, ",")
	if strings.TrimSpace(natsServers) == "" {
		return nil, fmt.Errorf("NATS server URL is empty")
	}
	if strings.TrimSpace(cfg.AuthToken) == "" {
		return nil, fmt.Errorf("NATS auth token is empty")
	}

	writeTimeout := cfg.WriteTimeout
	if writeTimeout == 0 {
		writeTimeout = 10 * time.Second
	}

	batchSize := cfg.BatchSize
	if batchSize == 0 {
		batchSize = 100
	}

	batchTimeout := cfg.BatchTimeout
	if batchTimeout == 0 {
		batchTimeout = 100 * time.Millisecond
	}

	nc, err := nats.Connect(natsServers, nats.Token(cfg.AuthToken), nats.Name("vihi-video-service-publisher"))
	if err != nil {
		return nil, fmt.Errorf("failed to connect to NATS: %w", err)
	}
	js, err := nc.JetStream(nats.PublishAsyncMaxPending(batchSize))
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("failed to create JetStream context: %w", err)
	}
	_ = writeTimeout
	_ = batchTimeout

	return &Publisher{
		nc:                nc,
		js:                js,
		processingSubject: cfg.ProcessingSubject,
		statusSubject:     cfg.StatusSubject,
		subtitleSubject:   cfg.SubtitleSubject,
	}, nil
}

// Close closes the NATS connection
func (p *Publisher) Close() error {
	if p == nil || p.nc == nil {
		return nil
	}
	p.nc.Close()
	return nil
}

// VideoUploadCompletedEvent is published when a video upload is confirmed
type VideoUploadCompletedEvent struct {
	EventType          string            `json:"event_type"`
	VideoID            uuid.UUID         `json:"video_id"`
	UserID             uuid.UUID         `json:"user_id"`
	SourceFile         FileReference     `json:"source_file"`
	ThumbnailFile      *FileReference    `json:"thumbnail_file,omitempty"`
	RequestedQualities []string          `json:"requested_qualities"`
	ExtractAudio       bool              `json:"extract_audio"`
	Metadata           map[string]string `json:"metadata,omitempty"`
	Timestamp          int64             `json:"timestamp"`
}

// FileReference contains S3 file location info
type FileReference struct {
	Bucket string `json:"bucket"`
	Key    string `json:"key"`
}

// VideoProcessingStatusEvent is published when processing status changes
type VideoProcessingStatusEvent struct {
	EventType    string    `json:"event_type"`
	VideoID      uuid.UUID `json:"video_id"`
	Status       string    `json:"status"`
	Progress     int32     `json:"progress"`
	ErrorMessage string    `json:"error_message,omitempty"`
	Timestamp    int64     `json:"timestamp"`
}

// VideoProcessingCompletedEvent is published when processing finishes successfully.
type VideoProcessingCompletedEvent struct {
	VideoID   uuid.UUID `json:"video_id"`
	JobID     uuid.UUID `json:"job_id"`
	UserID    uuid.UUID `json:"user_id"`
	Timestamp time.Time `json:"timestamp"`
}

// VideoProcessingFailedEvent is published when processing fails.
type VideoProcessingFailedEvent struct {
	VideoID      uuid.UUID              `json:"video_id"`
	JobID        uuid.UUID              `json:"job_id"`
	UserID       uuid.UUID              `json:"user_id"`
	Error        string                 `json:"error"`
	ErrorDetails map[string]interface{} `json:"error_details,omitempty"`
	RetryCount   int                    `json:"retry_count"`
	Timestamp    time.Time              `json:"timestamp"`
}

// VideoDeletedEvent is published when a video is deleted
type VideoDeletedEvent struct {
	EventType string          `json:"event_type"`
	VideoID   uuid.UUID       `json:"video_id"`
	UserID    uuid.UUID       `json:"user_id"`
	Files     []FileReference `json:"files"`
	Timestamp int64           `json:"timestamp"`
}

type SubtitleRequestedEvent struct {
	VideoID          string   `json:"video_id"`
	UserID           string   `json:"user_id"`
	SourceBucket     string   `json:"source_bucket"`
	SourceKey        string   `json:"source_key"`
	SourceLocale     string   `json:"source_locale,omitempty"`
	RequestedLocales []string `json:"requested_locales"`
}

// PublishVideoUploadCompleted publishes an upload completed event
func (p *Publisher) PublishVideoUploadCompleted(ctx context.Context, event VideoUploadCompletedEvent) error {
	event.EventType = "video.upload.completed"
	event.Timestamp = time.Now().Unix()

	return p.publishToProcessing(ctx, event.VideoID.String(), event)
}

// PublishVideoProcessingStatus publishes a processing status update
func (p *Publisher) PublishVideoProcessingStatus(ctx context.Context, event VideoProcessingStatusEvent) error {
	event.EventType = "video.processing.status"
	event.Timestamp = time.Now().Unix()

	return p.publishToStatus(ctx, event.VideoID.String(), event)
}

// PublishVideoProcessingCompleted publishes a vihi.video.processing.completed cloud event.
func (p *Publisher) PublishVideoProcessingCompleted(ctx context.Context, event VideoProcessingCompletedEvent) error {
	event.Timestamp = time.Now()
	return p.publishToProcessing(ctx, event.VideoID.String(), event)
}

// PublishVideoProcessingFailed publishes a vihi.video.processing.failed cloud event.
func (p *Publisher) PublishVideoProcessingFailed(ctx context.Context, event VideoProcessingFailedEvent) error {
	event.Timestamp = time.Now()
	return p.publishToProcessing(ctx, event.VideoID.String(), event)
}

// PublishVideoDeleted publishes a video deleted event
func (p *Publisher) PublishVideoDeleted(ctx context.Context, event VideoDeletedEvent) error {
	event.EventType = "video.deleted"
	event.Timestamp = time.Now().Unix()

	return p.publishToProcessing(ctx, event.VideoID.String(), event)
}

func (p *Publisher) PublishSubtitleRequested(ctx context.Context, event SubtitleRequestedEvent) error {
	if p == nil || p.js == nil || strings.TrimSpace(p.subtitleSubject) == "" {
		return nil
	}
	body, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("failed to marshal subtitle request event: %w", err)
	}
	ce := CloudEventEnvelope{
		SpecVersion: "1.0",
		Type:        "vihi.localization.subtitles.requested.v1",
		Source:      "/services/video-service",
		ID:          uuid.NewString(),
		Time:        time.Now(),
		Data:        body,
	}
	value, err := json.Marshal(ce)
	if err != nil {
		return fmt.Errorf("failed to marshal subtitle request cloudevent: %w", err)
	}
	msg := &nats.Msg{
		Subject: p.subtitleSubject,
		Data:    value,
		Header: nats.Header{
			"X-Message-Key": []string{event.VideoID},
			"Nats-Msg-Id":   []string{ce.ID},
		},
	}
	if _, err := p.js.PublishMsg(msg, nats.Context(ctx)); err != nil {
		return fmt.Errorf("failed to publish subtitle request: %w", err)
	}
	return nil
}

// publishToProcessing publishes a message to the processing subject
func (p *Publisher) publishToProcessing(ctx context.Context, key string, event interface{}) error {
	// Wrap in CloudEvents Envelope
	// We need to inspect the event to set the correct Type, but for now we'll use a generic mapping or rely on the Type field inside the event if possible.
	// However, the event is passed as interface{}.
	// Let's assert specific types to get metadata if needed, or better yet, pass the Type as an argument.
	// Ah, the caller sets EventType on the struct.

	// Marshaling the event first to be put into Data
	dataBytes, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("failed to marshal event data: %w", err)
	}

	// Determine EventType from the event
	var eventType string
	if e, ok := event.(VideoUploadCompletedEvent); ok {
		eventType = e.EventType
	} else if e, ok := event.(VideoDeletedEvent); ok {
		eventType = e.EventType
	} else if e, ok := event.(ThumbnailUploadedEvent); ok {
		eventType = e.EventType
	} else if _, ok := event.(VideoProcessingCompletedEvent); ok {
		eventType = "vihi.video.processing.completed"
	} else if _, ok := event.(VideoProcessingFailedEvent); ok {
		eventType = "vihi.video.processing.failed"
	} else {
		eventType = "vihi.video.unknown"
	}

	ce := CloudEventEnvelope{
		SpecVersion: "1.0",
		Type:        eventType,
		Source:      "/services/video-service",
		ID:          uuid.New().String(),
		Time:        time.Now(),
		Data:        json.RawMessage(dataBytes),
	}

	value, err := json.Marshal(ce)
	if err != nil {
		return fmt.Errorf("failed to marshal CloudEvent: %w", err)
	}

	msg := &nats.Msg{
		Subject: p.processingSubject,
		Data:    value,
		Header: nats.Header{
			"X-Message-Key": []string{key},
			"Nats-Msg-Id":   []string{ce.ID},
		},
	}

	if _, err := p.js.PublishMsg(msg, nats.Context(ctx)); err != nil {
		return fmt.Errorf("failed to publish to processing subject: %w", err)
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

// publishToStatus publishes a message to the status subject
func (p *Publisher) publishToStatus(ctx context.Context, key string, event interface{}) error {
	dataBytes, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("failed to marshal event data: %w", err)
	}

	var eventType string
	if e, ok := event.(VideoProcessingStatusEvent); ok {
		eventType = e.EventType
	} else {
		eventType = "vihi.video.processing.status"
	}

	ce := CloudEventEnvelope{
		SpecVersion: "1.0",
		Type:        eventType,
		Source:      "/services/video-service",
		ID:          uuid.New().String(),
		Time:        time.Now(),
		Data:        json.RawMessage(dataBytes),
	}

	value, err := json.Marshal(ce)
	if err != nil {
		return fmt.Errorf("failed to marshal CloudEvent: %w", err)
	}

	msg := &nats.Msg{
		Subject: p.statusSubject,
		Data:    value,
		Header: nats.Header{
			"X-Message-Key": []string{key},
			"Nats-Msg-Id":   []string{ce.ID},
		},
	}

	if _, err := p.js.PublishMsg(msg, nats.Context(ctx)); err != nil {
		return fmt.Errorf("failed to publish to status subject: %w", err)
	}

	return nil
}

// ThumbnailUploadedEvent is published when a custom thumbnail is uploaded
type ThumbnailUploadedEvent struct {
	EventType     string        `json:"event_type"`
	VideoID       uuid.UUID     `json:"video_id"`
	ThumbnailFile FileReference `json:"thumbnail_file"`
	Timestamp     int64         `json:"timestamp"`
}

// PublishThumbnailUploaded publishes a thumbnail uploaded event
func (p *Publisher) PublishThumbnailUploaded(ctx context.Context, event ThumbnailUploadedEvent) error {
	event.EventType = "thumbnail.upload.completed"
	event.Timestamp = time.Now().Unix()

	return p.publishToProcessing(ctx, event.VideoID.String(), event)
}
