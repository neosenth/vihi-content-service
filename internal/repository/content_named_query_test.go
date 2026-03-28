package repository

import (
	"context"
	"strings"
	"testing"
)

type fakeNamedContentExecutor struct {
	query string
	args  []any
}

func (f *fakeNamedContentExecutor) GetContext(_ context.Context, dest any, query string, args ...any) error {
	f.query = query
	f.args = append([]any(nil), args...)
	return nil
}

func TestHasUnboundNamedParams(t *testing.T) {
	t.Run("detects unbound named parameter", func(t *testing.T) {
		if !hasUnboundNamedParams(`SELECT * FROM contents WHERE content_id = :content_id`) {
			t.Fatalf("expected unbound named parameter to be detected")
		}
	})

	t.Run("ignores postgres casts and quoted literals", func(t *testing.T) {
		query := `
SELECT hero_media_asset_id::text, 'https://cdn.example.com/video:thumb' AS asset_url
FROM contents
WHERE content_id = $1 AND state = 'draft'
`
		if hasUnboundNamedParams(query) {
			t.Fatalf("expected postgres casts and quoted literals to be ignored")
		}
	})
}

func TestQueryNamedContentBindsToDollarPlaceholders(t *testing.T) {
	exec := &fakeNamedContentExecutor{}
	query := `
INSERT INTO contents (content_id, creator_id)
VALUES (:content_id, :creator_id)
RETURNING hero_media_asset_id::text
`
	_, err := queryNamedContent(context.Background(), exec, query, map[string]any{
		"content_id": "content-123",
		"creator_id": "creator-456",
	})
	if err != nil {
		t.Fatalf("queryNamedContent returned error: %v", err)
	}
	if strings.Contains(exec.query, ":content_id") || strings.Contains(exec.query, ":creator_id") {
		t.Fatalf("expected named placeholders to be rebound, got query %q", exec.query)
	}
	if !strings.Contains(exec.query, "$1") || !strings.Contains(exec.query, "$2") {
		t.Fatalf("expected dollar placeholders in query, got %q", exec.query)
	}
	if len(exec.args) != 2 {
		t.Fatalf("expected 2 bound args, got %d", len(exec.args))
	}
}
