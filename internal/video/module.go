// Package video hosts the absorbed vihi-video-service domain inside the
// content-service binary. It preserves the original service's behavior:
// its own database (vihi_video_db, via VIDEO_DB_*), Redis cache, S3/R2
// upload-session handling, NATS publishers (processing/status/subtitle
// subjects), the account-deletion consumer (exact durable name and saga
// service_name), media-token issuance, and its own auth interceptor.
package video

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"github.com/jmoiron/sqlx"
	"github.com/redis/go-redis/v9"

	"git.xsenth.com/neosenth/vihi-content-service/internal/readiness"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/accountdeletion"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/client"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/config"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/handler"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/middleware"
	natspkg "git.xsenth.com/neosenth/vihi-content-service/internal/video/pkg/nats"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/pkg/s3"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/repository"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video/service"

	"git.xsenth.com/neosenth/vihi-gen-go/video/v1/videov1connect"
)

// ReflectionServiceNames lists the proto services the video domain exposes,
// matching the names the standalone service registered for gRPC reflection.
var ReflectionServiceNames = []string{
	"video.v1.VideoService",
}

// Module owns the video domain's resources inside the merged process.
type Module struct {
	db             *sqlx.DB
	redisClient    *redis.Client
	natsPublisher  *natspkg.Publisher
	deletionWorker *accountdeletion.Worker
	deletionOK     bool
}

// Setup loads the video domain configuration, opens its own database pool,
// connects Redis/S3/NATS, and mounts the video connect handlers (with the
// video auth interceptor) on mux. The account-deletion consumer is only
// CONSTRUCTED here; it starts in StartConsumers, once the merged binary's
// HTTP listener is accepting connections.
func Setup(appCtx context.Context, mux *http.ServeMux) (*Module, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}

	m := &Module{}

	// Own database pool (vihi_video_db).
	db, err := sqlx.Connect("postgres", cfg.GetDatabaseURL())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(cfg.Database.MaxOpenConns)
	db.SetMaxIdleConns(cfg.Database.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.Database.ConnMaxLifetime)
	m.db = db
	slog.Info("video domain: connected to database")

	// Redis client (standalone or sentinel), warn-only on ping like before.
	if cfg.Redis.Mode == "sentinel" {
		failoverOpts := &redis.FailoverOptions{
			MasterName:    cfg.Redis.MasterName,
			SentinelAddrs: cfg.Redis.SentinelAddrs,
			Password:      cfg.Redis.Password,
			DB:            cfg.Redis.DB,
		}
		if cfg.Redis.SentinelPassword != "" {
			failoverOpts.SentinelPassword = cfg.Redis.SentinelPassword
		}
		m.redisClient = redis.NewFailoverClient(failoverOpts)
		slog.Info("video domain: initialized Redis client in sentinel mode",
			"master", cfg.Redis.MasterName,
			"sentinels", cfg.Redis.SentinelAddrs)
	} else {
		m.redisClient = redis.NewClient(&redis.Options{
			Addr:     cfg.GetRedisAddr(),
			Password: cfg.Redis.Password,
			DB:       cfg.Redis.DB,
		})
		slog.Info("video domain: initialized Redis client in standalone mode", "addr", cfg.GetRedisAddr())
	}
	if err := m.redisClient.Ping(context.Background()).Err(); err != nil {
		slog.Warn("video domain: failed to connect to Redis, continuing without caching", "error", err)
	} else {
		slog.Info("video domain: connected to Redis")
	}

	// S3 client for upload sessions and media objects.
	s3Client, err := s3.NewClient(s3.ClientConfig{
		Endpoint:         cfg.S3.Endpoint,
		Region:           cfg.S3.Region,
		AccessKeyID:      cfg.S3.AccessKeyID,
		SecretAccessKey:  cfg.S3.SecretAccessKey,
		MediaBucket:      cfg.S3.MediaBucket,
		VideoInputBucket: cfg.S3.VideoInputBucket,
		UsePathStyle:     cfg.S3.UsePathStyle,
		UploadExpiry:     cfg.S3.UploadExpiry,
		MultipartSize:    cfg.S3.MultipartSize,
	})
	if err != nil {
		m.Close()
		return nil, err
	}
	slog.Info("video domain: initialized S3 client")

	// NATS publisher for video processing/status/subtitle subjects.
	natsPublisher, err := natspkg.NewPublisher(natspkg.PublisherConfig{
		Servers:           cfg.NATS.Servers,
		AuthToken:         cfg.NATS.AuthToken,
		ProcessingSubject: cfg.NATS.ProcessingSubject,
		StatusSubject:     cfg.NATS.StatusSubject,
		SubtitleSubject:   cfg.NATS.SubtitleSubject,
		WriteTimeout:      cfg.NATS.WriteTimeout,
		RequiredAcks:      cfg.NATS.RequiredAcks,
	})
	if err != nil {
		m.Close()
		return nil, err
	}
	m.natsPublisher = natsPublisher
	slog.Info("video domain: initialized NATS publisher")

	// Content client: defaults to this same process (self) unless
	// CONTENT_SERVICE_URL is set explicitly.
	contentClient := client.NewContentClient(client.ContentClientConfig{
		BaseURL:     cfg.ContentService.URL,
		Timeout:     cfg.ContentService.Timeout,
		ServiceName: cfg.Service.ServiceName,
	})
	slog.Info("video domain: initialized Content Service client", "url", cfg.ContentService.URL)

	// Repositories.
	videoRepo := repository.NewVideoRepository(db)
	videoFileRepo := repository.NewVideoFileRepository(db)
	captionTrackRepo := repository.NewCaptionTrackRepository(db)
	uploadSessionRepo := repository.NewUploadSessionRepository(db)
	soundRepo := repository.NewSoundRepository(db)

	// Domain service.
	videoService := service.NewVideoService(
		service.Config{
			MaxVideoSize:      cfg.Service.MaxVideoSize,
			MaxThumbnailSize:  cfg.Service.MaxThumbnailSize,
			DefaultPageSize:   cfg.Service.DefaultPageSize,
			MaxPageSize:       cfg.Service.MaxPageSize,
			TrendingSoundsMin: cfg.Service.TrendingSoundsMin,
			RedisKeyPrefix:    cfg.Redis.KeyPrefix,
			MediaAuthSecret:   cfg.Service.MediaAuthSecret,
			MediaCDNDomain:    cfg.Service.MediaCDNDomain,
			MediaCookieDomain: cfg.Service.MediaCookieDomain,
		},
		s3Client,
		natsPublisher,
		m.redisClient,
		contentClient,
		videoRepo,
		videoFileRepo,
		captionTrackRepo,
		uploadSessionRepo,
		soundRepo,
	)

	// Account deletion consumer keeps its exact durable name
	// (vihi-video-service-account-deletion) and saga service_name ("video").
	// Constructed here, started in StartConsumers (post-listen).
	m.deletionWorker = accountdeletion.NewWorker(db, s3Client, cfg.NATS.Servers, cfg.NATS.AuthToken, cfg.NATS.UserEventSubject)

	// Handlers with the video domain's own auth interceptor.
	videoHandler := handler.NewVideoServiceHandler(videoService)
	internalVideoHandler := handler.NewInternalVideoServiceHandler(videoService)
	interceptors := connect.WithInterceptors(
		middleware.NewAuthInterceptor(cfg),
	)

	path, h := videov1connect.NewVideoServiceHandler(videoHandler, interceptors)
	mux.Handle(path, h)
	internalPath, internalH := videov1connect.NewInternalVideoServiceHandler(internalVideoHandler, interceptors)
	mux.Handle(internalPath, internalH)

	return m, nil
}

// StartConsumers starts the video domain's NATS consumers. It must only be
// called once the merged binary's HTTP listener is accepting connections
// (uniform post-listen consumer start across all absorbed domains).
func (m *Module) StartConsumers(ctx context.Context) {
	if m.deletionWorker != nil {
		if err := m.deletionWorker.Start(ctx); err != nil {
			slog.Warn("video domain: account deletion worker disabled", "error", err)
		} else {
			m.deletionOK = true
			slog.Info("video domain: account deletion worker started")
		}
	}
}

// StopConsumers stops the video domain's NATS consumers. Idempotent; called
// BEFORE the HTTP server drains on shutdown.
func (m *Module) StopConsumers() {
	if m.deletionWorker != nil && m.deletionOK {
		m.deletionWorker.Stop()
		m.deletionOK = false
	}
}

// ReadyChecks returns readiness probes for the video domain's dependencies.
// The database is a HARD check (shared fate inside the one binary); Redis is
// a SOFT check: the domain only loses caching without it, so an outage (or a
// nil/disabled client) reports degraded but never blocks readiness.
func (m *Module) ReadyChecks(ctx context.Context) []readiness.Check {
	checks := make([]readiness.Check, 0, 2)
	dbCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	checks = append(checks, readiness.Check{Name: "video-database", Err: m.db.PingContext(dbCtx)})
	cancel()
	redisCheck := readiness.Check{Name: "video-redis", Soft: true}
	if m.redisClient == nil {
		redisCheck.Err = readiness.ErrRedisUnavailable
	} else {
		redisCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		redisCheck.Err = m.redisClient.Ping(redisCtx).Err()
		cancel()
	}
	return append(checks, redisCheck)
}

// Close tears down the video domain's resources (consumers first, then
// connections/pools).
func (m *Module) Close() {
	m.StopConsumers()
	if m.natsPublisher != nil {
		m.natsPublisher.Close()
	}
	if m.redisClient != nil {
		_ = m.redisClient.Close()
	}
	if m.db != nil {
		_ = m.db.Close()
	}
}
