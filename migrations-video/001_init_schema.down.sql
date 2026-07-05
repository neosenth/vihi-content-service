-- ============================================================================
-- Video Service: Media-Only Initial Schema Rollback
-- ============================================================================

DROP TRIGGER IF EXISTS trigger_create_video_stats ON videos;
DROP TRIGGER IF EXISTS trigger_update_sound_count ON videos;
DROP TRIGGER IF EXISTS trigger_increment_sound_count ON videos;
DROP TRIGGER IF EXISTS update_processing_tasks_updated_at ON processing_tasks;
DROP TRIGGER IF EXISTS update_processing_jobs_updated_at ON processing_jobs;
DROP TRIGGER IF EXISTS update_video_stats_updated_at ON video_stats;
DROP TRIGGER IF EXISTS trg_video_sound_start_ms_default ON videos;
DROP TRIGGER IF EXISTS update_upload_sessions_updated_at ON upload_sessions;
DROP TRIGGER IF EXISTS update_sounds_updated_at ON sounds;
DROP TRIGGER IF EXISTS update_video_files_updated_at ON video_files;
DROP TRIGGER IF EXISTS update_videos_updated_at ON videos;

DROP FUNCTION IF EXISTS create_video_stats_record();
DROP FUNCTION IF EXISTS set_video_sound_start_ms_default();
DROP FUNCTION IF EXISTS decrement_sound_use_count();
DROP FUNCTION IF EXISTS increment_sound_use_count();
DROP FUNCTION IF EXISTS update_updated_at_column();

DROP TABLE IF EXISTS processing_metrics;
DROP TABLE IF EXISTS processing_tasks;
DROP TABLE IF EXISTS processing_jobs;
DROP TABLE IF EXISTS upload_sessions;
DROP TABLE IF EXISTS caption_tracks;
DROP TABLE IF EXISTS video_files;
DROP TABLE IF EXISTS video_stats;

ALTER TABLE sounds DROP CONSTRAINT IF EXISTS fk_sounds_original_video;

DROP TABLE IF EXISTS videos;
DROP TABLE IF EXISTS sounds;
