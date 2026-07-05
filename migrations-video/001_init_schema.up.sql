-- ============================================================================
-- Video Service: Media-Only Initial Schema
-- ============================================================================
-- Canonical responsibilities:
-- - media asset lifecycle
-- - transcoding / processing state
-- - playback file storage metadata
-- - sound attachment / usage counts
--
-- Content semantics live in content-service.
-- Gig semantics live in gig-service.
-- ============================================================================

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_user WHERE usename = current_user AND usesuper = true) THEN
        CREATE EXTENSION IF NOT EXISTS pgcrypto;
    ELSE
        IF NOT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pgcrypto') THEN
            RAISE EXCEPTION 'Extension "pgcrypto" is required before running video init schema as user %.', current_user;
        END IF;
    END IF;
END $$;

-- ============================================================================
-- SOUNDS
-- ============================================================================

CREATE TABLE IF NOT EXISTS sounds (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    title VARCHAR(255) NOT NULL,
    artist VARCHAR(255),
    original_video_id UUID,
    s3_bucket VARCHAR(100) NOT NULL,
    s3_key VARCHAR(500) NOT NULL,
    duration_ms INTEGER,
    use_count BIGINT NOT NULL DEFAULT 0,
    is_original BOOLEAN NOT NULL DEFAULT TRUE,
    cover_url TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_sounds_use_count ON sounds(use_count DESC);
CREATE INDEX IF NOT EXISTS idx_sounds_created_at ON sounds(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_sounds_original_video ON sounds(original_video_id)
    WHERE original_video_id IS NOT NULL;

-- ============================================================================
-- VIDEOS (MEDIA ASSETS)
-- ============================================================================

CREATE TABLE IF NOT EXISTS videos (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    content_id UUID NOT NULL,
    user_id UUID NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'pending',
    duration_ms INTEGER,
    sound_id UUID REFERENCES sounds(id) ON DELETE SET NULL,
    sound_start_ms INTEGER NOT NULL DEFAULT 0,
    view_count BIGINT NOT NULL DEFAULT 0,
    like_count BIGINT NOT NULL DEFAULT 0,
    comment_count BIGINT NOT NULL DEFAULT 0,
    share_count BIGINT NOT NULL DEFAULT 0,
    save_count BIGINT NOT NULL DEFAULT 0,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    content_hash VARCHAR(500),
    published_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at TIMESTAMPTZ,
    CONSTRAINT videos_content_id_key UNIQUE (content_id)
);

CREATE INDEX IF NOT EXISTS idx_videos_user_id ON videos(user_id);
CREATE INDEX IF NOT EXISTS idx_videos_status ON videos(status);
CREATE INDEX IF NOT EXISTS idx_videos_sound_id ON videos(sound_id);
CREATE INDEX IF NOT EXISTS idx_videos_created_at ON videos(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_videos_published_at ON videos(published_at DESC);
CREATE INDEX IF NOT EXISTS idx_videos_deleted_at ON videos(deleted_at) WHERE deleted_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_videos_content_id ON videos(content_id);
CREATE INDEX IF NOT EXISTS idx_videos_metadata ON videos USING GIN (metadata);
CREATE INDEX IF NOT EXISTS idx_videos_content_hash ON videos(content_hash) WHERE content_hash IS NOT NULL;

ALTER TABLE sounds
    ADD CONSTRAINT fk_sounds_original_video
    FOREIGN KEY (original_video_id) REFERENCES videos(id) ON DELETE SET NULL;

-- ============================================================================
-- VIDEO STATS
-- ============================================================================

CREATE TABLE IF NOT EXISTS video_stats (
    video_id UUID PRIMARY KEY REFERENCES videos(id) ON DELETE CASCADE,
    view_count BIGINT NOT NULL DEFAULT 0,
    like_count BIGINT NOT NULL DEFAULT 0,
    comment_count BIGINT NOT NULL DEFAULT 0,
    share_count BIGINT NOT NULL DEFAULT 0,
    save_count BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- ============================================================================
-- VIDEO FILES
-- ============================================================================

CREATE TABLE IF NOT EXISTS video_files (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    video_id UUID NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
    file_type VARCHAR(20) NOT NULL,
    quality VARCHAR(20),
    s3_bucket VARCHAR(100) NOT NULL,
    s3_key VARCHAR(500) NOT NULL,
    original_filename VARCHAR(255),
    file_size BIGINT,
    mime_type VARCHAR(100),
    width INTEGER,
    height INTEGER,
    bitrate BIGINT,
    processing_status VARCHAR(20) NOT NULL DEFAULT 'pending',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_video_files_video_id ON video_files(video_id);
CREATE INDEX IF NOT EXISTS idx_video_files_file_type ON video_files(file_type);
CREATE INDEX IF NOT EXISTS idx_video_files_processing_status ON video_files(processing_status);
CREATE UNIQUE INDEX IF NOT EXISTS idx_video_files_unique_quality
    ON video_files(video_id, file_type, quality);
CREATE UNIQUE INDEX IF NOT EXISTS idx_video_files_unique_storage_key
    ON video_files(video_id, file_type, s3_key);

CREATE TABLE IF NOT EXISTS caption_tracks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    video_id UUID NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
    locale VARCHAR(20) NOT NULL,
    is_source BOOLEAN NOT NULL DEFAULT FALSE,
    file_format VARCHAR(20) NOT NULL DEFAULT 'vtt',
    s3_bucket VARCHAR(100) NOT NULL,
    s3_key VARCHAR(500) NOT NULL,
    processing_status VARCHAR(20) NOT NULL DEFAULT 'ready',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT caption_tracks_video_locale_format_uniq UNIQUE(video_id, locale, file_format)
);

CREATE INDEX IF NOT EXISTS idx_caption_tracks_video_id ON caption_tracks(video_id);
CREATE INDEX IF NOT EXISTS idx_caption_tracks_locale ON caption_tracks(locale);

-- ============================================================================
-- UPLOAD SESSIONS
-- ============================================================================

CREATE TABLE IF NOT EXISTS upload_sessions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    video_id UUID NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
    upload_id VARCHAR(500) NOT NULL,
    s3_bucket VARCHAR(100) NOT NULL,
    s3_key VARCHAR(500) NOT NULL,
    file_size BIGINT NOT NULL,
    content_type VARCHAR(100) NOT NULL,
    total_parts INTEGER,
    completed_parts INTEGER NOT NULL DEFAULT 0,
    status VARCHAR(20) NOT NULL DEFAULT 'pending',
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_upload_sessions_video_id ON upload_sessions(video_id);
CREATE INDEX IF NOT EXISTS idx_upload_sessions_status ON upload_sessions(status);
CREATE INDEX IF NOT EXISTS idx_upload_sessions_expires_at ON upload_sessions(expires_at);

-- ============================================================================
-- VIDEO WORKER PROCESSING
-- ============================================================================

CREATE TABLE IF NOT EXISTS processing_jobs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    video_id UUID NOT NULL,
    user_id UUID NOT NULL,
    source_bucket VARCHAR(255) NOT NULL,
    source_key VARCHAR(512) NOT NULL,
    requested_qualities TEXT[] NOT NULL DEFAULT '{1080x1920,720x1280,480x854,360x640}',
    extract_audio BOOLEAN NOT NULL DEFAULT false,
    generate_hls BOOLEAN NOT NULL DEFAULT true,
    generate_preview BOOLEAN NOT NULL DEFAULT true,
    hls_segment_duration INTEGER NOT NULL DEFAULT 4,
    preview_duration INTEGER NOT NULL DEFAULT 5,
    status VARCHAR(50) NOT NULL DEFAULT 'queued',
    progress INTEGER DEFAULT 0 CHECK (progress >= 0 AND progress <= 100),
    worker_id VARCHAR(255),
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    error_message TEXT,
    error_details JSONB,
    retry_count INTEGER NOT NULL DEFAULT 0,
    max_retries INTEGER NOT NULL DEFAULT 3,
    input_file_size BIGINT,
    input_duration_ms INTEGER,
    input_width INTEGER,
    input_height INTEGER,
    input_codec VARCHAR(100),
    input_bitrate BIGINT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_processing_jobs_video_id ON processing_jobs(video_id);
CREATE INDEX IF NOT EXISTS idx_processing_jobs_status ON processing_jobs(status);
CREATE INDEX IF NOT EXISTS idx_processing_jobs_created_at ON processing_jobs(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_processing_jobs_worker_id ON processing_jobs(worker_id)
    WHERE worker_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_processing_jobs_user_id ON processing_jobs(user_id);

CREATE TABLE IF NOT EXISTS processing_tasks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id UUID NOT NULL,
    task_type VARCHAR(50) NOT NULL,
    task_name VARCHAR(255) NOT NULL,
    status VARCHAR(50) NOT NULL DEFAULT 'pending',
    progress INTEGER DEFAULT 0 CHECK (progress >= 0 AND progress <= 100),
    input_path TEXT,
    output_path TEXT,
    parameters JSONB,
    quality VARCHAR(50),
    target_width INTEGER,
    target_height INTEGER,
    target_bitrate INTEGER,
    is_preview_clip BOOLEAN NOT NULL DEFAULT false,
    output_bucket VARCHAR(255),
    output_key VARCHAR(512),
    output_file_size BIGINT,
    error_message TEXT,
    error_details JSONB,
    retry_count INTEGER NOT NULL DEFAULT 0,
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    duration_ms INTEGER,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conname = 'fk_processing_tasks_job_id'
    ) THEN
        ALTER TABLE processing_tasks
            ADD CONSTRAINT fk_processing_tasks_job_id
            FOREIGN KEY (job_id) REFERENCES processing_jobs(id) ON DELETE CASCADE;
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_processing_tasks_job_id ON processing_tasks(job_id);
CREATE INDEX IF NOT EXISTS idx_processing_tasks_status ON processing_tasks(status);
CREATE INDEX IF NOT EXISTS idx_processing_tasks_task_type ON processing_tasks(task_type);

CREATE TABLE IF NOT EXISTS processing_metrics (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id UUID NOT NULL,
    total_duration_ms INTEGER NOT NULL DEFAULT 0,
    validation_duration_ms INTEGER NOT NULL DEFAULT 0,
    metadata_duration_ms INTEGER NOT NULL DEFAULT 0,
    transcode_duration_ms INTEGER NOT NULL DEFAULT 0,
    thumbnail_duration_ms INTEGER NOT NULL DEFAULT 0,
    hls_duration_ms INTEGER NOT NULL DEFAULT 0,
    upload_duration_ms INTEGER NOT NULL DEFAULT 0,
    input_file_size BIGINT NOT NULL DEFAULT 0,
    output_file_size BIGINT NOT NULL DEFAULT 0,
    compression_ratio FLOAT NOT NULL DEFAULT 0.0,
    qualities_generated INTEGER NOT NULL DEFAULT 0,
    thumbnails_generated INTEGER NOT NULL DEFAULT 0,
    preview_clips_generated INTEGER NOT NULL DEFAULT 0,
    hls_segment_count INTEGER NOT NULL DEFAULT 0,
    ffmpeg_calls INTEGER NOT NULL DEFAULT 0,
    ffmpeg_total_time_ms INTEGER NOT NULL DEFAULT 0,
    ffmpeg_avg_time_ms INTEGER NOT NULL DEFAULT 0,
    tasks_total INTEGER NOT NULL DEFAULT 0,
    tasks_completed INTEGER NOT NULL DEFAULT 0,
    tasks_failed INTEGER NOT NULL DEFAULT 0,
    tasks_skipped INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conname = 'fk_processing_metrics_job_id'
    ) THEN
        ALTER TABLE processing_metrics
            ADD CONSTRAINT fk_processing_metrics_job_id
            FOREIGN KEY (job_id) REFERENCES processing_jobs(id) ON DELETE CASCADE;
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_processing_metrics_job_id ON processing_metrics(job_id);

-- ============================================================================
-- FUNCTIONS
-- ============================================================================

CREATE OR REPLACE FUNCTION update_updated_at_column()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = CURRENT_TIMESTAMP;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION increment_sound_use_count()
RETURNS TRIGGER AS $$
BEGIN
    IF NEW.sound_id IS NOT NULL THEN
        UPDATE sounds SET use_count = use_count + 1 WHERE id = NEW.sound_id;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION decrement_sound_use_count()
RETURNS TRIGGER AS $$
BEGIN
    IF OLD.sound_id IS NOT NULL AND (NEW.sound_id IS NULL OR NEW.sound_id != OLD.sound_id) THEN
        UPDATE sounds SET use_count = GREATEST(use_count - 1, 0) WHERE id = OLD.sound_id;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION create_video_stats_record()
RETURNS TRIGGER AS $$
BEGIN
    INSERT INTO video_stats (video_id) VALUES (NEW.id)
    ON CONFLICT (video_id) DO NOTHING;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION set_video_sound_start_ms_default()
RETURNS trigger AS $$
BEGIN
    IF NEW.sound_start_ms IS NULL THEN
        NEW.sound_start_ms := 0;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- ============================================================================
-- TRIGGERS
-- ============================================================================

CREATE TRIGGER update_videos_updated_at
    BEFORE UPDATE ON videos
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

CREATE TRIGGER update_video_files_updated_at
    BEFORE UPDATE ON video_files
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

CREATE TRIGGER update_sounds_updated_at
    BEFORE UPDATE ON sounds
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

CREATE TRIGGER update_upload_sessions_updated_at
    BEFORE UPDATE ON upload_sessions
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

CREATE TRIGGER update_video_stats_updated_at
    BEFORE UPDATE ON video_stats
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

CREATE TRIGGER trg_video_sound_start_ms_default
    BEFORE INSERT OR UPDATE ON videos
    FOR EACH ROW
    EXECUTE FUNCTION set_video_sound_start_ms_default();

CREATE TRIGGER update_processing_jobs_updated_at
    BEFORE UPDATE ON processing_jobs
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

CREATE TRIGGER update_processing_tasks_updated_at
    BEFORE UPDATE ON processing_tasks
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

CREATE TRIGGER trigger_increment_sound_count
    AFTER INSERT ON videos
    FOR EACH ROW EXECUTE FUNCTION increment_sound_use_count();

CREATE TRIGGER trigger_update_sound_count
    AFTER UPDATE OF sound_id ON videos
    FOR EACH ROW EXECUTE FUNCTION decrement_sound_use_count();

CREATE TRIGGER trigger_create_video_stats
    AFTER INSERT ON videos
    FOR EACH ROW EXECUTE FUNCTION create_video_stats_record();
