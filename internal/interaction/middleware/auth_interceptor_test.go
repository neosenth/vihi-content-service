package middleware

import (
	"context"
	"net/http"
	"testing"
)

func TestWithUserIDFromHeaders(t *testing.T) {
	header := make(http.Header)
	header.Set("X-User-ID", "viewer-123")

	ctx := withUserIDFromHeaders(context.Background(), header)

	if got := GetUserIDFromContext(ctx); got != "viewer-123" {
		t.Fatalf("expected user id to be copied into context, got %q", got)
	}
}

func TestWithUserIDFromHeaders_IgnoresMissingHeader(t *testing.T) {
	ctx := withUserIDFromHeaders(context.Background(), make(http.Header))

	if got := GetUserIDFromContext(ctx); got != "" {
		t.Fatalf("expected empty user id, got %q", got)
	}
}
