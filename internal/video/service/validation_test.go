package service

import "testing"

func TestValidateUploadInputAcceptsMatchingVideoContentTypes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		filename    string
		contentType string
	}{
		{name: "mp4", filename: "source.mp4", contentType: "video/mp4"},
		{name: "m4v", filename: "source.m4v", contentType: "video/x-m4v"},
		{name: "mov", filename: "source.mov", contentType: "video/quicktime"},
		{name: "webm", filename: "source.webm", contentType: "video/webm"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if err := ValidateUploadInput(tc.filename, 1024, tc.contentType, 10*1024); err != nil {
				t.Fatalf("ValidateUploadInput returned error: %v", err)
			}
		})
	}
}

func TestValidateUploadInputRejectsMismatchedVideoExtension(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		filename    string
		contentType string
	}{
		{name: "webm declared as mp4", filename: "source.webm", contentType: "video/mp4"},
		{name: "mp4 declared as webm", filename: "source.mp4", contentType: "video/webm"},
		{name: "mov declared as m4v", filename: "source.mov", contentType: "video/x-m4v"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if err := ValidateUploadInput(tc.filename, 1024, tc.contentType, 10*1024); err == nil {
				t.Fatal("expected mismatched extension/content type to fail")
			}
		})
	}
}
