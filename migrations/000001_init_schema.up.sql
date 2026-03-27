CREATE TABLE IF NOT EXISTS contents (
  content_id UUID PRIMARY KEY,
  creator_id UUID NOT NULL,
  content_type VARCHAR(50) NOT NULL,
  state VARCHAR(50) NOT NULL,
  visibility VARCHAR(50) NOT NULL,
  hero_media_asset_id UUID NOT NULL,
  hls_url TEXT NOT NULL DEFAULT '',
  thumbnail_url TEXT NOT NULL DEFAULT '',
  caption TEXT NOT NULL DEFAULT '',
  processing_status TEXT NOT NULL DEFAULT '',
  job_id UUID NULL,
  job_title TEXT NULL,
  currency VARCHAR(10) NULL,
  estimated_price BIGINT NULL,
  accepted_price BIGINT NULL,
  job_status VARCHAR(50) NULL,
  bid_count INTEGER NULL,
  urgency VARCHAR(50) NULL,
  location_name TEXT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  archived_at TIMESTAMPTZ NULL,
  tombstoned_at TIMESTAMPTZ NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_contents_hero_media_asset_id ON contents(hero_media_asset_id);
CREATE INDEX IF NOT EXISTS idx_contents_creator_id ON contents(creator_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_contents_content_type ON contents(content_type, state, updated_at DESC);
