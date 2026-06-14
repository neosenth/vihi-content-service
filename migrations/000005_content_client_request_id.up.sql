-- Idempotency key for CreateContentDraft so a retried request (e.g. after a
-- dropped connection mid-post) returns the existing draft instead of creating a
-- duplicate. Empty string means "no idempotency"; the partial unique index
-- excludes empties so legacy/no-key rows are unconstrained.
ALTER TABLE contents
  ADD COLUMN IF NOT EXISTS client_request_id TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS idx_contents_creator_client_request_id
  ON contents (creator_id, client_request_id)
  WHERE client_request_id <> '';
