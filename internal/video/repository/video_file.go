package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"git.xsenth.com/neosenth/vihi-content-service/internal/video/models"
)

// VideoFileRepository handles video file database operations
type VideoFileRepository struct {
	db *sqlx.DB
}

// NewVideoFileRepository creates a new video file repository
func NewVideoFileRepository(db *sqlx.DB) *VideoFileRepository {
	return &VideoFileRepository{db: db}
}

func (r *VideoFileRepository) DB() *sqlx.DB {
	return r.db
}

const videoFileSelectColumns = "id, video_id, file_type, quality, s3_bucket, s3_key, original_filename, file_size, mime_type, width, height, bitrate, processing_status, created_at, updated_at"

// Create inserts a new video file into the database
func (r *VideoFileRepository) Create(ctx context.Context, file *models.VideoFile) error {
	return r.CreateOrUpdate(ctx, file)
}

func (r *VideoFileRepository) CreateOrUpdate(ctx context.Context, file *models.VideoFile) error {
	return r.CreateOrUpdateTx(ctx, r.db, file)
}

func (r *VideoFileRepository) CreateOrUpdateTx(ctx context.Context, exec sqlx.ExtContext, file *models.VideoFile) error {
	query := `
		INSERT INTO video_files (
			id, video_id, file_type, quality, s3_bucket, s3_key,
			file_size, mime_type, width, height, bitrate, processing_status,
			created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14
		)
		ON CONFLICT (video_id, file_type, s3_key) DO UPDATE SET
			quality = EXCLUDED.quality,
			file_size = EXCLUDED.file_size,
			mime_type = EXCLUDED.mime_type,
			width = EXCLUDED.width,
			height = EXCLUDED.height,
			bitrate = EXCLUDED.bitrate,
			processing_status = EXCLUDED.processing_status,
			updated_at = EXCLUDED.updated_at
	`

	now := time.Now()
	if file.ID == uuid.Nil {
		file.ID = uuid.New()
	}
	file.CreatedAt = now
	file.UpdatedAt = now

	_, err := exec.ExecContext(ctx, query,
		file.ID, file.VideoID, file.FileType, file.Quality, file.S3Bucket, file.S3Key,
		file.FileSize, file.MimeType, file.Width, file.Height, file.Bitrate, file.ProcessingStatus,
		file.CreatedAt, file.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("failed to create video file: %w", err)
	}

	return nil
}

// GetByID retrieves a video file by its ID
func (r *VideoFileRepository) GetByID(ctx context.Context, id uuid.UUID) (*models.VideoFile, error) {
	query := fmt.Sprintf(`SELECT %s FROM video_files WHERE id = $1`, videoFileSelectColumns)

	var file models.VideoFile
	if err := r.db.GetContext(ctx, &file, query, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get video file: %w", err)
	}

	return &file, nil
}

// GetByVideoID retrieves all files for a video
func (r *VideoFileRepository) GetByVideoID(ctx context.Context, videoID uuid.UUID) ([]*models.VideoFile, error) {
	query := fmt.Sprintf(`SELECT %s FROM video_files WHERE video_id = $1 ORDER BY created_at`, videoFileSelectColumns)

	var files []*models.VideoFile
	if err := r.db.SelectContext(ctx, &files, query, videoID); err != nil {
		return nil, fmt.Errorf("failed to get video files: %w", err)
	}

	return files, nil
}

// GetByVideoIDs retrieves files for multiple videos in a single query
func (r *VideoFileRepository) GetByVideoIDs(ctx context.Context, videoIDs []uuid.UUID) (map[uuid.UUID][]*models.VideoFile, error) {
	if len(videoIDs) == 0 {
		return make(map[uuid.UUID][]*models.VideoFile), nil
	}

	query, args, err := sqlx.In(
		fmt.Sprintf(`SELECT %s FROM video_files WHERE video_id IN (?) ORDER BY video_id, created_at`, videoFileSelectColumns),
		videoIDs,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to build IN query for video files: %w", err)
	}
	query = r.db.Rebind(query)

	var files []*models.VideoFile
	if err := r.db.SelectContext(ctx, &files, query, args...); err != nil {
		return nil, fmt.Errorf("failed to get video files: %w", err)
	}

	// Group files by video ID
	result := make(map[uuid.UUID][]*models.VideoFile)
	for _, file := range files {
		result[file.VideoID] = append(result[file.VideoID], file)
	}

	return result, nil
}

// GetByVideoIDAndType retrieves files of a specific type for a video
func (r *VideoFileRepository) GetByVideoIDAndType(ctx context.Context, videoID uuid.UUID, fileType string) ([]*models.VideoFile, error) {
	query := fmt.Sprintf(`SELECT %s FROM video_files WHERE video_id = $1 AND file_type = $2 ORDER BY created_at`, videoFileSelectColumns)

	var files []*models.VideoFile
	if err := r.db.SelectContext(ctx, &files, query, videoID, fileType); err != nil {
		return nil, fmt.Errorf("failed to get video files by type: %w", err)
	}

	return files, nil
}

// GetSourceFile retrieves the source file for a video
func (r *VideoFileRepository) GetSourceFile(ctx context.Context, videoID uuid.UUID) (*models.VideoFile, error) {
	query := fmt.Sprintf(`SELECT %s FROM video_files WHERE video_id = $1 AND file_type = $2 LIMIT 1`, videoFileSelectColumns)

	var file models.VideoFile
	if err := r.db.GetContext(ctx, &file, query, videoID, models.FileTypeSource); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get source file: %w", err)
	}

	return &file, nil
}

// GetThumbnail retrieves the thumbnail for a video
func (r *VideoFileRepository) GetThumbnail(ctx context.Context, videoID uuid.UUID) (*models.VideoFile, error) {
	query := fmt.Sprintf(`SELECT %s FROM video_files WHERE video_id = $1 AND file_type = $2 LIMIT 1`, videoFileSelectColumns)

	var file models.VideoFile
	if err := r.db.GetContext(ctx, &file, query, videoID, models.FileTypeThumbnail); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get thumbnail: %w", err)
	}

	return &file, nil
}

// GetReadyFiles retrieves all ready files for a video
func (r *VideoFileRepository) GetReadyFiles(ctx context.Context, videoID uuid.UUID) ([]*models.VideoFile, error) {
	query := fmt.Sprintf(`
		SELECT %s FROM video_files 
		WHERE video_id = $1 AND processing_status = $2 
		ORDER BY created_at
	`, videoFileSelectColumns)

	var files []*models.VideoFile
	if err := r.db.SelectContext(ctx, &files, query, videoID, models.ProcessingStatusCompleted); err != nil {
		return nil, fmt.Errorf("failed to get ready files: %w", err)
	}

	return files, nil
}

// Update updates a video file in the database
func (r *VideoFileRepository) Update(ctx context.Context, file *models.VideoFile) error {
	query := `
		UPDATE video_files SET
			file_type = $2,
			quality = $3,
			s3_bucket = $4,
			s3_key = $5,
			file_size = $6,
			mime_type = $7,
			width = $8,
			height = $9,
			bitrate = $10,
			processing_status = $11,
			updated_at = $12
		WHERE id = $1
	`

	file.UpdatedAt = time.Now()

	_, err := r.db.ExecContext(ctx, query,
		file.ID, file.FileType, file.Quality, file.S3Bucket, file.S3Key,
		file.FileSize, file.MimeType, file.Width, file.Height, file.Bitrate, file.ProcessingStatus,
		file.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("failed to update video file: %w", err)
	}

	return nil
}

// UpdateProcessingStatus updates the processing status of a video file
func (r *VideoFileRepository) UpdateProcessingStatus(ctx context.Context, id uuid.UUID, status string) error {
	query := `UPDATE video_files SET processing_status = $2, updated_at = $3 WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, id, status, time.Now())
	return err
}

// Delete deletes a video file from the database
func (r *VideoFileRepository) Delete(ctx context.Context, id uuid.UUID) error {
	query := `DELETE FROM video_files WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, id)
	return err
}

// DeleteByVideoID deletes all files for a video
func (r *VideoFileRepository) DeleteByVideoID(ctx context.Context, videoID uuid.UUID) error {
	query := `DELETE FROM video_files WHERE video_id = $1`
	_, err := r.db.ExecContext(ctx, query, videoID)
	return err
}

// UploadSessionRepository handles upload session database operations
type UploadSessionRepository struct {
	db *sqlx.DB
}

// NewUploadSessionRepository creates a new upload session repository
func NewUploadSessionRepository(db *sqlx.DB) *UploadSessionRepository {
	return &UploadSessionRepository{db: db}
}

const uploadSessionSelectColumns = "id, video_id, upload_id, s3_bucket, s3_key, file_size, content_type, total_parts, completed_parts, status, expires_at, created_at, updated_at"

// Create inserts a new upload session
func (r *UploadSessionRepository) Create(ctx context.Context, session *models.UploadSession) error {
	query := `
		INSERT INTO upload_sessions (
			id, video_id, upload_id, s3_bucket, s3_key,
			file_size, content_type, total_parts, completed_parts, status, expires_at,
			created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13
		)
	`

	now := time.Now()
	if session.ID == uuid.Nil {
		session.ID = uuid.New()
	}
	session.CreatedAt = now
	session.UpdatedAt = now

	_, err := r.db.ExecContext(ctx, query,
		session.ID, session.VideoID, session.UploadID, session.S3Bucket, session.S3Key,
		session.FileSize, session.ContentType, session.TotalParts, session.CompletedParts, session.Status, session.ExpiresAt,
		session.CreatedAt, session.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("failed to create upload session: %w", err)
	}

	return nil
}

// GetByVideoID retrieves the active upload session for a video
func (r *UploadSessionRepository) GetByVideoID(ctx context.Context, videoID uuid.UUID) (*models.UploadSession, error) {
	query := fmt.Sprintf(`SELECT %s FROM upload_sessions WHERE video_id = $1 AND status = $2 ORDER BY created_at DESC LIMIT 1`, uploadSessionSelectColumns)

	var session models.UploadSession
	if err := r.db.GetContext(ctx, &session, query, videoID, models.UploadSessionStatusPending); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get upload session: %w", err)
	}

	return &session, nil
}

// UpdateStatus updates the status of an upload session
func (r *UploadSessionRepository) UpdateStatus(ctx context.Context, id uuid.UUID, status string) error {
	query := `UPDATE upload_sessions SET status = $2, updated_at = $3 WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, id, status, time.Now())
	return err
}

// Delete deletes an upload session
func (r *UploadSessionRepository) Delete(ctx context.Context, id uuid.UUID) error {
	query := `DELETE FROM upload_sessions WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, id)
	return err
}

// CleanupExpired removes expired upload sessions
func (r *UploadSessionRepository) CleanupExpired(ctx context.Context) (int64, error) {
	query := `DELETE FROM upload_sessions WHERE expires_at < $1 AND status = $2`
	result, err := r.db.ExecContext(ctx, query, time.Now(), models.UploadSessionStatusPending)
	if err != nil {
		return 0, err
	}
	count, _ := result.RowsAffected()
	return count, nil
}
