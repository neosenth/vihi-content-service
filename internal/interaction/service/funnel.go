package service

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/pkg/errutil"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/repository"
)

// defaultFunnelWindow is the look-back used when the admin query omits a range.
const defaultFunnelWindow = 7 * 24 * time.Hour

// TrackFunnelEventInput is the validated input for an anonymous funnel event.
type TrackFunnelEventInput struct {
	DeviceID        string
	EventName       string
	SessionID       string
	Properties      map[string]string
	ClientTimestamp time.Time
}

// TrackFunnelEvent persists one anonymous guest-funnel event. No identity is
// ever associated on this path — the public RPC is identity-stripped.
func (s *InteractionService) TrackFunnelEvent(ctx context.Context, in TrackFunnelEventInput) error {
	deviceID := strings.TrimSpace(in.DeviceID)
	eventName := strings.TrimSpace(in.EventName)
	if deviceID == "" || eventName == "" {
		return errutil.NewInvalidArgumentError("device_id and event_name are required")
	}
	return s.funnelRepo.InsertEvent(ctx, &repository.FunnelEvent{
		DeviceID:        deviceID,
		EventName:       eventName,
		SessionID:       strings.TrimSpace(in.SessionID),
		Properties:      in.Properties,
		ClientTimestamp: in.ClientTimestamp,
	})
}

// LinkGuestDevice stitches an authenticated user to the guest device they came
// from. Called at signup/login; first conversion wins.
func (s *InteractionService) LinkGuestDevice(ctx context.Context, deviceID string, userID uuid.UUID) error {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return errutil.NewInvalidArgumentError("device_id is required")
	}
	if userID == uuid.Nil {
		return errutil.ErrUnauthorized
	}
	return s.funnelRepo.LinkDevice(ctx, deviceID, userID)
}

// GetGuestFunnel aggregates the funnel over the given window, defaulting an
// open range to the last 7 days. Returns the report plus the window actually
// used (so the caller can echo it back).
func (s *InteractionService) GetGuestFunnel(ctx context.Context, from, to time.Time) (*repository.GuestFunnelReport, time.Time, time.Time, error) {
	if to.IsZero() {
		to = time.Now()
	}
	if from.IsZero() {
		from = to.Add(-defaultFunnelWindow)
	}
	report, err := s.funnelRepo.GetGuestFunnel(ctx, from, to)
	if err != nil {
		return nil, from, to, err
	}
	return report, from, to, nil
}
