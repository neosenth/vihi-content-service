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
	ContentEventGigExtensionUpdate = "content.gig_extension_updated"
	ContentEventLocalizationUpsert = "vihi.localization.text.upserted.v1"
)

const (
	OutboxStatusPending    = "pending"
	OutboxStatusProcessing = "processing"
	OutboxStatusDispatched = "dispatched"
	OutboxStatusFailed     = "failed"
)

type ContentLifecyclePayload struct {
	EventType               string                                   `json:"event_type"`
	ContentID               string                                   `json:"content_id"`
	CreatorID               string                                   `json:"creator_id"`
	ContentType             string                                   `json:"content_type"`
	State                   string                                   `json:"state"`
	Visibility              string                                   `json:"visibility"`
	HeroMediaAssetID        string                                   `json:"hero_media_asset_id,omitempty"`
	HLSURL                  string                                   `json:"hls_url,omitempty"`
	ThumbnailURL            string                                   `json:"thumbnail_url,omitempty"`
	ProcessingStatus        string                                   `json:"processing_status,omitempty"`
	BodyText                string                                   `json:"body_text,omitempty"`
	BodyLocale              string                                   `json:"body_locale,omitempty"`
	AIAnalysisJobID         string                                   `json:"ai_analysis_job_id,omitempty"`
	AudioLocaleHint         string                                   `json:"audio_locale_hint,omitempty"`
	AudioLocaleConfidence   float64                                  `json:"audio_locale_confidence"`
	AudioSpeechPresent      bool                                     `json:"audio_speech_present"`
	AudioIsMixedLanguage    bool                                     `json:"audio_is_mixed_language"`
	AudioLocaleAlternatives []string                                 `json:"audio_locale_alternatives,omitempty"`
	GigID                   *string                                  `json:"gig_id,omitempty"`
	GigStatus               *string                                  `json:"gig_status,omitempty"`
	SelectedLocation        *ContentLifecycleSelectedLocationPayload `json:"selected_location,omitempty"`
	PassiveRankGeo          *ContentLifecyclePassiveRankGeoPayload   `json:"passive_rank_geo,omitempty"`
	UpdatedAtUnixMs         int64                                    `json:"updated_at_unix_ms"`
}

type ContentLifecycleSelectedLocationPayload struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	PlaceName string  `json:"place_name,omitempty"`
	PlaceID   string  `json:"place_id,omitempty"`
}

type ContentLifecyclePassiveRankGeoPayload struct {
	Latitude    float64 `json:"latitude"`
	Longitude   float64 `json:"longitude"`
	City        string  `json:"city,omitempty"`
	Country     string  `json:"country,omitempty"`
	CountryCode string  `json:"country_code,omitempty"`
}

type LocalizationTextUpsertPayload struct {
	ResourceType string `json:"resource_type"`
	ResourceID   string `json:"resource_id"`
	FieldName    string `json:"field_name"`
	OwnerService string `json:"owner_service"`
	SourceLocale string `json:"source_locale"`
	SourceText   string `json:"source_text"`
	VersionHash  string `json:"version_hash,omitempty"`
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
