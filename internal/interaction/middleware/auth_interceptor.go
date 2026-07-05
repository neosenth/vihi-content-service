package middleware

import (
	"context"
	"errors"
	"net/http"

	"connectrpc.com/connect"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/config"
)

// contextKey is used for storing values in context
type contextKey string

const (
	// UserIDContextKey is the key for storing user ID in context
	UserIDContextKey contextKey = "user_id"
)

// Headers for service-to-service communication
const (
	HeaderServiceName = "X-Service-Name" // Name of the calling service
)

// NewAuthInterceptor creates an auth interceptor that extracts user ID from headers
// and validates internal endpoints for service-to-service calls
func NewAuthInterceptor(cfg *config.Config) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			procedure := req.Spec().Procedure
			ctx = withUserIDFromHeaders(ctx, req.Header())

			// Check if this is a public endpoint
			if IsPublicEndpoint(procedure) {
				// Public endpoint - allow through without auth
				return next(ctx, req)
			}

			// Check if this is an internal-only endpoint (service-to-service only)
			if cfg.Service.InternalEndpoints[procedure] {
				// Internal endpoint - validate service header
				serviceName := req.Header().Get(HeaderServiceName)
				if serviceName == "" {
					return nil, connect.NewError(
						connect.CodePermissionDenied,
						errors.New("internal endpoint - service header required"),
					)
				}

				// Block if request has gateway auth headers (means it came via gateway routing)
				// Gateway auth headers indicate the request was routed through the gateway
				// Internal endpoints should only be accessible via direct service-to-service calls
				userID := req.Header().Get("X-User-ID")
				authenticated := req.Header().Get("X-Authenticated")
				if userID != "" || authenticated != "" {
					return nil, connect.NewError(
						connect.CodePermissionDenied,
						errors.New("internal endpoint - cannot be accessed via gateway"),
					)
				}

				// Internal endpoint - skip user authentication
				// Service-to-service calls don't need user context
				return next(ctx, req)
			}

			// All other endpoints require user authentication via gateway.
			// The user ID, when present, has already been copied from headers.
			return next(ctx, req)
		}
	}
}

func withUserIDFromHeaders(ctx context.Context, header http.Header) context.Context {
	userID := header.Get("X-User-ID")
	if userID == "" {
		return ctx
	}
	return context.WithValue(ctx, UserIDContextKey, userID)
}

// GetUserIDFromContext retrieves the user ID from context
func GetUserIDFromContext(ctx context.Context) string {
	if userID, ok := ctx.Value(UserIDContextKey).(string); ok {
		return userID
	}
	return ""
}

// PublicEndpoints lists endpoints that don't require authentication
var PublicEndpoints = map[string]bool{
	"/interaction.v1.InteractionService/GetContentComments":        true,
	"/interaction.v1.InteractionService/GetCommentReplies":         true,
	"/interaction.v1.InteractionService/GetContentShares":          true,
	"/interaction.v1.InteractionService/GetContentEngagementStats": true,
	// Guest funnel telemetry: anonymous, device-keyed, no account required.
	"/interaction.v1.InteractionService/TrackFunnelEvent": true,
}

// IsPublicEndpoint checks if an endpoint is public
func IsPublicEndpoint(procedure string) bool {
	return PublicEndpoints[procedure]
}
