package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/grpcreflect"
	"git.xsenth.com/neosenth/vihi-content-service/internal/client"
	"git.xsenth.com/neosenth/vihi-content-service/internal/config"
	"git.xsenth.com/neosenth/vihi-content-service/internal/events"
	"git.xsenth.com/neosenth/vihi-content-service/internal/handler"
	"git.xsenth.com/neosenth/vihi-content-service/internal/middleware"
	"git.xsenth.com/neosenth/vihi-content-service/internal/repository"
	"git.xsenth.com/neosenth/vihi-content-service/internal/service"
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
	jobClient := client.NewJobClient(cfg.JobService.BaseURL, 5*time.Second)
	userClient := client.NewUserClient(cfg.UserService.BaseURL, cfg.UserService.Timeout)
	publisher, err := events.NewPublisher(cfg.NATS.Servers, cfg.NATS.AuthToken, cfg.NATS.SubjectEvents)
	if err != nil {
		log.Fatalf("create content event publisher: %v", err)
	}
	defer publisher.Close()
	dispatcher := service.NewContentOutboxDispatcher(outboxRepo, publisher)
	dispatcher.Start()
	defer dispatcher.Stop()
	svc := service.NewContentService(repo, outboxRepo, jobClient, userClient)
	h := handler.NewHandler(svc)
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
		if err := db.PingContext(r.Context()); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("database not ready"))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("Ready"))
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
