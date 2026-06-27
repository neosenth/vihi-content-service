DROP INDEX IF EXISTS idx_contents_creator_linked_package;
ALTER TABLE contents DROP COLUMN IF EXISTS linked_package_id;
