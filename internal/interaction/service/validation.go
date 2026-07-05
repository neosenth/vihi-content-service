package service

import (
	"strings"
	"unicode/utf8"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/models"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/pkg/errutil"
)

// ValidationConfig holds validation configuration
type ValidationConfig struct {
	MaxCommentLength int
}

// DefaultValidationConfig returns default validation configuration
func DefaultValidationConfig() ValidationConfig {
	return ValidationConfig{
		MaxCommentLength: 1000,
	}
}

// ValidateCommentContent validates comment content
func ValidateCommentContent(content string, maxLength int) error {
	content = strings.TrimSpace(content)

	if content == "" {
		return errutil.ErrContentEmpty
	}

	if utf8.RuneCountInString(content) > maxLength {
		return errutil.ErrContentTooLong
	}

	return nil
}

// SanitizeCommentContent sanitizes comment content
func SanitizeCommentContent(content string) string {
	// Trim whitespace
	content = strings.TrimSpace(content)

	// Remove null bytes
	content = strings.ReplaceAll(content, "\x00", "")

	// Normalize line breaks
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")

	// Limit consecutive newlines
	for strings.Contains(content, "\n\n\n") {
		content = strings.ReplaceAll(content, "\n\n\n", "\n\n")
	}

	return content
}

// ValidateSharePlatform validates a share platform
func ValidateSharePlatform(platform string) error {
	if !models.IsValidPlatform(platform) {
		return errutil.ErrInvalidPlatform
	}
	return nil
}

// ValidateContentReportReason validates a video/comment report reason.
func ValidateContentReportReason(reason string) error {
	if !models.IsValidContentReportReason(reason) {
		return errutil.ErrInvalidReportReason
	}
	return nil
}

// ValidateUserReportReason validates a user report reason.
func ValidateUserReportReason(reason string) error {
	if !models.IsValidUserReportReason(reason) {
		return errutil.ErrInvalidReportReason
	}
	return nil
}

// ValidateEventType validates an event type
func ValidateEventType(eventType string) error {
	if !models.IsValidEventType(eventType) {
		return errutil.ErrInvalidEventType
	}
	return nil
}

// ValidateReportDetails validates report details
func ValidateReportDetails(details string) string {
	// Trim and limit length
	details = strings.TrimSpace(details)
	if utf8.RuneCountInString(details) > 500 {
		runes := []rune(details)
		details = string(runes[:500])
	}
	return details
}
