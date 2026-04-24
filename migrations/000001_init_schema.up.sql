CREATE TABLE IF NOT EXISTS contents (
  content_id UUID PRIMARY KEY,
  creator_id UUID NOT NULL,
  content_type VARCHAR(50) NOT NULL,
  state VARCHAR(50) NOT NULL,
  visibility VARCHAR(50) NOT NULL,
  hero_media_asset_id UUID NULL,
  hls_url TEXT NOT NULL DEFAULT '',
  thumbnail_url TEXT NOT NULL DEFAULT '',
  body_text TEXT NOT NULL DEFAULT '',
  body_locale TEXT NOT NULL DEFAULT '',
  ai_analysis_job_id TEXT NOT NULL DEFAULT '',
  audio_locale_hint TEXT NOT NULL DEFAULT '',
  audio_locale_confidence DOUBLE PRECISION NOT NULL DEFAULT 0,
  audio_speech_present BOOLEAN NOT NULL DEFAULT FALSE,
  audio_is_mixed_language BOOLEAN NOT NULL DEFAULT FALSE,
  audio_locale_alternatives TEXT[] NOT NULL DEFAULT '{}'::TEXT[],
  processing_status TEXT NOT NULL DEFAULT '',
  hashtags TEXT[] NOT NULL DEFAULT '{}'::TEXT[],
  mentions TEXT[] NOT NULL DEFAULT '{}'::TEXT[],
  location_lat DOUBLE PRECISION NULL,
  location_lng DOUBLE PRECISION NULL,
  place_name TEXT NULL,
  place_id TEXT NULL,
  gig_id UUID NULL,
  gig_title TEXT NULL,
  currency VARCHAR(10) NULL,
  estimated_price BIGINT NULL,
  accepted_price BIGINT NULL,
  gig_status VARCHAR(50) NULL,
  quote_count INTEGER NULL,
  urgency VARCHAR(50) NULL,
  location_name TEXT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  archived_at TIMESTAMPTZ NULL,
  tombstoned_at TIMESTAMPTZ NULL,
  search_document tsvector NOT NULL DEFAULT ''::tsvector
);

CREATE OR REPLACE FUNCTION contents_search_document_update() RETURNS trigger AS $$
BEGIN
  NEW.search_document :=
    setweight(to_tsvector('simple', COALESCE(NEW.body_text, '')), 'A') ||
    setweight(to_tsvector('simple', array_to_string(NEW.hashtags, ' ')), 'A') ||
    setweight(to_tsvector('simple', COALESCE(NEW.gig_title, '')), 'A') ||
    setweight(to_tsvector('simple', COALESCE(NEW.location_name, '')), 'B') ||
    setweight(to_tsvector('simple', COALESCE(NEW.place_name, '')), 'B');
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_contents_search_document ON contents;
CREATE TRIGGER trg_contents_search_document
BEFORE INSERT OR UPDATE OF body_text, hashtags, gig_title, location_name, place_name
ON contents
FOR EACH ROW
EXECUTE FUNCTION contents_search_document_update();

CREATE UNIQUE INDEX IF NOT EXISTS idx_contents_hero_media_asset_id
  ON contents(hero_media_asset_id)
  WHERE hero_media_asset_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_contents_creator_id
  ON contents(creator_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_contents_content_type
  ON contents(content_type, state, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_contents_public_updated_at
  ON contents(state, visibility, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_contents_search_document
  ON contents USING GIN (search_document);
CREATE INDEX IF NOT EXISTS idx_contents_hashtags
  ON contents USING GIN (hashtags);
CREATE INDEX IF NOT EXISTS idx_contents_location_lat_lng
  ON contents(location_lat, location_lng);

CREATE TABLE IF NOT EXISTS content_outbox_events (
  id UUID PRIMARY KEY,
  event_type TEXT NOT NULL,
  content_id UUID NOT NULL REFERENCES contents(content_id) ON DELETE CASCADE,
  payload JSONB NOT NULL,
  status TEXT NOT NULL,
  attempt_count INTEGER NOT NULL DEFAULT 0,
  available_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  lease_owner TEXT NULL,
  lease_expires_at TIMESTAMPTZ NULL,
  last_error TEXT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  dispatched_at TIMESTAMPTZ NULL
);

CREATE INDEX IF NOT EXISTS idx_content_outbox_dispatch
  ON content_outbox_events(status, available_at, created_at);
CREATE INDEX IF NOT EXISTS idx_content_outbox_content_id
  ON content_outbox_events(content_id);
