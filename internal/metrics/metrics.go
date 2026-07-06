// Package metrics owns the merged content-service binary's single /metrics
// endpoint. None of the absorbed domains use a Prometheus client library:
// the link domain hand-rolls a plain-text exposition (share_link_*) and the
// video/interaction domains expose no metrics at all, so instead of a
// prometheus.Gatherer this registry concatenates plain-text expositions:
// content's own gauges first (content_service_*), then each registered
// domain exposer (e.g. the link domain's share_link_* counters).
package metrics

import (
	"fmt"
	"io"
	"net/http"
	"sort"
	"sync"
)

// Exposer writes one domain's plain-text metrics exposition.
type Exposer func(io.Writer)

// Registry is the combined /metrics handler for the merged process.
type Registry struct {
	mu       sync.Mutex
	degraded map[string]bool
	exposers []Exposer
}

// New creates an empty registry.
func New() *Registry {
	return &Registry{degraded: make(map[string]bool)}
}

// SetDegraded records whether a soft readiness dependency (e.g. a domain's
// Redis) is currently degraded. Exported as the gauge
// content_service_ready_soft_degraded{check="<name>"}.
func (r *Registry) SetDegraded(check string, degraded bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.degraded[check] = degraded
}

// AddExposer appends a domain's plain-text metrics exposition to /metrics.
func (r *Registry) AddExposer(fn Exposer) {
	if fn == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.exposers = append(r.exposers, fn)
}

// ServeHTTP writes the combined exposition.
func (r *Registry) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	r.mu.Lock()
	names := make([]string, 0, len(r.degraded))
	for name := range r.degraded {
		names = append(names, name)
	}
	sort.Strings(names)
	values := make(map[string]bool, len(r.degraded))
	for name, v := range r.degraded {
		values[name] = v
	}
	exposers := make([]Exposer, len(r.exposers))
	copy(exposers, r.exposers)
	r.mu.Unlock()

	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = fmt.Fprintf(w, "content_service_up 1\n")
	for _, name := range names {
		v := 0
		if values[name] {
			v = 1
		}
		_, _ = fmt.Fprintf(w, "content_service_ready_soft_degraded{check=%q} %d\n", name, v)
	}
	for _, expose := range exposers {
		expose(w)
	}
}
