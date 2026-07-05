package integration

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/models"
	natspkg "git.xsenth.com/neosenth/vihi-content-service/internal/interaction/pkg/nats"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/repository"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/service"
)

// EventTrackingTestSuite tests Event Tracking APIs
type EventTrackingTestSuite struct {
	suite.Suite
	db            *sqlx.DB
	service       *service.InteractionService
	eventRepo     *repository.EventRepository
	testUserID    uuid.UUID
	testContentID uuid.UUID
	testViewID    uuid.UUID
	sessionID     string
}

// SetupSuite runs once before all tests
func (suite *EventTrackingTestSuite) SetupSuite() {
	// Connect to test database
	dbURL := getTestDatabaseURL()
	db, err := sqlx.Connect("postgres", dbURL)
	require.NoError(suite.T(), err)
	suite.db = db

	// Create repositories
	likeRepo := repository.NewLikeRepository(db)
	commentRepo := repository.NewCommentRepository(db)
	shareRepo := repository.NewShareRepository(db)
	bookmarkRepo := repository.NewBookmarkRepository(db)
	viewRepo := repository.NewViewRepository(db)
	suite.eventRepo = repository.NewEventRepository(db)
	eventLogRepo := repository.NewInteractionEventLogRepository(db)
	outboxRepo := repository.NewInteractionOutboxRepository(db)
	reportRepo := repository.NewReportRepository(db)
	statsRepo := repository.NewStatsRepository(db)
	flagsRepo := repository.NewInteractionFlagsRepository(db)

	// Create Redis client
	redisClient := redis.NewClient(&redis.Options{
		Addr: "localhost:6379",
		DB:   1,
	})

	// Create NATS publisher (use nil for tests to avoid NATS server dependency)
	var natsPublisher *natspkg.Publisher

	// Create service
	suite.service = service.NewInteractionService(
		db,
		service.DefaultConfig(),
		redisClient,
		natsPublisher,
		likeRepo,
		commentRepo,
		shareRepo,
		bookmarkRepo,
		viewRepo,
		suite.eventRepo,
		eventLogRepo,
		outboxRepo,
		reportRepo,
		statsRepo,
		flagsRepo,
	)

	// Generate test IDs
	suite.testUserID = uuid.New()
	suite.testContentID = uuid.New()
	suite.testViewID = uuid.New()
	suite.sessionID = uuid.NewString()
}

// SetupTest runs before each test
func (suite *EventTrackingTestSuite) SetupTest() {
	// Clean up content_events table
	_, err := suite.db.Exec("DELETE FROM content_events")
	require.NoError(suite.T(), err, "Failed to clean content_events table")
	_, err = suite.db.Exec("DELETE FROM content_views")
	require.NoError(suite.T(), err, "Failed to clean content_views table")
}

// TearDownSuite runs once after all tests
func (suite *EventTrackingTestSuite) TearDownSuite() {
	if suite.db != nil {
		suite.db.Close()
	}
}

func (suite *EventTrackingTestSuite) createTrackedView(ctx context.Context, sessionID string) uuid.UUID {
	output, err := suite.service.TrackContentView(ctx, service.TrackContentViewInput{
		ContentID:  suite.testContentID,
		UserID:     &suite.testUserID,
		SessionID:  sessionID,
		Source:     "event_tracking_test",
		DeviceType: "ios",
		AppVersion: "1.0.0",
	})
	require.NoError(suite.T(), err)
	require.NotNil(suite.T(), output)
	return output.ViewID
}

// ==================== TRACK CONTENT EVENT TESTS ====================

func (suite *EventTrackingTestSuite) TestTrackContentEvent_Success() {
	ctx := context.Background()

	// Act - Track event without view_id to avoid FK constraint
	err := suite.service.TrackContentEvent(ctx, service.TrackContentEventInput{
		ContentID:          suite.testContentID,
		UserID:             &suite.testUserID,
		SessionID:          suite.sessionID,
		ViewID:             nil, // Skip view_id to avoid FK constraint
		EventType:          "play",
		PlaybackPositionMs: 1500,
		ClientTimestamp:    time.Now(),
		Metadata: map[string]string{
			"source": "fyp",
			"device": "iPhone",
		},
	})

	// Assert
	assert.NoError(suite.T(), err)

	// Verify database state
	var dbEvent models.ContentEvent
	err = suite.db.Get(&dbEvent,
		"SELECT id, content_id, user_id, session_id, view_id, event_type, playback_position_ms, client_timestamp, metadata FROM content_events WHERE session_id = $1",
		suite.sessionID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), suite.testContentID, dbEvent.ContentID)
	assert.NotNil(suite.T(), dbEvent.UserID)
	assert.Equal(suite.T(), suite.testUserID, *dbEvent.UserID)
	assert.Equal(suite.T(), suite.sessionID, dbEvent.SessionID)
	assert.Nil(suite.T(), dbEvent.ViewID)
	assert.Equal(suite.T(), "play", dbEvent.EventType)
	assert.NotNil(suite.T(), dbEvent.PlaybackPositionMs)
	assert.Equal(suite.T(), int32(1500), *dbEvent.PlaybackPositionMs)
	assert.NotNil(suite.T(), dbEvent.Metadata)
	assert.Equal(suite.T(), "fyp", dbEvent.Metadata["source"])
	assert.Equal(suite.T(), "iPhone", dbEvent.Metadata["device"])
}

func (suite *EventTrackingTestSuite) TestTrackContentEvent_WithViewID() {
	ctx := context.Background()
	sessionID := uuid.NewString()
	viewID := suite.createTrackedView(ctx, sessionID)

	err := suite.service.TrackContentEvent(ctx, service.TrackContentEventInput{
		ContentID:          suite.testContentID,
		UserID:             &suite.testUserID,
		SessionID:          sessionID,
		ViewID:             &viewID,
		EventType:          "pause",
		PlaybackPositionMs: 2200,
		ClientTimestamp:    time.Now(),
	})

	assert.NoError(suite.T(), err)

	var dbEvent models.ContentEvent
	err = suite.db.Get(&dbEvent,
		"SELECT view_id, event_type, playback_position_ms FROM content_events WHERE session_id = $1 ORDER BY server_timestamp DESC LIMIT 1",
		sessionID)
	require.NoError(suite.T(), err)
	require.NotNil(suite.T(), dbEvent.ViewID)
	assert.Equal(suite.T(), viewID, *dbEvent.ViewID)
	assert.Equal(suite.T(), "pause", dbEvent.EventType)
	require.NotNil(suite.T(), dbEvent.PlaybackPositionMs)
	assert.Equal(suite.T(), int32(2200), *dbEvent.PlaybackPositionMs)
}

func (suite *EventTrackingTestSuite) TestTrackContentEvent_AllEventTypes() {
	ctx := context.Background()

	testCases := []struct {
		name      string
		eventType string
	}{
		{"Play", "play"},
		{"Pause", "pause"},
		{"Resume", "resume"},
		{"Seek", "seek"},
		{"Replay", "replay"},
		{"Skip", "skip"},
		{"Complete", "complete"},
		{"Sound On", "sound_on"},
		{"Sound Off", "sound_off"},
		{"Fullscreen Enter", "fullscreen_enter"},
		{"Fullscreen Exit", "fullscreen_exit"},
		{"Share Intent", "share_intent"},
		{"Comment Open", "comment_open"},
		{"Profile Tap", "profile_tap"},
		{"Hashtag Tap", "hashtag_tap"},
		{"Sound Tap", "sound_tap"},
		{"Loop", "loop"},
	}

	for _, tc := range testCases {
		suite.T().Run(tc.name, func(t *testing.T) {
			sessionID := uuid.NewString()

			err := suite.service.TrackContentEvent(ctx, service.TrackContentEventInput{
				ContentID:       suite.testContentID,
				UserID:          &suite.testUserID,
				SessionID:       sessionID,
				EventType:       tc.eventType,
				ClientTimestamp: time.Now(),
			})

			assert.NoError(t, err)

			// Verify event type stored correctly
			var eventType string
			err = suite.db.Get(&eventType,
				"SELECT event_type FROM content_events WHERE session_id = $1",
				sessionID)
			require.NoError(t, err)
			assert.Equal(t, tc.eventType, eventType)
		})
	}
}

func (suite *EventTrackingTestSuite) TestTrackContentEvent_InvalidEventType() {
	ctx := context.Background()

	// Act
	err := suite.service.TrackContentEvent(ctx, service.TrackContentEventInput{
		ContentID:       suite.testContentID,
		UserID:          &suite.testUserID,
		SessionID:       suite.sessionID,
		EventType:       "invalid_event_type",
		ClientTimestamp: time.Now(),
	})

	// Assert
	assert.Error(suite.T(), err)
	assert.Contains(suite.T(), err.Error(), "invalid event type")

	// Verify no event created in database
	var count int
	suite.db.Get(&count, "SELECT COUNT(*) FROM content_events WHERE session_id = $1", suite.sessionID)
	assert.Equal(suite.T(), 0, count)
}

func (suite *EventTrackingTestSuite) TestTrackContentEvent_AnonymousUser() {
	ctx := context.Background()

	// Act - Track event without user ID
	err := suite.service.TrackContentEvent(ctx, service.TrackContentEventInput{
		ContentID:       suite.testContentID,
		UserID:          nil,
		SessionID:       suite.sessionID,
		EventType:       "pause",
		ClientTimestamp: time.Now(),
	})

	// Assert
	assert.NoError(suite.T(), err)

	// Verify database - user_id should be NULL
	var dbEvent models.ContentEvent
	err = suite.db.Get(&dbEvent,
		"SELECT id, content_id, user_id, session_id, event_type FROM content_events WHERE session_id = $1",
		suite.sessionID)
	require.NoError(suite.T(), err)
	assert.Nil(suite.T(), dbEvent.UserID)
}

func (suite *EventTrackingTestSuite) TestTrackContentEvent_WithoutMetadata() {
	ctx := context.Background()

	// Act
	err := suite.service.TrackContentEvent(ctx, service.TrackContentEventInput{
		ContentID:          suite.testContentID,
		UserID:             &suite.testUserID,
		SessionID:          suite.sessionID,
		EventType:          "complete",
		PlaybackPositionMs: 30000,
		ClientTimestamp:    time.Now(),
		Metadata:           nil,
	})

	// Assert
	assert.NoError(suite.T(), err)

	// Verify metadata is NULL in database
	var metadata models.JSONMap
	err = suite.db.Get(&metadata,
		"SELECT COALESCE(metadata, '{}'::jsonb) FROM content_events WHERE session_id = $1",
		suite.sessionID)
	require.NoError(suite.T(), err)
	assert.Empty(suite.T(), metadata)
}

func (suite *EventTrackingTestSuite) TestTrackContentEvent_WithoutPlaybackPosition() {
	ctx := context.Background()

	// Act
	err := suite.service.TrackContentEvent(ctx, service.TrackContentEventInput{
		ContentID:          suite.testContentID,
		UserID:             &suite.testUserID,
		SessionID:          suite.sessionID,
		EventType:          "comment_open",
		PlaybackPositionMs: 0, // Zero position
		ClientTimestamp:    time.Now(),
	})

	// Assert
	assert.NoError(suite.T(), err)

	// Verify playback_position_ms is NULL in database
	var dbEvent models.ContentEvent
	err = suite.db.Get(&dbEvent,
		"SELECT playback_position_ms FROM content_events WHERE session_id = $1",
		suite.sessionID)
	require.NoError(suite.T(), err)
	assert.Nil(suite.T(), dbEvent.PlaybackPositionMs)
}

// ==================== BATCH TRACK EVENTS TESTS ====================

func (suite *EventTrackingTestSuite) TestBatchTrackEvents_Success() {
	ctx := context.Background()

	// Arrange - Create multiple events
	events := []service.TrackContentEventInput{
		{
			ContentID:          suite.testContentID,
			UserID:             &suite.testUserID,
			EventType:          "play",
			PlaybackPositionMs: 0,
			ClientTimestamp:    time.Now(),
		},
		{
			ContentID:          suite.testContentID,
			UserID:             &suite.testUserID,
			EventType:          "pause",
			PlaybackPositionMs: 5000,
			ClientTimestamp:    time.Now(),
		},
		{
			ContentID:          suite.testContentID,
			UserID:             &suite.testUserID,
			EventType:          "resume",
			PlaybackPositionMs: 5000,
			ClientTimestamp:    time.Now(),
		},
	}

	// Act
	inserted, rejected, err := suite.service.BatchTrackEvents(ctx, service.BatchTrackEventsInput{
		Events:    events,
		SessionID: suite.sessionID,
	})

	// Assert
	assert.NoError(suite.T(), err)
	assert.Equal(suite.T(), 3, inserted, "Should insert 3 events")
	assert.Equal(suite.T(), 0, rejected, "Should have no rejections")

	// Verify database state
	var count int
	err = suite.db.Get(&count,
		"SELECT COUNT(*) FROM content_events WHERE session_id = $1",
		suite.sessionID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), 3, count)
}

func (suite *EventTrackingTestSuite) TestBatchTrackEvents_WithInvalidEvents() {
	ctx := context.Background()

	// Arrange - Mix valid and invalid events
	events := []service.TrackContentEventInput{
		{
			ContentID:       suite.testContentID,
			UserID:          &suite.testUserID,
			EventType:       "play",
			ClientTimestamp: time.Now(),
		},
		{
			ContentID:       suite.testContentID,
			UserID:          &suite.testUserID,
			EventType:       "invalid_type", // Invalid
			ClientTimestamp: time.Now(),
		},
		{
			ContentID:       suite.testContentID,
			UserID:          &suite.testUserID,
			EventType:       "pause",
			ClientTimestamp: time.Now(),
		},
		{
			ContentID:       suite.testContentID,
			UserID:          &suite.testUserID,
			EventType:       "another_invalid", // Invalid
			ClientTimestamp: time.Now(),
		},
	}

	// Act
	inserted, rejected, err := suite.service.BatchTrackEvents(ctx, service.BatchTrackEventsInput{
		Events:    events,
		SessionID: suite.sessionID,
	})

	// Assert
	assert.NoError(suite.T(), err)
	assert.Equal(suite.T(), 2, inserted, "Should insert 2 valid events")
	assert.Equal(suite.T(), 2, rejected, "Should reject 2 invalid events")

	// Verify only valid events in database
	var count int
	err = suite.db.Get(&count,
		"SELECT COUNT(*) FROM content_events WHERE session_id = $1",
		suite.sessionID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), 2, count, "Only valid events should be stored")
}

func (suite *EventTrackingTestSuite) TestBatchTrackEvents_EmptyBatch() {
	ctx := context.Background()

	// Act
	inserted, rejected, err := suite.service.BatchTrackEvents(ctx, service.BatchTrackEventsInput{
		Events:    []service.TrackContentEventInput{},
		SessionID: suite.sessionID,
	})

	// Assert
	assert.NoError(suite.T(), err)
	assert.Equal(suite.T(), 0, inserted)
	assert.Equal(suite.T(), 0, rejected)
}

func (suite *EventTrackingTestSuite) TestBatchTrackEvents_LargeBatch() {
	ctx := context.Background()

	// Arrange - Create 100 events
	events := make([]service.TrackContentEventInput, 100)
	for i := 0; i < 100; i++ {
		events[i] = service.TrackContentEventInput{
			ContentID:          suite.testContentID,
			UserID:             &suite.testUserID,
			EventType:          "play",
			PlaybackPositionMs: int32(i * 100),
			ClientTimestamp:    time.Now(),
		}
	}

	// Act
	inserted, rejected, err := suite.service.BatchTrackEvents(ctx, service.BatchTrackEventsInput{
		Events:    events,
		SessionID: suite.sessionID,
	})

	// Assert
	assert.NoError(suite.T(), err)
	assert.Equal(suite.T(), 100, inserted)
	assert.Equal(suite.T(), 0, rejected)

	// Verify database count
	var count int
	err = suite.db.Get(&count,
		"SELECT COUNT(*) FROM content_events WHERE session_id = $1",
		suite.sessionID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), 100, count)
}

func (suite *EventTrackingTestSuite) TestBatchTrackEvents_WithMetadata() {
	ctx := context.Background()

	// Arrange
	events := []service.TrackContentEventInput{
		{
			ContentID:       suite.testContentID,
			UserID:          &suite.testUserID,
			EventType:       "profile_tap",
			ClientTimestamp: time.Now(),
			Metadata: map[string]string{
				"target_user_id": uuid.NewString(),
				"source":         "video_overlay",
			},
		},
		{
			ContentID:       suite.testContentID,
			UserID:          &suite.testUserID,
			EventType:       "hashtag_tap",
			ClientTimestamp: time.Now(),
			Metadata: map[string]string{
				"hashtag": "travel",
			},
		},
	}

	// Act
	inserted, rejected, err := suite.service.BatchTrackEvents(ctx, service.BatchTrackEventsInput{
		Events:    events,
		SessionID: suite.sessionID,
	})

	// Assert
	assert.NoError(suite.T(), err)
	assert.Equal(suite.T(), 2, inserted)
	assert.Equal(suite.T(), 0, rejected)

	// Verify metadata stored correctly
	var dbEvents []models.ContentEvent
	err = suite.db.Select(&dbEvents,
		"SELECT event_type, metadata FROM content_events WHERE session_id = $1 ORDER BY server_timestamp",
		suite.sessionID)
	require.NoError(suite.T(), err)
	assert.Len(suite.T(), dbEvents, 2)
	assert.NotNil(suite.T(), dbEvents[0].Metadata)
	assert.Equal(suite.T(), "video_overlay", dbEvents[0].Metadata["source"])
	assert.NotNil(suite.T(), dbEvents[1].Metadata)
	assert.Equal(suite.T(), "travel", dbEvents[1].Metadata["hashtag"])
}

func (suite *EventTrackingTestSuite) TestBatchTrackEvents_WithViewID() {
	ctx := context.Background()
	sessionID := uuid.NewString()
	viewID := suite.createTrackedView(ctx, sessionID)

	events := []service.TrackContentEventInput{
		{
			ContentID:          suite.testContentID,
			UserID:             &suite.testUserID,
			ViewID:             &viewID,
			EventType:          "pause",
			PlaybackPositionMs: 1400,
			ClientTimestamp:    time.Now(),
		},
		{
			ContentID:       suite.testContentID,
			UserID:          &suite.testUserID,
			ViewID:          &viewID,
			EventType:       "resume",
			ClientTimestamp: time.Now(),
		},
	}

	inserted, rejected, err := suite.service.BatchTrackEvents(ctx, service.BatchTrackEventsInput{
		Events:    events,
		SessionID: sessionID,
	})

	assert.NoError(suite.T(), err)
	assert.Equal(suite.T(), 2, inserted)
	assert.Equal(suite.T(), 0, rejected)

	var count int
	err = suite.db.Get(&count,
		"SELECT COUNT(*) FROM content_events WHERE session_id = $1 AND view_id = $2",
		sessionID, viewID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), 2, count)
}

// Run the test suite
func TestEventTrackingTestSuite(t *testing.T) {
	suite.Run(t, new(EventTrackingTestSuite))
}
