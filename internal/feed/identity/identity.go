// Package identity resolves the feed domain's outbound service identity
// inside the merged content-service binary. FEED_SERVICE_NAME is the value
// the feed domain's clients send as X-Service-Name on internal calls. It
// intentionally does NOT fall back to the shared SERVICE_NAME (which the
// merged binary sets to the content-service identity): downstream
// internal-endpoint allowlists expect "feed-service", mirroring the
// VIDEO_SERVICE_NAME / INTERACTION_SERVICE_NAME pattern.
package identity

import (
	"os"
	"strings"
)

// ServiceName returns the feed domain's outbound X-Service-Name identity.
func ServiceName() string {
	if v := strings.TrimSpace(os.Getenv("FEED_SERVICE_NAME")); v != "" {
		return v
	}
	return "feed-service"
}
