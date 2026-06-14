-- Typo-tolerant content search (search stopgap, see docs/SEARCH_RELEVANCE_AUDIT_AND_OVERHAUL_PLAN.md).
-- The primary matcher is now a PREFIX tsquery (plumb:* matches "plumbing"); these
-- pg_trgm GIN indexes back a fuzzy fallback (body_text/gig_title % query) so near
-- misses like "plummbing" still surface. Subsumed later by the hybrid search index.
CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE INDEX IF NOT EXISTS idx_contents_body_text_trgm
  ON contents USING gin (body_text gin_trgm_ops);

CREATE INDEX IF NOT EXISTS idx_contents_gig_title_trgm
  ON contents USING gin (gig_title gin_trgm_ops);
