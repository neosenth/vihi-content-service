package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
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
	dispatcher := service.NewContentOutboxDispatcher(outboxRepo, publisher)
	dispatcher.Start()
	defer dispatcher.Stop()
	appCtx, appCancel := context.WithCancel(context.Background())
	defer appCancel()
	deletionWorker := accountdeletion.NewWorker(db, cfg.NATS.Servers, cfg.NATS.AuthToken, cfg.NATS.SubjectUserEvents, cfg.NATS.SubjectLocalizationDelete)
	if err := deletionWorker.Start(appCtx); err != nil {
		log.Printf("account deletion worker disabled: %v", err)
	} else {
		defer deletionWorker.Stop()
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
	// interceptor and NATS wiring, mounted on the same mux.
	videoModule, err := video.Setup(appCtx, mux)
	if err != nil {
		log.Fatalf("setup video domain: %v", err)
	}
	defer videoModule.Close()

	// Absorbed interaction domain: own config, own database pool, own auth
	// interceptor, outbox dispatcher and NATS wiring, mounted on the same mux.
	interactionModule, err := interaction.Setup(appCtx, mux)
	if err != nil {
		log.Fatalf("setup interaction domain: %v", err)
	}
	defer interactionModule.Close()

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
	defer linkModule.Close()

	// Single /metrics endpoint: content's own gauges (content_service_*)
	// plus every absorbed domain that exposes metrics (currently only the
	// link domain's hand-rolled share_link_* exposition; video/interaction
	// expose none).
	metricsRegistry := metrics.New()
	metricsRegistry.AddExposer(linkModule.MetricsExposition())
	mux.Handle("/metrics", metricsRegistry)

	if cfg.Service.EnableReflection {
		reflectionNames := append(
			[]string{handler.ContentServiceName, handler.InternalContentServiceName},
			video.ReflectionServiceNames...,
		)
		reflectionNames = append(reflectionNames, interaction.ReflectionServiceNames...)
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

	go func() {
		log.Printf("vihi-content-service listening on %s", server.Addr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		log.Printf("shutdown: %v", err)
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
