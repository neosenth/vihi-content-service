package integration

import (
	"context"
	"os"
	"testing"
	"time"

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

// ShareBookmarkTestSuite tests Share and Bookmark functionality
type ShareBookmarkTestSuite struct {
	suite.Suite
	db            *sqlx.DB
	service       *service.InteractionService
	shareRepo     *repository.ShareRepository
	bookmarkRepo  *repository.BookmarkRepository
	testUserID    uuid.UUID
	testContentID uuid.UUID
	anotherUserID uuid.UUID
}

// SetupSuite runs once before all tests
func (suite *ShareBookmarkTestSuite) SetupSuite() {
	// Connect to test database
	dbURL := getShareBookmarkTestDBURL()
	db, err := sqlx.Connect("postgres", dbURL)
	require.NoError(suite.T(), err)
	suite.db = db

	// Create repositories
	likeRepo := repository.NewLikeRepository(db)
	commentRepo := repository.NewCommentRepository(db)
	suite.shareRepo = repository.NewShareRepository(db)
	suite.bookmarkRepo = repository.NewBookmarkRepository(db)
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

	// Create service (NATS publisher can be nil for tests)
	var natsPublisher *natspkg.Publisher

	suite.service = service.NewInteractionService(
		db,
		service.DefaultConfig(),
		redisClient,
		natsPublisher,
		likeRepo,
		commentRepo,
		suite.shareRepo,
		suite.bookmarkRepo,
		viewRepo,
		eventRepo,
		eventLogRepo,
		outboxRepo,
		reportRepo,
		statsRepo,
		flagsRepo,
	)

	// Create test users
	suite.testUserID = uuid.New()
	suite.testContentID = uuid.New()
	suite.anotherUserID = uuid.New()
}

// TearDownSuite runs once after all tests
func (suite *ShareBookmarkTestSuite) TearDownSuite() {
	suite.db.Close()
}

// SetupTest runs before each test
func (suite *ShareBookmarkTestSuite) SetupTest() {
	// Clear tables
	_, err := suite.db.Exec("DELETE FROM content_shares")
	require.NoError(suite.T(), err)
	_, err = suite.db.Exec("DELETE FROM bookmarks")
	require.NoError(suite.T(), err)
}

// ==================== SHARE TESTS ====================

// TestShareVideo_Success tests successful share
func (suite *ShareBookmarkTestSuite) TestShareVideo_Success() {
	ctx := context.Background()

	// Act - Share video
	count, err := suite.service.ShareVideo(ctx, suite.testUserID, suite.testContentID, "twitter", nil)

	// Assert
	assert.NoError(suite.T(), err)
	assert.Equal(suite.T(), int64(1), count, "Share count should be 1")

	// Verify in database
	var dbCount int
	err = suite.db.Get(&dbCount,
		"SELECT COUNT(*) FROM content_shares WHERE user_id = $1 AND content_id = $2",
		suite.testUserID, suite.testContentID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), 1, dbCount)

	// Verify platform is stored
	var platform string
	err = suite.db.Get(&platform,
		"SELECT platform FROM content_shares WHERE user_id = $1 AND content_id = $2",
		suite.testUserID, suite.testContentID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), "twitter", platform)
}

// TestShareVideo_WithRecipient tests sharing with recipient user
func (suite *ShareBookmarkTestSuite) TestShareVideo_WithRecipient() {
	ctx := context.Background()

	// Act - Share video with recipient
	count, err := suite.service.ShareVideo(ctx, suite.testUserID, suite.testContentID, "internal", &suite.anotherUserID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.Equal(suite.T(), int64(1), count)

	// Verify recipient is stored
	var recipientID uuid.UUID
	err = suite.db.Get(&recipientID,
		"SELECT recipient_user_id FROM content_shares WHERE user_id = $1 AND content_id = $2",
		suite.testUserID, suite.testContentID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), suite.anotherUserID, recipientID)
}

// TestShareVideo_InvalidPlatform tests platform validation
func (suite *ShareBookmarkTestSuite) TestShareVideo_InvalidPlatform() {
	ctx := context.Background()

	testCases := []struct {
		name     string
		platform string
		wantErr  bool
	}{
		{
			name:     "Empty platform",
			platform: "",
			wantErr:  true,
		},
		{
			name:     "Invalid platform",
			platform: "invalid_platform",
			wantErr:  true,
		},
		{
			name:     "Valid platform - twitter",
			platform: "twitter",
			wantErr:  false,
		},
		{
			name:     "Valid platform - facebook",
			platform: "facebook",
			wantErr:  false,
		},
		{
			name:     "Valid platform - whatsapp",
			platform: "whatsapp",
			wantErr:  false,
		},
		{
			name:     "Valid platform - internal",
			platform: "internal",
			wantErr:  false,
		},
	}

	for _, tc := range testCases {
		suite.T().Run(tc.name, func(t *testing.T) {
			count, err := suite.service.ShareVideo(ctx, suite.testUserID, suite.testContentID, tc.platform, nil)

			if tc.wantErr {
				assert.Error(t, err)
				assert.Equal(t, int64(0), count)
			} else {
				assert.NoError(t, err)
				assert.Greater(t, count, int64(0))
			}
		})
	}
}

// TestShareVideo_MultipleShares tests multiple shares tracking
func (suite *ShareBookmarkTestSuite) TestShareVideo_MultipleShares() {
	ctx := context.Background()

	// Multiple users share same video
	count1, _ := suite.service.ShareVideo(ctx, suite.testUserID, suite.testContentID, "twitter", nil)
	count2, _ := suite.service.ShareVideo(ctx, suite.anotherUserID, suite.testContentID, "facebook", nil)

	// Assert count increments
	assert.Equal(suite.T(), int64(1), count1)
	assert.Equal(suite.T(), int64(2), count2, "Count should increment")

	// Same user shares again on different platform
	count3, _ := suite.service.ShareVideo(ctx, suite.testUserID, suite.testContentID, "whatsapp", nil)
	assert.Equal(suite.T(), int64(3), count3, "Same user can share multiple times")
}

// TestGetContentShares_Success tests getting share stats
func (suite *ShareBookmarkTestSuite) TestGetContentShares_Success() {
	ctx := context.Background()

	// Create shares on different platforms
	suite.service.ShareVideo(ctx, suite.testUserID, suite.testContentID, "twitter", nil)
	suite.service.ShareVideo(ctx, suite.anotherUserID, suite.testContentID, "twitter", nil)
	suite.service.ShareVideo(ctx, suite.testUserID, suite.testContentID, "facebook", nil)

	// Get stats
	stats, err := suite.service.GetContentShares(ctx, suite.testContentID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.NotNil(suite.T(), stats)
	assert.Equal(suite.T(), int64(3), stats.TotalShares)
	assert.Equal(suite.T(), int64(2), stats.PlatformBreakdown["twitter"])
	assert.Equal(suite.T(), int64(1), stats.PlatformBreakdown["facebook"])
}

// TestGetContentShares_NoShares tests empty stats
func (suite *ShareBookmarkTestSuite) TestGetContentShares_NoShares() {
	ctx := context.Background()

	// Get stats for video with no shares
	stats, err := suite.service.GetContentShares(ctx, suite.testContentID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.NotNil(suite.T(), stats)
	assert.Equal(suite.T(), int64(0), stats.TotalShares)
}

// ==================== BOOKMARK TESTS ====================

// TestBookmarkVideo_Success tests successful bookmark
func (suite *ShareBookmarkTestSuite) TestBookmarkVideo_Success() {
	ctx := context.Background()

	// Act - Bookmark video
	isBookmarked, count, err := suite.service.BookmarkVideo(ctx, suite.testUserID, suite.testContentID, nil)

	// Assert
	assert.NoError(suite.T(), err)
	assert.True(suite.T(), isBookmarked)
	assert.Equal(suite.T(), int64(1), count)

	// Verify in database
	var dbCount int
	err = suite.db.Get(&dbCount,
		"SELECT COUNT(*) FROM bookmarks WHERE user_id = $1 AND content_id = $2",
		suite.testUserID, suite.testContentID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), 1, dbCount)

	// Verify created_at
	var createdAt time.Time
	err = suite.db.Get(&createdAt,
		"SELECT created_at FROM bookmarks WHERE user_id = $1 AND content_id = $2",
		suite.testUserID, suite.testContentID)
	require.NoError(suite.T(), err)
	assert.WithinDuration(suite.T(), time.Now(), createdAt, 5*time.Second)
}

// TestBookmarkVideo_WithCollection tests bookmark with collection
func (suite *ShareBookmarkTestSuite) TestBookmarkVideo_WithCollection() {
	ctx := context.Background()
	collectionID := uuid.New()

	// Act - Bookmark with collection
	isBookmarked, _, err := suite.service.BookmarkVideo(ctx, suite.testUserID, suite.testContentID, &collectionID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.True(suite.T(), isBookmarked)

	// Verify collection is stored
	var dbCollectionID uuid.UUID
	err = suite.db.Get(&dbCollectionID,
		"SELECT collection_id FROM bookmarks WHERE user_id = $1 AND content_id = $2",
		suite.testUserID, suite.testContentID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), collectionID, dbCollectionID)
}

// TestBookmarkVideo_Toggle tests toggle behavior
func (suite *ShareBookmarkTestSuite) TestBookmarkVideo_Toggle() {
	ctx := context.Background()

	// Bookmark
	isBookmarked, count, err := suite.service.BookmarkVideo(ctx, suite.testUserID, suite.testContentID, nil)
	require.NoError(suite.T(), err)
	assert.True(suite.T(), isBookmarked)
	assert.Equal(suite.T(), int64(1), count)

	// Bookmark again (should toggle to unbookmark)
	isBookmarked, count, err = suite.service.BookmarkVideo(ctx, suite.testUserID, suite.testContentID, nil)

	// Assert
	assert.NoError(suite.T(), err)
	assert.False(suite.T(), isBookmarked, "Should toggle to unbookmarked")
	assert.Equal(suite.T(), int64(0), count)

	// Verify removed from database
	var dbCount int
	suite.db.Get(&dbCount,
		"SELECT COUNT(*) FROM bookmarks WHERE user_id = $1 AND content_id = $2",
		suite.testUserID, suite.testContentID)
	assert.Equal(suite.T(), 0, dbCount)
}

// TestRemoveBookmark_Success tests explicit unbookmark
func (suite *ShareBookmarkTestSuite) TestRemoveBookmark_Success() {
	ctx := context.Background()

	// Create bookmark first
	suite.service.BookmarkVideo(ctx, suite.testUserID, suite.testContentID, nil)

	// Remove
	count, err := suite.service.RemoveBookmark(ctx, suite.testUserID, suite.testContentID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.Equal(suite.T(), int64(0), count)

	// Verify removed
	var dbCount int
	suite.db.Get(&dbCount,
		"SELECT COUNT(*) FROM bookmarks WHERE user_id = $1 AND content_id = $2",
		suite.testUserID, suite.testContentID)
	assert.Equal(suite.T(), 0, dbCount)
}

// TestRemoveBookmark_Idempotent tests idempotent removal
func (suite *ShareBookmarkTestSuite) TestRemoveBookmark_Idempotent() {
	ctx := context.Background()

	// Remove non-existent bookmark (should not error)
	count, err := suite.service.RemoveBookmark(ctx, suite.testUserID, suite.testContentID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.Equal(suite.T(), int64(0), count)
}

// TestIsContentBookmarked_True tests check bookmarked status.
func (suite *ShareBookmarkTestSuite) TestIsContentBookmarked_True() {
	ctx := context.Background()

	// Create bookmark
	suite.service.BookmarkVideo(ctx, suite.testUserID, suite.testContentID, nil)

	// Check
	isBookmarked, err := suite.service.IsContentBookmarked(ctx, suite.testUserID, suite.testContentID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.True(suite.T(), isBookmarked)
}

// TestIsContentBookmarked_False tests unbookmarked status.
func (suite *ShareBookmarkTestSuite) TestIsContentBookmarked_False() {
	ctx := context.Background()

	// Check non-bookmarked video
	isBookmarked, err := suite.service.IsContentBookmarked(ctx, suite.testUserID, suite.testContentID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.False(suite.T(), isBookmarked)
}

// TestGetUserBookmarks_Success tests fetching bookmarks
func (suite *ShareBookmarkTestSuite) TestGetUserBookmarks_Success() {
	ctx := context.Background()

	// Create 3 bookmarks
	videos := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	for _, contentID := range videos {
		_, _, err := suite.service.BookmarkVideo(ctx, suite.testUserID, contentID, nil)
		require.NoError(suite.T(), err)
		time.Sleep(1 * time.Millisecond)
	}

	// Get bookmarks
	bookmarks, total, err := suite.service.GetUserBookmarks(ctx, suite.testUserID, nil, 20, 0)

	// Assert
	assert.NoError(suite.T(), err)
	assert.Len(suite.T(), bookmarks, 3)
	assert.Equal(suite.T(), int64(3), total)

	// Verify ordering (most recent first)
	for i := 0; i < len(bookmarks)-1; i++ {
		assert.True(suite.T(), bookmarks[i].BookmarkedAt.After(bookmarks[i+1].BookmarkedAt),
			"Bookmarks should be ordered newest first")
	}
}

// TestGetUserBookmarks_WithCollection tests filtering by collection
func (suite *ShareBookmarkTestSuite) TestGetUserBookmarks_WithCollection() {
	ctx := context.Background()
	collection1 := uuid.New()
	collection2 := uuid.New()

	// Create bookmarks in different collections
	suite.service.BookmarkVideo(ctx, suite.testUserID, uuid.New(), &collection1)
	suite.service.BookmarkVideo(ctx, suite.testUserID, uuid.New(), &collection1)
	suite.service.BookmarkVideo(ctx, suite.testUserID, uuid.New(), &collection2)
	suite.service.BookmarkVideo(ctx, suite.testUserID, uuid.New(), nil) // No collection

	// Get bookmarks from collection 1
	bookmarks, total, err := suite.service.GetUserBookmarks(ctx, suite.testUserID, &collection1, 20, 0)

	// Assert
	assert.NoError(suite.T(), err)
	assert.Len(suite.T(), bookmarks, 2, "Should only return collection 1 bookmarks")
	assert.Equal(suite.T(), int64(2), total)
}

// TestGetUserBookmarks_NoBookmarks tests empty result
func (suite *ShareBookmarkTestSuite) TestGetUserBookmarks_NoBookmarks() {
	ctx := context.Background()

	// Get bookmarks for user with none
	bookmarks, total, err := suite.service.GetUserBookmarks(ctx, suite.testUserID, nil, 20, 0)

	// Assert
	assert.NoError(suite.T(), err)
	assert.Empty(suite.T(), bookmarks)
	assert.Equal(suite.T(), int64(0), total)
}

// TestGetUserBookmarks_Pagination tests pagination
func (suite *ShareBookmarkTestSuite) TestGetUserBookmarks_Pagination() {
	ctx := context.Background()

	// Create 15 bookmarks
	for i := 0; i < 15; i++ {
		_, _, err := suite.service.BookmarkVideo(ctx, suite.testUserID, uuid.New(), nil)
		require.NoError(suite.T(), err)
		time.Sleep(1 * time.Millisecond)
	}

	// Get first page
	page1, total, err := suite.service.GetUserBookmarks(ctx, suite.testUserID, nil, 10, 0)
	assert.NoError(suite.T(), err)
	assert.Len(suite.T(), page1, 10)
	assert.Equal(suite.T(), int64(15), total)

	// Get second page
	page2, _, err := suite.service.GetUserBookmarks(ctx, suite.testUserID, nil, 10, 10)
	assert.NoError(suite.T(), err)
	assert.Len(suite.T(), page2, 5)

	// Verify no overlap
	for _, b1 := range page1 {
		for _, b2 := range page2 {
			assert.NotEqual(suite.T(), b1.ContentID, b2.ContentID, "Pages should not overlap")
		}
	}
}

// Helper function
func getShareBookmarkTestDBURL() string {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		url = "postgres://vihi:vihi123@localhost:5432/vihi_db?sslmode=disable"
	}
	return url
}

// Run the test suite
func TestShareBookmarkTestSuite(t *testing.T) {
	suite.Run(t, new(ShareBookmarkTestSuite))
}
