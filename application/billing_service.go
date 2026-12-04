package application

import (
	"context"
	"fmt"
	"strings"
)

// billingService implements invoice queries.
type billingService struct {
	repo BillingRepository
}

// NewBillingService creates a new BillingService.
func NewBillingService(repo BillingRepository) BillingService {
	return &billingService{repo: repo}
}

func (s *billingService) ListInvoices(ctx context.Context, userID string) ([]InvoiceResponse, error) {
	invoices, err := s.repo.ListInvoices(ctx, userID)
	if err != nil {
		return nil, err
	}
	for i := range invoices {
		invoices[i].Amount = formatInvoiceAmount(invoices[i].AmountMinor, invoices[i].Currency)
	}
	return invoices, nil
}

func (s *billingService) GetInvoice(ctx context.Context, userID, invoiceID string) (InvoiceResponse, error) {
	invoice, err := s.repo.GetInvoice(ctx, userID, invoiceID)
	if err != nil {
		return InvoiceResponse{}, err
	}
	invoice.Amount = formatInvoiceAmount(invoice.AmountMinor, invoice.Currency)
	return invoice, nil
}

func formatInvoiceAmount(amountMinor int64, currency string) string {
	const scale = uint64(100)
	negative := amountMinor < 0
	var magnitude uint64
	if negative {
		magnitude = uint64(-(amountMinor + 1)) + 1
	} else {
		magnitude = uint64(amountMinor)
	}

	sign := ""
	if negative {
		sign = "-"
	}
	return fmt.Sprintf("%s %s%d.%02d",
		strings.ToUpper(currency), sign, magnitude/scale, magnitude%scale)
}
