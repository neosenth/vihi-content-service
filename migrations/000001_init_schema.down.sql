DROP TRIGGER IF EXISTS trg_contents_search_document ON contents;
DROP FUNCTION IF EXISTS contents_search_document_update();
DROP INDEX IF EXISTS idx_content_outbox_content_id;
DROP TABLE IF EXISTS content_outbox_events;
DROP TABLE IF EXISTS contents;
