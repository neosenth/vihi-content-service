package service

import (
	"testing"
	"time"

	"git.xsenth.com/neosenth/vihi-content-service/internal/models"
)

func TestPublishedContentLifecyclePayloadSelectedLocationWins(t *testing.T) {
	lat := 12.9716
	lng := 77.5946
	placeName := "Bengaluru"
	item := lifecyclePayloadContent("video_post")
	item.LocationLat = &lat
	item.LocationLng = &lng
	item.PlaceName = &placeName

	payload := publishedContentLifecyclePayload(item, &models.ContentLifecyclePassiveRankGeoPayload{
		Latitude:    19.076,
		Longitude:   72.8777,
		City:        "Mumbai",
		Country:     "India",
		CountryCode: "IN",
	})

	if payload.SelectedLocation == nil {
		t.Fatal("expected selected_location")
	}
	if payload.SelectedLocation.Latitude != lat || payload.SelectedLocation.Longitude != lng {
		t.Fatalf("unexpected selected location: %+v", payload.SelectedLocation)
	}
	if payload.SelectedLocation.PlaceName != placeName {
		t.Fatalf("expected place name %q, got %q", placeName, payload.SelectedLocation.PlaceName)
	}
	if payload.PassiveRankGeo != nil {
		t.Fatalf("expected passive_rank_geo to be omitted when selected location exists, got %+v", payload.PassiveRankGeo)
	}
}

func TestPublishedContentLifecyclePayloadNormalPostUsesPassiveRankGeo(t *testing.T) {
	item := lifecyclePayloadContent("video_post")

	payload := publishedContentLifecyclePayload(item, &models.ContentLifecyclePassiveRankGeoPayload{
		Latitude:    19.076,
		Longitude:   72.8777,
		City:        " Mumbai ",
		Country:     " India ",
		CountryCode: " IN ",
	})

	if payload.SelectedLocation != nil {
		t.Fatalf("expected selected_location to be omitted, got %+v", payload.SelectedLocation)
	}
	if payload.PassiveRankGeo == nil {
		t.Fatal("expected passive_rank_geo")
	}
	if payload.PassiveRankGeo.City != "Mumbai" || payload.PassiveRankGeo.Country != "India" || payload.PassiveRankGeo.CountryCode != "IN" {
		t.Fatalf("expected trimmed passive geo labels, got %+v", payload.PassiveRankGeo)
	}
}

func TestPublishedContentLifecyclePayloadGigPostDoesNotUsePassiveRankGeo(t *testing.T) {
	item := lifecyclePayloadContent("gig_post")

	payload := publishedContentLifecyclePayload(item, &models.ContentLifecyclePassiveRankGeoPayload{
		Latitude:  19.076,
		Longitude: 72.8777,
	})

	if payload.PassiveRankGeo != nil {
		t.Fatalf("expected passive_rank_geo to be omitted for gig posts, got %+v", payload.PassiveRankGeo)
	}
}

func lifecyclePayloadContent(contentType string) *models.Content {
	return &models.Content{
		ContentID:        "content-1",
		CreatorID:        "creator-1",
		ContentType:      contentType,
		State:            "live",
		Visibility:       "public",
		HeroMediaAssetID: "media-1",
		HLSURL:           "https://cdn.example.com/master.m3u8",
		ProcessingStatus: "ready",
		UpdatedAt:        time.Unix(1_700_000_000, 0).UTC(),
	}
}
