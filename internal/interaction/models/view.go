package models

import (
	"time"

	"github.com/google/uuid"
)

// ContentView represents a view session for a video
type ContentView struct {
	ID                uuid.UUID  `db:"id"`
	ContentID         uuid.UUID  `db:"content_id"`
	UserID            *uuid.UUID `db:"user_id"`
	SessionID         string     `db:"session_id"`
	ViewSource        *string    `db:"view_source"`
	ReferrerContentID *uuid.UUID `db:"referrer_content_id"`

	// Watch metrics
	WatchTimeMs     int32   `db:"watch_time_ms"`
	MediaDurationMs *int32  `db:"media_duration_ms"`
	WatchPercentage float32 `db:"watch_percentage"`
	ReplayCount     int32   `db:"replay_count"`
	LoopCount       int32   `db:"loop_count"`

	// Context
	IsSoundOn    bool    `db:"is_sound_on"`
	IsFullscreen bool    `db:"is_fullscreen"`
	ExitReason   *string `db:"exit_reason"`

	// Timestamps
	StartedAt   time.Time  `db:"started_at"`
	CompletedAt *time.Time `db:"completed_at"`

	// Device/context info
	DeviceType  *string `db:"device_type"`
	AppVersion  *string `db:"app_version"`
	CountryCode *string `db:"country_code"`
}

// ViewSource represents where the view originated from
type ViewSource string

const (
	ViewSourceFYP       ViewSource = "fyp"
	ViewSourceFollowing ViewSource = "following"
	ViewSourceProfile   ViewSource = "profile"
	ViewSourceSearch    ViewSource = "search"
	ViewSourceHashtag   ViewSource = "hashtag"
	ViewSourceSound     ViewSource = "sound"
	ViewSourceDirect    ViewSource = "direct"
	ViewSourceShare     ViewSource = "share"
)

// ExitReason represents why a user left the video
type ExitReason string

const (
	ExitReasonScrollNext    ExitReason = "scroll_next"
	ExitReasonScrollPrev    ExitReason = "scroll_prev"
	ExitReasonBack          ExitReason = "back"
	ExitReasonProfileTap    ExitReason = "profile_tap"
	ExitReasonExternal      ExitReason = "external"
	ExitReasonAppBackground ExitReason = "app_background"
	ExitReasonOther         ExitReason = "other"
)

// IsSkip returns true if the view was a skip (<2s watch time)
func (v *ContentView) IsSkip() bool {
	return v.WatchTimeMs < 2000
}

// IsComplete returns true if the video was watched to completion (>90%)
func (v *ContentView) IsComplete() bool {
	return v.WatchPercentage >= 0.9
}

// DeviceType represents the type of device
type DeviceType string

const (
	DeviceTypeIOS     DeviceType = "ios"
	DeviceTypeAndroid DeviceType = "android"
	DeviceTypeWeb     DeviceType = "web"
)
