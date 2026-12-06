package transport

import (
	"log/slog"
	"net/http"

	"metrics-gateway/internal/orchestrator"
)

func NewHTTPHandler(logger *slog.Logger, usageService *orchestrator.UsageOrchestrator, invoiceService InvoiceCreator, deliveryService InvoiceDeliveryRecorder, usageToken, billingToken string) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/api/v1/metrics/usage", NewUsageHTTPHandler(logger, usageService, usageToken))
	mux.Handle("/api/v1/billing/invoices", NewInvoiceHTTPHandler(logger, invoiceService, billingToken))
	mux.Handle("/api/v1/billing/invoices/receipt", NewInvoiceReceiptHTTPHandler(logger, deliveryService, billingToken))
	return mux
}
