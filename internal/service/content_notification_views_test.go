package service

import (
	"testing"

	"git.xsenth.com/neosenth/vihi-content-service/internal/models"
)

func TestNotificationContentViewsForRequester(t *testing.T) {
	t.Run("returns only public live content for non owners in request order", func(t *testing.T) {
		items := []*models.Content{
			{
				ContentID:    "content-public",
				CreatorID:    "creator-a",
				State:        "live",
				Visibility:   "public",
				ThumbnailURL: "https://cdn.example.com/public.jpg",
			},
			{
				ContentID:    "content-private",
				CreatorID:    "creator-a",
				State:        "live",
				Visibility:   "private",
				ThumbnailURL: "https://cdn.example.com/private.jpg",
			},
			{
				ContentID:    "content-draft",
				CreatorID:    "creator-b",
				State:        "draft",
				Visibility:   "public",
				ThumbnailURL: "https://cdn.example.com/draft.jpg",
			},
			{
				ContentID:    "content-no-thumb",
				CreatorID:    "creator-c",
				State:        "live",
				Visibility:   "public",
				ThumbnailURL: "",
			},
		}

		views := notificationContentViewsForRequester("viewer-1", []string{
			"content-draft",
			"content-public",
			"content-public",
			"content-private",
			"content-no-thumb",
		}, items)

		if len(views) != 1 {
			t.Fatalf("expected 1 visible item, got %d", len(views))
		}
		if views[0].GetContentId() != "content-public" {
			t.Fatalf("expected content-public, got %q", views[0].GetContentId())
		}
	})

	t.Run("allows owners to hydrate their own non public or non live content", func(t *testing.T) {
		items := []*models.Content{
			{
				ContentID:    "content-private",
				CreatorID:    "owner-1",
				State:        "live",
				Visibility:   "private",
				ThumbnailURL: "https://cdn.example.com/private.jpg",
			},
			{
				ContentID:    "content-draft",
				CreatorID:    "owner-1",
				State:        "draft",
				Visibility:   "followers",
				ThumbnailURL: "https://cdn.example.com/draft.jpg",
			},
		}

		views := notificationContentViewsForRequester("owner-1", []string{
			"content-draft",
			"content-private",
		}, items)

		if len(views) != 2 {
			t.Fatalf("expected 2 owner-visible items, got %d", len(views))
		}
		if views[0].GetContentId() != "content-draft" || views[1].GetContentId() != "content-private" {
			t.Fatalf("unexpected view order: %+v", views)
		}
	})
}
