package service

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"

	contentv1 "git.xsenth.com/neosenth/vihi-gen-go/content/v1"
)

func TestUpdateContentOnLivePostEnqueuesUpdatedEventOnly(t *testing.T) {
	svc, mock, cleanup := newPublishContentTestService(t)
	defer cleanup()
	bodyText := "updated caption"

	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT " + contentSelectColumnsForTest + " FROM contents WHERE content_id = $1",
	)).
		WithArgs("content-1").
		WillReturnRows(contentRowForTest("content-1", "creator-1", "live"))
	mock.ExpectBegin()
	mock.ExpectQuery("UPDATE contents").
		WillReturnRows(contentRowForTest("content-1", "creator-1", "live"))
	mock.ExpectExec(regexp.QuoteMeta(`
	INSERT INTO content_outbox_events (
	  id, event_type, content_id, payload, status, attempt_count, available_at, created_at
	) VALUES ($1, $2, $3, $4, $5, 0, NOW(), NOW())
	`)).
		WithArgs(sqlmock.AnyArg(), "content.updated", "content-1", sqlmock.AnyArg(), "pending").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`
	INSERT INTO content_outbox_events (
	  id, event_type, content_id, payload, status, attempt_count, available_at, created_at
	) VALUES ($1, $2, $3, $4, $5, 0, NOW(), NOW())
	`)).
		WithArgs(sqlmock.AnyArg(), "vihi.localization.text.upserted.v1", "content-1", sqlmock.AnyArg(), "pending").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	updated, err := svc.UpdateContent(context.Background(), "creator-1", &contentv1.UpdateContentRequest{
		ContentId: "content-1",
		BodyText:  &bodyText,
	})
	if err != nil {
		t.Fatalf("UpdateContent returned error: %v", err)
	}
	if updated == nil || updated.State != "live" {
		t.Fatalf("expected live content, got %+v", updated)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations not met: %v", err)
	}
}
