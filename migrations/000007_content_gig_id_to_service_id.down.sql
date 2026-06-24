-- Revert service_id back to gig_id.
DO $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM information_schema.columns
    WHERE table_name = 'contents' AND column_name = 'service_id'
  ) AND NOT EXISTS (
    SELECT 1 FROM information_schema.columns
    WHERE table_name = 'contents' AND column_name = 'gig_id'
  ) THEN
    ALTER TABLE contents RENAME COLUMN service_id TO gig_id;
  END IF;
END $$;
