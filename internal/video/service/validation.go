package service

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"git.xsenth.com/neosenth/vihi-content-service/internal/video/pkg/errutil"
)

const (
	MinFileSize = 1 // 1 byte
)

var (
	// Filename validation - prevent directory traversal
	filenameRegex = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)
)

// ValidateUploadInput validates upload request parameters
func ValidateUploadInput(
	filename string,
	fileSize int64,
	contentType string,
	maxVideoSize int64,
) error {
	// Validate filename
	if filename == "" {
		return errutil.NewInvalidArgumentError("filename is required")
	}

	if len(filename) > 255 {
		return errutil.NewInvalidArgumentError("filename too long (max 255 chars)")
	}

	// Prevent directory traversal attacks
	if strings.Contains(filename, "..") || strings.Contains(filename, "/") || strings.Contains(filename, "\\") {
		return errutil.NewInvalidArgumentError("filename contains invalid characters")
	}

	// Validate file size
	if fileSize <= 0 {
		return errutil.NewInvalidArgumentError("file_size must be positive")
	}

	if fileSize > maxVideoSize {
		return errutil.NewInvalidArgumentError(fmt.Sprintf("file exceeds maximum size (%d MB)", maxVideoSize/(1024*1024)))
	}

	// Validate content type
	if !AllowedVideoContentTypes[contentType] {
		return errutil.ErrInvalidContentType
	}
	if !isVideoExtensionAllowedForContentType(filename, contentType) {
		return errutil.NewInvalidArgumentError("filename extension does not match content type")
	}

	return nil
}

// ValidateThumbnailInput validates thumbnail upload parameters
func ValidateThumbnailInput(
	filename string,
	fileSize int64,
	contentType string,
	maxThumbnailSize int64,
) error {
	// Validate filename
	if filename == "" {
		return errutil.NewInvalidArgumentError("filename is required")
	}

	if len(filename) > 255 {
		return errutil.NewInvalidArgumentError("filename too long (max 255 chars)")
	}

	// Prevent directory traversal
	if strings.Contains(filename, "..") || strings.Contains(filename, "/") || strings.Contains(filename, "\\") {
		return errutil.NewInvalidArgumentError("filename contains invalid characters")
	}

	// Validate file size
	if fileSize <= 0 {
		return errutil.NewInvalidArgumentError("file_size must be positive")
	}

	if fileSize > maxThumbnailSize {
		return errutil.NewInvalidArgumentError(fmt.Sprintf("thumbnail exceeds maximum size (%d MB)", maxThumbnailSize/(1024*1024)))
	}

	// Validate content type
	if !AllowedImageContentTypes[contentType] {
		return errutil.ErrInvalidContentType
	}

	return nil
}

// ValidatePagination validates pagination parameters
func ValidatePagination(limit, offset int, maxPageSize int) error {
	if limit < 0 {
		return errutil.NewInvalidArgumentError("limit cannot be negative")
	}

	if offset < 0 {
		return errutil.NewInvalidArgumentError("offset cannot be negative")
	}

	if limit > maxPageSize {
		return errutil.NewInvalidArgumentError(fmt.Sprintf("limit exceeds maximum (%d)", maxPageSize))
	}

	return nil
}

func isVideoExtensionAllowedForContentType(filename, contentType string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	switch contentType {
	case "video/mp4":
		return ext == ".mp4"
	case "video/x-m4v":
		return ext == ".m4v"
	case "video/quicktime":
		return ext == ".mov"
	case "video/webm":
		return ext == ".webm"
	default:
		return false
	}
}
