package models

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

const (
	ContentEventUpdated            = "content.updated"
	ContentEventPublished          = "content.published"
	ContentEventArchived           = "content.archived"
	ContentEventTombstoned         = "content.tombstoned"
	ContentEventHeroMediaChanged   = "content.hero_media_changed"
	ContentEventJobExtensionUpdate = "content.job_extension_updated"
)

const (
	OutboxStatusPending    = "pending"
	OutboxStatusProcessing = "processing"
	OutboxStatusDispatched = "dispatched"
	OutboxStatusFailed     = "failed"
)

type ContentLifecyclePayload struct {
	EventType        string  `json:"event_type"`
	ContentID        string  `json:"content_id"`
	CreatorID        string  `json:"creator_id"`
	ContentType      string  `json:"content_type"`
	State            string  `json:"state"`
	Visibility       string  `json:"visibility"`
	HeroMediaAssetID string  `json:"hero_media_asset_id,omitempty"`
	HLSURL           string  `json:"hls_url,omitempty"`
	ThumbnailURL     string  `json:"thumbnail_url,omitempty"`
	ProcessingStatus string  `json:"processing_status,omitempty"`
	Caption          string  `json:"caption,omitempty"`
	JobID            *string `json:"job_id,omitempty"`
	JobStatus        *string `json:"job_status,omitempty"`
	UpdatedAtUnixMs  int64   `json:"updated_at_unix_ms"`
}

type ContentOutboxEvent struct {
	ID             uuid.UUID       `db:"id"`
	EventType      string          `db:"event_type"`
	ContentID      string          `db:"content_id"`
	Payload        json.RawMessage `db:"payload"`
	Status         string          `db:"status"`
	AttemptCount   int             `db:"attempt_count"`
	AvailableAt    time.Time       `db:"available_at"`
	LeaseOwner     *string         `db:"lease_owner"`
	LeaseExpiresAt *time.Time      `db:"lease_expires_at"`
	LastError      *string         `db:"last_error"`
	CreatedAt      time.Time       `db:"created_at"`
	DispatchedAt   *time.Time      `db:"dispatched_at"`
}
