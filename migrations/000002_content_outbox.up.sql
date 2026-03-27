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

