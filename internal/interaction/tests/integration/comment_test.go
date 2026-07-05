package integration

import (
	"context"
	"os"
	"strings"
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

// CommentServiceTestSuite tests Comment functionality with real database
type CommentServiceTestSuite struct {
	suite.Suite
	db            *sqlx.DB
	service       *service.InteractionService
	commentRepo   *repository.CommentRepository
	likeRepo      *repository.LikeRepository
	testUserID    uuid.UUID
	testContentID uuid.UUID
	anotherUserID uuid.UUID
}

// SetupSuite runs once before all tests
func (suite *CommentServiceTestSuite) SetupSuite() {
	// Connect to test database
	dbURL := getTestDBURL()
	db, err := sqlx.Connect("postgres", dbURL)
	require.NoError(suite.T(), err)
	suite.db = db

	// Create repositories
	suite.commentRepo = repository.NewCommentRepository(db)
	suite.likeRepo = repository.NewLikeRepository(db)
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

	// Create service (NATS publisher can be nil for tests)
	var natsPublisher *natspkg.Publisher

	suite.service = service.NewInteractionService(
		db,
		service.DefaultConfig(),
		redisClient,
		natsPublisher,
		suite.likeRepo,
		suite.commentRepo,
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

	// Create test users
	suite.testUserID = uuid.New()
	suite.testContentID = uuid.New()
	suite.anotherUserID = uuid.New()
}

// TearDownSuite runs once after all tests
func (suite *CommentServiceTestSuite) TearDownSuite() {
	suite.db.Close()
}

// SetupTest runs before each test
func (suite *CommentServiceTestSuite) SetupTest() {
	// Clear comments and likes tables
	_, err := suite.db.Exec("DELETE FROM comment_likes")
	require.NoError(suite.T(), err)
	_, err = suite.db.Exec("DELETE FROM comments")
	require.NoError(suite.T(), err)
}

// TestCreateComment_Success tests successful comment creation
func (suite *CommentServiceTestSuite) TestCreateComment_Success() {
	ctx := context.Background()
	content := "This is a great video!"

	// Act
	comment, err := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, content, nil)

	// Assert service response
	assert.NoError(suite.T(), err)
	assert.NotNil(suite.T(), comment)
	assert.Equal(suite.T(), content, comment.Content)
	assert.Equal(suite.T(), suite.testUserID, comment.UserID)
	assert.Equal(suite.T(), suite.testContentID, comment.ContentID)
	assert.Nil(suite.T(), comment.ParentID)
	assert.False(suite.T(), comment.IsDeleted)

	// Verify database state
	var dbComment models.Comment
	err = suite.db.Get(&dbComment,
		"SELECT id, user_id, content_id, content, is_deleted, created_at FROM comments WHERE id = $1",
		comment.ID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), content, dbComment.Content)
	assert.False(suite.T(), dbComment.IsDeleted)
	assert.WithinDuration(suite.T(), time.Now(), dbComment.CreatedAt, 5*time.Second)
}

// TestCreateComment_WithReply tests creating a reply to a comment
func (suite *CommentServiceTestSuite) TestCreateComment_WithReply() {
	ctx := context.Background()

	// Create parent comment
	parentComment, err := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, "Parent comment", nil)
	require.NoError(suite.T(), err)

	// Create reply
	replyContent := "Great point!"
	reply, err := suite.service.CreateComment(ctx, suite.anotherUserID, suite.testContentID, replyContent, &parentComment.ID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.NotNil(suite.T(), reply)
	assert.Equal(suite.T(), replyContent, reply.Content)
	assert.NotNil(suite.T(), reply.ParentID)
	assert.Equal(suite.T(), parentComment.ID, *reply.ParentID)

	// Verify in database
	var dbReply models.Comment
	err = suite.db.Get(&dbReply,
		"SELECT id, parent_id FROM comments WHERE id = $1",
		reply.ID)
	require.NoError(suite.T(), err)
	assert.NotNil(suite.T(), dbReply.ParentID)
	assert.Equal(suite.T(), parentComment.ID, *dbReply.ParentID)
}

// TestCreateComment_InvalidContent tests validation
func (suite *CommentServiceTestSuite) TestCreateComment_InvalidContent() {
	ctx := context.Background()

	testCases := []struct {
		name    string
		content string
		wantErr bool
	}{
		{
			name:    "Empty content",
			content: "",
			wantErr: true,
		},
		{
			name:    "Only whitespace",
			content: "   \n\t  ",
			wantErr: true,
		},
		{
			name:    "Too long (>1000 chars)",
			content: strings.Repeat("a", 1001),
			wantErr: true,
		},
		{
			name:    "Valid content",
			content: "This is valid!",
			wantErr: false,
		},
	}

	for _, tc := range testCases {
		suite.T().Run(tc.name, func(t *testing.T) {
			comment, err := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, tc.content, nil)

			if tc.wantErr {
				assert.Error(t, err)
				assert.Nil(t, comment)
			} else {
				assert.NoError(t, err)
				assert.NotNil(t, comment)
			}
		})
	}
}

// TestCreateComment_NonExistentParent tests reply to deleted/non-existent comment
func (suite *CommentServiceTestSuite) TestCreateComment_NonExistentParent() {
	ctx := context.Background()

	// Try to reply to non-existent comment
	fakeParentID := uuid.New()
	comment, err := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, "Reply to nothing", &fakeParentID)

	// Assert
	assert.Error(suite.T(), err)
	assert.Nil(suite.T(), comment)
}

// TestUpdateComment_Success tests successful comment update
func (suite *CommentServiceTestSuite) TestUpdateComment_Success() {
	ctx := context.Background()

	// Create comment
	originalContent := "Original content"
	comment, err := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, originalContent, nil)
	require.NoError(suite.T(), err)

	// Update comment
	newContent := "Updated content"
	updatedComment, err := suite.service.UpdateComment(ctx, suite.testUserID, comment.ID, newContent)

	// Assert
	assert.NoError(suite.T(), err)
	assert.Equal(suite.T(), newContent, updatedComment.Content)
	assert.Equal(suite.T(), comment.ID, updatedComment.ID)

	// Verify in database
	var dbComment models.Comment
	suite.db.Get(&dbComment, "SELECT content, updated_at FROM comments WHERE id = $1", comment.ID)
	assert.Equal(suite.T(), newContent, dbComment.Content)
	assert.NotNil(suite.T(), dbComment.UpdatedAt)
}

// TestUpdateComment_NotOwner tests that users can't edit others' comments
func (suite *CommentServiceTestSuite) TestUpdateComment_NotOwner() {
	ctx := context.Background()

	// User 1 creates comment
	comment, err := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, "My comment", nil)
	require.NoError(suite.T(), err)

	// User 2 tries to update it
	_, err = suite.service.UpdateComment(ctx, suite.anotherUserID, comment.ID, "Hacked content")

	// Assert
	assert.Error(suite.T(), err)
	assert.Contains(suite.T(), err.Error(), "not the owner")

	// Verify content unchanged in database
	var dbComment models.Comment
	suite.db.Get(&dbComment, "SELECT content FROM comments WHERE id = $1", comment.ID)
	assert.Equal(suite.T(), "My comment", dbComment.Content)
}

// TestDeleteComment_Success tests soft delete
func (suite *CommentServiceTestSuite) TestDeleteComment_Success() {
	ctx := context.Background()

	// Create comment
	comment, err := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, "Will be deleted", nil)
	require.NoError(suite.T(), err)

	// Delete comment
	_, _, err = suite.service.DeleteComment(ctx, suite.testUserID, comment.ID)

	// Assert
	assert.NoError(suite.T(), err)

	// Verify soft delete in database
	var dbComment models.Comment
	err = suite.db.Get(&dbComment, "SELECT is_deleted, deleted_at FROM comments WHERE id = $1", comment.ID)
	require.NoError(suite.T(), err)
	assert.True(suite.T(), dbComment.IsDeleted, "Comment should be marked as deleted")
	assert.NotNil(suite.T(), dbComment.DeletedAt, "deleted_at should be set")
}

// TestDeleteComment_NotOwner tests authorization
func (suite *CommentServiceTestSuite) TestDeleteComment_NotOwner() {
	ctx := context.Background()

	// User 1 creates comment
	comment, err := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, "My comment", nil)
	require.NoError(suite.T(), err)

	// User 2 tries to delete it
	_, _, err = suite.service.DeleteComment(ctx, suite.anotherUserID, comment.ID)

	// Assert
	assert.Error(suite.T(), err)

	// Verify comment still exists and not deleted
	var dbComment models.Comment
	suite.db.Get(&dbComment, "SELECT is_deleted FROM comments WHERE id = $1", comment.ID)
	assert.False(suite.T(), dbComment.IsDeleted)
}

// TestDeleteComment_WithReplies_TombstonesParent preserves thread continuity.
func (suite *CommentServiceTestSuite) TestDeleteComment_WithReplies_TombstonesParent() {
	ctx := context.Background()

	parent, err := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, "Parent", nil)
	require.NoError(suite.T(), err)

	_, err = suite.service.CreateComment(ctx, suite.anotherUserID, suite.testContentID, "Reply 1", &parent.ID)
	require.NoError(suite.T(), err)
	_, err = suite.service.CreateComment(ctx, suite.anotherUserID, suite.testContentID, "Reply 2", &parent.ID)
	require.NoError(suite.T(), err)

	beforeCount, err := suite.commentRepo.GetContentCommentCount(ctx, suite.testContentID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), int64(3), beforeCount)

	_, _, err = suite.service.DeleteComment(ctx, suite.testUserID, parent.ID)
	require.NoError(suite.T(), err)

	afterCount, err := suite.commentRepo.GetContentCommentCount(ctx, suite.testContentID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), int64(3), afterCount, "tombstoned parent remains visible")

	var dbParent models.Comment
	err = suite.db.Get(&dbParent,
		"SELECT is_deleted, content, reply_count FROM comments WHERE id = $1",
		parent.ID,
	)
	require.NoError(suite.T(), err)
	assert.True(suite.T(), dbParent.IsDeleted, "parent should be tombstoned")
	assert.Equal(suite.T(), "[deleted]", dbParent.Content, "tombstoned content should be redacted")
	assert.Equal(suite.T(), int64(2), dbParent.ReplyCount, "reply count should remain unchanged")

	comments, total, err := suite.service.GetContentComments(ctx, suite.testContentID, "newest", 20, 0)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), int64(1), total, "top-level list should still contain tombstoned parent")
	require.Len(suite.T(), comments, 1)
	assert.Equal(suite.T(), parent.ID, comments[0].ID)
	assert.Equal(suite.T(), "[deleted]", comments[0].Content)
}

// TestDeleteReply_UpdatesParentReplyCount verifies reply deletion decrements counters.
func (suite *CommentServiceTestSuite) TestDeleteReply_UpdatesParentReplyCount() {
	ctx := context.Background()

	parent, err := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, "Parent", nil)
	require.NoError(suite.T(), err)
	reply, err := suite.service.CreateComment(ctx, suite.anotherUserID, suite.testContentID, "Reply", &parent.ID)
	require.NoError(suite.T(), err)

	beforeCount, err := suite.commentRepo.GetContentCommentCount(ctx, suite.testContentID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), int64(2), beforeCount)

	_, _, err = suite.service.DeleteComment(ctx, suite.anotherUserID, reply.ID)
	require.NoError(suite.T(), err)

	afterCount, err := suite.commentRepo.GetContentCommentCount(ctx, suite.testContentID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), int64(1), afterCount)

	var dbParent models.Comment
	err = suite.db.Get(&dbParent, "SELECT reply_count FROM comments WHERE id = $1", parent.ID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), int64(0), dbParent.ReplyCount)
}

// TestGetContentComments_Success tests fetching comments
func (suite *CommentServiceTestSuite) TestGetContentComments_Success() {
	ctx := context.Background()

	// Create 3 comments
	for i := 0; i < 3; i++ {
		_, err := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID,
			"Comment "+string(rune('A'+i)), nil)
		require.NoError(suite.T(), err)
		time.Sleep(1 * time.Millisecond) // Ensure different timestamps
	}

	// Get comments
	comments, total, err := suite.service.GetContentComments(ctx, suite.testContentID, "newest", 20, 0)

	// Assert
	assert.NoError(suite.T(), err)
	assert.Len(suite.T(), comments, 3)
	assert.Equal(suite.T(), int64(3), total)

	// Verify ordering (newest first)
	for i := 0; i < len(comments)-1; i++ {
		assert.True(suite.T(), comments[i].CreatedAt.After(comments[i+1].CreatedAt),
			"Comments should be ordered newest first")
	}
}

// TestGetContentComments_ExcludesDeleted tests that deleted comments are filtered
func (suite *CommentServiceTestSuite) TestGetContentComments_ExcludesDeleted() {
	ctx := context.Background()

	// Create 2 comments
	comment1, _ := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, "Comment 1", nil)
	_, _ = suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, "Comment 2", nil)

	// Delete first comment
	_, _, _ = suite.service.DeleteComment(ctx, suite.testUserID, comment1.ID)

	// Get comments
	comments, total, err := suite.service.GetContentComments(ctx, suite.testContentID, "newest", 20, 0)

	// Assert - should only return 1 comment
	assert.NoError(suite.T(), err)
	assert.Len(suite.T(), comments, 1, "Should exclude deleted comments")
	assert.Equal(suite.T(), int64(1), total)
}

// TestGetCommentReplies_Success tests fetching replies
func (suite *CommentServiceTestSuite) TestGetCommentReplies_Success() {
	ctx := context.Background()

	// Create parent comment
	parent, err := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, "Parent", nil)
	require.NoError(suite.T(), err)

	// Create 3 replies
	for i := 0; i < 3; i++ {
		_, err := suite.service.CreateComment(ctx, suite.anotherUserID, suite.testContentID,
			"Reply "+string(rune('1'+i)), &parent.ID)
		require.NoError(suite.T(), err)
		time.Sleep(1 * time.Millisecond)
	}

	// Get replies
	replies, total, err := suite.service.GetCommentReplies(ctx, parent.ID, 20, 0)

	// Assert
	assert.NoError(suite.T(), err)
	assert.Len(suite.T(), replies, 3)
	assert.Equal(suite.T(), int64(3), total)

	// Verify all replies have correct parent_id
	for _, reply := range replies {
		assert.NotNil(suite.T(), reply.ParentID)
		assert.Equal(suite.T(), parent.ID, *reply.ParentID)
	}
}

func (suite *CommentServiceTestSuite) TestHydrateCommentLikeState_ContentComments() {
	ctx := context.Background()

	likedComment, err := suite.service.CreateComment(
		ctx,
		suite.testUserID,
		suite.testContentID,
		"Liked comment",
		nil,
	)
	require.NoError(suite.T(), err)
	unlikedComment, err := suite.service.CreateComment(
		ctx,
		suite.testUserID,
		suite.testContentID,
		"Unliked comment",
		nil,
	)
	require.NoError(suite.T(), err)
	_, _, err = suite.service.LikeComment(ctx, suite.anotherUserID, likedComment.ID)
	require.NoError(suite.T(), err)

	comments, _, err := suite.service.GetContentComments(
		ctx,
		suite.testContentID,
		"newest",
		20,
		0,
	)
	require.NoError(suite.T(), err)

	err = suite.service.HydrateCommentLikeState(ctx, suite.anotherUserID, comments)
	require.NoError(suite.T(), err)

	byID := map[uuid.UUID]*models.Comment{}
	for _, comment := range comments {
		byID[comment.ID] = comment
	}

	require.Contains(suite.T(), byID, likedComment.ID)
	require.Contains(suite.T(), byID, unlikedComment.ID)
	assert.True(suite.T(), byID[likedComment.ID].IsLiked)
	assert.False(suite.T(), byID[unlikedComment.ID].IsLiked)
}

func (suite *CommentServiceTestSuite) TestHydrateCommentLikeState_Replies() {
	ctx := context.Background()

	parent, err := suite.service.CreateComment(
		ctx,
		suite.testUserID,
		suite.testContentID,
		"Parent",
		nil,
	)
	require.NoError(suite.T(), err)
	likedReply, err := suite.service.CreateComment(
		ctx,
		suite.testUserID,
		suite.testContentID,
		"Liked reply",
		&parent.ID,
	)
	require.NoError(suite.T(), err)
	unlikedReply, err := suite.service.CreateComment(
		ctx,
		suite.testUserID,
		suite.testContentID,
		"Unliked reply",
		&parent.ID,
	)
	require.NoError(suite.T(), err)
	_, _, err = suite.service.LikeComment(ctx, suite.anotherUserID, likedReply.ID)
	require.NoError(suite.T(), err)

	replies, _, err := suite.service.GetCommentReplies(ctx, parent.ID, 20, 0)
	require.NoError(suite.T(), err)

	err = suite.service.HydrateCommentLikeState(ctx, suite.anotherUserID, replies)
	require.NoError(suite.T(), err)

	byID := map[uuid.UUID]*models.Comment{}
	for _, reply := range replies {
		byID[reply.ID] = reply
	}

	require.Contains(suite.T(), byID, likedReply.ID)
	require.Contains(suite.T(), byID, unlikedReply.ID)
	assert.True(suite.T(), byID[likedReply.ID].IsLiked)
	assert.False(suite.T(), byID[unlikedReply.ID].IsLiked)
}

// TestLikeComment_Success tests liking a comment
func (suite *CommentServiceTestSuite) TestLikeComment_Success() {
	ctx := context.Background()

	// Create comment
	comment, err := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, "Nice!", nil)
	require.NoError(suite.T(), err)

	// Like comment
	isLiked, count, err := suite.service.LikeComment(ctx, suite.anotherUserID, comment.ID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.True(suite.T(), isLiked)
	assert.Equal(suite.T(), int64(1), count)

	// Verify in database
	var dbCount int
	suite.db.Get(&dbCount, "SELECT COUNT(*) FROM comment_likes WHERE user_id = $1 AND comment_id = $2",
		suite.anotherUserID, comment.ID)
	assert.Equal(suite.T(), 1, dbCount)
}

// TestLikeComment_Toggle tests toggle behavior
func (suite *CommentServiceTestSuite) TestLikeComment_Toggle() {
	ctx := context.Background()

	// Create comment
	comment, err := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, "Nice!", nil)
	require.NoError(suite.T(), err)

	// Like comment
	isLiked, _, err := suite.service.LikeComment(ctx, suite.anotherUserID, comment.ID)
	require.NoError(suite.T(), err)
	assert.True(suite.T(), isLiked)

	// Like again (should unlike)
	isLiked, count, err := suite.service.LikeComment(ctx, suite.anotherUserID, comment.ID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.False(suite.T(), isLiked, "Should toggle to unliked")
	assert.Equal(suite.T(), int64(0), count)

	// Verify in database
	var dbCount int
	suite.db.Get(&dbCount, "SELECT COUNT(*) FROM comment_likes WHERE user_id = $1 AND comment_id = $2",
		suite.anotherUserID, comment.ID)
	assert.Equal(suite.T(), 0, dbCount)
}

// TestUnlikeComment_Success tests explicit unlike
func (suite *CommentServiceTestSuite) TestUnlikeComment_Success() {
	ctx := context.Background()

	// Create and like comment
	comment, _ := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID, "Nice!", nil)
	suite.service.LikeComment(ctx, suite.anotherUserID, comment.ID)

	// Unlike
	count, err := suite.service.UnlikeComment(ctx, suite.anotherUserID, comment.ID)

	// Assert
	assert.NoError(suite.T(), err)
	assert.Equal(suite.T(), int64(0), count)

	// Verify in database
	var dbCount int
	suite.db.Get(&dbCount, "SELECT COUNT(*) FROM comment_likes WHERE user_id = $1 AND comment_id = $2",
		suite.anotherUserID, comment.ID)
	assert.Equal(suite.T(), 0, dbCount)
}

// TestCommentPagination tests pagination
func (suite *CommentServiceTestSuite) TestCommentPagination() {
	ctx := context.Background()

	// Create 25 comments
	for i := 0; i < 25; i++ {
		_, err := suite.service.CreateComment(ctx, suite.testUserID, suite.testContentID,
			"Comment number "+string(rune('0'+i)), nil)
		require.NoError(suite.T(), err)
		time.Sleep(1 * time.Millisecond)
	}

	// Get first page (10 items)
	page1, total, err := suite.service.GetContentComments(ctx, suite.testContentID, "newest", 10, 0)
	assert.NoError(suite.T(), err)
	assert.Len(suite.T(), page1, 10)
	assert.Equal(suite.T(), int64(25), total)

	// Get second page
	page2, _, err := suite.service.GetContentComments(ctx, suite.testContentID, "newest", 10, 10)
	assert.NoError(suite.T(), err)
	assert.Len(suite.T(), page2, 10)

	// Verify no overlap
	for _, c1 := range page1 {
		for _, c2 := range page2 {
			assert.NotEqual(suite.T(), c1.ID, c2.ID, "Pages should not overlap")
		}
	}
}

// Helper function
func getTestDBURL() string {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		url = "postgres://vihi:vihi123@localhost:5432/vihi_db?sslmode=disable"
	}
	return url
}

// Run the test suite
func TestCommentServiceTestSuite(t *testing.T) {
	suite.Run(t, new(CommentServiceTestSuite))
}
