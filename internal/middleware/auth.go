package middleware

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"git.xsenth.com/neosenth/vihi-content-service/internal/config"
	"git.xsenth.com/neosenth/vihi-content-service/internal/models"
)

type contextKey string

const (
	userIDKey contextKey = "user_id"
)

const (
	HeaderUserID         = "X-User-ID"
	HeaderAuthenticated  = "X-Authenticated"
	HeaderServiceName    = "X-Service-Name"
	HeaderGeoSource      = "X-Geo-Source"
	HeaderGeoCity        = "X-Geo-City"
	HeaderGeoCountry     = "X-Geo-Country"
	HeaderGeoCountryCode = "X-Geo-Country-Code"
	HeaderGeoLatitude    = "X-Geo-Latitude"
	HeaderGeoLongitude   = "X-Geo-Longitude"
	GeoSourceIPCoarse    = "ip_coarse"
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

func TrustedGatewayPassiveRankGeo(header http.Header) *models.ContentLifecyclePassiveRankGeoPayload {
	if header == nil || !headersAreTrusted(header) {
		return nil
	}
	if !strings.EqualFold(strings.TrimSpace(header.Get(HeaderGeoSource)), GeoSourceIPCoarse) {
		return nil
	}
	lat, ok := parseGeoCoordinate(header.Get(HeaderGeoLatitude), -90, 90)
	if !ok {
		return nil
	}
	lng, ok := parseGeoCoordinate(header.Get(HeaderGeoLongitude), -180, 180)
	if !ok {
		return nil
	}
	return &models.ContentLifecyclePassiveRankGeoPayload{
		Latitude:    lat,
		Longitude:   lng,
		City:        strings.TrimSpace(header.Get(HeaderGeoCity)),
		Country:     strings.TrimSpace(header.Get(HeaderGeoCountry)),
		CountryCode: strings.TrimSpace(header.Get(HeaderGeoCountryCode)),
	}
}

func headersAreTrusted(header http.Header) bool {
	return strings.EqualFold(strings.TrimSpace(header.Get(HeaderAuthenticated)), "true") ||
		strings.TrimSpace(header.Get(HeaderServiceName)) != ""
}

func parseGeoCoordinate(raw string, minValue, maxValue float64) (float64, bool) {
	value, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || value < minValue || value > maxValue {
		return 0, false
	}
	return value, true
}
