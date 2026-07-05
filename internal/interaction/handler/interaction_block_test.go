package handler

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/models"
)

type fakeUserResolver struct {
	blocked map[uuid.UUID]bool
	err     error
}

func (f *fakeUserResolver) BatchGetUserSummaries(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]*models.UserSummary, error) {
	return map[uuid.UUID]*models.UserSummary{}, nil
}

func (f *fakeUserResolver) GetBlockedUserIDs(ctx context.Context, requesterID uuid.UUID, targetIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := make(map[uuid.UUID]bool, len(targetIDs))
	for _, targetID := range targetIDs {
		if f.blocked[targetID] {
			out[targetID] = true
		}
	}
	return out, nil
}

func TestInteractionHandlerFilterBlockedUserIDs_FailsClosedOnResolverError(t *testing.T) {
	h := &InteractionServiceHandler{
		userClient: &fakeUserResolver{err: errors.New("user-service unavailable")},
	}

	if _, err := h.filterBlockedUserIDs(context.Background(), uuid.New(), []uuid.UUID{uuid.New()}); err == nil {
		t.Fatal("expected resolver failure to be returned")
	}
}

func TestInteractionHandlerFilterBlockedComments_FiltersBlockedAuthors(t *testing.T) {
	viewerID := uuid.New()
	blockedAuthorID := uuid.New()
	allowedAuthorID := uuid.New()
	h := &InteractionServiceHandler{
		userClient: &fakeUserResolver{
			blocked: map[uuid.UUID]bool{blockedAuthorID: true},
		},
	}

	filtered, err := h.filterBlockedComments(context.Background(), viewerID, []*models.Comment{
		{ID: uuid.New(), UserID: blockedAuthorID, Content: "blocked"},
		{ID: uuid.New(), UserID: allowedAuthorID, Content: "allowed"},
	})
	if err != nil {
		t.Fatalf("filterBlockedComments returned error: %v", err)
	}
	if len(filtered) != 1 {
		t.Fatalf("expected 1 visible comment, got %d", len(filtered))
	}
	if filtered[0].Content != "allowed" {
		t.Fatalf("expected allowed comment to remain, got %q", filtered[0].Content)
	}
}
