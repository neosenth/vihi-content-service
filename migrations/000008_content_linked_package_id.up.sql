-- Shoppable Takes: optionally link a video (VIDEO_POST) to one of the
-- creator's service packages (booking.v1.ServicePackage.id). Empty string means
-- "not shoppable". The link doubles as the service tag — a Take whose linked
-- package belongs to subcategory S is implicitly scoped to S.
ALTER TABLE contents
  ADD COLUMN IF NOT EXISTS linked_package_id TEXT NOT NULL DEFAULT '';

-- Surface a creator's shoppable Takes quickly (e.g. storefront / Pro · Service
-- "intelligent mix"); excludes the unlinked majority.
CREATE INDEX IF NOT EXISTS idx_contents_creator_linked_package
  ON contents (creator_id, linked_package_id)
  WHERE linked_package_id <> '';
