package service

import (
	"testing"

	contentv1 "git.xsenth.com/neosenth/vihi-gen-go/content/v1"
	"git.xsenth.com/neosenth/vihi-content-service/internal/models"
)

func TestApplyLocationPreservesZeroCoordinateWhenLocationMetadataExists(t *testing.T) {
	item := &models.Content{}

	applyLocation(item, &contentv1.ContentLocation{
		Latitude:  0,
		Longitude: 77.5946,
		PlaceName: "Bengaluru",
		PlaceId:   "place-1",
	})

	if item.LocationLat == nil || item.LocationLng == nil {
		t.Fatalf("expected location coordinates to be stored")
	}
	if item.LocationLat != nil && *item.LocationLat != 0 {
		t.Fatalf("expected latitude 0 to be preserved, got %v", *item.LocationLat)
	}
	if item.LocationLng != nil && *item.LocationLng != 77.5946 {
		t.Fatalf("expected longitude 77.5946, got %v", *item.LocationLng)
	}
	if item.PlaceName == nil || *item.PlaceName != "Bengaluru" {
		t.Fatalf("expected place name to be stored")
	}
	if item.PlaceID == nil || *item.PlaceID != "place-1" {
		t.Fatalf("expected place id to be stored")
	}
}
