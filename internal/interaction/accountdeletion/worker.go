package accountdeletion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/nats-io/nats.go"
)

const (
	eventTypePurgeRequested   = "vihi.user.account_deletion.purge_requested"
	eventTypeCleanupCompleted = "vihi.user.account_deletion.cleanup_completed"
	serviceName               = "interaction"
	userEventsStream          = "USER_CHAT_EVENTS"
)

type Worker struct {
	db      *sqlx.DB
	servers []string
	token   string
	subject string
	durable string
	nc      *nats.Conn
	sub     *nats.Subscription
}

func NewWorker(db *sqlx.DB, servers []string, token, subject string) *Worker {
	return &Worker{
		db:      db,
		servers: servers,
		token:   token,
		subject: subject,
		durable: "vihi-interaction-service-account-deletion",
	}
}

func (w *Worker) Start(ctx context.Context) error {
	if w == nil || w.db == nil || len(w.servers) == 0 || strings.TrimSpace(w.token) == "" || strings.TrimSpace(w.subject) == "" {
		return nil
	}
	nc, err := nats.Connect(strings.Join(w.servers, ","), nats.Token(w.token), nats.Name("vihi-interaction-service-account-deletion"))
	if err != nil {
		return fmt.Errorf("connect nats: %w", err)
	}
	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		return fmt.Errorf("jetstream: %w", err)
	}
	sub, err := js.PullSubscribe(w.subject, w.durable, nats.BindStream(userEventsStream), nats.ManualAck())
	if err != nil {
		nc.Close()
		return fmt.Errorf("subscribe: %w", err)
	}
	w.nc = nc
	w.sub = sub
	go w.run(ctx, js)
	go func() {
		<-ctx.Done()
		w.Stop()
	}()
	return nil
}

func (w *Worker) Stop() {
	if w.sub != nil {
		_ = w.sub.Drain()
	}
	if w.nc != nil {
		w.nc.Close()
	}
}

func (w *Worker) run(ctx context.Context, js nats.JetStreamContext) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		fetchCtx, cancel := context.WithTimeout(ctx, time.Second)
		msgs, err := w.sub.Fetch(1, nats.Context(fetchCtx))
		cancel()
		if err != nil {
			if errors.Is(err, nats.ErrTimeout) || errors.Is(err, context.DeadlineExceeded) ||
				strings.Contains(err.Error(), "timeout") ||
				strings.Contains(err.Error(), "deadline exceeded") {
				continue
			}
			slog.Error("account deletion fetch failed", "error", err)
			time.Sleep(time.Second)
			continue
		}
		for _, msg := range msgs {
			done := make(chan struct{})
			go keepMessageInProgress(ctx, msg, done)
			err := w.handleMessage(ctx, js, msg)
			close(done)
			if err != nil {
				slog.Error("account deletion interaction cleanup failed", "error", err)
				_ = msg.Nak()
				continue
			}
			_ = msg.Ack()
		}
	}
}

func keepMessageInProgress(ctx context.Context, msg *nats.Msg, done <-chan struct{}) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-ticker.C:
			_ = msg.InProgress()
		}
	}
}

type cloudEvent struct {
	SpecVersion string          `json:"specversion"`
	Type        string          `json:"type"`
	Source      string          `json:"source"`
	ID          string          `json:"id"`
	Time        time.Time       `json:"time"`
	Data        json.RawMessage `json:"data"`
}

type deletionPayload struct {
	UserID        string `json:"user_id"`
	DeletionJobID string `json:"deletion_job_id"`
}

func (w *Worker) handleMessage(ctx context.Context, js nats.JetStreamContext, msg *nats.Msg) error {
	var envelope cloudEvent
	if err := json.Unmarshal(msg.Data, &envelope); err != nil {
		return fmt.Errorf("unmarshal cloudevent: %w", err)
	}
	if envelope.Type != eventTypePurgeRequested {
		return nil
	}
	var payload deletionPayload
	if err := json.Unmarshal(envelope.Data, &payload); err != nil {
		return fmt.Errorf("unmarshal deletion payload: %w", err)
	}
	userID, err := uuid.Parse(payload.UserID)
	if err != nil {
		return fmt.Errorf("parse user_id: %w", err)
	}
	jobID, err := uuid.Parse(payload.DeletionJobID)
	if err != nil {
		return fmt.Errorf("parse deletion_job_id: %w", err)
	}
	if err := w.cleanupInteractions(ctx, userID); err != nil {
		return err
	}
	return publishCleanupCompleted(ctx, js, w.subject, userID, jobID)
}

func (w *Worker) cleanupInteractions(ctx context.Context, userID uuid.UUID) error {
	tx, err := w.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var affected []uuid.UUID
	if err := tx.SelectContext(ctx, &affected, `
		SELECT DISTINCT content_id FROM content_likes WHERE user_id = $1
		UNION
		SELECT DISTINCT content_id FROM bookmarks WHERE user_id = $1
		UNION
		SELECT DISTINCT content_id FROM content_shares WHERE user_id = $1 OR recipient_user_id = $1
		UNION
		SELECT DISTINCT content_id FROM comments WHERE user_id = $1
	`, userID); err != nil {
		return err
	}

	statements := []string{
		`DELETE FROM content_likes WHERE user_id = $1`,
		`DELETE FROM bookmarks WHERE user_id = $1`,
		`DELETE FROM content_shares WHERE user_id = $1 OR recipient_user_id = $1`,
		`DELETE FROM comment_likes WHERE user_id = $1`,
		`DELETE FROM reports WHERE reporter_user_id = $1`,
		`DELETE FROM user_engagement_profiles WHERE user_id = $1`,
		`DELETE FROM user_content_interaction_flags WHERE user_id = $1`,
	}
	for _, stmt := range statements {
		if _, err := tx.ExecContext(ctx, stmt, userID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE comments
		SET content = '[deleted]',
		    is_deleted = TRUE,
		    is_pinned = FALSE,
		    is_creator_liked = FALSE,
		    deleted_at = COALESCE(deleted_at, NOW()),
		    updated_at = NOW()
		WHERE user_id = $1
	`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE content_views
		SET user_id = NULL,
		    session_id = 'deleted-account'
		WHERE user_id = $1
	`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE content_events
		SET user_id = NULL,
		    session_id = 'deleted-account',
		    metadata = COALESCE(metadata, '{}'::jsonb) - 'user_id'
		WHERE user_id = $1
	`, userID); err != nil {
		return err
	}
	if len(affected) > 0 {
		if _, err := tx.ExecContext(ctx, `
			UPDATE comments c
			SET like_count = (
			        SELECT COUNT(*) FROM comment_likes cl WHERE cl.comment_id = c.id
			    ),
			    reply_count = (
			        SELECT COUNT(*) FROM comments r WHERE r.parent_id = c.id AND r.is_deleted = FALSE
			    ),
			    updated_at = NOW()
			WHERE c.content_id = ANY($1)
		`, pq.Array(affected)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE content_engagement_stats s
			SET like_count = (SELECT COUNT(*) FROM content_likes l WHERE l.content_id = s.content_id),
			    comment_count = (SELECT COUNT(*) FROM comments c WHERE c.content_id = s.content_id AND c.is_deleted = FALSE),
			    share_count = (SELECT COUNT(*) FROM content_shares sh WHERE sh.content_id = s.content_id),
			    bookmark_count = (SELECT COUNT(*) FROM bookmarks b WHERE b.content_id = s.content_id),
			    updated_at = NOW()
			WHERE s.content_id = ANY($1)
		`, pq.Array(affected)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func publishCleanupCompleted(ctx context.Context, js nats.JetStreamContext, subject string, userID, jobID uuid.UUID) error {
	eventID := uuid.NewString()
	aggregateKey := "account_deletion:" + jobID.String()
	data, err := json.Marshal(map[string]any{
		"event_id":        eventID,
		"aggregate_key":   aggregateKey,
		"user_id":         userID.String(),
		"deletion_job_id": jobID.String(),
		"service_name":    serviceName,
		"completed_at":    time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return err
	}
	body, err := json.Marshal(cloudEvent{
		SpecVersion: "1.0",
		Type:        eventTypeCleanupCompleted,
		Source:      "/services/interaction-service",
		ID:          eventID,
		Time:        time.Now().UTC(),
		Data:        data,
	})
	if err != nil {
		return err
	}
	_, err = js.PublishMsg(&nats.Msg{
		Subject: subject,
		Data:    body,
		Header: nats.Header{
			"X-Message-Key": []string{aggregateKey},
			"Nats-Msg-Id":   []string{eventID},
		},
	}, nats.Context(ctx))
	return err
}
