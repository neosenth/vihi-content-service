package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/grpcreflect"
	"git.xsenth.com/neosenth/vihi-content-service/internal/accountdeletion"
	"git.xsenth.com/neosenth/vihi-content-service/internal/client"
	"git.xsenth.com/neosenth/vihi-content-service/internal/config"
	"git.xsenth.com/neosenth/vihi-content-service/internal/events"
	"git.xsenth.com/neosenth/vihi-content-service/internal/feed"
	"git.xsenth.com/neosenth/vihi-content-service/internal/handler"
	"git.xsenth.com/neosenth/vihi-content-service/internal/interaction"
	"git.xsenth.com/neosenth/vihi-content-service/internal/link"
	"git.xsenth.com/neosenth/vihi-content-service/internal/metrics"
	"git.xsenth.com/neosenth/vihi-content-service/internal/middleware"
	"git.xsenth.com/neosenth/vihi-content-service/internal/readiness"
	"git.xsenth.com/neosenth/vihi-content-service/internal/repository"
	"git.xsenth.com/neosenth/vihi-content-service/internal/service"
	"git.xsenth.com/neosenth/vihi-content-service/internal/video"
	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	db, err := sqlx.Connect("postgres", cfg.Database.DSN())
	if err != nil {
		log.Fatalf("connect db: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(cfg.Database.MaxOpenConns)
	db.SetMaxIdleConns(cfg.Database.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.Database.ConnMaxLifetime)

	repo := repository.NewContentRepository(db)
	outboxRepo := repository.NewContentOutboxRepository(db)
	userClient := client.NewUserClient(cfg.UserService.BaseURL, cfg.UserService.Timeout)
	localizationClient := client.NewLocalizationClient(cfg.LocalizationService.BaseURL, cfg.LocalizationService.Timeout)
	publisher, err := events.NewPublisher(cfg.NATS.Servers, cfg.NATS.AuthToken, cfg.NATS.SubjectEvents, cfg.NATS.SubjectLocalizationUpsert)
	if err != nil {
		log.Fatalf("create content event publisher: %v", err)
	}
	defer publisher.Close()
	// Content's own outbox dispatcher and account-deletion worker only talk to
	// the database and NATS (never back into this process), so they may start
	// before the HTTP listener, exactly like the standalone content-service.
	// They are still STOPPED before the HTTP drain on shutdown (see below).
	dispatcher := service.NewContentOutboxDispatcher(outboxRepo, publisher)
	dispatcher.Start()
	appCtx, appCancel := context.WithCancel(context.Background())
	defer appCancel()
	deletionWorker := accountdeletion.NewWorker(db, cfg.NATS.Servers, cfg.NATS.AuthToken, cfg.NATS.SubjectUserEvents, cfg.NATS.SubjectLocalizationDelete)
	deletionWorkerStarted := false
	if err := deletionWorker.Start(appCtx); err != nil {
		log.Printf("account deletion worker disabled: %v", err)
	} else {
		deletionWorkerStarted = true
		log.Println("account deletion worker started")
	}
	svc := service.NewContentService(repo, outboxRepo, userClient)
	h := handler.NewHandler(svc, localizationClient)
	interceptors := connect.WithInterceptors(
		middleware.NewAuthInterceptor(cfg),
	)

	mux := http.NewServeMux()
	contentPath, contentHandler := handler.NewContentServiceHandler(h, interceptors)
	internalPath, internalHandler := handler.NewInternalContentServiceHandler(h, interceptors)
	mux.Handle(contentPath, contentHandler)
	mux.Handle(internalPath, internalHandler)

	// Absorbed video domain: own config, own database pool, own auth
	// interceptor and NATS wiring, mounted on the same mux. Setup only wires
	// resources and handlers; consumers start after the listener (see
	// StartConsumers below), and modules are closed explicitly during the
	// ordered shutdown sequence at the bottom of main.
	videoModule, err := video.Setup(appCtx, mux)
	if err != nil {
		log.Fatalf("setup video domain: %v", err)
	}

	// Absorbed interaction domain: own config, own database pool, own auth
	// interceptor, outbox dispatcher and NATS wiring, mounted on the same mux.
	interactionModule, err := interaction.Setup(appCtx, mux)
	if err != nil {
		log.Fatalf("setup interaction domain: %v", err)
	}

	// Absorbed link domain (plain HTTP, no proto): own config, own database
	// pool, Redis preview cache and NATS wiring; its handler is mounted ONLY
	// on its actual route set (/s/, /v/, /u/, /api/short-links,
	// /.well-known/*, /stores/*, /public/*, /favicon.ico) — never as a "/"
	// fallback, so unmatched paths 404 and /metrics stays this process's own
	// combined handler below.
	linkModule, err := link.Setup(appCtx, mux)
	if err != nil {
		log.Fatalf("setup link domain: %v", err)
	}

	// Absorbed feed domain (which itself carries the absorbed search lane):
	// own config, own database pool (vihi_feed_db), own Redis keyspace, NATS
	// events consumers + two account-deletion participants, feed-ml client,
	// and its own feed/search interceptor chains, mounted on the same mux
	// (feed.v1.FeedService, feed.v1.InternalFeedService,
	// search.v1.SearchService).
	feedModule, err := feed.Setup(appCtx, mux)
	if err != nil {
		log.Fatalf("setup feed domain: %v", err)
	}

	modules := []interface {
		StartConsumers(context.Context)
		StopConsumers()
		Close()
	}{videoModule, interactionModule, linkModule, feedModule}

	// Single /metrics endpoint: content's own gauges (content_service_*)
	// plus every absorbed domain that exposes metrics (the link domain's
	// hand-rolled share_link_* exposition and the feed domain's Prometheus
	// feed_*/search_* metrics; video/interaction expose none).
	metricsRegistry := metrics.New()
	metricsRegistry.AddExposer(linkModule.MetricsExposition())
	metricsRegistry.AddExposer(feedModule.MetricsExposition())
	mux.Handle("/metrics", metricsRegistry)

	if cfg.Service.EnableReflection {
		reflectionNames := append(
			[]string{handler.ContentServiceName, handler.InternalContentServiceName},
			video.ReflectionServiceNames...,
		)
		reflectionNames = append(reflectionNames, interaction.ReflectionServiceNames...)
		reflectionNames = append(reflectionNames, feed.ReflectionServiceNames...)
		reflector := grpcreflect.NewStaticReflector(reflectionNames...)
		mux.Handle(grpcreflect.NewHandlerV1(reflector))
		mux.Handle(grpcreflect.NewHandlerV1Alpha(reflector))
	}

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	})
	mux.HandleFunc("/ready", func(w http.ResponseWriter, r *http.Request) {
		// Database checks are HARD (one binary, shared fate); every Redis
		// check the modules report is SOFT: degraded is logged + exported as
		// a gauge on /metrics but never fails readiness (mirroring how
		// feed-service treats Redis as a soft dependency).
		checks := []readiness.Check{
			{Name: "database", Err: pingReady(r.Context(), db.PingContext)()},
		}
		checks = append(checks, videoModule.ReadyChecks(r.Context())...)
		checks = append(checks, interactionModule.ReadyChecks(r.Context())...)
		checks = append(checks, linkModule.ReadyChecks(r.Context())...)
		checks = append(checks, feedModule.ReadyChecks(r.Context())...)
		for _, check := range checks {
			if !check.Soft {
				continue
			}
			degraded := check.Err != nil
			metricsRegistry.SetDegraded(check.Name, degraded)
			if degraded {
				log.Printf("readiness: soft dependency degraded (not failing /ready): %s: %v", check.Name, check.Err)
			}
		}
		result := readiness.Evaluate(checks)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(result.HTTPStatus)
		_ = json.NewEncoder(w).Encode(readinessResponse{Status: result.Status, Checks: result.Checks})
	})

	// Full timeout profile of the link domain's deployed standalone config
	// (this merged server now fronts PUBLIC vihi.now link traffic). Setting
	// WriteTimeout is safe: the content/video/interaction gen-go connect
	// handlers register unary RPCs only — no server/bidi streaming handlers
	// exist — so no long-lived response streams can be cut off.
	server := &http.Server{
		Addr:              fmt.Sprintf("%s:%d", cfg.Service.Host, cfg.Service.Port),
		Handler:           h2c.NewHandler(mux, &http2.Server{}),
		ReadTimeout:       cfg.Service.ReadTimeout,
		WriteTimeout:      cfg.Service.WriteTimeout,
		IdleTimeout:       cfg.Service.IdleTimeout,
		ReadHeaderTimeout: cfg.Service.ReadHeaderTimeout,
		MaxHeaderBytes:    cfg.Service.MaxHeaderBytes,
	}

	// Listen explicitly so the module consumers below only start once the
	// socket is accepting connections (mirrors vihi-user-service): the feed
	// domain's JetStream consumers and projection backfill call this same
	// binary's endpoints over loopback immediately, so consuming events before
	// the server listens would fail every in-process call.
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	go func() {
		log.Printf("vihi-content-service listening on %s", server.Addr)
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Fatalf("serve: %v", err)
		}
	}()

	// HTTP listener is accepting: start EVERY module's NATS consumers and
	// background workers. Only the feed domain's consumers/backfill actually
	// loop back into this process, but gating all module consumer-starts on
	// the listener keeps startup uniform. The dedicated workers context lets
	// them be cancelled BEFORE the HTTP server drains on shutdown.
	workersCtx, workersCancel := context.WithCancel(appCtx)
	defer workersCancel()
	for _, m := range modules {
		m.StartConsumers(workersCtx)
	}

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("shutting down: stopping consumers/workers before draining HTTP")

	// 1) Stop all consumers/workers FIRST (bounded), so no in-flight event
	//    handler issues loopback calls into a draining server (mirrors the
	//    user-service stop-workers-then-drain fix).
	workersCancel()
	dispatcher.Stop()
	if deletionWorkerStarted {
		deletionWorker.Stop()
	}
	for _, m := range modules {
		m.StopConsumers()
	}

	// 2) Drain the HTTP server.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		log.Printf("shutdown: %v", err)
	}

	// 3) Close module pools/connections (content's own db/publisher close via
	//    the defers at the top of main).
	for _, m := range modules {
		m.Close()
	}
}

type readinessResponse struct {
	Status string                  `json:"status"`
	Checks []readiness.CheckResult `json:"checks"`
}

func pingReady(ctx context.Context, fn func(context.Context) error) func() error {
	return func() error {
		readyCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		return fn(readyCtx)
	}
}

func checkHTTPDependency(ctx context.Context, baseURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/health", nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	return nil
}
