package link

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// MountRoutes must register the link handler ONLY on its actual route set:
// requests outside those prefixes must 404 at the mux without ever reaching
// the link handler (the link domain is not the fallback for unmatched paths).
func TestMountRoutesServesExactRouteSet(t *testing.T) {
	mux := http.NewServeMux()
	reached := false
	MountRoutes(mux, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	}))

	linkPaths := []struct {
		method string
		path   string
	}{
		{"GET", "/s/abc123"},
		{"GET", "/v/00000000-0000-0000-0000-000000000000"},
		{"GET", "/u/00000000-0000-0000-0000-000000000000"},
		{"POST", "/api/short-links"},
		{"GET", "/api/short-links/abc123/resolve"},
		{"GET", "/.well-known/assetlinks.json"},
		{"GET", "/.well-known/apple-app-site-association"},
		{"GET", "/well-known/assetlinks.json"},
		{"GET", "/stores/android"},
		{"GET", "/stores/ios"},
		{"GET", "/public/vihi-logo-280px.png"},
		{"GET", "/favicon.ico"},
	}
	for _, tc := range linkPaths {
		reached = false
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if !reached {
			t.Errorf("%s %s: expected to reach the link handler, got mux status %d", tc.method, tc.path, rec.Code)
		}
	}

	// Paths the link domain must NOT swallow: they 404 at the mux (or are
	// owned by other handlers in the real server) and never reach link.
	nonLinkPaths := []string{
		"/",
		"/metrics",
		"/health",
		"/ready",
		"/some-random-path",
		"/content.v1.ContentService/GetContent",
		"/video.v1.VideoService/GetVideo",
		"/interaction.v1.InteractionService/LikeContent",
		"/apiv2/other",
	}
	for _, path := range nonLinkPaths {
		reached = false
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if reached {
			t.Errorf("GET %s: must not reach the link handler", path)
		}
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: expected 404 from mux on link-only registration, got %d", path, rec.Code)
		}
	}
}
