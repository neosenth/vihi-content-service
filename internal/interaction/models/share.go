package models

import (
	"time"

	"github.com/google/uuid"
)

// ContentShare represents a share action
type ContentShare struct {
	ID              uuid.UUID  `db:"id"`
	UserID          uuid.UUID  `db:"user_id"`
	ContentID       uuid.UUID  `db:"content_id"`
	Platform        string     `db:"platform"`
	RecipientUserID *uuid.UUID `db:"recipient_user_id"`
	CreatedAt       time.Time  `db:"created_at"`
}

// SharePlatform represents where content was shared
type SharePlatform string

const (
	SharePlatformInternal  SharePlatform = "internal"
	SharePlatformCopyLink  SharePlatform = "copy_link"
	SharePlatformWhatsApp  SharePlatform = "whatsapp"
	SharePlatformInstagram SharePlatform = "instagram"
	SharePlatformTwitter   SharePlatform = "twitter"
	SharePlatformFacebook  SharePlatform = "facebook"
	SharePlatformTelegram  SharePlatform = "telegram"
	SharePlatformSnapchat  SharePlatform = "snapchat"
	SharePlatformSMS       SharePlatform = "sms"
	SharePlatformEmail     SharePlatform = "email"
	SharePlatformOther     SharePlatform = "other"
)

// ValidSharePlatforms contains all valid share platforms
var ValidSharePlatforms = map[SharePlatform]bool{
	SharePlatformInternal:  true,
	SharePlatformCopyLink:  true,
	SharePlatformWhatsApp:  true,
	SharePlatformInstagram: true,
	SharePlatformTwitter:   true,
	SharePlatformFacebook:  true,
	SharePlatformTelegram:  true,
	SharePlatformSnapchat:  true,
	SharePlatformSMS:       true,
	SharePlatformEmail:     true,
	SharePlatformOther:     true,
}

// IsValidPlatform checks if a platform string is valid
func IsValidPlatform(platform string) bool {
	return ValidSharePlatforms[SharePlatform(platform)]
}

// ShareStats holds share statistics for a video
type ShareStats struct {
	TotalShares       int64            `db:"total_shares"`
	PlatformBreakdown map[string]int64 `db:"-"`
}
