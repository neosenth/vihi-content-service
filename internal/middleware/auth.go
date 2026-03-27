package middleware

import (
	"context"
	"errors"
	"net/http"

	"connectrpc.com/connect"
	"git.xsenth.com/neosenth/vihi-content-service/internal/config"
)

type contextKey string

const (
	userIDKey contextKey = "user_id"
)

const (
	HeaderUserID        = "X-User-ID"
	HeaderAuthenticated = "X-Authenticated"
	HeaderServiceName   = "X-Service-Name"
)

func NewAuthInterceptor(cfg *config.Config) connect.Interceptor {
	return &authInterceptor{cfg: cfg}
}

type authInterceptor struct {
	cfg *config.Config
}

func (i *authInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		ctx, err := i.authenticate(ctx, req.Spec().Procedure, req.Header())
		if err != nil {
			return nil, err
		}
		return next(ctx, req)
	}
}

func (i *authInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (i *authInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		ctx, err := i.authenticate(ctx, conn.Spec().Procedure, conn.RequestHeader())
		if err != nil {
			return err
		}
		return next(ctx, conn)
	}
}

func (i *authInterceptor) authenticate(ctx context.Context, procedure string, header http.Header) (context.Context, error) {
	if i.cfg.Service.PublicEndpoints[procedure] {
		userID := header.Get(HeaderUserID)
		authenticated := header.Get(HeaderAuthenticated)
		if userID != "" && authenticated == "true" {
			return context.WithValue(ctx, userIDKey, userID), nil
		}
		return ctx, nil
	}

	if i.cfg.Service.InternalEndpoints[procedure] {
		if header.Get(HeaderServiceName) == "" {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("internal endpoint - service header required"))
		}
		if header.Get(HeaderUserID) != "" || header.Get(HeaderAuthenticated) != "" {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("internal endpoint - cannot be accessed via gateway"))
		}
		return ctx, nil
	}

	userID := header.Get(HeaderUserID)
	authenticated := header.Get(HeaderAuthenticated)
	if userID == "" || authenticated != "true" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}

	return context.WithValue(ctx, userIDKey, userID), nil
}

func MustGetUserID(ctx context.Context) string {
	userID, _ := ctx.Value(userIDKey).(string)
	return userID
}
