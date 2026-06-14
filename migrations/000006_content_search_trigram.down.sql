DROP INDEX IF EXISTS idx_contents_gig_title_trgm;
DROP INDEX IF EXISTS idx_contents_body_text_trgm;
-- Leave the pg_trgm extension in place; other objects may depend on it.
