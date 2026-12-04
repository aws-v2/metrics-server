package repository

import (
	"context"

	"metrics-gateway/application"
)

// ListInvoices returns a user's invoices, newest first.
func (r *PostgresRepository) ListInvoices(ctx context.Context, userID string) ([]application.InvoiceResponse, error) {
	invoices := make([]application.InvoiceResponse, 0)
	query := `
		SELECT id, number, TO_CHAR(date, 'YYYY-MM-DD') AS date, amount_minor, currency,
		       status, pdf_url, hosted_url
		FROM invoices
		WHERE user_id = $1
		ORDER BY date DESC, number DESC`
	err := r.db.SelectContext(ctx, &invoices, query, userID)
	return invoices, err
}

// GetInvoice returns an invoice only when it belongs to the requesting user.
func (r *PostgresRepository) GetInvoice(ctx context.Context, userID, invoiceID string) (application.InvoiceResponse, error) {
	var invoice application.InvoiceResponse
	query := `
		SELECT id, number, TO_CHAR(date, 'YYYY-MM-DD') AS date, amount_minor, currency,
		       status, pdf_url, hosted_url
		FROM invoices
		WHERE user_id = $1 AND id = $2`
	err := r.db.GetContext(ctx, &invoice, query, userID, invoiceID)
	return invoice, err
}
