CREATE UNIQUE INDEX IF NOT EXISTS idx_content_outbox_tombstoned_once
  ON content_outbox_events(content_id, event_type)
  WHERE event_type = 'content.tombstoned';
