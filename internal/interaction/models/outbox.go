package models

import (
	"time"

	"github.com/google/uuid"
)

const (
	OutboxStatusPending    = "pending"
	OutboxStatusLeased     = "leased"
	OutboxStatusDispatched = "dispatched"
	OutboxStatusDeadLetter = "dead_letter"
)

type InteractionEventLog struct {
	ID          uuid.UUID  `db:"id"`
	EventType   string     `db:"event_type"`
	ContentID   uuid.UUID  `db:"content_id"`
	UserID      *uuid.UUID `db:"user_id"`
	AggregateID *uuid.UUID `db:"aggregate_id"`
	Payload     JSONMap    `db:"payload"`
	CreatedAt   time.Time  `db:"created_at"`
}

type InteractionOutboxEvent struct {
	ID                 uuid.UUID  `db:"id"`
	InteractionEventID uuid.UUID  `db:"interaction_event_id"`
	Subject            string     `db:"subject"`
	MessageKey         string     `db:"message_key"`
	IdempotencyKey     string     `db:"idempotency_key"`
	Payload            JSONMap    `db:"payload"`
	Status             string     `db:"status"`
	AttemptCount       int        `db:"attempt_count"`
	AvailableAt        time.Time  `db:"available_at"`
	LeaseOwner         *string    `db:"lease_owner"`
	LeaseExpiresAt     *time.Time `db:"lease_expires_at"`
	LastError          *string    `db:"last_error"`
	CreatedAt          time.Time  `db:"created_at"`
	UpdatedAt          time.Time  `db:"updated_at"`
	DispatchedAt       *time.Time `db:"dispatched_at"`
}
