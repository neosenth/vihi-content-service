package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/models"
)

// ReportRepository handles report database operations
type ReportRepository struct {
	db *sqlx.DB
}

// NewReportRepository creates a new report repository
func NewReportRepository(db *sqlx.DB) *ReportRepository {
	return &ReportRepository{db: db}
}

// Create inserts a new report
func (r *ReportRepository) Create(ctx context.Context, report *models.Report) error {
	if report.ID == uuid.Nil {
		report.ID = uuid.New()
	}
	report.CreatedAt = time.Now()
	report.Status = string(models.ReportStatusPending)

	query := `
		INSERT INTO reports (id, reporter_user_id, content_type, content_id, reason, details, status, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`

	_, err := r.db.ExecContext(ctx, query,
		report.ID, report.ReporterUserID, report.ContentType, report.ContentID,
		report.Reason, report.Details, report.Status, report.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("failed to create report: %w", err)
	}

	return nil
}

// GetByID retrieves a report by ID
func (r *ReportRepository) GetByID(ctx context.Context, id uuid.UUID) (*models.Report, error) {
	query := `
		SELECT id, reporter_user_id, content_type, content_id, reason, details,
		       status, reviewed_by, reviewed_at, created_at
		FROM reports WHERE id = $1
	`

	var report models.Report
	if err := r.db.GetContext(ctx, &report, query, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get report: %w", err)
	}

	return &report, nil
}

// HasUserReported checks if a user has already reported content
func (r *ReportRepository) HasUserReported(ctx context.Context, userID uuid.UUID, contentType string, contentID uuid.UUID) (bool, error) {
	query := `
		SELECT EXISTS(
			SELECT 1 FROM reports 
			WHERE reporter_user_id = $1 AND content_type = $2 AND content_id = $3
		)
	`

	var exists bool
	if err := r.db.GetContext(ctx, &exists, query, userID, contentType, contentID); err != nil {
		return false, fmt.Errorf("failed to check report: %w", err)
	}

	return exists, nil
}

// GetPendingReports retrieves pending reports for moderation
func (r *ReportRepository) GetPendingReports(ctx context.Context, limit, offset int) ([]*models.Report, int64, error) {
	// Get total count
	countQuery := `SELECT COUNT(*) FROM reports WHERE status = $1`
	var total int64
	if err := r.db.GetContext(ctx, &total, countQuery, string(models.ReportStatusPending)); err != nil {
		return nil, 0, fmt.Errorf("failed to count reports: %w", err)
	}

	// Get reports
	query := `
		SELECT id, reporter_user_id, content_type, content_id, reason, details,
		       status, reviewed_by, reviewed_at, created_at
		FROM reports 
		WHERE status = $1
		ORDER BY created_at ASC
		LIMIT $2 OFFSET $3
	`

	var reports []*models.Report
	if err := r.db.SelectContext(ctx, &reports, query, string(models.ReportStatusPending), limit, offset); err != nil {
		return nil, 0, fmt.Errorf("failed to get reports: %w", err)
	}

	return reports, total, nil
}

// GetReportsByContent retrieves reports for specific content
func (r *ReportRepository) GetReportsByContent(ctx context.Context, contentType string, contentID uuid.UUID) ([]*models.Report, error) {
	query := `
		SELECT id, reporter_user_id, content_type, content_id, reason, details,
		       status, reviewed_by, reviewed_at, created_at
		FROM reports 
		WHERE content_type = $1 AND content_id = $2
		ORDER BY created_at DESC
	`

	var reports []*models.Report
	if err := r.db.SelectContext(ctx, &reports, query, contentType, contentID); err != nil {
		return nil, fmt.Errorf("failed to get content reports: %w", err)
	}

	return reports, nil
}

// UpdateStatus updates the status of a report
func (r *ReportRepository) UpdateStatus(ctx context.Context, id uuid.UUID, status string, reviewerID uuid.UUID) error {
	now := time.Now()
	query := `
		UPDATE reports SET status = $2, reviewed_by = $3, reviewed_at = $4
		WHERE id = $1
	`
	_, err := r.db.ExecContext(ctx, query, id, status, reviewerID, now)
	return err
}

// GetReportCountByContent returns the report count for content
func (r *ReportRepository) GetReportCountByContent(ctx context.Context, contentType string, contentID uuid.UUID) (int64, error) {
	query := `SELECT COUNT(*) FROM reports WHERE content_type = $1 AND content_id = $2`

	var count int64
	if err := r.db.GetContext(ctx, &count, query, contentType, contentID); err != nil {
		return 0, fmt.Errorf("failed to get report count: %w", err)
	}

	return count, nil
}
