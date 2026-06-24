-- Gig marketplace removal: rename the legacy contents.gig_id column to
-- service_id, matching content.v1.EventRequestSummary.service_id (proto
-- field 3, formerly gig_id) in vihi-gen-go v0.0.195.
DO $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM information_schema.columns
    WHERE table_name = 'contents' AND column_name = 'gig_id'
  ) AND NOT EXISTS (
    SELECT 1 FROM information_schema.columns
    WHERE table_name = 'contents' AND column_name = 'service_id'
  ) THEN
    ALTER TABLE contents RENAME COLUMN gig_id TO service_id;
  END IF;
END $$;
