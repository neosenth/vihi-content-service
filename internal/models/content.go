package models

import (
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type Content struct {
	ContentID                  string         `db:"content_id"`
	CreatorID                  string         `db:"creator_id"`
	ContentType                string         `db:"content_type"`
	State                      string         `db:"state"`
	Visibility                 string         `db:"visibility"`
	ModerationState            string         `db:"moderation_state"`
	HeroMediaAssetID           string         `db:"hero_media_asset_id"`
	HLSURL                     string         `db:"hls_url"`
	ThumbnailURL               string         `db:"thumbnail_url"`
	BodyText                   string         `db:"body_text"`
	BodyLocale                 string         `db:"body_locale"`
	ClientRequestID            string         `db:"client_request_id"`
	AIAnalysisJobID            string         `db:"ai_analysis_job_id"`
	AudioLocaleHint            string         `db:"audio_locale_hint"`
	AudioLocaleConfidence      float64        `db:"audio_locale_confidence"`
	AudioSpeechPresent         bool           `db:"audio_speech_present"`
	AudioIsMixedLanguage       bool           `db:"audio_is_mixed_language"`
	AudioLocaleAlternatives    pq.StringArray `db:"audio_locale_alternatives"`
	AudioSpeechPresentSet      bool           `db:"-"`
	AudioIsMixedLanguageSet    bool           `db:"-"`
	AudioLocaleAlternativesSet bool           `db:"-"`
	ProcessingStatus           string         `db:"processing_status"`
	Hashtags                   pq.StringArray `db:"hashtags"`
	Mentions                   pq.StringArray `db:"mentions"`
	LocationLat                *float64       `db:"location_lat"`
	LocationLng                *float64       `db:"location_lng"`
	PlaceName                  *string        `db:"place_name"`
	PlaceID                    *string        `db:"place_id"`
	GigID                      *string        `db:"gig_id"`
	GigTitle                   *string        `db:"gig_title"`
	Currency                   *string        `db:"currency"`
	EstimatedPrice             *int64         `db:"estimated_price"`
	AcceptedPrice              *int64         `db:"accepted_price"`
	GigStatus                  *string        `db:"gig_status"`
	QuoteCount                 *int32         `db:"quote_count"`
	Urgency                    *string        `db:"urgency"`
	LocationName               *string        `db:"location_name"`
	CreatedAt                  time.Time      `db:"created_at"`
	UpdatedAt                  time.Time      `db:"updated_at"`
	ArchivedAt                 *time.Time     `db:"archived_at"`
	TombstonedAt               *time.Time     `db:"tombstoned_at"`
}

type HashtagCount struct {
	Name     string `db:"name"`
	UseCount int64  `db:"use_count"`
}

func NewContentID() string {
	return uuid.NewString()
}
