package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"metrics-gateway/application"
	"metrics-gateway/internal/billing"
)

const maxInvoiceRequestSize = 64 << 10

type InvoiceCreator interface {
	CreateOrGet(ctx context.Context, tenantID string, periodStart, periodEnd time.Time, dueDate *time.Time) ([]application.GeneratedInvoice, error)
}

type createInvoiceRequest struct {
	TenantID    string
	PeriodStart time.Time
	PeriodEnd   time.Time
	DueDate     *time.Time
}

type invoiceRequestJSON struct {
	TenantID    string `json:"tenant_id"`
	PeriodStart string `json:"period_start"`
	PeriodEnd   string `json:"period_end"`
	DueDate     string `json:"due_date,omitempty"`
}

type InvoiceNATSHandler struct {
	logger  *slog.Logger
	nc      *nats.Conn
	prefix  string
	service InvoiceCreator
}

func NewInvoiceNATSHandler(logger *slog.Logger, nc *nats.Conn, prefix string, service InvoiceCreator) *InvoiceNATSHandler {
	return &InvoiceNATSHandler{logger: logger, nc: nc, prefix: strings.TrimSuffix(prefix, "."), service: service}
}

func (h *InvoiceNATSHandler) Start() error {
	subject := h.prefix + ".auth.billing.create_invoice"
	if _, err := h.nc.QueueSubscribe(subject, "metrics-service", h.handleCreateInvoice); err != nil {
		return fmt.Errorf("subscribe to invoice creation subject %s: %w", subject, err)
	}
	if h.nc.IsConnected() {
		if err := h.nc.FlushTimeout(5 * time.Second); err != nil {
			return fmt.Errorf("flush invoice creation subscription: %w", err)
		}
	} else {
		h.logger.Warn("NATS is disconnected; invoice creation subscription will activate after reconnect", "subject", subject)
	}
	h.logger.Info("invoice creation subscription configured", "subject", subject)
	return nil
}

func (h *InvoiceNATSHandler) handleCreateInvoice(msg *nats.Msg) {
	if msg.Reply == "" {
		h.logger.Warn("invoice creation request received without reply subject")
		return
	}
	request, err := decodeCreateInvoiceRequest(msg.Data)
	if err != nil {
		h.respond(msg, map[string]string{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	invoices, err := h.service.CreateOrGet(ctx, request.TenantID, request.PeriodStart, request.PeriodEnd, request.DueDate)
	if err != nil {
		h.logger.Error("failed to create invoice", "tenant_id", request.TenantID, "error", err)
		h.respond(msg, map[string]string{"error": err.Error()})
		return
	}
	h.respond(msg, formatInvoiceGenerationResponse(invoices))
}

func (h *InvoiceNATSHandler) respond(msg *nats.Msg, response any) {
	payload, err := json.Marshal(response)
	if err != nil {
		h.logger.Error("failed to encode invoice generation response", "error", err)
		return
	}
	if err := msg.Respond(payload); err != nil {
		h.logger.Error("failed to reply to invoice generation request", "error", err)
	}
}

type InvoiceHTTPHandler struct {
	logger  *slog.Logger
	service InvoiceCreator
	token   string
}

func NewInvoiceHTTPHandler(logger *slog.Logger, service InvoiceCreator, token string) *InvoiceHTTPHandler {
	return &InvoiceHTTPHandler{logger: logger, service: service, token: token}
}

func (h *InvoiceHTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/v1/billing/invoices" {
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
	r.Body = http.MaxBytesReader(w, r.Body, maxInvoiceRequestSize)
	payload, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "request body is too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "could not read request body", http.StatusBadRequest)
		}
		return
	}
	request, err := decodeCreateInvoiceRequest(payload)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	invoices, err := h.service.CreateOrGet(ctx, request.TenantID, request.PeriodStart, request.PeriodEnd, request.DueDate)
	if err != nil {
		h.logger.Error("failed to create invoice over HTTP", "tenant_id", request.TenantID, "error", err)
		status := http.StatusServiceUnavailable
		if errors.Is(err, application.ErrInvalidInvoiceRequest) {
			status = http.StatusBadRequest
		} else if errors.Is(err, application.ErrEmptyInvoicePeriod) ||
			errors.Is(err, billing.ErrMissingPricingRule) ||
			errors.Is(err, billing.ErrAmbiguousPricing) {
			status = http.StatusUnprocessableEntity
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(formatInvoiceGenerationResponse(invoices))
}

func decodeCreateInvoiceRequest(payload []byte) (createInvoiceRequest, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	var wire invoiceRequestJSON
	if err := decoder.Decode(&wire); err != nil {
		return createInvoiceRequest{}, fmt.Errorf("invalid invoice request: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return createInvoiceRequest{}, fmt.Errorf("invoice request must contain one JSON object")
	}
	if strings.TrimSpace(wire.TenantID) == "" || strings.TrimSpace(wire.TenantID) != wire.TenantID ||
		len(wire.TenantID) > 200 || wire.PeriodStart == "" || wire.PeriodEnd == "" {
		return createInvoiceRequest{}, fmt.Errorf("tenant_id, period_start, and period_end are required")
	}
	start, err := time.Parse("2006-01-02", wire.PeriodStart)
	if err != nil {
		return createInvoiceRequest{}, fmt.Errorf("period_start must be YYYY-MM-DD: %w", err)
	}
	end, err := time.Parse("2006-01-02", wire.PeriodEnd)
	if err != nil {
		return createInvoiceRequest{}, fmt.Errorf("period_end must be YYYY-MM-DD: %w", err)
	}
	if !start.Before(end) {
		return createInvoiceRequest{}, fmt.Errorf("period_end must be after period_start (exclusive)")
	}
	request := createInvoiceRequest{TenantID: wire.TenantID, PeriodStart: start, PeriodEnd: end}
	if wire.DueDate != "" {
		dueDate, err := time.Parse("2006-01-02", wire.DueDate)
		if err != nil {
			return createInvoiceRequest{}, fmt.Errorf("due_date must be YYYY-MM-DD: %w", err)
		}
		request.DueDate = &dueDate
	}
	return request, nil
}

func formatInvoiceGenerationResponse(invoices []application.GeneratedInvoice) any {
	if len(invoices) == 1 {
		return invoices[0]
	}
	return invoices
}
