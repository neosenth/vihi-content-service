package service

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

type fakeMentionResolver struct {
	ids []uuid.UUID
}

func (f *fakeMentionResolver) ResolveMentionedUserIDs(ctx context.Context, usernames []string) ([]uuid.UUID, error) {
	return f.ids, nil
}

func TestExtractMentionedUsernames(t *testing.T) {
	content := "hello @alpha_user and @Beta.User and duplicate @alpha_user and bad @ab"
	got := extractMentionedUsernames(content)
	if len(got) != 2 {
		t.Fatalf("expected 2 usernames, got %d: %#v", len(got), got)
	}
	if got[0] != "alpha_user" || got[1] != "Beta.User" {
		t.Fatalf("unexpected usernames: %#v", got)
	}
}

func TestResolveMentionedUserIDsFiltersAuthorAndDedups(t *testing.T) {
	authorID := uuid.New()
	other := uuid.New()
	svc := &InteractionService{
		mentionResolver: &fakeMentionResolver{
			ids: []uuid.UUID{authorID, other, other},
		},
	}

	got := svc.resolveMentionedUserIDs(context.Background(), "hey @someone", authorID)
	if len(got) != 1 {
		t.Fatalf("expected 1 mention id, got %d: %#v", len(got), got)
	}
	if got[0] != other.String() {
		t.Fatalf("expected %s, got %#v", other.String(), got)
	}
}
