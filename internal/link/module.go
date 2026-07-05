// Package link hosts the absorbed vihi-link-service domain inside the
// content-service binary. It is a PLAIN HTTP domain (no proto/Connect
// surface): share-link creation/resolution, share redirects, content/profile
// preview pages and the /.well-known app-association files served on
// vihi.now. It preserves the standalone service's behavior: its own database
// (vihi_share_link_db, via LINK_DB_*), the Redis preview cache (link-service
// key prefix), the share-events NATS publisher, the two cache-invalidation
// consumers (exact durables link-service-content-cache-invalidator /
// link-service-user-cache-invalidator), the account-deletion saga consumer
// (durable vihi-link-service-account-deletion, service_name "link_service"),
// and the content-tombstone cleanup consumer (durable
// vihi-link-service-content-tombstone-cleanup). Its FEED_SERVICE_URL and
// USER_SERVICE_URL clients keep their env names.
package link

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"git.xsenth.com/neosenth/vihi-content-service/internal/link/accountdeletion"
	"git.xsenth.com/neosenth/vihi-content-service/internal/link/config"
	"git.xsenth.com/neosenth/vihi-content-service/internal/link/events"
	"git.xsenth.com/neosenth/vihi-content-service/internal/link/feedclient"
	"git.xsenth.com/neosenth/vihi-content-service/internal/link/handler"
	"git.xsenth.com/neosenth/vihi-content-service/internal/link/metrics"
	"git.xsenth.com/neosenth/vihi-content-service/internal/link/previewcache"
	"git.xsenth.com/neosenth/vihi-content-service/internal/link/repository"
	"git.xsenth.com/neosenth/vihi-content-service/internal/link/userclient"
	"git.xsenth.com/neosenth/vihi-content-service/internal/readiness"
)

// Module owns the link domain's resources inside the merged process.
type Module struct {
	cfg                    *config.Config
	pool                   *pgxpool.Pool
	redisClient            redis.UniversalClient
	publisher              *events.Publisher
	contentInvalidations   *events.InvalidationConsumer
	userInvalidations      *events.InvalidationConsumer
	invalidationsStarted   bool
	deletionWorker         *accountdeletion.Worker
	deletionOK             bool
	contentTombstoneWorker *accountdeletion.ContentTombstoneWorker
	tombstoneOK            bool
	metrics                *metrics.Metrics
}

// routePatterns enumerates exactly the paths the standalone link service's
// handler served, so the link domain is mounted on its actual route set
// instead of being the fallback for every unmatched path. NOT registered
// here: "/" (owned by vihi-web at the gateway; unmatched paths must 404),
// "/health" and "/ready" (content's probe handlers) and "/metrics" (content's
// combined metrics handler, which includes the link exposition via
// MetricsExposition).
var routePatterns = []string{
	"/s/",               // GET share redirect
	"/v/",               // GET content preview page
	"/u/",               // GET profile preview page
	"/api/short-links",  // POST create short link
	"/api/short-links/", // GET /api/short-links/{code}/resolve
	"/.well-known/",     // assetlinks.json + apple-app-site-association
	"/well-known/",      // proxy-normalized variant the handler also accepts
	"/stores/",          // GET /stores/android + /stores/ios redirects
	"/public/",          // GET bundled public assets
	"/favicon.ico",      // GET favicon
}

// MountRoutes registers the link handler on its exact route set. The handler
// keeps doing its own method/path dispatch (including 404s for unknown
// sub-paths); anything outside these prefixes never reaches the link domain.
func MountRoutes(mux *http.ServeMux, h http.Handler) {
	for _, pattern := range routePatterns {
		mux.Handle(pattern, h)
	}
}

// Setup loads the link domain configuration, opens its own database pool
// (vihi_share_link_db), connects Redis/NATS, and mounts the link HTTP handler
// on its exact route set (/s/, /v/, /u/, /api/short-links, /.well-known/*,
// /stores/*, /public/*, /favicon.ico) — NOT as a "/" fallback, so unmatched
// paths 404 at the mux and /metrics, /health and /ready remain the content
// process's own handlers. The cache-invalidation consumers and the
// account-deletion/content-tombstone workers are only CONSTRUCTED here; they
// start in StartConsumers, once the merged binary's HTTP listener is
// accepting connections.
func Setup(appCtx context.Context, mux *http.ServeMux) (*Module, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("link config: %w", err)
	}

	m := &Module{cfg: cfg}

	// Own database pool (vihi_share_link_db).
	pool, err := connectDB(appCtx, cfg)
	if err != nil {
		return nil, fmt.Errorf("link database: %w", err)
	}
	m.pool = pool
	slog.Info("link domain: connected to database")

	// Redis preview cache (warn-only when unavailable, like the standalone
	// service: the domain degrades to uncached previews).
	m.redisClient = connectRedis(appCtx, cfg)
	var cache *previewcache.Cache
	if m.redisClient != nil {
		cache = previewcache.New(m.redisClient, cfg.Redis.KeyPrefix, cfg.Share.PreviewCacheTTL, cfg.Share.PreviewCacheStaleTTL)
		slog.Info("link domain: preview cache enabled", "key_prefix", cfg.Redis.KeyPrefix)
	}

	repo := repository.New(pool)
	var feedClient *feedclient.Client
	if cfg.Dependencies.FeedServiceURL != "" {
		feedClient = feedclient.New(cfg.Dependencies.FeedServiceURL, cfg.Dependencies.FeedServiceTimeout)
		feedClient.SetCircuitBreaker(cfg.Dependencies.FeedCircuitFailureThreshold, cfg.Dependencies.FeedCircuitCooldown)
	}
	var userClient *userclient.Client
	if cfg.Dependencies.UserServiceURL != "" {
		userClient = userclient.New(cfg.Dependencies.UserServiceURL, cfg.Dependencies.UserServiceTimeout)
	}

	// Share-events publisher (vihi.share.events.v1).
	m.publisher = events.NewPublisher(cfg.NATS.Servers, cfg.NATS.AuthToken, cfg.NATS.SubjectEvents)

	// Cache-invalidation consumers keep their exact durable names derived
	// from the "link-service" base: link-service-content-cache-invalidator
	// and link-service-user-cache-invalidator. Constructed here (this
	// connects and subscribes), started in StartConsumers (post-listen).
	m.contentInvalidations = events.NewInvalidationConsumer(cfg.NATS.Servers, cfg.NATS.AuthToken, cfg.NATS.SubjectContentEvents, cfg.NATS.Durable, cache)
	m.userInvalidations = events.NewInvalidationConsumer(cfg.NATS.Servers, cfg.NATS.AuthToken, cfg.NATS.SubjectUserEvents, cfg.NATS.Durable, cache)

	// Account-deletion saga consumer keeps durable
	// vihi-link-service-account-deletion and saga service_name "link_service".
	// Constructed here, started in StartConsumers.
	m.deletionWorker = accountdeletion.NewWorker(pool, cache, cfg.NATS.Servers, cfg.NATS.AuthToken, cfg.NATS.SubjectUserEvents)

	// Content-tombstone cleanup consumer keeps durable
	// vihi-link-service-content-tombstone-cleanup. Constructed here, started
	// in StartConsumers.
	m.contentTombstoneWorker = accountdeletion.NewContentTombstoneWorker(pool, cache, cfg.NATS.Servers, cfg.NATS.AuthToken, cfg.NATS.SubjectContentEvents)

	metricsCollector := metrics.New()
	m.metrics = metricsCollector
	h := handler.New(cfg, repo, feedClient, userClient, cache, m.publisher, metricsCollector)

	// The standalone service mounted this handler at "/"; inside the merged
	// binary it is mounted ONLY on its actual route set (see routePatterns),
	// so the link domain never becomes the fallback for unmatched paths:
	// those 404 at the mux, and /metrics, /health and /ready stay owned by
	// the content process.
	MountRoutes(mux, h)
	slog.Info("link domain: HTTP routes mounted", "base_url", cfg.Share.BaseURL, "routes", routePatterns)

	return m, nil
}

// StartConsumers starts the link domain's NATS consumers (cache invalidators,
// account-deletion saga participant, content-tombstone cleanup). It must only
// be called once the merged binary's HTTP listener is accepting connections
// (uniform post-listen consumer start across all absorbed domains).
func (m *Module) StartConsumers(ctx context.Context) {
	if m.contentInvalidations != nil {
		m.contentInvalidations.Start()
	}
	if m.userInvalidations != nil {
		m.userInvalidations.Start()
	}
	m.invalidationsStarted = true
	if m.deletionWorker != nil {
		if err := m.deletionWorker.Start(ctx); err != nil {
			slog.Warn("link domain: account deletion worker disabled", "error", err)
		} else {
			m.deletionOK = true
			slog.Info("link domain: account deletion worker started")
		}
	}
	if m.contentTombstoneWorker != nil {
		if err := m.contentTombstoneWorker.Start(ctx); err != nil {
			slog.Warn("link domain: content tombstone share-link cleanup worker disabled", "error", err)
		} else {
			m.tombstoneOK = true
			slog.Info("link domain: content tombstone share-link cleanup worker started")
		}
	}
}

// StopConsumers stops the link domain's NATS consumers. Idempotent; called
// BEFORE the HTTP server drains on shutdown.
func (m *Module) StopConsumers() {
	if m.invalidationsStarted {
		if m.contentInvalidations != nil {
			m.contentInvalidations.Stop()
		}
		if m.userInvalidations != nil {
			m.userInvalidations.Stop()
		}
		m.invalidationsStarted = false
	}
	if m.deletionWorker != nil && m.deletionOK {
		m.deletionWorker.Stop()
		m.deletionOK = false
	}
	if m.contentTombstoneWorker != nil && m.tombstoneOK {
		m.contentTombstoneWorker.Stop()
		m.tombstoneOK = false
	}
}

// MetricsExposition returns the link domain's plain-text metrics writer
// (share_link_*), for inclusion in the merged process's combined /metrics
// endpoint.
func (m *Module) MetricsExposition() func(w io.Writer) {
	return m.metrics.Expose
}

// ReadyChecks returns readiness probes for the link domain's dependencies.
// The database is a HARD check (shared fate inside the one binary); Redis is
// a SOFT check: the domain degrades to uncached previews without it, so an
// outage (or a nil client after the warn-only connect) reports degraded but
// never blocks readiness.
func (m *Module) ReadyChecks(ctx context.Context) []readiness.Check {
	checks := make([]readiness.Check, 0, 2)
	dbCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	checks = append(checks, readiness.Check{Name: "link-database", Err: m.pool.Ping(dbCtx)})
	cancel()
	if m.cfg.Redis.Mode == "sentinel" || strings.TrimSpace(m.cfg.Redis.Addr) != "" {
		redisCheck := readiness.Check{Name: "link-redis", Soft: true}
		if m.redisClient == nil {
			redisCheck.Err = readiness.ErrRedisUnavailable
		} else {
			redisCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			redisCheck.Err = m.redisClient.Ping(redisCtx).Err()
			cancel()
		}
		checks = append(checks, redisCheck)
	}
	return checks
}

// Close tears down the link domain's resources (consumers first, then
// connections/pools).
func (m *Module) Close() {
	m.StopConsumers()
	if m.publisher != nil {
		m.publisher.Close()
	}
	if m.redisClient != nil {
		_ = m.redisClient.Close()
	}
	if m.pool != nil {
		m.pool.Close()
	}
}

func connectDB(ctx context.Context, cfg *config.Config) (*pgxpool.Pool, error) {
	poolCfg, err := pgxpool.ParseConfig(cfg.Database.DSN())
	if err != nil {
		return nil, fmt.Errorf("parse db config: %w", err)
	}
	poolCfg.MaxConns = int32(cfg.Database.MaxOpenConns)
	poolCfg.MinConns = int32(cfg.Database.MaxIdleConns)
	poolCfg.MaxConnLifetime = cfg.Database.ConnMaxLifetime
	poolCfg.MaxConnIdleTime = cfg.Database.ConnMaxIdleTime
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("database ping: %w", err)
	}
	return pool, nil
}

func connectRedis(ctx context.Context, cfg *config.Config) redis.UniversalClient {
	var client redis.UniversalClient
	if cfg.Redis.Mode == "sentinel" {
		if len(cfg.Redis.SentinelAddrs) == 0 {
			return nil
		}
		failoverOpts := &redis.FailoverOptions{
			MasterName:    cfg.Redis.MasterName,
			SentinelAddrs: cfg.Redis.SentinelAddrs,
			Password:      cfg.Redis.Password,
			DB:            cfg.Redis.DB,
			PoolSize:      cfg.Redis.PoolSize,
			MinIdleConns:  cfg.Redis.MinIdleConns,
		}
		if cfg.Redis.SentinelPassword != "" {
			failoverOpts.SentinelPassword = cfg.Redis.SentinelPassword
		}
		client = redis.NewFailoverClient(failoverOpts)
	} else {
		if cfg.Redis.Addr == "" {
			return nil
		}
		client = redis.NewClient(&redis.Options{
			Addr:         cfg.Redis.Addr,
			Password:     cfg.Redis.Password,
			DB:           cfg.Redis.DB,
			PoolSize:     cfg.Redis.PoolSize,
			MinIdleConns: cfg.Redis.MinIdleConns,
		})
	}
	if err := client.Ping(ctx).Err(); err != nil {
		slog.Warn("link domain: redis unavailable; preview cache disabled", "error", err)
		_ = client.Close()
		return nil
	}
	return client
}
