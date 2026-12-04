package application

import "context"

// BillingService provides invoice queries for the auth service.
type BillingService interface {
	ListInvoices(ctx context.Context, userID string) ([]InvoiceResponse, error)
	GetInvoice(ctx context.Context, userID, invoiceID string) (InvoiceResponse, error)
}

// BillingRepository provides persistence for invoice queries.
type BillingRepository interface {
	ListInvoices(ctx context.Context, userID string) ([]InvoiceResponse, error)
	GetInvoice(ctx context.Context, userID, invoiceID string) (InvoiceResponse, error)
}
