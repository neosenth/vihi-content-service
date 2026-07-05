package metrics

import (
	"net/http/httptest"
	"strings"
	"testing"

	linkmetrics "git.xsenth.com/neosenth/vihi-content-service/internal/link/metrics"
)

func TestMetricsEndpointServesContentAndLinkMetrics(t *testing.T) {
	reg := New()
	reg.SetDegraded("video-redis", false)
	reg.SetDegraded("interaction-redis", true)

	lm := linkmetrics.New()
	lm.IncRequests()
	lm.IncRequests()
	reg.AddExposer(lm.Expose)

	rec := httptest.NewRecorder()
	reg.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))

	if rec.Code != 200 {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"content_service_up 1",
		`content_service_ready_soft_degraded{check="video-redis"} 0`,
		`content_service_ready_soft_degraded{check="interaction-redis"} 1`,
		"share_link_requests_total 2",
		"share_link_request_errors_total 0",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected /metrics body to contain %q, got:\n%s", want, body)
		}
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("expected text/plain content type, got %q", ct)
	}
}

func TestMetricsEndpointWithoutExposers(t *testing.T) {
	reg := New()
	rec := httptest.NewRecorder()
	reg.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(rec.Body.String(), "content_service_up 1") {
		t.Fatalf("expected content_service_up gauge, got:\n%s", rec.Body.String())
	}
}
