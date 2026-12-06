package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"metrics-gateway/internal/billing"
	"metrics-gateway/internal/usage"
)

type invoiceRepositoryStub struct {
	charges []billing.Charge
	created []InvoiceDocument
}

func (r *invoiceRepositoryStub) LoadChargesForRun(context.Context, string) ([]billing.Charge, error) {
	return r.charges, nil
}

func (r *invoiceRepositoryStub) CreateOrGetInvoice(_ context.Context, invoice InvoiceDocument, _ []billing.Charge) (InvoiceDocument, error) {
	invoice.ID = "invoice-" + invoice.Currency
	invoice.Number = "INV-2026-001"
	invoice.IssueDate = time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	invoice.Status = "finalized"
	invoice.DeliveryStatus = "pending"
	r.created = append(r.created, invoice)
	return invoice, nil
}

func TestInvoiceGeneratorCreatesCurrencySeparatedInvoicesAndEscapedHTML(t *testing.T) {
	start, end := MonthlyBillingPeriod(2026, time.December)
	billingRepo := &billingRepositoryStub{
		usageRecords: []usage.Record{{
			EventID: "event-1", OwnerID: "<tenant>", ResourceID: "i-001",
			Service: "ec2", Metric: "instance_runtime", BillableQty: 720,
			BillableUnit: "instance_hours", OccurredAt: start,
		}},
		rules: []billing.PricingRule{{
			ID: "ec2-price", Service: "ec2", Metric: "instance_runtime",
			Unit: "instance_hours", UnitPrice: "0.05", Currency: "USD",
			EffectiveAt: start.Add(-time.Hour),
		}},
		runID: "run-1", created: true,
	}
	invoiceRepo := &invoiceRepositoryStub{charges: []billing.Charge{
		{ID: "charge-usd", TenantID: "<tenant>", ResourceID: "i-001", Service: "ec2", Metric: "instance_runtime", Quantity: 720, Unit: "instance_hours", UnitPrice: "0.05", Currency: "USD", AmountMinor: 3600, Description: "ec2 instance_runtime - i-001"},
		{ID: "charge-eur", TenantID: "<tenant>", ResourceID: "bucket-1", Service: "s3", Metric: "storage_bytes", Quantity: 4, Unit: "gigabyte_hours", UnitPrice: "0.10", Currency: "EUR", AmountMinor: 40, Description: "s3 storage_bytes - bucket-1"},
	}}
	generator := NewInvoiceGenerator(NewBillingEngine(billingRepo), invoiceRepo)

	invoices, err := generator.CreateOrGet(context.Background(), "<tenant>", start, end, nil)
	if err != nil {
		t.Fatalf("CreateOrGet() error = %v", err)
	}
	if len(invoices) != 2 || invoices[0].Invoice.Currency != "EUR" || invoices[1].Invoice.Currency != "USD" {
		t.Fatalf("CreateOrGet() invoices = %#v", invoices)
	}
	if invoices[1].Invoice.TotalDueMinor != 3600 || len(invoices[1].Invoice.Items) != 1 {
		t.Errorf("USD invoice = %#v", invoices[1].Invoice)
	}
	html := invoices[1].HTMLTemplate
	if !strings.Contains(html, "Total due") || !strings.Contains(html, "USD 36.00") ||
		!strings.Contains(html, "&lt;tenant&gt;") || strings.Contains(html, "<tenant>") {
		t.Errorf("rendered invoice HTML is missing expected content or failed to escape tenant ID")
	}
}

func TestInvoiceGeneratorRequiresChargesAndValidDueDate(t *testing.T) {
	start, end := MonthlyBillingPeriod(2026, time.December)
	billingRepo := &billingRepositoryStub{runID: "run-empty", created: true}
	invoiceRepo := &invoiceRepositoryStub{}
	generator := NewInvoiceGenerator(NewBillingEngine(billingRepo), invoiceRepo)

	dueDate := end.Add(-24 * time.Hour)
	_, err := generator.CreateOrGet(context.Background(), "tenant-1", start, end, &dueDate)
	if !errors.Is(err, ErrInvalidInvoiceRequest) {
		t.Fatalf("CreateOrGet() error = %v, want invalid due date", err)
	}
	_, err = generator.CreateOrGet(context.Background(), "tenant-1", start, end, nil)
	if !errors.Is(err, ErrEmptyInvoicePeriod) {
		t.Fatalf("CreateOrGet() error = %v, want ErrEmptyInvoicePeriod", err)
	}
}
