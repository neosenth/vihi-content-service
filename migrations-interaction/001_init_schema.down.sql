-- ============================================================================
-- Interactions Service: Initial Schema Rollback
-- ============================================================================
-- This rollback script reverses all schema changes from the initial migration
-- ============================================================================

-- Drop triggers first
DROP TRIGGER IF EXISTS trigger_update_comment_reply_count ON comments;
DROP TRIGGER IF EXISTS trigger_update_comment_like_count ON comment_likes;

-- Drop functions
DROP FUNCTION IF EXISTS update_comment_reply_count();
DROP FUNCTION IF EXISTS update_comment_like_count();

-- Drop tables in reverse dependency order
DROP TABLE IF EXISTS interaction_outbox_events;
DROP TABLE IF EXISTS interaction_event_log;
DROP TABLE IF EXISTS user_content_interaction_flags;
DROP TABLE IF EXISTS interaction_counters;
DROP TABLE IF EXISTS user_engagement_profiles;
DROP TABLE IF EXISTS content_engagement_stats;
DROP TABLE IF EXISTS content_events;

DROP TABLE IF EXISTS content_views;
DROP TABLE IF EXISTS reports;
DROP TABLE IF EXISTS bookmarks;
DROP TABLE IF EXISTS content_shares;
DROP TABLE IF EXISTS comment_likes;
DROP TABLE IF EXISTS comments;
DROP TABLE IF EXISTS content_likes;
