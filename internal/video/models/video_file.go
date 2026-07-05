package models

import (
	"time"

	"github.com/google/uuid"
)

// File types
const (
	FileTypeSource      = "source"
	FileTypeProgressive = "progressive"
	FileTypeHLS         = "hls"
	FileTypeThumbnail   = "thumbnail"
	FileTypePreview     = "preview"
	FileTypeVTT         = "vtt" // WebVTT for seek preview
	FileTypeCaption     = "caption"
	FileTypeAudio       = "audio"
)

// Processing status
const (
	ProcessingStatusPending    = "pending"
	ProcessingStatusProcessing = "processing"
	ProcessingStatusCompleted  = "completed"
	ProcessingStatusFailed     = "failed"
)

// Quality levels
const (
	Quality1080p    = "1080p"
	Quality720p     = "720p"
	Quality480p     = "480p"
	QualityOriginal = "original"
)

// VideoFile represents a file associated with a video stored in S3
type VideoFile struct {
	ID               uuid.UUID `db:"id"`
	VideoID          uuid.UUID `db:"video_id"`
	FileType         string    `db:"file_type"`
	Quality          *string   `db:"quality"`
	S3Bucket         string    `db:"s3_bucket"`
	S3Key            string    `db:"s3_key"`
	OriginalFilename *string   `db:"original_filename"` // User's original filename
	FileSize         *int64    `db:"file_size"`
	MimeType         *string   `db:"mime_type"`
	Width            *int32    `db:"width"`
	Height           *int32    `db:"height"`
	Bitrate          *int64    `db:"bitrate"`
	ProcessingStatus string    `db:"processing_status"`
	CreatedAt        time.Time `db:"created_at"`
	UpdatedAt        time.Time `db:"updated_at"`
}

type CaptionTrack struct {
	ID               uuid.UUID `db:"id"`
	VideoID          uuid.UUID `db:"video_id"`
	Locale           string    `db:"locale"`
	IsSource         bool      `db:"is_source"`
	FileFormat       string    `db:"file_format"`
	S3Bucket         string    `db:"s3_bucket"`
	S3Key            string    `db:"s3_key"`
	ProcessingStatus string    `db:"processing_status"`
	CreatedAt        time.Time `db:"created_at"`
	UpdatedAt        time.Time `db:"updated_at"`
}

// IsReady returns true if the file has been processed successfully
func (vf *VideoFile) IsReady() bool {
	return vf.ProcessingStatus == ProcessingStatusCompleted
}

// IsThumbnail returns true if this is a thumbnail file
func (vf *VideoFile) IsThumbnail() bool {
	return vf.FileType == FileTypeThumbnail
}

// IsSource returns true if this is the source file
func (vf *VideoFile) IsSource() bool {
	return vf.FileType == FileTypeSource
}

// UploadSession tracks multipart upload progress
type UploadSession struct {
	ID             uuid.UUID `db:"id"`
	VideoID        uuid.UUID `db:"video_id"`
	UploadID       string    `db:"upload_id"`
	S3Bucket       string    `db:"s3_bucket"`
	S3Key          string    `db:"s3_key"`
	FileSize       int64     `db:"file_size"`
	ContentType    string    `db:"content_type"`
	TotalParts     *int32    `db:"total_parts"`
	CompletedParts int32     `db:"completed_parts"`
	Status         string    `db:"status"`
	ExpiresAt      time.Time `db:"expires_at"`
	CreatedAt      time.Time `db:"created_at"`
	UpdatedAt      time.Time `db:"updated_at"`
}

// UploadSessionStatus constants
const (
	UploadSessionStatusPending   = "pending"
	UploadSessionStatusUploading = "uploading"
	UploadSessionStatusCompleted = "completed"
	UploadSessionStatusCancelled = "cancelled"
	UploadSessionStatusExpired   = "expired"
)

// IsExpired checks if the upload session has expired
func (us *UploadSession) IsExpired() bool {
	return time.Now().After(us.ExpiresAt)
}
