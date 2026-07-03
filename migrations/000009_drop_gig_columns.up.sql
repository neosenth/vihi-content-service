-- Pre-pivot hygiene: the gig-marketplace columns on contents (and the
-- celebrations-era pricing fields) have no code references — the write path
-- uses explicit column lists without them since the pivot teardown. The
-- search-vector trigger and trigram fallback index referenced gig_title, so
-- both are rebuilt without it.

-- Rebuild the search-vector trigger without gig_title.
CREATE OR REPLACE FUNCTION contents_search_document_update() RETURNS trigger AS $$
BEGIN
  NEW.search_document :=
    setweight(to_tsvector('simple', COALESCE(NEW.body_text, '')), 'A') ||
    setweight(to_tsvector('simple', array_to_string(NEW.hashtags, ' ')), 'A') ||
    setweight(to_tsvector('simple', COALESCE(NEW.location_name, '')), 'B') ||
    setweight(to_tsvector('simple', COALESCE(NEW.place_name, '')), 'B');
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_contents_search_document ON contents;
CREATE TRIGGER trg_contents_search_document
BEFORE INSERT OR UPDATE OF body_text, hashtags, location_name, place_name
ON contents
FOR EACH ROW
EXECUTE FUNCTION contents_search_document_update();

DROP INDEX IF EXISTS idx_contents_gig_title_trgm;

ALTER TABLE contents
    DROP COLUMN IF EXISTS service_id,
    DROP COLUMN IF EXISTS gig_title,
    DROP COLUMN IF EXISTS gig_status,
    DROP COLUMN IF EXISTS quote_count,
    DROP COLUMN IF EXISTS urgency,
    DROP COLUMN IF EXISTS currency,
    DROP COLUMN IF EXISTS estimated_price,
    DROP COLUMN IF EXISTS accepted_price;
