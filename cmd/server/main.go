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
	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"github.com/neosenth/vihi-content-service/internal/accountdeletion"
	"github.com/neosenth/vihi-content-service/internal/client"
	"github.com/neosenth/vihi-content-service/internal/config"
	"github.com/neosenth/vihi-content-service/internal/events"
	"github.com/neosenth/vihi-content-service/internal/handler"
	"github.com/neosenth/vihi-content-service/internal/middleware"
	"github.com/neosenth/vihi-content-service/internal/repository"
	"github.com/neosenth/vihi-content-service/internal/service"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	// Open, not Connect: sqlx.Connect dials immediately, and on scale-to-zero that
	// means every bot that cold-starts the container wakes Postgres before anyone
	// has asked for data. database/sql pools lazily, so the first real query
	// dials. Connectivity is still proven before traffic shifts -- the
	// vihi-migrate job runs against this same database on every deploy.
	// See LAZY_DB_PLAN.md.
	db, err := sqlx.Open("postgres", cfg.Database.DSN())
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

	if cfg.Service.EnableReflection {
		reflector := grpcreflect.NewStaticReflector(handler.ContentServiceName, handler.InternalContentServiceName)
		mux.Handle(grpcreflect.NewHandlerV1(reflector))
		mux.Handle(grpcreflect.NewHandlerV1Alpha(reflector))
	}

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	})
	mux.HandleFunc("/ready", func(w http.ResponseWriter, r *http.Request) {
		checks := []readinessCheck{
			readyCheck("database", pingReady(r.Context(), db.PingContext)),
		}
		writeReadiness(w, checks)
	})

	server := &http.Server{
		Addr:              fmt.Sprintf("%s:%d", cfg.Service.Host, cfg.Service.Port),
		Handler:           h2c.NewHandler(mux, &http2.Server{}),
		ReadHeaderTimeout: 30 * time.Second,
		ReadTimeout:       0,
		WriteTimeout:      0,
		IdleTimeout:       30 * time.Minute,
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

type readinessCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type readinessResponse struct {
	Status string           `json:"status"`
	Checks []readinessCheck `json:"checks"`
}

func readyCheck(name string, fn func() error) readinessCheck {
	if err := fn(); err != nil {
		return readinessCheck{Name: name, Status: "fail", Detail: err.Error()}
	}
	return readinessCheck{Name: name, Status: "ok"}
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

func writeReadiness(w http.ResponseWriter, checks []readinessCheck) {
	status := http.StatusOK
	body := readinessResponse{Status: "ok", Checks: checks}
	for _, check := range checks {
		if check.Status != "ok" {
			status = http.StatusServiceUnavailable
			body.Status = "fail"
			break
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
