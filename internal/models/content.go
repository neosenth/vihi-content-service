package models

import "time"

type Content struct {
	ContentID        string     `db:"content_id"`
	CreatorID        string     `db:"creator_id"`
	ContentType      string     `db:"content_type"`
	State            string     `db:"state"`
	Visibility       string     `db:"visibility"`
	HeroMediaAssetID string     `db:"hero_media_asset_id"`
	HLSURL           string     `db:"hls_url"`
	ThumbnailURL     string     `db:"thumbnail_url"`
	Caption          string     `db:"caption"`
	ProcessingStatus string     `db:"processing_status"`
	JobID            *string    `db:"job_id"`
	JobTitle         *string    `db:"job_title"`
	Currency         *string    `db:"currency"`
	EstimatedPrice   *int64     `db:"estimated_price"`
	AcceptedPrice    *int64     `db:"accepted_price"`
	JobStatus        *string    `db:"job_status"`
	BidCount         *int32     `db:"bid_count"`
	Urgency          *string    `db:"urgency"`
	LocationName     *string    `db:"location_name"`
	CreatedAt        time.Time  `db:"created_at"`
	UpdatedAt        time.Time  `db:"updated_at"`
	ArchivedAt       *time.Time `db:"archived_at"`
	TombstonedAt     *time.Time `db:"tombstoned_at"`
}
