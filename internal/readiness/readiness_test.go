package readiness

import (
	"errors"
	"net/http"
	"testing"
)

func TestEvaluateAllOK(t *testing.T) {
	res := Evaluate([]Check{
		{Name: "database"},
		{Name: "video-redis", Soft: true},
	})
	if res.Status != StatusOK || res.HTTPStatus != http.StatusOK {
		t.Fatalf("expected ok/200, got %s/%d", res.Status, res.HTTPStatus)
	}
	for _, c := range res.Checks {
		if c.Status != StatusOK {
			t.Fatalf("check %s: expected ok, got %s", c.Name, c.Status)
		}
	}
}

func TestEvaluateSoftFailureIsDegradedNotFail(t *testing.T) {
	res := Evaluate([]Check{
		{Name: "database"},
		{Name: "video-redis", Soft: true, Err: errors.New("connection refused")},
	})
	if res.HTTPStatus != http.StatusOK {
		t.Fatalf("soft failure must not fail readiness: got HTTP %d", res.HTTPStatus)
	}
	if res.Status != StatusDegraded {
		t.Fatalf("expected overall degraded, got %s", res.Status)
	}
	if res.Checks[1].Status != StatusDegraded {
		t.Fatalf("expected degraded check, got %s", res.Checks[1].Status)
	}
	if res.Checks[1].Detail != "connection refused" {
		t.Fatalf("expected detail preserved, got %q", res.Checks[1].Detail)
	}
}

func TestEvaluateNilRedisClientIsDegradedNotFail(t *testing.T) {
	// A domain with a nil Redis client (disabled/misconfigured) reports
	// ErrRedisUnavailable on a soft check; that must never block readiness.
	res := Evaluate([]Check{
		{Name: "database"},
		{Name: "link-redis", Soft: true, Err: ErrRedisUnavailable},
	})
	if res.HTTPStatus != http.StatusOK {
		t.Fatalf("nil redis client must not fail readiness: got HTTP %d", res.HTTPStatus)
	}
	if res.Status != StatusDegraded {
		t.Fatalf("expected overall degraded, got %s", res.Status)
	}
}

func TestEvaluateHardFailureFailsReadiness(t *testing.T) {
	res := Evaluate([]Check{
		{Name: "database", Err: errors.New("dial tcp: refused")},
		{Name: "interaction-redis", Soft: true, Err: errors.New("down")},
	})
	if res.HTTPStatus != http.StatusServiceUnavailable {
		t.Fatalf("hard failure must return 503, got %d", res.HTTPStatus)
	}
	if res.Status != StatusFail {
		t.Fatalf("expected overall fail, got %s", res.Status)
	}
}

func TestEvaluateHardFailureAfterSoftStaysFail(t *testing.T) {
	res := Evaluate([]Check{
		{Name: "video-redis", Soft: true, Err: errors.New("down")},
		{Name: "video-database", Err: errors.New("down")},
	})
	if res.Status != StatusFail || res.HTTPStatus != http.StatusServiceUnavailable {
		t.Fatalf("expected fail/503, got %s/%d", res.Status, res.HTTPStatus)
	}
}
