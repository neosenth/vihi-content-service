// Package feed hosts the absorbed vihi-feed-service domain (which itself
// already absorbed the search domain as its internal/search lane) inside the
// content-service binary. It preserves the original service's behavior: its
// own database (vihi_feed_db, via FEED_DB_*), its Redis keyspace
// (FEED_REDIS_KEY_PREFIX, connection shared via REDIS_*), the feed-ml client,
// the four feed-service-group NATS consumers plus both account-deletion
// participants (exact durable names and saga service_names), and the feed and
// search lanes' own auth/rate-limit interceptor chains. It serves
// feed.v1.FeedService, feed.v1.InternalFeedService and
// search.v1.SearchService on the merged mux.
package feed

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/expfmt"
	"github.com/redis/go-redis/v9"

	"git.xsenth.com/neosenth/vihi-content-service/internal/feed/accountdeletion"
	"git.xsenth.com/neosenth/vihi-content-service/internal/feed/cache"
	"git.xsenth.com/neosenth/vihi-content-service/internal/feed/config"
	"git.xsenth.com/neosenth/vihi-content-service/internal/feed/consumer"
	"git.xsenth.com/neosenth/vihi-content-service/internal/feed/contentclient"
	"git.xsenth.com/neosenth/vihi-content-service/internal/feed/handler"
	"git.xsenth.com/neosenth/vihi-content-service/internal/feed/interactionclient"
	"git.xsenth.com/neosenth/vihi-content-service/internal/feed/localizationclient"
	"git.xsenth.com/neosenth/vihi-content-service/internal/feed/middleware"
	"git.xsenth.com/neosenth/vihi-content-service/internal/feed/mlclient"
	"git.xsenth.com/neosenth/vihi-content-service/internal/feed/observability"
	"git.xsenth.com/neosenth/vihi-content-service/internal/feed/ratelimit"
	"git.xsenth.com/neosenth/vihi-content-service/internal/feed/repository"
	searchaccountdeletion "git.xsenth.com/neosenth/vihi-content-service/internal/feed/search/accountdeletion"
	searchaggregator "git.xsenth.com/neosenth/vihi-content-service/internal/feed/search/aggregator"
	searchcache "git.xsenth.com/neosenth/vihi-content-service/internal/feed/search/cache"
	searchapiclient "git.xsenth.com/neosenth/vihi-content-service/internal/feed/search/client"
	searchconfig "git.xsenth.com/neosenth/vihi-content-service/internal/feed/search/config"
	searchhandler "git.xsenth.com/neosenth/vihi-content-service/internal/feed/search/handler"
	searchmiddleware "git.xsenth.com/neosenth/vihi-content-service/internal/feed/search/middleware"
	searchobservability "git.xsenth.com/neosenth/vihi-content-service/internal/feed/search/observability"
	searchservice "git.xsenth.com/neosenth/vihi-content-service/internal/feed/search/service"
	"git.xsenth.com/neosenth/vihi-content-service/internal/feed/searchclient"
	"git.xsenth.com/neosenth/vihi-content-service/internal/feed/service"
	"git.xsenth.com/neosenth/vihi-content-service/internal/feed/userclient"
	"git.xsenth.com/neosenth/vihi-content-service/internal/readiness"
	"git.xsenth.com/neosenth/vihi-gen-go/feed/v1/feedv1connect"
	"git.xsenth.com/neosenth/vihi-gen-go/search/v1/searchv1connect"
)

// ReflectionServiceNames lists the proto services the feed domain exposes
// (its own two services plus the embedded search lane), matching the names
// the standalone feed-service registered for gRPC reflection.
var ReflectionServiceNames = []string{
	feedv1connect.FeedServiceName,
	feedv1connect.InternalFeedServiceName,
	searchv1connect.SearchServiceName,
}

// Module owns the feed domain's resources inside the merged process.
type Module struct {
	cfg                  *config.Config
	db                   *sqlx.DB
	redisClient          *redis.Client
	feedService          *service.FeedService
	eventsConsumer       *consumer.EventsConsumer
	eventsStarted        bool
	deletionWorker       *accountdeletion.Worker
	deletionOK           bool
	searchDeletionWorker *searchaccountdeletion.Worker
	searchDeletionOK     bool
	backfillCancel       context.CancelFunc
}

// Setup loads the feed domain configuration, opens its own database pool,
// connects its Redis client, wires the embedded search lane, and mounts the
// feed + search connect handlers (each with its own interceptor chain) on
// mux. The NATS events consumers, both account-deletion workers and the
// projection backfill are only CONSTRUCTED here; they start in StartConsumers,
// once the merged binary's HTTP listener is accepting connections — they call
// this same process's endpoints over loopback (content/interaction clients),
// so consuming events before the server listens would fail those calls.
func Setup(appCtx context.Context, mux *http.ServeMux) (*Module, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}

	m := &Module{cfg: cfg}

	// Own database pool (vihi_feed_db).
	db, err := connectDB(cfg.Database)
	if err != nil {
		return nil, err
	}
	m.db = db
	log.Println("feed domain: connected to database")

	// Redis client (standalone or sentinel). Redis stays a SOFT dependency
	// for cache and rate limiting, exactly like the standalone service.
	m.redisClient = connectRedis(cfg.Redis)

	pingCtx, pingCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer pingCancel()
	// Redis health is tracked on both lanes' gauges: the feed gauge
	// (feed_soft_dependency_healthy) and the search lane's gauge
	// (search_soft_dependency_healthy), matching the standalone binary.
	if m.redisClient != nil {
		if err := m.redisClient.Ping(pingCtx).Err(); err != nil {
			log.Printf("feed domain: WARNING: Redis unavailable, continuing in degraded mode: %v", err)
			observability.SetSoftDependencyHealthy("redis", false)
			searchobservability.SetSoftDependencyHealthy("redis", false)
		} else {
			log.Println("feed domain: connected to Redis")
			observability.SetSoftDependencyHealthy("redis", true)
			searchobservability.SetSoftDependencyHealthy("redis", true)
		}
	}

	// Repositories.
	feedRepo := repository.NewFeedRepository(db)
	locationRepo := repository.NewLocationRepository(db)
	contentScoreRepo := repository.NewContentScoreRepository(db)

	// Cache (feed keyspace: FEED_REDIS_KEY_PREFIX).
	feedCache := cache.NewFeedCache(m.redisClient, cfg.Redis.KeyPrefix)

	// ML client (FEED_ML_* moves as-is; FEED_ML_HOST keeps pointing at the
	// feed-ml Service DNS — ML behavior is unchanged by the merge).
	mlClient := mlclient.NewClient(&cfg.FeedML)

	// Interaction client for is_liked / is_bookmarked. In the merged binary
	// INTERACTION_SERVICE_URL defaults to this same process.
	var interactionClient *interactionclient.Client
	if cfg.Interaction.Enabled && cfg.Interaction.ServiceURL != "" {
		interactionClient = interactionclient.NewClient(cfg.Interaction.ServiceURL, nil)
		log.Println("feed domain: interaction service enabled for feed enrichment")
	}

	// Content client (InternalContentService), likewise defaulting to self.
	var contentClient *contentclient.Client
	if cfg.Content.ServiceURL != "" {
		contentClient = contentclient.NewClient(cfg.Content.ServiceURL, cfg.Content.Timeout)
		log.Println("feed domain: content service (InternalContentService) enabled for feed identity and discovery")
	}

	// NATS events consumers (durable base feed-service-group over the
	// interaction/content/user/video subjects, exact standalone names).
	// Constructed here (this connects and subscribes); message consumption
	// starts in StartConsumers (post-listen): the consumer resolves content
	// over the loopback content client.
	m.eventsConsumer = consumer.NewEventsConsumer(&cfg.NATS, contentScoreRepo, contentClient, feedRepo, feedCache)

	// Account deletion participant keeps its exact durable name
	// (vihi-feed-service-account-deletion-cleanup) and saga service_name
	// ("feed"). Constructed here, started in StartConsumers.
	m.deletionWorker = accountdeletion.NewWorker(db, feedCache, cfg.NATS.Servers, cfg.NATS.AuthToken, cfg.NATS.SubjectUserEvents)

	// User client for following feed (InternalUserService.GetFollowing).
	var feedUserClient *userclient.Client
	if cfg.User.ServiceURL != "" {
		feedUserClient = userclient.NewClient(cfg.User.ServiceURL, cfg.User.Timeout)
		log.Println("feed domain: user service (InternalUserService) enabled for following feed")
	}

	// Discover trending searches loop back into the embedded search lane by
	// default (SEARCH_SERVICE_URL defaults to this binary's own base URL).
	var discoverSearchClient *searchclient.Client
	if cfg.Search.DiscoverEnabled {
		discoverSearchClient = searchclient.NewClient(cfg.Search.ServiceURL, cfg.Search.Timeout)
		log.Printf("feed domain: search service enabled for discover trending searches (url=%s)", cfg.Search.ServiceURL)
	} else {
		log.Println("feed domain: discover trending searches disabled (SEARCH_DISCOVER_ENABLED=false)")
	}

	var localizationClient *localizationclient.Client
	if cfg.Localization.ServiceURL != "" {
		localizationClient = localizationclient.NewClient(cfg.Localization.ServiceURL, cfg.Localization.Timeout)
		log.Println("feed domain: localization service enabled for feed text resolution")
	}

	// Domain service.
	feedService := service.NewFeedService(
		feedRepo,
		locationRepo,
		contentScoreRepo,
		feedCache,
		mlClient,
		interactionClient,
		cfg.Interaction.Enabled,
		contentClient,
		feedUserClient,
		discoverSearchClient,
		&cfg.Feed,
		&cfg.FeedML,
	)
	// Projection backfill calls the loopback content/interaction clients
	// immediately on start, so it too starts in StartConsumers (post-listen).
	m.feedService = feedService

	// Handlers.
	feedHandler := handler.NewFeedHandler(feedService, feedUserClient, localizationClient)
	internalFeedHandler := handler.NewInternalFeedServiceHandler(feedService)

	// ---------------------------------------------------------------------
	// Embedded search lane (formerly vihi-search-service, absorbed by the
	// feed domain before this merge). Serves search.v1.SearchService from
	// this binary. Shares the feed Redis client (same endpoint/DB; search
	// keeps its own SEARCH_REDIS_KEY_PREFIX) and the feed NATS settings for
	// its account-deletion cleanup consumer.
	// ---------------------------------------------------------------------
	searchCfg, err := searchconfig.Load(cfg.SelfBaseURL())
	if err != nil {
		m.Close()
		return nil, fmt.Errorf("load search configuration: %w", err)
	}

	searchUserClient := searchapiclient.NewUserClient(searchapiclient.UserClientConfig{
		BaseURL: searchCfg.UserService.URL,
		Timeout: searchCfg.UserService.Timeout,
	})
	// Content/hashtag discovery loops back into this process by default
	// (FEED_SERVICE_URL defaults to SelfBaseURL, i.e. this merged mux).
	searchFeedClient := searchapiclient.NewFeedClient(searchapiclient.FeedClientConfig{
		BaseURL: searchCfg.FeedService.URL,
		Timeout: searchCfg.FeedService.Timeout,
	})
	searchInteractionClient := searchapiclient.NewInteractionClient(searchapiclient.InteractionClientConfig{
		BaseURL:     searchCfg.InteractionService.URL,
		Timeout:     searchCfg.InteractionService.Timeout,
		ServiceName: searchCfg.Service.ServiceName,
	})
	log.Printf("feed domain: search lane clients initialized (feed=%s user=%s interaction=%s)",
		searchCfg.FeedService.URL, searchCfg.UserService.URL, searchCfg.InteractionService.URL)

	var searchResultCache *searchcache.RedisCache
	var searchAutocomplete *searchservice.AutocompleteService
	if m.redisClient != nil {
		if searchCfg.Cache.Enabled {
			searchResultCache = searchcache.NewRedisCache(m.redisClient, searchCfg.Redis.KeyPrefix)
		}
		searchAutocomplete = searchservice.NewAutocompleteService(m.redisClient, searchCfg.Redis.KeyPrefix)
	}

	// Search lane's account-deletion participant keeps its exact durable
	// name (vihi-search-service-account-deletion) and saga service_name
	// ("search"). Constructed here, started in StartConsumers.
	m.searchDeletionWorker = searchaccountdeletion.NewWorker(
		m.redisClient,
		searchCfg.Redis.KeyPrefix,
		cfg.NATS.Servers,
		cfg.NATS.AuthToken,
		cfg.NATS.SubjectUserEvents,
	)

	searchSvc := searchservice.NewSearchService(
		searchUserClient,
		searchFeedClient,
		searchaggregator.NewResultAggregator(searchservice.CalculateSimilarity),
		searchResultCache,
		searchAutocomplete,
		searchservice.NewFuzzyMatcher(),
		searchservice.NewPersonalizer(searchUserClient, searchInteractionClient),
		searchCfg,
	)
	searchHandler := searchhandler.NewSearchHandler(searchSvc)

	// The search lane keeps its own interceptor chain (auth semantics and
	// rate-limit buckets are search-specific).
	searchInterceptors := connect.WithInterceptors(
		searchmiddleware.NewAuthInterceptor(searchCfg),
		searchmiddleware.NewRateLimitInterceptor(searchCfg, ratelimit.NewRedisLimiter(m.redisClient, searchCfg.Service.RateLimitKeyPrefix)),
	)

	// Feed lane interceptors (feed auth + feed rate-limit buckets).
	interceptors := connect.WithInterceptors(
		middleware.AuthInterceptor(cfg),
		middleware.NewRateLimitInterceptor(cfg, ratelimit.NewRedisLimiter(m.redisClient, cfg.RateLimit.KeyPrefix)),
	)

	path, connectHandler := feedv1connect.NewFeedServiceHandler(feedHandler, interceptors)
	internalPath, internalConnectHandler := feedv1connect.NewInternalFeedServiceHandler(internalFeedHandler, interceptors)
	searchPath, searchConnectHandler := searchv1connect.NewSearchServiceHandler(searchHandler, searchInterceptors)
	mux.Handle(path, connectHandler)
	mux.Handle(internalPath, internalConnectHandler)
	mux.Handle(searchPath, searchConnectHandler)

	return m, nil
}

// StartConsumers starts the feed domain's NATS consumers and background
// workers: the events consumer, both account-deletion participants (feed +
// search lane) and the projection backfill. It must only be called once the
// merged binary's HTTP listener is accepting connections — the events
// consumer and backfill call this same process's endpoints over loopback.
func (m *Module) StartConsumers(ctx context.Context) {
	if m.eventsConsumer != nil {
		m.eventsConsumer.Start()
		m.eventsStarted = true
	}

	if m.deletionWorker != nil {
		if err := m.deletionWorker.Start(ctx); err != nil {
			log.Printf("feed domain: account deletion worker disabled: %v", err)
		} else {
			m.deletionOK = true
			log.Println("feed domain: account deletion worker started")
		}
	}

	if m.searchDeletionWorker != nil {
		if err := m.searchDeletionWorker.Start(ctx); err != nil {
			log.Printf("feed domain: account deletion search cleanup worker disabled: %v", err)
		} else {
			m.searchDeletionOK = true
			log.Println("feed domain: account deletion search cleanup worker started")
		}
	}

	if m.cfg.Feed.ProjectionBackfillEnabled && m.feedService != nil {
		backfillCtx, backfillCancel := context.WithCancel(ctx)
		m.backfillCancel = backfillCancel
		go m.feedService.RunProjectionBackfill(backfillCtx, m.cfg.Feed.ProjectionBackfillInterval, m.cfg.Feed.ProjectionBackfillBatchSize)
		log.Printf(
			"feed domain: projection backfill enabled (interval=%s batch_size=%d)",
			m.cfg.Feed.ProjectionBackfillInterval,
			m.cfg.Feed.ProjectionBackfillBatchSize,
		)
	}
}

// StopConsumers stops the feed domain's NATS consumers and background
// workers. Idempotent; called BEFORE the HTTP server drains on shutdown.
func (m *Module) StopConsumers() {
	if m.backfillCancel != nil {
		m.backfillCancel()
		m.backfillCancel = nil
	}
	if m.eventsConsumer != nil && m.eventsStarted {
		_ = m.eventsConsumer.Stop()
		m.eventsStarted = false
	}
	if m.deletionWorker != nil && m.deletionOK {
		m.deletionWorker.Stop()
		m.deletionOK = false
	}
	if m.searchDeletionWorker != nil && m.searchDeletionOK {
		m.searchDeletionWorker.Stop()
		m.searchDeletionOK = false
	}
}

// ReadyChecks returns readiness probes for the feed domain's dependencies.
// The database is a HARD check (shared fate inside the one binary); Redis is
// SOFT: the domain only degrades caching/rate-limiting without it, matching
// the standalone service's /ready semantics. The soft check also refreshes
// both lanes' soft-dependency gauges, as the standalone /ready handler did.
func (m *Module) ReadyChecks(ctx context.Context) []readiness.Check {
	checks := make([]readiness.Check, 0, 2)
	dbCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	checks = append(checks, readiness.Check{Name: "feed-database", Err: m.db.PingContext(dbCtx)})
	cancel()
	if m.cfg.RateLimit.Enabled || m.cfg.Redis.KeyPrefix != "" {
		redisCheck := readiness.Check{Name: "feed-redis", Soft: true}
		if m.redisClient == nil {
			redisCheck.Err = readiness.ErrRedisUnavailable
		} else {
			redisCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			redisCheck.Err = m.redisClient.Ping(redisCtx).Err()
			cancel()
		}
		healthy := redisCheck.Err == nil
		observability.SetSoftDependencyHealthy("redis", healthy)
		searchobservability.SetSoftDependencyHealthy("redis", healthy)
		checks = append(checks, redisCheck)
	}
	return checks
}

// MetricsExposition exposes the feed + search lanes' Prometheus metrics
// (feed_*, search_*, plus the process/go collectors of the default registry)
// as a plain-text exposition for the merged binary's combined /metrics
// endpoint. The standalone feed-service served promhttp.Handler(), i.e. the
// default registry, which is exactly what is rendered here.
func (m *Module) MetricsExposition() func(io.Writer) {
	return func(w io.Writer) {
		mfs, err := prometheus.DefaultGatherer.Gather()
		if err != nil {
			fmt.Fprintf(w, "# feed domain metrics gather error: %v\n", err)
			return
		}
		for _, mf := range mfs {
			if _, err := expfmt.MetricFamilyToText(w, mf); err != nil {
				return
			}
		}
	}
}

// Close tears down the feed domain's resources (consumers first, then
// connections/pools). The events consumer's NATS connection is closed here
// even when StartConsumers never ran (its Stop is idempotent and Setup's
// failure path calls Close before returning).
func (m *Module) Close() {
	m.StopConsumers()
	if m.eventsConsumer != nil {
		_ = m.eventsConsumer.Stop()
	}
	if m.redisClient != nil {
		_ = m.redisClient.Close()
	}
	if m.db != nil {
		_ = m.db.Close()
	}
}

// connectDB opens the feed domain's own database pool (FEED_DB_*).
func connectDB(cfg config.DatabaseConfig) (*sqlx.DB, error) {
	db, err := sqlx.Connect("postgres", cfg.DSN())
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetMaxIdleConns(cfg.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	db.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)

	// Verify connection
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	return db, nil
}

// connectRedis builds the feed domain's Redis client (standalone or
// sentinel), byte-for-byte the standalone binary's connectRedis.
func connectRedis(cfg config.RedisConfig) *redis.Client {
	if cfg.Mode == "sentinel" {
		failoverOpts := &redis.FailoverOptions{
			MasterName:    cfg.MasterName,
			SentinelAddrs: cfg.SentinelAddrs,
			Password:      cfg.Password,
			DB:            cfg.DB,
			PoolSize:      cfg.PoolSize,
			MinIdleConns:  cfg.MinIdleConns,
		}
		if cfg.SentinelPassword != "" {
			failoverOpts.SentinelPassword = cfg.SentinelPassword
		}
		return redis.NewFailoverClient(failoverOpts)
	}

	return redis.NewClient(&redis.Options{
		Addr:         cfg.GetAddr(),
		Password:     cfg.Password,
		DB:           cfg.DB,
		PoolSize:     cfg.PoolSize,
		MinIdleConns: cfg.MinIdleConns,
	})
}
