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
	"github.com/nats-io/nats.go"

	s3storage "git.xsenth.com/neosenth/vihi-content-service/internal/video/pkg/s3"
)

const (
	eventTypePurgeRequested   = "vihi.user.account_deletion.purge_requested"
	eventTypeCleanupCompleted = "vihi.user.account_deletion.cleanup_completed"
	serviceName               = "video"
	userEventsStream          = "USER_CHAT_EVENTS"
)

type Worker struct {
	db      *sqlx.DB
	storage *s3storage.Client
	servers []string
	token   string
	subject string
	durable string
	nc      *nats.Conn
	sub     *nats.Subscription
}

func NewWorker(db *sqlx.DB, storage *s3storage.Client, servers []string, token, subject string) *Worker {
	return &Worker{
		db:      db,
		storage: storage,
		servers: servers,
		token:   token,
		subject: subject,
		durable: "vihi-video-service-account-deletion",
	}
}

func (w *Worker) Start(ctx context.Context) error {
	if w == nil || w.db == nil || len(w.servers) == 0 || strings.TrimSpace(w.token) == "" || strings.TrimSpace(w.subject) == "" {
		return nil
	}
	nc, err := nats.Connect(strings.Join(w.servers, ","), nats.Token(w.token), nats.Name("vihi-video-service-account-deletion"))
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
				slog.Error("account deletion video cleanup failed", "error", err)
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

type objectRef struct {
	Bucket string `db:"bucket"`
	Key    string `db:"key"`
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
	if err := w.cleanupVideos(ctx, userID); err != nil {
		return err
	}
	return publishCleanupCompleted(ctx, js, w.subject, userID, jobID)
}

func (w *Worker) cleanupVideos(ctx context.Context, userID uuid.UUID) error {
	objects, err := w.collectObjects(ctx, userID)
	if err != nil {
		return err
	}
	if err := w.deleteObjects(ctx, objects); err != nil {
		return err
	}

	tx, err := w.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		UPDATE processing_tasks
		SET status = 'cancelled',
		    error_message = 'account deleted',
		    completed_at = COALESCE(completed_at, NOW()),
		    updated_at = NOW()
		WHERE job_id IN (SELECT id FROM processing_jobs WHERE user_id = $1)
		  AND status NOT IN ('completed', 'failed', 'cancelled')
	`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE processing_jobs
		SET status = 'cancelled',
		    error_message = 'account deleted',
		    completed_at = COALESCE(completed_at, NOW()),
		    updated_at = NOW()
		WHERE user_id = $1
		  AND status NOT IN ('completed', 'failed', 'cancelled')
	`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE sounds
		SET original_video_id = NULL,
		    cover_url = NULL,
		    updated_at = NOW()
		WHERE original_video_id IN (SELECT id FROM videos WHERE user_id = $1)
	`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM upload_sessions
		WHERE video_id IN (SELECT id FROM videos WHERE user_id = $1)
	`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM caption_tracks
		WHERE video_id IN (SELECT id FROM videos WHERE user_id = $1)
	`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM video_files
		WHERE video_id IN (SELECT id FROM videos WHERE user_id = $1)
	`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM video_stats
		WHERE video_id IN (SELECT id FROM videos WHERE user_id = $1)
	`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE videos
		SET status = 'deleted',
		    duration_ms = NULL,
		    sound_id = NULL,
		    sound_start_ms = 0,
		    view_count = 0,
		    like_count = 0,
		    comment_count = 0,
		    share_count = 0,
		    save_count = 0,
		    metadata = metadata || '{"account_deleted": true}'::jsonb,
		    content_hash = NULL,
		    published_at = NULL,
		    deleted_at = COALESCE(deleted_at, NOW()),
		    updated_at = NOW()
		WHERE user_id = $1
	`, userID); err != nil {
		return err
	}
	return tx.Commit()
}

func (w *Worker) collectObjects(ctx context.Context, userID uuid.UUID) ([]objectRef, error) {
	var objects []objectRef
	query := `
		SELECT s3_bucket AS bucket, s3_key AS key FROM video_files WHERE video_id IN (SELECT id FROM videos WHERE user_id = $1)
		UNION
		SELECT s3_bucket AS bucket, s3_key AS key FROM caption_tracks WHERE video_id IN (SELECT id FROM videos WHERE user_id = $1)
		UNION
		SELECT s3_bucket AS bucket, s3_key AS key FROM upload_sessions WHERE video_id IN (SELECT id FROM videos WHERE user_id = $1)
		UNION
		SELECT source_bucket AS bucket, source_key AS key FROM processing_jobs WHERE user_id = $1
		UNION
		SELECT output_bucket AS bucket, output_key AS key
		FROM processing_tasks
		WHERE job_id IN (SELECT id FROM processing_jobs WHERE user_id = $1)
		  AND output_bucket IS NOT NULL AND output_key IS NOT NULL
	`
	if err := w.db.SelectContext(ctx, &objects, query, userID); err != nil {
		return nil, err
	}
	return objects, nil
}

func (w *Worker) deleteObjects(ctx context.Context, objects []objectRef) error {
	if w.storage == nil || len(objects) == 0 {
		return nil
	}
	grouped := make(map[string][]string)
	for _, object := range objects {
		if strings.TrimSpace(object.Bucket) == "" || strings.TrimSpace(object.Key) == "" {
			continue
		}
		grouped[object.Bucket] = append(grouped[object.Bucket], object.Key)
	}
	for bucket, keys := range grouped {
		for start := 0; start < len(keys); start += 1000 {
			end := start + 1000
			if end > len(keys) {
				end = len(keys)
			}
			if err := w.storage.DeleteObjects(ctx, bucket, keys[start:end]); err != nil {
				return fmt.Errorf("delete video objects bucket=%s: %w", bucket, err)
			}
		}
	}
	return nil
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
		Source:      "/services/video-service",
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
