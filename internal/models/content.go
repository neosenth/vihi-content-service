package models

import (
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type Content struct {
	ContentID        string         `db:"content_id"`
	CreatorID        string         `db:"creator_id"`
	ContentType      string         `db:"content_type"`
	State            string         `db:"state"`
	Visibility       string         `db:"visibility"`
	HeroMediaAssetID string         `db:"hero_media_asset_id"`
	HLSURL           string         `db:"hls_url"`
	ThumbnailURL     string         `db:"thumbnail_url"`
	BodyText         string         `db:"body_text"`
	BodyLocale       string         `db:"body_locale"`
	ProcessingStatus string         `db:"processing_status"`
	Hashtags         pq.StringArray `db:"hashtags"`
	Mentions         pq.StringArray `db:"mentions"`
	LocationLat      *float64       `db:"location_lat"`
	LocationLng      *float64       `db:"location_lng"`
	PlaceName        *string        `db:"place_name"`
	PlaceID          *string        `db:"place_id"`
	GigID            *string        `db:"gig_id"`
	GigTitle         *string        `db:"gig_title"`
	Currency         *string        `db:"currency"`
	EstimatedPrice   *int64         `db:"estimated_price"`
	AcceptedPrice    *int64         `db:"accepted_price"`
	GigStatus        *string        `db:"gig_status"`
	QuoteCount       *int32         `db:"quote_count"`
	Urgency          *string        `db:"urgency"`
	LocationName     *string        `db:"location_name"`
	CreatedAt        time.Time      `db:"created_at"`
	UpdatedAt        time.Time      `db:"updated_at"`
	ArchivedAt       *time.Time     `db:"archived_at"`
	TombstonedAt     *time.Time     `db:"tombstoned_at"`
}

type HashtagCount struct {
	Name     string `db:"name"`
	UseCount int64  `db:"use_count"`
}

func NewContentID() string {
	return uuid.NewString()
}
