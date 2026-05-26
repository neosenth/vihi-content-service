DROP INDEX IF EXISTS idx_contents_moderation_state_updated;

ALTER TABLE contents
  DROP COLUMN IF EXISTS moderated_at,
  DROP COLUMN IF EXISTS moderated_by,
  DROP COLUMN IF EXISTS moderation_reason,
  DROP COLUMN IF EXISTS moderation_reason_code,
  DROP COLUMN IF EXISTS moderation_state;

