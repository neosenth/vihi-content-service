// Package interaction hosts the absorbed vihi-interaction-service domain
// inside the content-service binary. It preserves the original service's
// behavior: its own database (vihi_interaction_db, via INTERACTION_DB_*, 16
// tables incl. interaction_outbox_events), Redis-backed rate limiting and
// caching, the engagement-events NATS publisher, the interaction outbox
// dispatcher (same polling loop), the account-deletion consumer (exact
// durable name and saga service_name "interaction"), guest-funnel reporting,
// reports, and its own auth interceptor.
package interaction

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"github.com/jmoiron/sqlx"
	"github.com/redis/go-redis/v9"

	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/accountdeletion"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/client"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/config"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/handler"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/middleware"
	natspkg "git.xsenth.com/neosenth/vihi-content-service/internal/interaction/pkg/nats"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/repository"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction/service"
	"git.xsenth.com/neosenth/vihi-content-service/internal/readiness"

	"git.xsenth.com/neosenth/vihi-gen-go/interaction/v1/interactionv1connect"
)

// ReflectionServiceNames lists the proto services the interaction domain
// exposes, matching the names the standalone service registered for gRPC
// reflection.
var ReflectionServiceNames = []string{
	interactionv1connect.InteractionServiceName,
	interactionv1connect.InternalInteractionServiceName,
}

// Module owns the interaction domain's resources inside the merged process.
type Module struct {
	db               *sqlx.DB
	redisClient      *redis.Client
	natsPublisher    *natspkg.Publisher
	outboxDispatcher *service.InteractionOutboxDispatcher
	outboxStarted    bool
	deletionWorker   *accountdeletion.Worker
	deletionOK       bool
}

// Setup loads the interaction domain configuration, opens its own database
// pool, connects Redis/NATS, and mounts the interaction connect handlers
// (with the interaction auth interceptor) on mux. The outbox dispatcher and
// the account-deletion consumer are only CONSTRUCTED here; they start in
// StartConsumers, once the merged binary's HTTP listener is accepting
// connections.
func Setup(appCtx context.Context, mux *http.ServeMux) (*Module, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}

	m := &Module{}

	// Own database pool (vihi_interaction_db).
	db, err := sqlx.Connect("postgres", cfg.GetDatabaseURL())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(cfg.Database.MaxOpenConns)
	db.SetMaxIdleConns(cfg.Database.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.Database.ConnMaxLifetime)
	m.db = db
	slog.Info("interaction domain: connected to database")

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
		slog.Info("interaction domain: initialized Redis client in sentinel mode",
			"master", cfg.Redis.MasterName,
			"sentinels", cfg.Redis.SentinelAddrs)
	} else {
		m.redisClient = redis.NewClient(&redis.Options{
			Addr:     cfg.GetRedisAddr(),
			Password: cfg.Redis.Password,
			DB:       cfg.Redis.DB,
		})
		slog.Info("interaction domain: initialized Redis client in standalone mode", "addr", cfg.GetRedisAddr())
	}
	if err := m.redisClient.Ping(context.Background()).Err(); err != nil {
		slog.Warn("interaction domain: failed to connect to Redis, continuing without caching", "error", err)
	} else {
		slog.Info("interaction domain: connected to Redis")
	}

	// NATS publisher for engagement events.
	natsPublisher, err := natspkg.NewPublisher(natspkg.PublisherConfig{
		Servers:       cfg.NATS.Servers,
		AuthToken:     cfg.NATS.AuthToken,
		SubjectEvents: cfg.NATS.SubjectEvents,
		WriteTimeout:  cfg.NATS.WriteTimeout,
		RequiredAcks:  cfg.NATS.RequiredAcks,
	})
	if err != nil {
		m.Close()
		return nil, err
	}
	m.natsPublisher = natsPublisher
	slog.Info("interaction domain: initialized NATS publisher")

	// Repositories.
	likeRepo := repository.NewLikeRepository(db)
	commentRepo := repository.NewCommentRepository(db)
	shareRepo := repository.NewShareRepository(db)
	bookmarkRepo := repository.NewBookmarkRepository(db)
	viewRepo := repository.NewViewRepository(db)
	eventRepo := repository.NewEventRepository(db)
	eventLogRepo := repository.NewInteractionEventLogRepository(db)
	outboxRepo := repository.NewInteractionOutboxRepository(db)
	reportRepo := repository.NewReportRepository(db)
	statsRepo := repository.NewStatsRepository(db)
	flagsRepo := repository.NewInteractionFlagsRepository(db)

	// Domain service.
	interactionService := service.NewInteractionService(
		db,
		service.Config{
			MaxCommentLength:  cfg.Service.MaxCommentLength,
			ViewSessionWindow: cfg.Service.ViewSessionWindow,
			DefaultPageSize:   cfg.Service.DefaultPageSize,
			MaxPageSize:       cfg.Service.MaxPageSize,
			RedisKeyPrefix:    cfg.Redis.KeyPrefix,
			LikeRateLimit:     cfg.Service.LikeRateLimit,
			CommentRateLimit:  cfg.Service.CommentRateLimit,
		},
		m.redisClient,
		natsPublisher,
		likeRepo,
		commentRepo,
		shareRepo,
		bookmarkRepo,
		viewRepo,
		eventRepo,
		eventLogRepo,
		outboxRepo,
		reportRepo,
		statsRepo,
		flagsRepo,
	)

	// Outbox dispatcher keeps the exact polling loop of the standalone
	// service (interaction_outbox_events -> engagement events subject).
	// Constructed here, started in StartConsumers (post-listen).
	m.outboxDispatcher = service.NewInteractionOutboxDispatcher(outboxRepo, natsPublisher)

	// Account deletion consumer keeps its exact durable name
	// (vihi-interaction-service-account-deletion) and saga service_name
	// ("interaction"). Constructed here, started in StartConsumers.
	m.deletionWorker = accountdeletion.NewWorker(db, cfg.NATS.Servers, cfg.NATS.AuthToken, cfg.NATS.UserEventSubject)

	// User client for resolving likers and comment authors (GetContentLikes,
	// Comment.User).
	var userClient *client.UserClient
	if cfg.UserService.URL != "" {
		userClient = client.NewUserClient(cfg.UserService.URL, cfg.UserService.Timeout)
		slog.Info("interaction domain: user service client enabled for interaction resolution")
		interactionService.SetMentionResolver(userClient)
		interactionService.SetBlockResolver(userClient)
	}

	// Content client: defaults to this same process (self) unless
	// CONTENT_SERVICE_URL is set explicitly.
	contentClient := client.NewContentClient(cfg.ContentService.URL, cfg.ContentService.Timeout)
	interactionService.SetContentClient(contentClient)
	slog.Info("interaction domain: content service client enabled for canonical notification thumbnails",
		"url", cfg.ContentService.URL)

	// Handlers with the interaction domain's own auth interceptor.
	interactionHandler := handler.NewInteractionServiceHandler(interactionService, userClient)
	internalInteractionHandler := handler.NewInternalInteractionServiceHandler(interactionService)
	interceptors := connect.WithInterceptors(
		middleware.NewAuthInterceptor(cfg),
	)

	path, h := interactionv1connect.NewInteractionServiceHandler(interactionHandler, interceptors)
	mux.Handle(path, h)
	internalPath, internalH := interactionv1connect.NewInternalInteractionServiceHandler(internalInteractionHandler, interceptors)
	mux.Handle(internalPath, internalH)

	return m, nil
}

// StartConsumers starts the interaction domain's background workers (outbox
// dispatcher + account-deletion consumer). It must only be called once the
// merged binary's HTTP listener is accepting connections (uniform post-listen
// consumer start across all absorbed domains).
func (m *Module) StartConsumers(ctx context.Context) {
	if m.outboxDispatcher != nil {
		m.outboxDispatcher.Start()
		m.outboxStarted = true
	}
	if m.deletionWorker != nil {
		if err := m.deletionWorker.Start(ctx); err != nil {
			slog.Warn("interaction domain: account deletion worker disabled", "error", err)
		} else {
			m.deletionOK = true
			slog.Info("interaction domain: account deletion worker started")
		}
	}
}

// StopConsumers stops the interaction domain's background workers. Idempotent;
// called BEFORE the HTTP server drains on shutdown.
func (m *Module) StopConsumers() {
	if m.outboxDispatcher != nil && m.outboxStarted {
		m.outboxDispatcher.Stop()
		m.outboxStarted = false
	}
	if m.deletionWorker != nil && m.deletionOK {
		m.deletionWorker.Stop()
		m.deletionOK = false
	}
}

// ReadyChecks returns readiness probes for the interaction domain's
// dependencies. The database is a HARD check (shared fate inside the one
// binary); Redis is a SOFT check: the domain degrades to uncached
// counters/rate-limits without it, so an outage (or a nil/disabled client)
// reports degraded but never blocks readiness.
func (m *Module) ReadyChecks(ctx context.Context) []readiness.Check {
	checks := make([]readiness.Check, 0, 2)
	dbCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	checks = append(checks, readiness.Check{Name: "interaction-database", Err: m.db.PingContext(dbCtx)})
	cancel()
	redisCheck := readiness.Check{Name: "interaction-redis", Soft: true}
	if m.redisClient == nil {
		redisCheck.Err = readiness.ErrRedisUnavailable
	} else {
		redisCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		redisCheck.Err = m.redisClient.Ping(redisCtx).Err()
		cancel()
	}
	return append(checks, redisCheck)
}

// Close tears down the interaction domain's resources (consumers first, then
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
