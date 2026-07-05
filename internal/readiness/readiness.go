// Package readiness aggregates per-domain dependency probes for the merged
// content-service binary's /ready endpoint.
//
// Checks come in two severities:
//   - hard (Soft=false): a failure makes /ready return 503. Database pools are
//     hard checks: the domains share one binary, so a dead database is shared
//     fate.
//   - soft (Soft=true): a failure is reported as "degraded" (logged and
//     exported as a gauge by the caller) but never blocks readiness. All Redis
//     checks are soft, mirroring how feed-service treats Redis: every domain
//     here degrades gracefully without it (caching/rate-limiting/preview
//     cache).
package readiness

import (
	"errors"
	"net/http"
)

// Statuses reported per check and for the overall response.
const (
	StatusOK       = "ok"
	StatusDegraded = "degraded"
	StatusFail     = "fail"
)

// ErrRedisUnavailable is reported by a domain whose Redis client is nil
// (disabled or misconfigured). It is always attached to a soft check, so it
// marks the response degraded but never fails readiness.
var ErrRedisUnavailable = errors.New("redis client unavailable (disabled or misconfigured)")

// Check is a single dependency probe result.
type Check struct {
	Name string
	Soft bool
	Err  error
}

// Status returns the per-check status string.
func (c Check) Status() string {
	if c.Err == nil {
		return StatusOK
	}
	if c.Soft {
		return StatusDegraded
	}
	return StatusFail
}

// CheckResult is the JSON shape of one check in the /ready response.
type CheckResult struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// Result is the aggregated readiness outcome.
type Result struct {
	Status     string
	HTTPStatus int
	Checks     []CheckResult
}

// Evaluate folds the checks into an overall result: any hard failure -> fail
// (503); otherwise any soft failure -> degraded (200); otherwise ok (200).
func Evaluate(checks []Check) Result {
	res := Result{
		Status:     StatusOK,
		HTTPStatus: http.StatusOK,
		Checks:     make([]CheckResult, 0, len(checks)),
	}
	for _, c := range checks {
		cr := CheckResult{Name: c.Name, Status: c.Status()}
		if c.Err != nil {
			cr.Detail = c.Err.Error()
		}
		res.Checks = append(res.Checks, cr)
		switch cr.Status {
		case StatusFail:
			res.Status = StatusFail
			res.HTTPStatus = http.StatusServiceUnavailable
		case StatusDegraded:
			if res.Status == StatusOK {
				res.Status = StatusDegraded
			}
		}
	}
	return res
}
