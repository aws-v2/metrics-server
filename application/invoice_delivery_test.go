package application

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type invoiceDeliveryRepositoryStub struct {
	tenantID      string
	invoiceID     string
	success       bool
	deliveryError string
	err           error
}

func (r *invoiceDeliveryRepositoryStub) RecordInvoiceDelivery(_ context.Context, tenantID, invoiceID string, success bool, deliveryError string) (InvoiceDocument, error) {
	r.tenantID, r.invoiceID, r.success, r.deliveryError = tenantID, invoiceID, success, deliveryError
	return InvoiceDocument{ID: invoiceID}, r.err
}

func TestInvoiceDeliveryServiceRecordsOutcomesAndClearsSuccessError(t *testing.T) {
	repo := &invoiceDeliveryRepositoryStub{}
	service := NewInvoiceDeliveryService(repo)

	invoice, err := service.RecordReceipt(context.Background(), "tenant-1", "invoice-1", true, "stale error")
	if err != nil {
		t.Fatalf("RecordReceipt() error = %v", err)
	}
	if invoice.ID != "invoice-1" || repo.tenantID != "tenant-1" || repo.invoiceID != "invoice-1" ||
		!repo.success || repo.deliveryError != "" {
		t.Fatalf("recorded successful receipt = invoice %#v, repository %#v", invoice, repo)
	}

	_, err = service.RecordReceipt(context.Background(), "tenant-1", "invoice-2", false, "mail failed")
	if err != nil {
		t.Fatalf("RecordReceipt() error = %v", err)
	}
	if repo.success || repo.deliveryError != "mail failed" || repo.invoiceID != "invoice-2" {
		t.Fatalf("recorded failed receipt = %#v", repo)
	}
}

func TestInvoiceDeliveryServiceRejectsInvalidReceipt(t *testing.T) {
	repo := &invoiceDeliveryRepositoryStub{}
	service := NewInvoiceDeliveryService(repo)
	for _, test := range []struct {
		tenantID  string
		invoiceID string
		detail    string
	}{
		{tenantID: " tenant-1", invoiceID: "invoice-1"},
		{tenantID: "tenant-1", invoiceID: "invoice-1 "},
		{tenantID: "tenant-1", invoiceID: "invoice-1", detail: strings.Repeat("x", 2001)},
	} {
		if _, err := service.RecordReceipt(context.Background(), test.tenantID, test.invoiceID, false, test.detail); !errors.Is(err, ErrInvalidDeliveryReceipt) {
			t.Errorf("RecordReceipt(%q, %q) error = %v, want ErrInvalidDeliveryReceipt", test.tenantID, test.invoiceID, err)
		}
	}
}
