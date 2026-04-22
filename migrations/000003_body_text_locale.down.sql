DROP TRIGGER IF EXISTS trg_contents_search_document ON contents;

ALTER TABLE contents
  DROP COLUMN IF EXISTS body_locale;

ALTER TABLE contents
  RENAME COLUMN body_text TO caption;

CREATE OR REPLACE FUNCTION contents_search_document_update() RETURNS trigger AS $$
BEGIN
  NEW.search_document :=
    setweight(to_tsvector('simple', COALESCE(NEW.caption, '')), 'A') ||
    setweight(to_tsvector('simple', array_to_string(NEW.hashtags, ' ')), 'A') ||
    setweight(to_tsvector('simple', COALESCE(NEW.gig_title, '')), 'A') ||
    setweight(to_tsvector('simple', COALESCE(NEW.location_name, '')), 'B') ||
    setweight(to_tsvector('simple', COALESCE(NEW.place_name, '')), 'B');
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_contents_search_document
BEFORE INSERT OR UPDATE OF caption, hashtags, gig_title, location_name, place_name
ON contents
FOR EACH ROW
EXECUTE FUNCTION contents_search_document_update();
