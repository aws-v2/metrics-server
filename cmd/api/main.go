package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"metrics-gateway/application"
	"metrics-gateway/internal/config"
	"metrics-gateway/internal/database"
	"metrics-gateway/internal/database/postgres"
	"metrics-gateway/internal/messaging"
	"metrics-gateway/internal/orchestrator"
	"metrics-gateway/internal/transport"
	"metrics-gateway/repository"
)

func main() {
	if err := run(); err != nil {
		slog.Error("metrics gateway stopped", "error", err)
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
	usageOrchestrator := orchestrator.NewUsageOrchestrator(repo)
	billingService := application.NewBillingService(repo)
	billingEngine := application.NewBillingEngine(repo)
	invoiceGenerator := application.NewInvoiceGenerator(billingEngine, repo)
	invoiceDeliveryService := application.NewInvoiceDeliveryService(repo)
	billingNATSHandler := transport.NewBillingNATSHandler(
		logger,
		natsClient.Conn,
		billingService,
		cfg.NATS.Prefix,
	)
	if err := billingNATSHandler.Start(); err != nil {
		return fmt.Errorf("start invoice NATS listener: %w", err)
	}
	logger.Info("billing NATS listener ready", "prefix", cfg.NATS.Prefix)

	invoiceNATSHandler := transport.NewInvoiceNATSHandler(logger, natsClient.Conn, cfg.NATS.Prefix, invoiceGenerator)
	if err := invoiceNATSHandler.Start(); err != nil {
		return fmt.Errorf("start invoice creation NATS listener: %w", err)
	}
	invoiceReceiptNATSHandler := transport.NewInvoiceReceiptNATSHandler(logger, natsClient.Conn, cfg.NATS.Prefix, invoiceDeliveryService)
	if err := invoiceReceiptNATSHandler.Start(); err != nil {
		return fmt.Errorf("start invoice receipt NATS listener: %w", err)
	}

	usageNATSHandler := transport.NewUsageNATSHandler(logger, natsClient.Conn, usageOrchestrator, cfg.NATS.Prefix)
	if err := usageNATSHandler.Start(); err != nil {
		return fmt.Errorf("start usage NATS listener: %w", err)
	}

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           transport.NewHTTPHandler(logger, usageOrchestrator, invoiceGenerator, invoiceDeliveryService, cfg.UsageIngestToken, cfg.BillingHTTPToken),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      45 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	httpErrors := make(chan error, 1)
	go func() {
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			httpErrors <- err
		}
	}()
	logger.Info("usage HTTP endpoint listening", "address", cfg.HTTPAddr, "path", "/api/v1/metrics/usage", "enabled", cfg.UsageIngestToken != "")
	logger.Info("invoice HTTP endpoint listening", "address", cfg.HTTPAddr, "path", "/api/v1/billing/invoices", "enabled", cfg.BillingHTTPToken != "")
	logger.Info("invoice receipt HTTP endpoint listening", "address", cfg.HTTPAddr, "path", "/api/v1/billing/invoices/receipt", "enabled", cfg.BillingHTTPToken != "")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case <-ctx.Done():
	case err := <-httpErrors:
		return fmt.Errorf("serve usage HTTP endpoint: %w", err)
	}
	logger.Info("shutdown signal received")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shut down usage HTTP endpoint: %w", err)
	}
	return nil
}
