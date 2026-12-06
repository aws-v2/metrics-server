package transport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"metrics-gateway/application"

	"github.com/nats-io/nats.go"
)

// BillingNATSHandler listens to NATS and responds to billing aggregation requests.
type BillingNATSHandler struct {
	logger *slog.Logger
	nc     *nats.Conn
	svc    application.BillingService
	prefix string
}

// NewBillingNATSHandler creates a new handler.
func NewBillingNATSHandler(logger *slog.Logger, nc *nats.Conn, svc application.BillingService, prefix string) *BillingNATSHandler {
	return &BillingNATSHandler{
		logger: logger,
		nc:     nc,
		svc:    svc,
		prefix: prefix,
	}
}

// Start subscribes to the invoice request subjects.
func (h *BillingNATSHandler) Start() error {
	invoiceSubscriptions := map[string]nats.MsgHandler{
		h.prefix + ".auth.billing.all_invoices": h.handleListInvoices,
		h.prefix + ".auth.billing.invoice":      h.handleGetInvoice,
	}
	for subject, handler := range invoiceSubscriptions {
		if _, err := h.nc.QueueSubscribe(subject, "metrics-service", handler); err != nil {
			return err
		}
		h.logger.Info("subscribed to NATS billing requests", "subject", subject)
	}
	if h.nc.IsConnected() {
		if err := h.nc.FlushTimeout(5 * time.Second); err != nil {
			return err
		}
	} else {
		h.logger.Warn("NATS is disconnected; billing subscriptions will activate after reconnect")
	}
	return nil
}

type invoiceListRequest struct {
	UserID string `json:"user_id"`
}

type invoiceRequest struct {
	UserID    string `json:"user_id"`
	InvoiceID string `json:"invoice_id"`
}

func (h *BillingNATSHandler) handleListInvoices(msg *nats.Msg) {

	if msg.Reply == "" {
		h.logger.Warn("invoice list request received without reply subject")
		return
	}

	var req invoiceListRequest
	if err := json.Unmarshal(msg.Data, &req); err != nil {
		h.logger.Warn("failed to decode invoice list request", "error", err)
		h.respondInvoiceJSON(msg, nil)
		return
	}
	req.UserID = strings.TrimSpace(req.UserID)
	if req.UserID == "" {
		h.logger.Warn("invoice list request is missing user_id")
		h.respondInvoiceJSON(msg, nil)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	invoices, err := h.svc.ListInvoices(ctx, req.UserID)
	if err != nil {
		h.logger.Error("failed to load invoices", "user_id", req.UserID, "error", err)
		h.respondInvoiceJSON(msg, nil)
		return
	}
	h.respondInvoiceJSON(msg, invoices)
	h.logger.Warn("Replied to billing.all_invoices")

}

func (h *BillingNATSHandler) handleGetInvoice(msg *nats.Msg) {
	if msg.Reply == "" {
		h.logger.Warn("invoice request received without reply subject")
		return
	}

	var req invoiceRequest
	if err := json.Unmarshal(msg.Data, &req); err != nil {
		h.logger.Warn("failed to decode invoice request", "error", err)
		h.respondInvoiceJSON(msg, nil)
		return
	}
	req.UserID = strings.TrimSpace(req.UserID)
	req.InvoiceID = strings.TrimSpace(req.InvoiceID)
	if req.UserID == "" || req.InvoiceID == "" {
		h.logger.Warn("invoice request is missing user_id or invoice_id")
		h.respondInvoiceJSON(msg, nil)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	invoice, err := h.svc.GetInvoice(ctx, req.UserID, req.InvoiceID)
	if errors.Is(err, sql.ErrNoRows) {
		h.logger.Warn("invoice not found for user", "user_id", req.UserID, "invoice_id", req.InvoiceID)
		h.respondInvoiceJSON(msg, nil)
		return
	}
	if err != nil {
		h.logger.Error("failed to load invoice", "user_id", req.UserID, "invoice_id", req.InvoiceID, "error", err)
		h.respondInvoiceJSON(msg, nil)
		return
	}
	h.respondInvoiceJSON(msg, invoice)
}

func (h *BillingNATSHandler) respondInvoiceJSON(msg *nats.Msg, response any) {
	payload, err := json.Marshal(response)
	if err != nil {
		h.logger.Error("failed to encode invoice response", "error", err)
		return
	}
	if err := msg.Respond(payload); err != nil {
		h.logger.Error("failed to reply to invoice request", "error", err)
	}
}
