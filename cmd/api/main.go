package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"task-management-service/internal/config"
	"task-management-service/internal/database"
	"task-management-service/internal/httpapi"
	"task-management-service/internal/repository"
	"task-management-service/internal/service"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	rootCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := database.OpenMySQL(rootCtx, cfg.MySQLDSN)
	if err != nil {
		logger.Error("mysql connection failed", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	redisClient, err := database.OpenRedis(rootCtx, cfg.RedisAddr, cfg.RedisPassword)
	if err != nil {
		logger.Error("redis connection failed", "error", err)
		os.Exit(1)
	}
	defer redisClient.Close()

	repo := repository.New(db)
	auth := service.NewAuth(repo, cfg.JWTSecret, cfg.JWTTTL)
	breaker := service.NewCircuitBreaker(3, cfg.BreakerTimeout)
	notifier := service.NewHTTPEmailNotifier(cfg.MockEmailURL, breaker)
	server := &http.Server{
		Addr: cfg.HTTPAddr, Handler: httpapi.New(repo, auth, redisClient, notifier).Router(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
	}

	go func() {
		logger.Info("http server started", "address", cfg.HTTPAddr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server failed", "error", err)
			stop()
		}
	}()
	<-rootCtx.Done()
	ctx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
	}
}
