package service

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

type fakeBlockResolver struct {
	blocked map[uuid.UUID]bool
	err     error
}

func (f *fakeBlockResolver) GetBlockedUserIDs(ctx context.Context, requesterID uuid.UUID, targetIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := make(map[uuid.UUID]bool, len(f.blocked))
	for _, targetID := range targetIDs {
		if f.blocked[targetID] {
			out[targetID] = true
		}
	}
	return out, nil
}

func TestEnsureUsersNotBlocked_AllowsUnblockedTargets(t *testing.T) {
	svc := &InteractionService{
		blockResolver: &fakeBlockResolver{blocked: map[uuid.UUID]bool{}},
	}
	requesterID := uuid.New()
	targetID := uuid.New()

	if err := svc.ensureUsersNotBlocked(context.Background(), requesterID, targetID); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
}

func TestEnsureUsersNotBlocked_RejectsBlockedTargets(t *testing.T) {
	targetID := uuid.New()
	svc := &InteractionService{
		blockResolver: &fakeBlockResolver{blocked: map[uuid.UUID]bool{targetID: true}},
	}

	err := svc.ensureUsersNotBlocked(context.Background(), uuid.New(), targetID)
	if err == nil {
		t.Fatal("expected blocked relationship error")
	}
}
