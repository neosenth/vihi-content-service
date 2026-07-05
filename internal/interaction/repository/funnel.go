package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// FunnelRepository handles guest-funnel analytics persistence: the anonymous
// guest_funnel_events hypertable and the device_account_links stitch table.
type FunnelRepository struct {
	db *sqlx.DB
}

// NewFunnelRepository creates a new funnel repository.
func NewFunnelRepository(db *sqlx.DB) *FunnelRepository {
	return &FunnelRepository{db: db}
}

// FunnelEvent is one anonymous guest-funnel data point.
type FunnelEvent struct {
	DeviceID        string
	EventName       string
	SessionID       string
	Properties      map[string]string
	ClientTimestamp time.Time
}

// FunnelStageCount is a per-event-name aggregate over a time window.
type FunnelStageCount struct {
	EventName     string `db:"event_name"`
	EventCount    int64  `db:"event_count"`
	UniqueDevices int64  `db:"unique_devices"`
}

// GuestFunnelReport is the aggregated funnel for the admin console.
type GuestFunnelReport struct {
	Stages           []FunnelStageCount
	TotalDevices     int64
	ConvertedDevices int64
}

// InsertEvent appends one anonymous funnel event. device_id and event_name are
// required; user_id is never set on this path (the public RPC strips identity).
func (r *FunnelRepository) InsertEvent(ctx context.Context, e *FunnelEvent) error {
	propsJSON, err := json.Marshal(e.Properties)
	if err != nil {
		propsJSON = []byte("{}")
	}

	var clientTS interface{}
	if !e.ClientTimestamp.IsZero() {
		clientTS = e.ClientTimestamp
	}

	const query = `
		INSERT INTO guest_funnel_events (
			id, device_id, event_name, session_id, properties, client_timestamp, server_timestamp
		) VALUES ($1, $2, $3, $4, $5, $6, NOW())
	`
	if _, err := r.db.ExecContext(ctx, query,
		uuid.New(), e.DeviceID, e.EventName, e.SessionID, propsJSON, clientTS,
	); err != nil {
		return fmt.Errorf("failed to insert funnel event: %w", err)
	}
	return nil
}

// LinkDevice records the device->account stitch. First conversion wins, so a
// repeated link (or a device that re-signs-up as a different account) keeps the
// original linked_at — the funnel counts a device's first conversion.
func (r *FunnelRepository) LinkDevice(ctx context.Context, deviceID string, userID uuid.UUID) error {
	const query = `
		INSERT INTO device_account_links (device_id, user_id, linked_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (device_id) DO NOTHING
	`
	if _, err := r.db.ExecContext(ctx, query, deviceID, userID); err != nil {
		return fmt.Errorf("failed to link device to account: %w", err)
	}
	return nil
}

// GetGuestFunnel aggregates the funnel over [from, to): per-stage counts, total
// distinct devices with any activity, and distinct devices that converted.
func (r *FunnelRepository) GetGuestFunnel(ctx context.Context, from, to time.Time) (*GuestFunnelReport, error) {
	report := &GuestFunnelReport{Stages: []FunnelStageCount{}}

	const stagesQuery = `
		SELECT event_name,
		       COUNT(*) AS event_count,
		       COUNT(DISTINCT device_id) AS unique_devices
		FROM guest_funnel_events
		WHERE server_timestamp >= $1 AND server_timestamp < $2
		GROUP BY event_name
		ORDER BY unique_devices DESC, event_count DESC
	`
	if err := r.db.SelectContext(ctx, &report.Stages, stagesQuery, from, to); err != nil {
		return nil, fmt.Errorf("failed to aggregate funnel stages: %w", err)
	}

	const totalQuery = `
		SELECT COUNT(DISTINCT device_id)
		FROM guest_funnel_events
		WHERE server_timestamp >= $1 AND server_timestamp < $2
	`
	if err := r.db.GetContext(ctx, &report.TotalDevices, totalQuery, from, to); err != nil {
		return nil, fmt.Errorf("failed to count funnel devices: %w", err)
	}

	const convertedQuery = `
		SELECT COUNT(DISTINCT device_id)
		FROM device_account_links
		WHERE linked_at >= $1 AND linked_at < $2
	`
	if err := r.db.GetContext(ctx, &report.ConvertedDevices, convertedQuery, from, to); err != nil {
		return nil, fmt.Errorf("failed to count converted devices: %w", err)
	}

	return report, nil
}
