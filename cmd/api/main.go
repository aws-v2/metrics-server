package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"metrics-gateway/application"
	"metrics-gateway/internal/config"
	"metrics-gateway/internal/database"
	"metrics-gateway/internal/database/postgres"
	"metrics-gateway/internal/messaging"
	"metrics-gateway/internal/transport"
	"metrics-gateway/repository"
)

func main() {
	if err := run(); err != nil {
		slog.Error("billing service stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	logger = logger.With("profile", cfg.AppProfile)

	natsHost, natsPort := cfg.NATS.HostPort()
	if err := config.CheckReachability(natsHost, natsPort, "NATS", cfg.AppProfile); err != nil {
		return fmt.Errorf("check NATS reachability: %w", err)
	}
	natsClient, err := messaging.NewClient(cfg.NATS.URL, cfg.NATS.User, cfg.NATS.Password)
	if err != nil {
		return fmt.Errorf("connect to NATS: %w", err)
	}
	defer natsClient.Close()

	if err := config.CheckReachability(cfg.DB.Host, cfg.DB.Port, "PostgreSQL", cfg.AppProfile); err != nil {
		return fmt.Errorf("check PostgreSQL reachability: %w", err)
	}
	db, err := database.NewPostgresDB(cfg.DB.ConnectionString())
	if err != nil {
		return fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	defer db.Close()

	if err := database.Migrate(db, postgres.Schema); err != nil {
		return fmt.Errorf("run database migrations: %w", err)
	}

	repo := repository.NewPostgresRepository(db)
	billingService := application.NewBillingService(repo)
	billingNATSHandler := transport.NewBillingNATSHandler(
		logger,
		natsClient.Conn,
		billingService,
		cfg.NATS.Prefix,
	)
	if err := billingNATSHandler.Start(); err != nil {
		return fmt.Errorf("start invoice NATS listener: %w", err)
	}
	logger.Info("invoice NATS listener ready", "prefix", cfg.NATS.Prefix)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	logger.Info("shutdown signal received")
	return nil
}
