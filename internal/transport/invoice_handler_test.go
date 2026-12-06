package transport

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"metrics-gateway/application"
)

type invoiceCreatorStub struct {
	tenantID string
	start    time.Time
	end      time.Time
	dueDate  *time.Time
	invoices []application.GeneratedInvoice
	err      error
}

func (s *invoiceCreatorStub) CreateOrGet(_ context.Context, tenantID string, start, end time.Time, dueDate *time.Time) ([]application.GeneratedInvoice, error) {
	s.tenantID, s.start, s.end, s.dueDate = tenantID, start, end, dueDate
	return s.invoices, s.err
}

type invoiceDeliveryStub struct {
	tenantID      string
	invoiceID     string
	success       bool
	deliveryError string
	invoice       application.InvoiceDocument
	err           error
}

func (s *invoiceDeliveryStub) RecordReceipt(_ context.Context, tenantID, invoiceID string, success bool, deliveryError string) (application.InvoiceDocument, error) {
	s.tenantID, s.invoiceID, s.success, s.deliveryError = tenantID, invoiceID, success, deliveryError
	return s.invoice, s.err
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestInvoiceHTTPHandlerReturnsSingleGeneratedInvoice(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	due := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	invoice := application.GeneratedInvoice{
		Invoice:      application.InvoiceDocument{ID: "invoice-1", TenantID: "tenant-1", PeriodStart: start, PeriodEnd: end},
		HTMLTemplate: "<html>invoice</html>",
	}
	service := &invoiceCreatorStub{invoices: []application.GeneratedInvoice{invoice}}
	handler := NewInvoiceHTTPHandler(testLogger(), service, "test-token")
	request := httptest.NewRequest(http.MethodPost, "/api/v1/billing/invoices",
		strings.NewReader(`{"tenant_id":"tenant-1","period_start":"2026-12-01","period_end":"2026-12-08","due_date":"2026-12-22"}`))
	request.Header.Set("Authorization", "Bearer test-token")
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("ServeHTTP() status = %d, body = %s", response.Code, response.Body)
	}
	var result application.GeneratedInvoice
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if result.Invoice.ID != "invoice-1" || result.HTMLTemplate != "<html>invoice</html>" {
		t.Fatalf("single invoice response = %#v", result)
	}
	if service.tenantID != "tenant-1" || !service.start.Equal(start) || !service.end.Equal(end) ||
		service.dueDate == nil || !service.dueDate.Equal(due) {
		t.Fatalf("CreateOrGet() arguments = %#v", service)
	}
}

func TestInvoiceResponseUsesInvoicesArrayForMultipleCurrencies(t *testing.T) {
	invoices := []application.GeneratedInvoice{{Invoice: application.InvoiceDocument{Currency: "EUR"}}, {Invoice: application.InvoiceDocument{Currency: "USD"}}}
	payload, err := json.Marshal(formatInvoiceGenerationResponse(invoices))
	if err != nil {
		t.Fatalf("encode response: %v", err)
	}
	var result []application.GeneratedInvoice
	if err := json.Unmarshal(payload, &result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(result) != 2 || result[0].Invoice.Currency != "EUR" || result[1].Invoice.Currency != "USD" {
		t.Fatalf("multiple-currency response = %#v", result)
	}
}

func TestInvoiceHTTPHandlerRejectsMissingTokenAndMalformedRequest(t *testing.T) {
	handler := NewInvoiceHTTPHandler(testLogger(), &invoiceCreatorStub{}, "test-token")
	for _, test := range []struct {
		name       string
		body       string
		token      string
		wantStatus int
	}{
		{name: "unauthorized", body: `{"tenant_id":"tenant-1","period_start":"2026-12-01","period_end":"2026-12-08"}`, wantStatus: http.StatusUnauthorized},
		{name: "invalid date", body: `{"tenant_id":"tenant-1","period_start":"2026-12-01T00:00:00Z","period_end":"2026-12-08"}`, token: "test-token", wantStatus: http.StatusBadRequest},
		{name: "extra JSON value", body: `{"tenant_id":"tenant-1","period_start":"2026-12-01","period_end":"2026-12-08"} {}`, token: "test-token", wantStatus: http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/v1/billing/invoices", strings.NewReader(test.body))
			if test.token != "" {
				request.Header.Set("Authorization", "Bearer "+test.token)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("ServeHTTP() status = %d, want %d", response.Code, test.wantStatus)
			}
		})
	}
}

func TestInvoiceReceiptHTTPHandlerPersistsDeliveryOutcome(t *testing.T) {
	service := &invoiceDeliveryStub{invoice: application.InvoiceDocument{ID: "invoice-1", Status: "pending_payment"}}
	handler := NewInvoiceReceiptHTTPHandler(testLogger(), service, "test-token")
	request := httptest.NewRequest(http.MethodPost, "/api/v1/billing/invoices/receipt",
		strings.NewReader(`{"tenant_id":"tenant-1","invoice_id":"invoice-1","success":false,"error":"mail provider unavailable"}`))
	request.Header.Set("Authorization", "Bearer test-token")
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("ServeHTTP() status = %d, body = %s", response.Code, response.Body)
	}
	if service.tenantID != "tenant-1" || service.invoiceID != "invoice-1" ||
		service.success || service.deliveryError != "mail provider unavailable" {
		t.Fatalf("RecordReceipt() arguments = %#v", service)
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if result["invoice"] == nil {
		t.Fatalf("receipt response = %s", response.Body)
	}
}

func TestInvoiceReceiptDecoderRequiresBooleanOutcome(t *testing.T) {
	for _, payload := range []string{
		`{"tenant_id":"tenant-1","invoice_id":"invoice-1"}`,
		`{"tenant_id":"tenant-1","invoice_id":"invoice-1","success":"true"}`,
	} {
		if _, err := decodeInvoiceReceipt([]byte(payload)); err == nil {
			t.Errorf("decodeInvoiceReceipt(%s) accepted invalid receipt", payload)
		}
	}
}
