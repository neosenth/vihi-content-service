DROP INDEX IF EXISTS idx_contents_creator_client_request_id;
ALTER TABLE contents DROP COLUMN IF EXISTS client_request_id;
