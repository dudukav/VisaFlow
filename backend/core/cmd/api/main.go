package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	applicationpostgres "visaflow/backend/core/internal/application/postgres"
	"visaflow/backend/core/internal/config"
	"visaflow/backend/core/internal/identity"
	identitypostgres "visaflow/backend/core/internal/identity/postgres"
	"visaflow/backend/core/internal/platform/httpserver"
	"visaflow/backend/core/internal/platform/observability"
	"visaflow/backend/core/internal/platform/postgres"
	transporthttp "visaflow/backend/core/internal/transport/http"
)

func main() {
	bootstrapLogger := observability.NewLogger(
		config.LogConfig{Level: config.LogLevelInfo},
		os.Stderr,
	)

	cfg, err := config.Load()
	if err != nil {
		bootstrapLogger.Error("load configuration", slog.Any("error", err))
		os.Exit(1)
	}

	logger := observability.NewLogger(cfg.Log, os.Stdout)
	if err := run(cfg, logger); err != nil {
		logger.Error("API stopped with an error", slog.Any("error", err))
		os.Exit(1)
	}
}

func run(cfg config.Config, logger *slog.Logger) error {
	signalContext, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	dbContext, cancelDB := context.WithTimeout(signalContext, 5*time.Second)
	db, err := postgres.Open(dbContext, cfg.DB.URL)
	cancelDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	telegram := identity.NewTelegramVerifier(cfg.Auth.TelegramBotToken, cfg.Auth.LocalFixture)
	auth := identity.NewAuthService(identitypostgres.NewSessions(db), telegram, time.Now)
	api := transporthttp.NewAuthHandler(auth, applicationpostgres.NewOwners(db), logger)
	handler := transporthttp.NewRouter(logger, api, api.SessionMiddleware)
	server := httpserver.New(cfg.Server, handler)

	serverErrors := make(chan error, 1)
	go func() {
		serverErrors <- server.Run()
	}()

	logger.Info("API starting", slog.String("address", cfg.Server.Address))

	select {
	case err := <-serverErrors:
		return err
	case <-signalContext.Done():
		logger.Info("shutdown signal received")
	}

	shutdownContext, cancel := context.WithTimeout(
		context.Background(),
		cfg.Server.ShutdownTimeout,
	)
	defer cancel()

	startedAt := time.Now()
	if err := server.Shutdown(shutdownContext); err != nil {
		return err
	}
	if err := <-serverErrors; err != nil {
		return err
	}

	logger.Info(
		"API stopped",
		slog.Int64("duration_ms", time.Since(startedAt).Milliseconds()),
	)
	return nil
}
