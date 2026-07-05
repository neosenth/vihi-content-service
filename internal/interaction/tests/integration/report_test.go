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

// ReportServiceTestSuite is the test suite for report APIs
type ReportServiceTestSuite struct {
	suite.Suite
	db            *sqlx.DB
	service       *service.InteractionService
	reportRepo    *repository.ReportRepository
	testUserID    uuid.UUID
	testContentID uuid.UUID
	testCommentID uuid.UUID
}

// SetupSuite runs once before all tests
func (suite *ReportServiceTestSuite) SetupSuite() {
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
	suite.reportRepo = repository.NewReportRepository(db)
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
		suite.reportRepo,
		statsRepo,
		flagsRepo,
	)

	// Generate test IDs
	suite.testUserID = uuid.New()
	suite.testContentID = uuid.New()
	suite.testCommentID = uuid.New()
}

// SetupTest runs before each test
func (suite *ReportServiceTestSuite) SetupTest() {
	// Clean up reports table
	_, err := suite.db.Exec("DELETE FROM reports")
	require.NoError(suite.T(), err, "Failed to clean reports table")
}

// TearDownSuite runs once after all tests
func (suite *ReportServiceTestSuite) TearDownSuite() {
	if suite.db != nil {
		suite.db.Close()
	}
}

// ==================== REPORT VIDEO TESTS ====================

func (suite *ReportServiceTestSuite) TestReportVideo_Success() {
	ctx := context.Background()

	// Act
	reportID, err := suite.service.ReportVideo(
		ctx,
		suite.testUserID,
		suite.testContentID,
		"fake_or_misleading",
		"This video is fake or misleading",
	)

	// Assert
	assert.NoError(suite.T(), err)
	assert.NotEmpty(suite.T(), reportID)

	// Parse report ID
	parsedID, err := uuid.Parse(reportID)
	require.NoError(suite.T(), err)

	// Verify database state
	var dbReport models.Report
	err = suite.db.Get(&dbReport,
		"SELECT id, reporter_user_id, content_type, content_id, reason, details, status FROM reports WHERE id = $1",
		parsedID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), suite.testUserID, dbReport.ReporterUserID)
	assert.Equal(suite.T(), "video", dbReport.ContentType)
	assert.Equal(suite.T(), suite.testContentID, dbReport.ContentID)
	assert.Equal(suite.T(), "fake_or_misleading", dbReport.Reason)
	assert.NotNil(suite.T(), dbReport.Details)
	assert.Equal(suite.T(), "This video is fake or misleading", *dbReport.Details)
	assert.Equal(suite.T(), "pending", dbReport.Status)
}

func (suite *ReportServiceTestSuite) TestReportVideo_AllReasons() {
	ctx := context.Background()

	testCases := []struct {
		name   string
		reason string
	}{
		{"Fake or Misleading", "fake_or_misleading"},
		{"Scam or Fraud Attempt", "scam_or_fraud_attempt"},
		{"Inappropriate or Offensive Content", "inappropriate_or_offensive_content"},
		{"Dangerous or Illegal Activity", "dangerous_or_illegal_activity"},
		{"Harassment or Abusive Language", "harassment_or_abusive_language"},
		{"Nudity or Sexual Activity", "nudity_or_sexual_activity"},
		{"Privacy Violation", "privacy_violation"},
		{"Other", "other"},
	}

	for _, tc := range testCases {
		suite.T().Run(tc.name, func(t *testing.T) {
			contentID := uuid.New()

			reportID, err := suite.service.ReportVideo(
				ctx,
				suite.testUserID,
				contentID,
				tc.reason,
				"Test report",
			)

			assert.NoError(t, err)
			assert.NotEmpty(t, reportID)

			// Verify reason stored correctly
			var reason string
			err = suite.db.Get(&reason,
				"SELECT reason FROM reports WHERE id = $1",
				reportID)
			require.NoError(t, err)
			assert.Equal(t, tc.reason, reason)
		})
	}
}

func (suite *ReportServiceTestSuite) TestReportVideo_InvalidReason() {
	ctx := context.Background()

	// Act
	reportID, err := suite.service.ReportVideo(
		ctx,
		suite.testUserID,
		suite.testContentID,
		"invalid_reason",
		"Details",
	)

	// Assert
	assert.Error(suite.T(), err)
	assert.Empty(suite.T(), reportID)
	assert.Contains(suite.T(), err.Error(), "invalid report reason")
}

func (suite *ReportServiceTestSuite) TestReportVideo_RejectsUserReason() {
	ctx := context.Background()

	reportID, err := suite.service.ReportVideo(
		ctx,
		suite.testUserID,
		suite.testContentID,
		"fake",
		"User-only reason should fail for videos",
	)

	assert.Error(suite.T(), err)
	assert.Empty(suite.T(), reportID)
	assert.Contains(suite.T(), err.Error(), "invalid report reason")
}

func (suite *ReportServiceTestSuite) TestReportVideo_AlreadyReported() {
	ctx := context.Background()

	// First report
	reportID1, err := suite.service.ReportVideo(
		ctx,
		suite.testUserID,
		suite.testContentID,
		"fake_or_misleading",
		"First report",
	)
	require.NoError(suite.T(), err)
	assert.NotEmpty(suite.T(), reportID1)

	// Try to report again
	reportID2, err := suite.service.ReportVideo(
		ctx,
		suite.testUserID,
		suite.testContentID,
		"privacy_violation",
		"Second report",
	)

	// Assert - Should fail with already reported error
	assert.Error(suite.T(), err)
	assert.Empty(suite.T(), reportID2)
	assert.Contains(suite.T(), err.Error(), "already reported")

	// Verify only one report in database
	var count int
	err = suite.db.Get(&count,
		"SELECT COUNT(*) FROM reports WHERE reporter_user_id = $1 AND content_id = $2",
		suite.testUserID, suite.testContentID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), 1, count)
}

func (suite *ReportServiceTestSuite) TestReportVideo_WithoutDetails() {
	ctx := context.Background()

	// Act - Report without details
	reportID, err := suite.service.ReportVideo(
		ctx,
		suite.testUserID,
		suite.testContentID,
		"other",
		"", // Empty details
	)

	// Assert
	assert.NoError(suite.T(), err)
	assert.NotEmpty(suite.T(), reportID)

	// Verify details is NULL in database
	var details *string
	err = suite.db.Get(&details,
		"SELECT details FROM reports WHERE id = $1",
		reportID)
	require.NoError(suite.T(), err)
	assert.Nil(suite.T(), details)
}

func (suite *ReportServiceTestSuite) TestReportVideo_MultipleUsers() {
	ctx := context.Background()

	// User 1 reports
	reportID1, err := suite.service.ReportVideo(
		ctx,
		suite.testUserID,
		suite.testContentID,
		"fake_or_misleading",
		"User 1 report",
	)
	require.NoError(suite.T(), err)
	assert.NotEmpty(suite.T(), reportID1)

	// User 2 reports the same video (should succeed)
	user2ID := uuid.New()
	reportID2, err := suite.service.ReportVideo(
		ctx,
		user2ID,
		suite.testContentID,
		"harassment_or_abusive_language",
		"User 2 report",
	)

	// Assert - Different users can report the same content
	assert.NoError(suite.T(), err)
	assert.NotEmpty(suite.T(), reportID2)
	assert.NotEqual(suite.T(), reportID1, reportID2)

	// Verify two reports in database
	var count int
	err = suite.db.Get(&count,
		"SELECT COUNT(*) FROM reports WHERE content_id = $1",
		suite.testContentID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), 2, count)
}

// ==================== REPORT COMMENT TESTS ====================

func (suite *ReportServiceTestSuite) TestReportComment_Success() {
	ctx := context.Background()

	// Act
	reportID, err := suite.service.ReportComment(
		ctx,
		suite.testUserID,
		suite.testCommentID,
		"harassment_or_abusive_language",
		"This comment is harassing",
	)

	// Assert
	assert.NoError(suite.T(), err)
	assert.NotEmpty(suite.T(), reportID)

	// Parse report ID
	parsedID, err := uuid.Parse(reportID)
	require.NoError(suite.T(), err)

	// Verify database state
	var dbReport models.Report
	err = suite.db.Get(&dbReport,
		"SELECT id, reporter_user_id, content_type, content_id, reason, details FROM reports WHERE id = $1",
		parsedID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), suite.testUserID, dbReport.ReporterUserID)
	assert.Equal(suite.T(), "comment", dbReport.ContentType)
	assert.Equal(suite.T(), suite.testCommentID, dbReport.ContentID)
	assert.Equal(suite.T(), "harassment_or_abusive_language", dbReport.Reason)
	assert.NotNil(suite.T(), dbReport.Details)
	assert.Equal(suite.T(), "This comment is harassing", *dbReport.Details)
}

func (suite *ReportServiceTestSuite) TestReportComment_InvalidReason() {
	ctx := context.Background()

	// Act
	reportID, err := suite.service.ReportComment(
		ctx,
		suite.testUserID,
		suite.testCommentID,
		"not_a_valid_reason",
		"Details",
	)

	// Assert
	assert.Error(suite.T(), err)
	assert.Empty(suite.T(), reportID)
	assert.Contains(suite.T(), err.Error(), "invalid report reason")
}

func (suite *ReportServiceTestSuite) TestReportComment_RejectsUserReason() {
	ctx := context.Background()

	reportID, err := suite.service.ReportComment(
		ctx,
		suite.testUserID,
		suite.testCommentID,
		"illegal",
		"User-only reason should fail for comments",
	)

	assert.Error(suite.T(), err)
	assert.Empty(suite.T(), reportID)
	assert.Contains(suite.T(), err.Error(), "invalid report reason")
}

func (suite *ReportServiceTestSuite) TestReportComment_AlreadyReported() {
	ctx := context.Background()

	// First report
	reportID1, err := suite.service.ReportComment(
		ctx,
		suite.testUserID,
		suite.testCommentID,
		"fake_or_misleading",
		"First report",
	)
	require.NoError(suite.T(), err)
	assert.NotEmpty(suite.T(), reportID1)

	// Try to report again
	reportID2, err := suite.service.ReportComment(
		ctx,
		suite.testUserID,
		suite.testCommentID,
		"dangerous_or_illegal_activity",
		"Second report",
	)

	// Assert - Should fail with already reported error
	assert.Error(suite.T(), err)
	assert.Empty(suite.T(), reportID2)
	assert.Contains(suite.T(), err.Error(), "already reported")

	// Verify only one report in database
	var count int
	err = suite.db.Get(&count,
		"SELECT COUNT(*) FROM reports WHERE reporter_user_id = $1 AND content_id = $2",
		suite.testUserID, suite.testCommentID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), 1, count)
}

func (suite *ReportServiceTestSuite) TestReportComment_WithoutDetails() {
	ctx := context.Background()

	// Act - Report without details
	reportID, err := suite.service.ReportComment(
		ctx,
		suite.testUserID,
		suite.testCommentID,
		"nudity_or_sexual_activity",
		"", // Empty details
	)

	// Assert
	assert.NoError(suite.T(), err)
	assert.NotEmpty(suite.T(), reportID)

	// Verify details is NULL in database
	var details *string
	err = suite.db.Get(&details,
		"SELECT details FROM reports WHERE id = $1",
		reportID)
	require.NoError(suite.T(), err)
	assert.Nil(suite.T(), details)
}

// ==================== CROSS-TYPE REPORTS ====================

func (suite *ReportServiceTestSuite) TestReportUser_Success() {
	ctx := context.Background()
	reportedUserID := uuid.New()

	reportID, err := suite.service.ReportUser(
		ctx,
		suite.testUserID,
		reportedUserID,
		"fake",
		"This user is impersonating someone else",
	)

	assert.NoError(suite.T(), err)
	assert.NotEmpty(suite.T(), reportID)

	parsedID, err := uuid.Parse(reportID)
	require.NoError(suite.T(), err)

	var dbReport models.Report
	err = suite.db.Get(&dbReport,
		"SELECT id, reporter_user_id, content_type, content_id, reason, details FROM reports WHERE id = $1",
		parsedID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), suite.testUserID, dbReport.ReporterUserID)
	assert.Equal(suite.T(), "user", dbReport.ContentType)
	assert.Equal(suite.T(), reportedUserID, dbReport.ContentID)
	assert.Equal(suite.T(), "fake", dbReport.Reason)
	assert.NotNil(suite.T(), dbReport.Details)
	assert.Equal(suite.T(), "This user is impersonating someone else", *dbReport.Details)
}

func (suite *ReportServiceTestSuite) TestReportUser_AllReasons() {
	ctx := context.Background()

	testCases := []struct {
		name   string
		reason string
	}{
		{"Fake", "fake"},
		{"Scam", "scam"},
		{"Misleading", "misleading"},
		{"Harassment", "harassment"},
		{"Spam", "spam"},
		{"Illegal", "illegal"},
		{"Suspicious", "suspicious"},
		{"Other", "other"},
	}

	for _, tc := range testCases {
		suite.T().Run(tc.name, func(t *testing.T) {
			reportedUserID := uuid.New()
			reportID, err := suite.service.ReportUser(
				ctx,
				suite.testUserID,
				reportedUserID,
				tc.reason,
				"Test report",
			)

			assert.NoError(t, err)
			assert.NotEmpty(t, reportID)

			var reason string
			err = suite.db.Get(&reason,
				"SELECT reason FROM reports WHERE id = $1",
				reportID)
			require.NoError(t, err)
			assert.Equal(t, tc.reason, reason)
		})
	}
}

func (suite *ReportServiceTestSuite) TestReportUser_InvalidReason() {
	ctx := context.Background()
	reportedUserID := uuid.New()

	reportID, err := suite.service.ReportUser(
		ctx,
		suite.testUserID,
		reportedUserID,
		"not_a_valid_reason",
		"Details",
	)

	assert.Error(suite.T(), err)
	assert.Empty(suite.T(), reportID)
	assert.Contains(suite.T(), err.Error(), "invalid report reason")
}

func (suite *ReportServiceTestSuite) TestReportUser_RejectsContentReason() {
	ctx := context.Background()
	reportedUserID := uuid.New()

	reportID, err := suite.service.ReportUser(
		ctx,
		suite.testUserID,
		reportedUserID,
		"privacy_violation",
		"Content-only reason should fail for users",
	)

	assert.Error(suite.T(), err)
	assert.Empty(suite.T(), reportID)
	assert.Contains(suite.T(), err.Error(), "invalid report reason")
}

func (suite *ReportServiceTestSuite) TestReportUser_AlreadyReported() {
	ctx := context.Background()
	reportedUserID := uuid.New()

	reportID1, err := suite.service.ReportUser(
		ctx,
		suite.testUserID,
		reportedUserID,
		"suspicious",
		"First report",
	)
	require.NoError(suite.T(), err)
	assert.NotEmpty(suite.T(), reportID1)

	reportID2, err := suite.service.ReportUser(
		ctx,
		suite.testUserID,
		reportedUserID,
		"scam",
		"Second report",
	)

	assert.Error(suite.T(), err)
	assert.Empty(suite.T(), reportID2)
	assert.Contains(suite.T(), err.Error(), "already reported")
}

func (suite *ReportServiceTestSuite) TestReportUser_WithoutDetails() {
	ctx := context.Background()
	reportedUserID := uuid.New()

	reportID, err := suite.service.ReportUser(
		ctx,
		suite.testUserID,
		reportedUserID,
		"other",
		"",
	)

	assert.NoError(suite.T(), err)
	assert.NotEmpty(suite.T(), reportID)

	var details *string
	err = suite.db.Get(&details,
		"SELECT details FROM reports WHERE id = $1",
		reportID)
	require.NoError(suite.T(), err)
	assert.Nil(suite.T(), details)
}

func (suite *ReportServiceTestSuite) TestReport_DifferentContentTypes() {
	ctx := context.Background()

	// User can report both a video and a comment
	videoReportID, err := suite.service.ReportVideo(
		ctx,
		suite.testUserID,
		suite.testContentID,
		"scam_or_fraud_attempt",
		"Video scam",
	)
	require.NoError(suite.T(), err)
	assert.NotEmpty(suite.T(), videoReportID)

	commentReportID, err := suite.service.ReportComment(
		ctx,
		suite.testUserID,
		suite.testCommentID,
		"privacy_violation",
		"Comment privacy violation",
	)
	require.NoError(suite.T(), err)
	assert.NotEmpty(suite.T(), commentReportID)

	// Verify both reports exist
	var count int
	err = suite.db.Get(&count,
		"SELECT COUNT(*) FROM reports WHERE reporter_user_id = $1",
		suite.testUserID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), 2, count)

	// Verify content types are different
	var contentTypes []string
	err = suite.db.Select(&contentTypes,
		"SELECT content_type FROM reports WHERE reporter_user_id = $1 ORDER BY content_type",
		suite.testUserID)
	require.NoError(suite.T(), err)
	assert.Equal(suite.T(), []string{"comment", "video"}, contentTypes)
}

func TestReportServiceTestSuite(t *testing.T) {
	suite.Run(t, new(ReportServiceTestSuite))
}
