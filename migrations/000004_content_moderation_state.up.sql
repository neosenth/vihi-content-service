ALTER TABLE contents
  ADD COLUMN IF NOT EXISTS moderation_state TEXT NOT NULL DEFAULT 'none',
  ADD COLUMN IF NOT EXISTS moderation_reason_code TEXT,
  ADD COLUMN IF NOT EXISTS moderation_reason TEXT,
  ADD COLUMN IF NOT EXISTS moderated_by UUID,
  ADD COLUMN IF NOT EXISTS moderated_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_contents_moderation_state_updated
  ON contents (moderation_state, updated_at DESC);

