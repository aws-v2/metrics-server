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
	"metrics-gateway/internal/messaging"

	"github.com/nats-io/nats.go"
)

// BillingNATSHandler listens to NATS and responds to billing aggregation requests.
type BillingNATSHandler struct {
	logger  *slog.Logger
	nc      *nats.Conn
	svc     application.BillingService
	profile string
	prefix  string
}

// NewBillingNATSHandler creates a new handler.
func NewBillingNATSHandler(logger *slog.Logger, nc *nats.Conn, svc application.BillingService, profile, prefix string) *BillingNATSHandler {
	return &BillingNATSHandler{
		logger:  logger,
		nc:      nc,
		svc:     svc,
		profile: profile,
		prefix:  prefix,
	}
}

// Start subscribes to the billing subject.
func (h *BillingNATSHandler) Start() error {
	usageSubject := messaging.BuildSubject(h.profile, "metrics", "v1", "billing", "usage.get")
	if _, err := h.nc.Subscribe(usageSubject, h.handleBillingRequest); err != nil {
		return err
	}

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
	h.logger.Info("subscribed to NATS billing requests", "subject", usageSubject)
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

// handleBillingRequest routes the request based on the resource prefix string
// (e.g. i-xxx = ec2, f-xxx = lambda, etc.) or a specified type if provided.
// For simplicity, we assume the Request contains the ResourceID and time bounds.
func (h *BillingNATSHandler) handleBillingRequest(msg *nats.Msg) {
	if msg.Reply == "" {
		h.logger.Warn("billing request received without reply subject")
		return
	}

	var req application.BillingUsageRequest
	if err := json.Unmarshal(msg.Data, &req); err != nil {
		h.logger.Error("failed to decode billing request", "error", err)
		h.replyError(msg.Reply, "invalid JSON payload")
		return
	}

	if req.ResourceID == "" || req.StartTime.IsZero() || req.EndTime.IsZero() {
		h.replyError(msg.Reply, "missing resource_id, start_time, or end_time")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var respPayload []byte
	var err error

	// Minimal heuristic to determine service type based on prefix if needed,
	// or assume the caller knows. Here we use basic prefix routing:
	// "i-" -> EC2
	// "rds-" -> RDS
	// "arn:aws:lambda:" or similar -> Lambda
	// We'll just do simple string matching for this demo format.
	if strings.HasPrefix(req.ResourceID, "i-") {
		var res application.EC2UsageResponse
		res, err = h.svc.CalculateEC2Usage(ctx, req.ResourceID, req.StartTime, req.EndTime)
		respPayload, _ = json.Marshal(res)
	} else if strings.HasPrefix(req.ResourceID, "rds-") {
		var res application.RDSUsageResponse
		res, err = h.svc.CalculateRDSUsage(ctx, req.ResourceID, req.StartTime, req.EndTime)
		respPayload, _ = json.Marshal(res)
	} else if strings.HasPrefix(req.ResourceID, "fun-") || strings.Contains(req.ResourceID, "lambda") {
		var res application.LambdaUsageResponse
		res, err = h.svc.CalculateLambdaUsage(ctx, req.ResourceID, req.StartTime, req.EndTime)
		respPayload, _ = json.Marshal(res)
	} else {
		// Default to S3 if unknown, or return error. We'll attempt S3.
		var res application.S3UsageResponse
		res, err = h.svc.CalculateS3Usage(ctx, req.ResourceID, req.StartTime, req.EndTime)
		respPayload, _ = json.Marshal(res)
	}

	if err != nil {
		h.logger.Error("failed to calculate billing usage", "resource", req.ResourceID, "error", err)
		h.replyError(msg.Reply, "internal server error calculating usage")
		return
	}

	h.nc.Publish(msg.Reply, respPayload)
}

func (h *BillingNATSHandler) replyError(replyTo, errMsg string) {
	resp := map[string]string{"error": errMsg}
	h.replyJSON(replyTo, resp)
}

func (h *BillingNATSHandler) replyJSON(replyTo string, response any) {
	payload, err := json.Marshal(response)
	if err != nil {
		h.logger.Error("failed to encode NATS response", "error", err)
		return
	}
	if err := h.nc.Publish(replyTo, payload); err != nil {
		h.logger.Error("failed to publish NATS response", "error", err)
	}
}
