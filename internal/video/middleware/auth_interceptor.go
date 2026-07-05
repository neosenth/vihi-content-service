package middleware

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"

	"git.xsenth.com/neosenth/vihi-content-service/internal/video/config"
)

// Headers set by the gateway after JWT validation
const (
	HeaderUserID        = "X-User-ID"
	HeaderAuthenticated = "X-Authenticated"
)

// Headers for service-to-service communication
const (
	HeaderServiceName = "X-Service-Name" // Name of the calling service
)

// AuthInterceptor extracts authentication information from requests
type AuthInterceptor struct {
	cfg *config.Config
}

// NewAuthInterceptor creates a new auth interceptor
func NewAuthInterceptor(cfg *config.Config) *AuthInterceptor {
	return &AuthInterceptor{cfg: cfg}
}

// WrapUnary implements connect.Interceptor for unary RPCs
func (i *AuthInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		procedure := req.Spec().Procedure

		// Check if this is an internal-only endpoint (service-to-service only)
		if i.cfg.Service.InternalEndpoints[procedure] {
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
			userID := req.Header().Get(HeaderUserID)
			authenticated := req.Header().Get(HeaderAuthenticated)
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

		// All other endpoints require user authentication via gateway
		// Extract user ID from header (set by gateway after token validation)
		userID := req.Header().Get(HeaderUserID)
		if userID != "" {
			ctx = context.WithValue(ctx, "user_id", userID)
		}

		// Extract other useful headers
		if sessionID := req.Header().Get("X-Session-ID"); sessionID != "" {
			ctx = context.WithValue(ctx, "session_id", sessionID)
		}

		if deviceID := req.Header().Get("X-Device-ID"); deviceID != "" {
			ctx = context.WithValue(ctx, "device_id", deviceID)
		}

		return next(ctx, req)
	}
}

// WrapStreamingClient implements connect.Interceptor for streaming client RPCs
func (i *AuthInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

// WrapStreamingHandler implements connect.Interceptor for streaming handler RPCs
func (i *AuthInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		// Extract user ID from header
		userID := conn.RequestHeader().Get("X-User-ID")
		if userID != "" {
			ctx = context.WithValue(ctx, "user_id", userID)
		}

		return next(ctx, conn)
	}
}

// LoggingInterceptor logs RPC requests and responses
type LoggingInterceptor struct {
	logger Logger
}

// Logger interface for logging
type Logger interface {
	Info(msg string, fields ...interface{})
	Error(msg string, fields ...interface{})
}

// NewLoggingInterceptor creates a new logging interceptor
func NewLoggingInterceptor(logger Logger) *LoggingInterceptor {
	return &LoggingInterceptor{logger: logger}
}

// WrapUnary implements connect.Interceptor for unary RPCs
func (i *LoggingInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		procedure := req.Spec().Procedure

		// Skip logging for health checks
		if strings.Contains(procedure, "Health") {
			return next(ctx, req)
		}

		i.logger.Info("RPC request",
			"procedure", procedure,
			"user_id", ctx.Value("user_id"),
		)

		resp, err := next(ctx, req)

		if err != nil {
			i.logger.Error("RPC error",
				"procedure", procedure,
				"error", err.Error(),
			)
		}

		return resp, err
	}
}

// WrapStreamingClient implements connect.Interceptor
func (i *LoggingInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

// WrapStreamingHandler implements connect.Interceptor
func (i *LoggingInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

// RecoveryInterceptor recovers from panics in handlers
type RecoveryInterceptor struct {
	logger Logger
}

// NewRecoveryInterceptor creates a new recovery interceptor
func NewRecoveryInterceptor(logger Logger) *RecoveryInterceptor {
	return &RecoveryInterceptor{logger: logger}
}

// WrapUnary implements connect.Interceptor for unary RPCs
func (i *RecoveryInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (resp connect.AnyResponse, err error) {
		defer func() {
			if r := recover(); r != nil {
				i.logger.Error("panic recovered",
					"procedure", req.Spec().Procedure,
					"panic", r,
				)
				err = connect.NewError(connect.CodeInternal, nil)
			}
		}()

		return next(ctx, req)
	}
}

// WrapStreamingClient implements connect.Interceptor
func (i *RecoveryInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

// WrapStreamingHandler implements connect.Interceptor
func (i *RecoveryInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) (err error) {
		defer func() {
			if r := recover(); r != nil {
				i.logger.Error("panic recovered in stream",
					"panic", r,
				)
				err = connect.NewError(connect.CodeInternal, nil)
			}
		}()

		return next(ctx, conn)
	}
}
