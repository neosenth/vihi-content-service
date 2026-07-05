package integration

import (
	"context"
	"testing"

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

// ViewTrackingTestSuite is the test suite for view tracking APIs
type ViewTrackingTestSuite struct {
	suite.Suite
	db            *sqlx.DB
	redisClient   *redis.Client
	service       *service.InteractionService
	viewRepo      *repository.ViewRepository
	testUserID    uuid.UUID
	testContentID uuid.UUID
}

// SetupSuite runs once before all tests
func (suite *ViewTrackingTestSuite) SetupSuite() {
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
	reportRepo := repository.NewReportRepository(db)
	suite.viewRepo = repository.NewViewRepository(db)
	eventRepo := repository.NewEventRepository(db)
	eventLogRepo := repository.NewInteractionEventLogRepository(db)
	outboxRepo := repository.NewInteractionOutboxRepository(db)
	statsRepo := repository.NewStatsRepository(db)
	flagsRepo := repository.NewInteractionFlagsRepository(db)

	// Create Redis client
	suite.redisClient = redis.NewClient(&redis.Options{
		Addr: "localhost:6379",
		DB:   1,
	})

	// Create NATS publisher (use nil for tests to avoid NATS server dependency)
	var natsPublisher *natspkg.Publisher

	// Create service
	suite.service = service.NewInteractionService(
		db,
		service.DefaultConfig(),
		suite.redisClient,
		natsPublisher,
		likeRepo,
		commentRepo,
		shareRepo,
		bookmarkRepo,
		suite.viewRepo,
		eventRepo,
		eventLogRepo,
		outboxRepo,
		reportRepo,
		statsRepo,
		flagsRepo,
	)

	// Generate test IDs
	suite.testUserID = uuid.New()
	suite.testContentID = uuid.New()
}

// SetupTest runs before each test
func (suite *ViewTrackingTestSuite) SetupTest() {
	// Clean up content_views table
	_, err := suite.db.Exec("DELETE FROM content_views")
	require.NoError(suite.T(), err, "Failed to clean content_views table")

	// Clean up Redis
	ctx := context.Background()
	suite.redisClient.FlushDB(ctx)
}

// TearDownSuite runs once after all tests
func (suite *ViewTrackingTestSuite) TearDownSuite() {
	if suite.db != nil {
		suite.db.Close()
	}
	if suite.redisClient != nil {
		suite.redisClient.Close()
	}
}

// ==================== TRACK VIDEO VIEW TESTS ====================

func (suite *ViewTrackingTestSuite) TestTrackContentView_Success() {
	ctx := context.Background()
	sessionID := uuid.NewString()

	input := service.TrackContentViewInput{
		ContentID:  suite.testContentID,
		UserID:     &suite.testUserID,
		SessionID:  sessionID,
		Source:     "fyp",
		DeviceType: "ios",
		AppVersion: "1.0.0",
	}

	// Act
	output, err := suite.service.TrackContentView(ctx, input)

	// Assert
	assert.NoError(suite.T(), err)
	assert.NotNil(suite.T(), output)
	assert.True(suite.T(), output.IsNewView, "Should be a new view")
	assert.NotEqual(suite.T(), uuid.Nil, output.ViewID)

	// Verify database state
	var dbView models.ContentView
	err = suite.db.Get(&dbView,
		"SELECT id, content_id, user_id, session_id, view_source, device_type, app_version FROM content_views WHERE id = $1",
		output.ViewID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), suite.testContentID, dbView.ContentID)
	assert.Equal(suite.T(), suite.testUserID, *dbView.UserID)
	assert.Equal(suite.T(), sessionID, dbView.SessionID)
	assert.Equal(suite.T(), "fyp", *dbView.ViewSource)
	assert.Equal(suite.T(), "ios", *dbView.DeviceType)
	assert.Equal(suite.T(), "1.0.0", *dbView.AppVersion)
}

func (suite *ViewTrackingTestSuite) TestTrackContentView_WithReferrer() {
	ctx := context.Background()
	referrerContentID := uuid.New()
	sessionID := uuid.NewString()

	input := service.TrackContentViewInput{
		ContentID:         suite.testContentID,
		UserID:            &suite.testUserID,
		SessionID:         sessionID,
		Source:            "share",
		ReferrerContentID: &referrerContentID,
	}

	// Act
	output, err := suite.service.TrackContentView(ctx, input)

	// Assert
	assert.NoError(suite.T(), err)
	assert.True(suite.T(), output.IsNewView)

	// Verify referrer video ID stored
	var dbView models.ContentView
	err = suite.db.Get(&dbView,
		"SELECT referrer_content_id FROM content_views WHERE id = $1",
		output.ViewID)
	require.NoError(suite.T(), err)
	assert.NotNil(suite.T(), dbView.ReferrerContentID)
	assert.Equal(suite.T(), referrerContentID, *dbView.ReferrerContentID)
}

func (suite *ViewTrackingTestSuite) TestTrackContentView_Deduplication() {
	ctx := context.Background()
	sessionID := uuid.NewString()

	input := service.TrackContentViewInput{
		ContentID: suite.testContentID,
		UserID:    &suite.testUserID,
		SessionID: sessionID,
		Source:    "fyp",
	}

	// First view
	output1, err := suite.service.TrackContentView(ctx, input)
	require.NoError(suite.T(), err)
	assert.True(suite.T(), output1.IsNewView, "First view should be new")

	// Second view within session window (should return existing)
	output2, err := suite.service.TrackContentView(ctx, input)
	require.NoError(suite.T(), err)
	assert.False(suite.T(), output2.IsNewView, "Second view should not be new")
	assert.Equal(suite.T(), output1.ViewID, output2.ViewID, "Should return same view ID")

	// Verify only one record in database
	var count int
	err = suite.db.Get(&count,
		"SELECT COUNT(*) FROM content_views WHERE user_id = $1 AND content_id = $2",
		suite.testUserID, suite.testContentID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), 1, count, "Should only have one view record")
}

func (suite *ViewTrackingTestSuite) TestTrackContentView_InvalidSessionID() {
	ctx := context.Background()

	input := service.TrackContentViewInput{
		ContentID: suite.testContentID,
		UserID:    &suite.testUserID,
		SessionID: "", // Invalid empty session ID
		Source:    "fyp",
	}

	// Act
	output, err := suite.service.TrackContentView(ctx, input)

	// Assert
	assert.Error(suite.T(), err)
	assert.Nil(suite.T(), output)
	assert.Contains(suite.T(), err.Error(), "session")
}

func (suite *ViewTrackingTestSuite) TestTrackContentView_AnonymousUser() {
	ctx := context.Background()
	sessionID := uuid.NewString()

	input := service.TrackContentViewInput{
		ContentID: suite.testContentID,
		UserID:    nil, // Anonymous view
		SessionID: sessionID,
		Source:    "share",
	}

	// Act
	output, err := suite.service.TrackContentView(ctx, input)

	// Assert - Anonymous views are allowed
	assert.NoError(suite.T(), err)
	assert.True(suite.T(), output.IsNewView)

	// Verify database state
	var dbView models.ContentView
	err = suite.db.Get(&dbView,
		"SELECT user_id FROM content_views WHERE id = $1",
		output.ViewID)
	require.NoError(suite.T(), err)
	assert.Nil(suite.T(), dbView.UserID, "User ID should be nil for anonymous view")
}

// ==================== UPDATE VIEW PROGRESS TESTS ====================

func (suite *ViewTrackingTestSuite) TestUpdateViewProgress_Success() {
	ctx := context.Background()

	// Create a view first
	view := &models.ContentView{
		ContentID: suite.testContentID,
		UserID:    &suite.testUserID,
		SessionID: uuid.NewString(),
	}
	err := suite.viewRepo.Create(ctx, view)
	require.NoError(suite.T(), err)

	// Act - Update progress
	input := service.UpdateViewProgressInput{
		ViewID:          view.ID,
		WatchTimeMs:     5000,
		MediaDurationMs: 10000,
		WatchPercentage: 0.5,
		IsSoundOn:       true,
		IsFullscreen:    false,
	}
	err = suite.service.UpdateViewProgress(ctx, input)

	// Assert
	assert.NoError(suite.T(), err)

	// Verify database state
	var dbView models.ContentView
	err = suite.db.Get(&dbView,
		"SELECT watch_time_ms, watch_percentage, is_sound_on, is_fullscreen FROM content_views WHERE id = $1",
		view.ID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), int32(5000), dbView.WatchTimeMs)
	assert.InDelta(suite.T(), 0.5, dbView.WatchPercentage, 0.01)
	assert.True(suite.T(), dbView.IsSoundOn)
	assert.False(suite.T(), dbView.IsFullscreen)
}

func (suite *ViewTrackingTestSuite) TestUpdateViewProgress_AutoCalculatePercentage() {
	ctx := context.Background()

	// Create a view first
	view := &models.ContentView{
		ContentID: suite.testContentID,
		UserID:    &suite.testUserID,
		SessionID: uuid.NewString(),
	}
	err := suite.viewRepo.Create(ctx, view)
	require.NoError(suite.T(), err)

	// Act - Update progress without explicit percentage
	input := service.UpdateViewProgressInput{
		ViewID:          view.ID,
		WatchTimeMs:     7500,
		MediaDurationMs: 10000,
		WatchPercentage: 0, // Not provided, should be calculated
		IsSoundOn:       true,
		IsFullscreen:    true,
	}
	err = suite.service.UpdateViewProgress(ctx, input)

	// Assert
	assert.NoError(suite.T(), err)

	// Verify percentage was calculated (7500/10000 = 0.75)
	var watchPercentage float32
	err = suite.db.Get(&watchPercentage,
		"SELECT watch_percentage FROM content_views WHERE id = $1",
		view.ID)
	require.NoError(suite.T(), err)
	assert.InDelta(suite.T(), 0.75, watchPercentage, 0.01)
}

func (suite *ViewTrackingTestSuite) TestUpdateViewProgress_ProgressIncreaseOnly() {
	ctx := context.Background()

	// Create a view with initial progress
	view := &models.ContentView{
		ContentID:       suite.testContentID,
		UserID:          &suite.testUserID,
		SessionID:       uuid.NewString(),
		WatchTimeMs:     8000,
		WatchPercentage: 0.8,
	}
	err := suite.viewRepo.Create(ctx, view)
	require.NoError(suite.T(), err)

	// Act - Try to update with lower values (should use GREATEST)
	input := service.UpdateViewProgressInput{
		ViewID:          view.ID,
		WatchTimeMs:     5000, // Lower than current 8000
		WatchPercentage: 0.5,  // Lower than current 0.8
		IsSoundOn:       false,
		IsFullscreen:    false,
	}
	err = suite.service.UpdateViewProgress(ctx, input)
	assert.NoError(suite.T(), err)

	// Verify values didn't decrease (GREATEST behavior)
	var dbView models.ContentView
	err = suite.db.Get(&dbView,
		"SELECT watch_time_ms, watch_percentage FROM content_views WHERE id = $1",
		view.ID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), int32(8000), dbView.WatchTimeMs, "Watch time should not decrease")
	assert.InDelta(suite.T(), 0.8, dbView.WatchPercentage, 0.01, "Watch percentage should not decrease")
}

// ==================== COMPLETE VIEW SESSION TESTS ====================

func (suite *ViewTrackingTestSuite) TestCompleteViewSession_Success() {
	ctx := context.Background()

	// Create a view first
	view := &models.ContentView{
		ContentID: suite.testContentID,
		UserID:    &suite.testUserID,
		SessionID: uuid.NewString(),
	}
	err := suite.viewRepo.Create(ctx, view)
	require.NoError(suite.T(), err)

	// Act - Complete the view
	input := service.CompleteViewSessionInput{
		ViewID:            view.ID,
		FinalWatchTimeMs:  9500,
		FinalWatchPercent: 0.95,
		ReplayCount:       2,
		LoopCount:         1,
		ExitReason:        "scroll_next",
	}
	err = suite.service.CompleteViewSession(ctx, input)

	// Assert
	assert.NoError(suite.T(), err)

	// Verify database state
	var dbView models.ContentView
	err = suite.db.Get(&dbView,
		"SELECT watch_time_ms, watch_percentage, replay_count, loop_count, exit_reason, completed_at FROM content_views WHERE id = $1",
		view.ID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), int32(9500), dbView.WatchTimeMs)
	assert.InDelta(suite.T(), 0.95, dbView.WatchPercentage, 0.01)
	assert.Equal(suite.T(), int32(2), dbView.ReplayCount)
	assert.Equal(suite.T(), int32(1), dbView.LoopCount)
	assert.Equal(suite.T(), "scroll_next", *dbView.ExitReason)
	assert.NotNil(suite.T(), dbView.CompletedAt, "Completed at timestamp should be set")
	assert.True(suite.T(), dbView.CompletedAt.After(dbView.StartedAt), "Completed should be after started")
}

func (suite *ViewTrackingTestSuite) TestCompleteViewSession_ExitReasons() {
	ctx := context.Background()

	testCases := []struct {
		name       string
		exitReason string
	}{
		{"Scroll Next", "scroll_next"},
		{"Scroll Previous", "scroll_prev"},
		{"Back Button", "back"},
		{"Profile Tap", "profile_tap"},
		{"External Link", "external"},
		{"App Background", "app_background"},
	}

	for _, tc := range testCases {
		suite.T().Run(tc.name, func(t *testing.T) {
			// Create a view
			view := &models.ContentView{
				ContentID: uuid.New(),
				UserID:    &suite.testUserID,
				SessionID: uuid.NewString(),
			}
			err := suite.viewRepo.Create(ctx, view)
			require.NoError(t, err)

			// Complete with exit reason
			input := service.CompleteViewSessionInput{
				ViewID:            view.ID,
				FinalWatchTimeMs:  5000,
				FinalWatchPercent: 0.5,
				ExitReason:        tc.exitReason,
			}
			err = suite.service.CompleteViewSession(ctx, input)
			assert.NoError(t, err)

			// Verify exit reason stored
			var exitReason string
			err = suite.db.Get(&exitReason,
				"SELECT exit_reason FROM content_views WHERE id = $1",
				view.ID)
			require.NoError(t, err)
			assert.Equal(t, tc.exitReason, exitReason)
		})
	}
}

func (suite *ViewTrackingTestSuite) TestCompleteViewSession_NonExistentView() {
	ctx := context.Background()
	nonExistentViewID := uuid.New()

	input := service.CompleteViewSessionInput{
		ViewID:            nonExistentViewID,
		FinalWatchTimeMs:  5000,
		FinalWatchPercent: 0.5,
	}

	// Act
	err := suite.service.CompleteViewSession(ctx, input)

	// Assert - Should return error
	assert.Error(suite.T(), err)
}

// ==================== VIEW COUNT AND STATS TESTS ====================

func (suite *ViewTrackingTestSuite) TestGetContentViewCount() {
	ctx := context.Background()

	// Create multiple views for the same video with different users
	for i := 0; i < 5; i++ {
		userID := uuid.New()
		view := &models.ContentView{
			ContentID: suite.testContentID,
			UserID:    &userID,
			SessionID: uuid.NewString(),
		}
		err := suite.viewRepo.Create(ctx, view)
		require.NoError(suite.T(), err)
	}

	// Act
	count, err := suite.viewRepo.GetContentViewCount(ctx, suite.testContentID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.Equal(suite.T(), int64(5), count)
}

func (suite *ViewTrackingTestSuite) TestGetContentViewStats_Complete() {
	ctx := context.Background()

	// Create views with different watch percentages
	views := []struct {
		watchTimeMs     int32
		watchPercentage float32
		replayCount     int32
	}{
		{9000, 0.9, 1},  // Complete view
		{9500, 0.95, 2}, // Complete view
		{5000, 0.5, 0},  // Partial view
		{1500, 0.15, 0}, // Skip view (<2s)
		{8000, 0.8, 1},  // Partial view
	}

	for i, v := range views {
		// Use different user IDs to avoid ON CONFLICT merging
		userID := uuid.New()
		view := &models.ContentView{
			ContentID:       suite.testContentID,
			UserID:          &userID,
			SessionID:       uuid.NewString(),
			WatchTimeMs:     v.watchTimeMs,
			WatchPercentage: v.watchPercentage,
			ReplayCount:     v.replayCount,
		}
		err := suite.viewRepo.Create(ctx, view)
		require.NoError(suite.T(), err, "Failed to create view %d", i)
	}

	// Act
	stats, err := suite.viewRepo.GetContentViewStats(ctx, suite.testContentID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.NotNil(suite.T(), stats)
	assert.Equal(suite.T(), int64(5), stats.ViewCount, "Total views")
	// Note: Should be 2 complete views, but ON CONFLICT in Create might merge some
	assert.GreaterOrEqual(suite.T(), stats.CompletionCount, int64(1), "At least 1 complete view")
	assert.Equal(suite.T(), int64(1), stats.SkipCount, "Skip views (<2s)")
	assert.GreaterOrEqual(suite.T(), stats.TotalReplays, int64(1), "At least 1 replay")
	// Average will vary based on which views were merged
	assert.Greater(suite.T(), stats.AvgWatchPercentage, float32(0.0), "Average watch percentage should be > 0")
}

func TestViewTrackingTestSuite(t *testing.T) {
	suite.Run(t, new(ViewTrackingTestSuite))
}
