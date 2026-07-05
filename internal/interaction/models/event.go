package models

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// ContentEvent represents a behavioral event during video playback
type ContentEvent struct {
	ID                 uuid.UUID  `db:"id"`
	ContentID          uuid.UUID  `db:"content_id"`
	UserID             *uuid.UUID `db:"user_id"`
	SessionID          string     `db:"session_id"`
	ViewID             *uuid.UUID `db:"view_id"`
	EventType          string     `db:"event_type"`
	PlaybackPositionMs *int32     `db:"playback_position_ms"`
	ClientTimestamp    time.Time  `db:"client_timestamp"`
	ServerTimestamp    time.Time  `db:"server_timestamp"`
	Metadata           JSONMap    `db:"metadata"`
}

// JSONMap is a custom type for JSONB columns
type JSONMap map[string]interface{}

// Scan implements the sql.Scanner interface
func (j *JSONMap) Scan(value interface{}) error {
	if value == nil {
		*j = make(JSONMap)
		return nil
	}
	bytes, ok := value.([]byte)
	if !ok {
		return nil
	}
	return json.Unmarshal(bytes, j)
}

// ContentEventType represents different types of video events
type ContentEventType string

const (
	EventTypePlay            ContentEventType = "play"
	EventTypePause           ContentEventType = "pause"
	EventTypeResume          ContentEventType = "resume"
	EventTypeSeek            ContentEventType = "seek"
	EventTypeReplay          ContentEventType = "replay"
	EventTypeSkip            ContentEventType = "skip"
	EventTypeComplete        ContentEventType = "complete"
	EventTypeSoundOn         ContentEventType = "sound_on"
	EventTypeSoundOff        ContentEventType = "sound_off"
	EventTypeFullscreenEnter ContentEventType = "fullscreen_enter"
	EventTypeFullscreenExit  ContentEventType = "fullscreen_exit"
	EventTypeShareIntent     ContentEventType = "share_intent"
	EventTypeCommentOpen     ContentEventType = "comment_open"
	EventTypeProfileTap      ContentEventType = "profile_tap"
	EventTypeHashtagTap      ContentEventType = "hashtag_tap"
	EventTypeSoundTap        ContentEventType = "sound_tap"
	EventTypeLoop            ContentEventType = "loop"
)

// ValidEventTypes contains all valid event types
var ValidEventTypes = map[ContentEventType]bool{
	EventTypePlay:            true,
	EventTypePause:           true,
	EventTypeResume:          true,
	EventTypeSeek:            true,
	EventTypeReplay:          true,
	EventTypeSkip:            true,
	EventTypeComplete:        true,
	EventTypeSoundOn:         true,
	EventTypeSoundOff:        true,
	EventTypeFullscreenEnter: true,
	EventTypeFullscreenExit:  true,
	EventTypeShareIntent:     true,
	EventTypeCommentOpen:     true,
	EventTypeProfileTap:      true,
	EventTypeHashtagTap:      true,
	EventTypeSoundTap:        true,
	EventTypeLoop:            true,
}

// IsValidEventType checks if an event type is valid
func IsValidEventType(eventType string) bool {
	return ValidEventTypes[ContentEventType(eventType)]
}

// IsHighValueEvent returns true if this event type is high-value for recommendations
func IsHighValueEvent(eventType ContentEventType) bool {
	highValueEvents := map[ContentEventType]bool{
		EventTypeReplay:      true,
		EventTypeComplete:    true,
		EventTypeShareIntent: true,
		EventTypeProfileTap:  true,
	}
	return highValueEvents[eventType]
}

// IsNegativeSignal returns true if this event type indicates disinterest
func IsNegativeSignal(eventType ContentEventType) bool {
	negativeEvents := map[ContentEventType]bool{
		EventTypeSkip: true,
	}
	return negativeEvents[eventType]
}
