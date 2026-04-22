ALTER TABLE contents
  RENAME COLUMN caption TO body_text;

ALTER TABLE contents
  ADD COLUMN IF NOT EXISTS body_locale TEXT NOT NULL DEFAULT '';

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
