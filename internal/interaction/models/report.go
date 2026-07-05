package models

import (
	"time"

	"github.com/google/uuid"
)

// Report represents a user report for content violation
type Report struct {
	ID             uuid.UUID  `db:"id"`
	ReporterUserID uuid.UUID  `db:"reporter_user_id"`
	ContentType    string     `db:"content_type"`
	ContentID      uuid.UUID  `db:"content_id"`
	Reason         string     `db:"reason"`
	Details        *string    `db:"details"`
	Status         string     `db:"status"`
	ReviewedBy     *uuid.UUID `db:"reviewed_by"`
	ReviewedAt     *time.Time `db:"reviewed_at"`
	CreatedAt      time.Time  `db:"created_at"`
}

// ContentType represents the type of content being reported
type ContentType string

const (
	ContentTypeVideo   ContentType = "video"
	ContentTypeComment ContentType = "comment"
	ContentTypeRating  ContentType = "rating"
	ContentTypeUser    ContentType = "user"
)

// UserReportReason represents reasons for reporting a user.
type UserReportReason string

const (
	UserReportReasonFake       UserReportReason = "fake"
	UserReportReasonScam       UserReportReason = "scam"
	UserReportReasonMisleading UserReportReason = "misleading"
	UserReportReasonHarassment UserReportReason = "harassment"
	UserReportReasonSpam       UserReportReason = "spam"
	UserReportReasonIllegal    UserReportReason = "illegal"
	UserReportReasonSuspicious UserReportReason = "suspicious"
	UserReportReasonOther      UserReportReason = "other"
)

// ContentReportReason represents reasons for reporting a video or comment.
type ContentReportReason string

const (
	ContentReportReasonFakeOrMisleading            ContentReportReason = "fake_or_misleading"
	ContentReportReasonScamOrFraudAttempt          ContentReportReason = "scam_or_fraud_attempt"
	ContentReportReasonInappropriateOrOffensive    ContentReportReason = "inappropriate_or_offensive_content"
	ContentReportReasonDangerousOrIllegalActivity  ContentReportReason = "dangerous_or_illegal_activity"
	ContentReportReasonHarassmentOrAbusiveLanguage ContentReportReason = "harassment_or_abusive_language"
	ContentReportReasonNudityOrSexualActivity      ContentReportReason = "nudity_or_sexual_activity"
	ContentReportReasonPrivacyViolation            ContentReportReason = "privacy_violation"
	ContentReportReasonOther                       ContentReportReason = "other"
)

// ReportStatus represents the status of a report
type ReportStatus string

const (
	ReportStatusPending   ReportStatus = "pending"
	ReportStatusReviewed  ReportStatus = "reviewed"
	ReportStatusActioned  ReportStatus = "actioned"
	ReportStatusDismissed ReportStatus = "dismissed"
)

// ValidUserReportReasons contains all valid user report reasons.
var ValidUserReportReasons = map[UserReportReason]bool{
	UserReportReasonFake:       true,
	UserReportReasonScam:       true,
	UserReportReasonMisleading: true,
	UserReportReasonHarassment: true,
	UserReportReasonSpam:       true,
	UserReportReasonIllegal:    true,
	UserReportReasonSuspicious: true,
	UserReportReasonOther:      true,
}

// ValidContentReportReasons contains all valid video/comment report reasons.
var ValidContentReportReasons = map[ContentReportReason]bool{
	ContentReportReasonFakeOrMisleading:            true,
	ContentReportReasonScamOrFraudAttempt:          true,
	ContentReportReasonInappropriateOrOffensive:    true,
	ContentReportReasonDangerousOrIllegalActivity:  true,
	ContentReportReasonHarassmentOrAbusiveLanguage: true,
	ContentReportReasonNudityOrSexualActivity:      true,
	ContentReportReasonPrivacyViolation:            true,
	ContentReportReasonOther:                       true,
}

// IsValidUserReportReason checks if a user-report reason is valid.
func IsValidUserReportReason(reason string) bool {
	return ValidUserReportReasons[UserReportReason(reason)]
}

// IsValidContentReportReason checks if a content-report reason is valid.
func IsValidContentReportReason(reason string) bool {
	return ValidContentReportReasons[ContentReportReason(reason)]
}
