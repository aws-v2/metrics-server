package application

import (
	"context"
	"fmt"
	"strings"

	"metrics-gateway/internal/billing"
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
	currency = strings.ToUpper(currency)
	exponent := billing.MinorUnitExponent(currency)
	scale := uint64(1)
	for range exponent {
		scale *= 10
	}
	amount := fmt.Sprintf("%s %s%d", currency, sign, magnitude/scale)
	if exponent > 0 {
		amount += fmt.Sprintf(".%0*d", exponent, magnitude%scale)
	}
	return amount
}
