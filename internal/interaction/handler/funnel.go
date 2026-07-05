package handler

import (
	"context"
	"time"

	"connectrpc.com/connect"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/pkg/errutil"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/service"

	interactionv1 "git.xsenth.com/neosenth/vihi-gen-go/interaction/v1"
)

// TrackFunnelEvent records an anonymous guest-funnel event keyed by device_id.
// PUBLIC: the gateway strips identity here, so no user is ever attached.
func (h *InteractionServiceHandler) TrackFunnelEvent(
	ctx context.Context,
	req *connect.Request[interactionv1.TrackFunnelEventRequest],
) (*connect.Response[interactionv1.TrackFunnelEventResponse], error) {
	in := service.TrackFunnelEventInput{
		DeviceID:   req.Msg.GetDeviceId(),
		EventName:  req.Msg.GetEventName(),
		SessionID:  req.Msg.GetSessionId(),
		Properties: req.Msg.GetProperties(),
	}
	if occurredAt := req.Msg.GetOccurredAt(); occurredAt > 0 {
		in.ClientTimestamp = time.UnixMilli(occurredAt)
	}
	if err := h.svc.TrackFunnelEvent(ctx, in); err != nil {
		return nil, errutil.ToConnectError(err)
	}
	return connect.NewResponse(&interactionv1.TrackFunnelEventResponse{Success: true}), nil
}

// LinkGuestDevice stitches the authenticated caller to a guest device_id.
// AUTHED: the user identity comes from the gateway-set context.
func (h *InteractionServiceHandler) LinkGuestDevice(
	ctx context.Context,
	req *connect.Request[interactionv1.LinkGuestDeviceRequest],
) (*connect.Response[interactionv1.LinkGuestDeviceResponse], error) {
	userID, err := getUserIDFromContext(ctx)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}
	if err := h.svc.LinkGuestDevice(ctx, req.Msg.GetDeviceId(), userID); err != nil {
		return nil, errutil.ToConnectError(err)
	}
	return connect.NewResponse(&interactionv1.LinkGuestDeviceResponse{Success: true}), nil
}

// GetGuestFunnel aggregates the guest funnel for the admin console. Internal-only.
func (h *InternalInteractionServiceHandler) GetGuestFunnel(
	ctx context.Context,
	req *connect.Request[interactionv1.GetGuestFunnelRequest],
) (*connect.Response[interactionv1.GetGuestFunnelResponse], error) {
	var from, to time.Time
	if v := req.Msg.GetFromUnix(); v > 0 {
		from = time.Unix(v, 0)
	}
	if v := req.Msg.GetToUnix(); v > 0 {
		to = time.Unix(v, 0)
	}

	report, fromUsed, toUsed, err := h.svc.GetGuestFunnel(ctx, from, to)
	if err != nil {
		return nil, errutil.ToConnectError(err)
	}

	stages := make([]*interactionv1.GuestFunnelStage, len(report.Stages))
	for i, st := range report.Stages {
		stages[i] = &interactionv1.GuestFunnelStage{
			EventName:     st.EventName,
			EventCount:    st.EventCount,
			UniqueDevices: st.UniqueDevices,
		}
	}

	return connect.NewResponse(&interactionv1.GetGuestFunnelResponse{
		Stages:           stages,
		TotalDevices:     report.TotalDevices,
		ConvertedDevices: report.ConvertedDevices,
		WindowFromUnix:   fromUsed.Unix(),
		WindowToUnix:     toUsed.Unix(),
	}), nil
}
