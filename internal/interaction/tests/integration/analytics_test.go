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

	natspkg "git.xsenth.com/neosenth/vihi-content-service/internal/interaction/pkg/nats"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/repository"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/service"
)

// AnalyticsTestSuite tests Analytics APIs
type AnalyticsTestSuite struct {
	suite.Suite
	db            *sqlx.DB
	service       *service.InteractionService
	testUserID    uuid.UUID
	testContentID uuid.UUID
	testVideo2ID  uuid.UUID
	testVideo3ID  uuid.UUID
}

// SetupSuite runs once before all tests
func (suite *AnalyticsTestSuite) SetupSuite() {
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
	eventRepo := repository.NewEventRepository(db)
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
	suite.testVideo2ID = uuid.New()
	suite.testVideo3ID = uuid.New()
}

// SetupTest runs before each test
func (suite *AnalyticsTestSuite) SetupTest() {
	// Clean up tables
	_, err := suite.db.Exec("DELETE FROM content_likes")
	require.NoError(suite.T(), err)
	_, err = suite.db.Exec("DELETE FROM comments")
	require.NoError(suite.T(), err)
	_, err = suite.db.Exec("DELETE FROM content_shares")
	require.NoError(suite.T(), err)
	_, err = suite.db.Exec("DELETE FROM bookmarks")
	require.NoError(suite.T(), err)
	_, err = suite.db.Exec("DELETE FROM user_content_interaction_flags")
	require.NoError(suite.T(), err)
}

// TearDownSuite runs once after all tests
func (suite *AnalyticsTestSuite) TearDownSuite() {
	if suite.db != nil {
		suite.db.Close()
	}
}

// ==================== GET VIDEO INTERACTION STATE TESTS ====================

func (suite *AnalyticsTestSuite) TestGetContentInteractionState_WithInteractions() {
	ctx := context.Background()

	// Arrange - Create some interactions
	_, _, err := suite.service.LikeVideo(ctx, suite.testUserID, suite.testContentID)
	require.NoError(suite.T(), err)

	_, _, err = suite.service.BookmarkVideo(ctx, suite.testUserID, suite.testContentID, nil)
	require.NoError(suite.T(), err)

	// Act
	state, err := suite.service.GetContentInteractionState(ctx, suite.testUserID, suite.testContentID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.NotNil(suite.T(), state)
	assert.True(suite.T(), state.IsLiked, "Video should be liked")
	assert.True(suite.T(), state.IsBookmarked, "Video should be bookmarked")
	assert.False(suite.T(), state.HasCommented, "Video should not have comments")
	assert.Equal(suite.T(), int64(1), state.LikeCount)
	assert.Equal(suite.T(), int64(1), state.BookmarkCount)
}

func (suite *AnalyticsTestSuite) TestGetContentInteractionState_NoInteractions() {
	ctx := context.Background()

	// Act - Check video with no interactions
	state, err := suite.service.GetContentInteractionState(ctx, suite.testUserID, suite.testContentID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.NotNil(suite.T(), state)
	assert.False(suite.T(), state.IsLiked)
	assert.False(suite.T(), state.IsBookmarked)
	assert.False(suite.T(), state.HasCommented)
	assert.Equal(suite.T(), int64(0), state.LikeCount)
	assert.Equal(suite.T(), int64(0), state.CommentCount)
	assert.Equal(suite.T(), int64(0), state.ShareCount)
	assert.Equal(suite.T(), int64(0), state.BookmarkCount)
}

func (suite *AnalyticsTestSuite) TestGetContentInteractionState_WithComments() {
	ctx := context.Background()

	// Arrange - Add a comment
	_, err := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, "Great video!", nil)
	require.NoError(suite.T(), err)

	// Act
	state, err := suite.service.GetContentInteractionState(ctx, suite.testUserID, suite.testContentID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.True(suite.T(), state.HasCommented)
	assert.Equal(suite.T(), int64(1), state.CommentCount)
}

// ==================== BATCH GET VIDEO INTERACTION STATES TESTS ====================

func (suite *AnalyticsTestSuite) TestBatchGetContentInteractionStates_MultipleVideos() {
	ctx := context.Background()

	// Arrange - Like video 1, bookmark video 2
	_, _, err := suite.service.LikeVideo(ctx, suite.testUserID, suite.testContentID)
	require.NoError(suite.T(), err)

	_, _, err = suite.service.BookmarkVideo(ctx, suite.testUserID, suite.testVideo2ID, nil)
	require.NoError(suite.T(), err)

	contentIDs := []uuid.UUID{suite.testContentID, suite.testVideo2ID, suite.testVideo3ID}

	// Act
	states, err := suite.service.BatchGetContentInteractionStates(ctx, suite.testUserID, contentIDs)

	// Assert
	assert.NoError(suite.T(), err)
	assert.Len(suite.T(), states, 3, "Should return states for all 3 videos")

	// Video 1 should be liked
	assert.True(suite.T(), states[suite.testContentID].IsLiked)
	assert.False(suite.T(), states[suite.testContentID].IsBookmarked)

	// Video 2 should be bookmarked
	assert.False(suite.T(), states[suite.testVideo2ID].IsLiked)
	assert.True(suite.T(), states[suite.testVideo2ID].IsBookmarked)

	// Video 3 should have no interactions
	assert.False(suite.T(), states[suite.testVideo3ID].IsLiked)
	assert.False(suite.T(), states[suite.testVideo3ID].IsBookmarked)
}

func (suite *AnalyticsTestSuite) TestBatchGetContentInteractionStates_EmptyList() {
	ctx := context.Background()

	// Act
	states, err := suite.service.BatchGetContentInteractionStates(ctx, suite.testUserID, []uuid.UUID{})

	// Assert
	assert.NoError(suite.T(), err)
	assert.Empty(suite.T(), states, "Should return empty map for empty input")
}

func (suite *AnalyticsTestSuite) TestBatchGetContentInteractionStates_SingleVideo() {
	ctx := context.Background()

	// Arrange - Like video
	_, _, err := suite.service.LikeVideo(ctx, suite.testUserID, suite.testContentID)
	require.NoError(suite.T(), err)

	// Act
	states, err := suite.service.BatchGetContentInteractionStates(ctx, suite.testUserID, []uuid.UUID{suite.testContentID})

	// Assert
	assert.NoError(suite.T(), err)
	assert.Len(suite.T(), states, 1)
	assert.True(suite.T(), states[suite.testContentID].IsLiked)
}

// ==================== GET VIDEO ENGAGEMENT STATS TESTS ====================

func (suite *AnalyticsTestSuite) TestGetContentEngagementStats_WithData() {
	ctx := context.Background()

	// Arrange - Create interactions from multiple users
	user2ID := uuid.New()
	user3ID := uuid.New()

	// 3 likes
	_, _, err := suite.service.LikeVideo(ctx, suite.testUserID, suite.testContentID)
	require.NoError(suite.T(), err)
	_, _, err = suite.service.LikeVideo(ctx, user2ID, suite.testContentID)
	require.NoError(suite.T(), err)
	_, _, err = suite.service.LikeVideo(ctx, user3ID, suite.testContentID)
	require.NoError(suite.T(), err)

	// 2 bookmarks
	_, _, err = suite.service.BookmarkVideo(ctx, suite.testUserID, suite.testContentID, nil)
	require.NoError(suite.T(), err)
	_, _, err = suite.service.BookmarkVideo(ctx, user2ID, suite.testContentID, nil)
	require.NoError(suite.T(), err)

	// 1 comment
	_, err = suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, "Nice!", nil)
	require.NoError(suite.T(), err)

	// 1 share
	_, err = suite.service.ShareVideo(ctx, suite.testUserID, suite.testContentID, "whatsapp", nil)
	require.NoError(suite.T(), err)

	// Act
	stats, err := suite.service.GetContentEngagementStats(ctx, suite.testContentID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.NotNil(suite.T(), stats)
	assert.Equal(suite.T(), suite.testContentID, stats.ContentID)
	assert.Equal(suite.T(), int64(3), stats.LikeCount)
	assert.Equal(suite.T(), int64(1), stats.CommentCount)
	assert.Equal(suite.T(), int64(1), stats.ShareCount)
	assert.Equal(suite.T(), int64(2), stats.BookmarkCount)
}

func (suite *AnalyticsTestSuite) TestGetContentEngagementStats_NoData() {
	ctx := context.Background()

	// Act - Get stats for video with no interactions
	stats, err := suite.service.GetContentEngagementStats(ctx, suite.testContentID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.NotNil(suite.T(), stats)
	assert.Equal(suite.T(), suite.testContentID, stats.ContentID)
	assert.Equal(suite.T(), int64(0), stats.LikeCount)
	assert.Equal(suite.T(), int64(0), stats.CommentCount)
	assert.Equal(suite.T(), int64(0), stats.ShareCount)
	assert.Equal(suite.T(), int64(0), stats.BookmarkCount)
	assert.Equal(suite.T(), int64(0), stats.ViewCount)
}

// ==================== GET USER ENGAGEMENT PROFILE TESTS ====================

func (suite *AnalyticsTestSuite) TestGetUserEngagementProfile_NoProfile() {
	ctx := context.Background()

	// Act - Get profile for user without any data
	profile, err := suite.service.GetUserEngagementProfile(ctx, suite.testUserID)

	// Assert - Should return nil since profile doesn't exist
	assert.NoError(suite.T(), err)
	// Profile might be nil or have zero values depending on implementation
	if profile != nil {
		assert.Equal(suite.T(), int64(0), profile.TotalLikes)
		assert.Equal(suite.T(), int64(0), profile.TotalComments)
		assert.Equal(suite.T(), int64(0), profile.TotalShares)
	}
}

func (suite *AnalyticsTestSuite) TestGetUserEngagementProfile_NewUser() {
	ctx := context.Background()
	newUserID := uuid.New()

	// Act
	profile, err := suite.service.GetUserEngagementProfile(ctx, newUserID)

	// Assert - Should handle gracefully (either nil or empty profile)
	assert.NoError(suite.T(), err)
	// Profile may be nil for non-existent users
	if profile != nil {
		assert.Equal(suite.T(), newUserID, profile.UserID)
	}
}

// Run the test suite
func TestAnalyticsTestSuite(t *testing.T) {
	suite.Run(t, new(AnalyticsTestSuite))
}
