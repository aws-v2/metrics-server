package transport

import (
	"bytes"
	"context"
	"database/sql"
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
)

type InvoiceDeliveryRecorder interface {
	RecordReceipt(ctx context.Context, tenantID, invoiceID string, success bool, deliveryError string) (application.InvoiceDocument, error)
}

type invoiceReceiptRequest struct {
	TenantID      string `json:"tenant_id"`
	InvoiceID     string `json:"invoice_id"`
	Success       *bool  `json:"success"`
	DeliveryError string `json:"error,omitempty"`
}

type InvoiceReceiptNATSHandler struct {
	logger  *slog.Logger
	nc      *nats.Conn
	prefix  string
	service InvoiceDeliveryRecorder
}

func NewInvoiceReceiptNATSHandler(logger *slog.Logger, nc *nats.Conn, prefix string, service InvoiceDeliveryRecorder) *InvoiceReceiptNATSHandler {
	return &InvoiceReceiptNATSHandler{
		logger: logger, nc: nc, prefix: strings.TrimSuffix(prefix, "."), service: service,
	}
}

func (h *InvoiceReceiptNATSHandler) Start() error {
	subject := h.prefix + ".auth.billing.invoice_reciept"
	if _, err := h.nc.QueueSubscribe(subject, "metrics-service", h.handleReceipt); err != nil {
		return fmt.Errorf("subscribe to invoice receipt subject %s: %w", subject, err)
	}
	if h.nc.IsConnected() {
		if err := h.nc.FlushTimeout(5 * time.Second); err != nil {
			return fmt.Errorf("flush invoice receipt subscription: %w", err)
		}
	} else {
		h.logger.Warn("NATS is disconnected; invoice receipt subscription will activate after reconnect", "subject", subject)
	}
	h.logger.Info("invoice receipt subscription configured", "subject", subject)
	return nil
}

func (h *InvoiceReceiptNATSHandler) handleReceipt(msg *nats.Msg) {
	request, err := decodeInvoiceReceipt(msg.Data)
	if err != nil {
		h.respond(msg, map[string]string{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	invoice, err := h.service.RecordReceipt(ctx, request.TenantID, request.InvoiceID, *request.Success, request.DeliveryError)
	if err != nil {
		h.logger.Error("failed to record invoice delivery receipt", "tenant_id", request.TenantID, "invoice_id", request.InvoiceID, "error", err)
		h.respond(msg, map[string]string{"error": err.Error()})
		return
	}
	h.respond(msg, map[string]any{"invoice": invoice})
}

func (h *InvoiceReceiptNATSHandler) respond(msg *nats.Msg, response any) {
	if msg.Reply == "" {
		return
	}
	payload, err := json.Marshal(response)
	if err != nil {
		h.logger.Error("failed to encode invoice receipt response", "error", err)
		return
	}
	if err := msg.Respond(payload); err != nil {
		h.logger.Error("failed to reply to invoice receipt", "error", err)
	}
}

type InvoiceReceiptHTTPHandler struct {
	logger  *slog.Logger
	service InvoiceDeliveryRecorder
	token   string
}

func NewInvoiceReceiptHTTPHandler(logger *slog.Logger, service InvoiceDeliveryRecorder, token string) *InvoiceReceiptHTTPHandler {
	return &InvoiceReceiptHTTPHandler{logger: logger, service: service, token: token}
}

func (h *InvoiceReceiptHTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/v1/billing/invoices/receipt" {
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
	request, err := decodeInvoiceReceipt(payload)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	invoice, err := h.service.RecordReceipt(ctx, request.TenantID, request.InvoiceID, *request.Success, request.DeliveryError)
	if err != nil {
		h.logger.Error("failed to record HTTP invoice delivery receipt", "tenant_id", request.TenantID, "invoice_id", request.InvoiceID, "error", err)
		status := http.StatusServiceUnavailable
		if errors.Is(err, application.ErrInvalidDeliveryReceipt) {
			status = http.StatusBadRequest
		} else if errors.Is(err, sql.ErrNoRows) {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]application.InvoiceDocument{"invoice": invoice})
}

func decodeInvoiceReceipt(payload []byte) (invoiceReceiptRequest, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	var request invoiceReceiptRequest
	if err := decoder.Decode(&request); err != nil {
		return invoiceReceiptRequest{}, fmt.Errorf("invalid invoice receipt: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return invoiceReceiptRequest{}, fmt.Errorf("invoice receipt must contain one JSON object")
	}
	if strings.TrimSpace(request.TenantID) == "" || strings.TrimSpace(request.TenantID) != request.TenantID ||
		strings.TrimSpace(request.InvoiceID) == "" || strings.TrimSpace(request.InvoiceID) != request.InvoiceID ||
		request.Success == nil {
		return invoiceReceiptRequest{}, fmt.Errorf("tenant_id, invoice_id, and success are required")
	}
	return request, nil
}
