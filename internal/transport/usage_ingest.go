package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"metrics-gateway/internal/orchestrator"
	"metrics-gateway/internal/usage"

	"github.com/nats-io/nats.go"
)

const maxUsageEventSize = 1 << 20

type UsageNATSHandler struct {
	logger *slog.Logger
	nc     *nats.Conn
	svc    *orchestrator.UsageOrchestrator
	prefix string
}

func NewUsageNATSHandler(logger *slog.Logger, nc *nats.Conn, svc *orchestrator.UsageOrchestrator, prefix string) *UsageNATSHandler {
	return &UsageNATSHandler{logger: logger, nc: nc, svc: svc, prefix: strings.TrimSuffix(prefix, ".")}
}

func (h *UsageNATSHandler) Start() error {
	subject := h.prefix + ".usage.metrics"
	if _, err := h.nc.QueueSubscribe(subject, "metrics-usage-ingestion", h.handleMessage); err != nil {
		return fmt.Errorf("subscribe to %s: %w", subject, err)
	}
	if h.nc.IsConnected() {
		if err := h.nc.FlushTimeout(5 * time.Second); err != nil {
			return fmt.Errorf("flush NATS usage subscription: %w", err)
		}
	} else {
		h.logger.Warn("NATS is disconnected; usage subscription will activate after reconnect", "subject", subject)
	}
	h.logger.Info("usage metrics subscription configured", "subject", subject)
	return nil
}

func (h *UsageNATSHandler) handleMessage(msg *nats.Msg) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	record, inserted, err := h.svc.Ingest(ctx, msg.Data)
	if err == nil {
		h.logger.Debug("usage metric ingested", "event_id", record.EventID, "duplicate", !inserted)
		return
	}
	h.logger.Error("failed to ingest NATS usage metric", "error", err)
}

type UsageHTTPHandler struct {
	logger *slog.Logger
	svc    *orchestrator.UsageOrchestrator
	token  string
}

func NewUsageHTTPHandler(logger *slog.Logger, svc *orchestrator.UsageOrchestrator, token string) *UsageHTTPHandler {
	return &UsageHTTPHandler{logger: logger, svc: svc, token: token}
}

func (h *UsageHTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/v1/metrics/usage" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !requireBearerToken(w, r, h.token) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUsageEventSize)
	rawEvent, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "request body is too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "could not read request body", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	record, inserted, err := h.svc.Ingest(ctx, rawEvent)
	if err != nil {
		if errors.Is(err, usage.ErrInvalidEvent) || errors.Is(err, orchestrator.ErrMalformedUsageEvent) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		h.logger.Error("failed to normalize HTTP usage metric", "error", err)
		if errors.Is(err, usage.ErrEventIDConflict) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		http.Error(w, "failed to persist usage event", http.StatusServiceUnavailable)
		return
	}
	status := http.StatusCreated
	if !inserted {
		status = http.StatusOK
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"event_id": record.EventID, "duplicate": !inserted,
		"billable_quantity": record.BillableQty, "billable_unit": record.BillableUnit,
	})
}
