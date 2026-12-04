package application

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// billingService implementation.
type billingService struct {
	logger *slog.Logger
	repo   BillingRepository
}

// NewBillingService creates a new BillingService.
func NewBillingService(logger *slog.Logger, repo BillingRepository) BillingService {
	return &billingService{logger: logger, repo: repo}
}

func (s *billingService) CalculateEC2Usage(ctx context.Context, instanceID string, start, end time.Time) (EC2UsageResponse, error) {
	return s.repo.GetEC2Usage(ctx, instanceID, start, end)
}

func (s *billingService) CalculateRDSUsage(ctx context.Context, instanceID string, start, end time.Time) (RDSUsageResponse, error) {
	return s.repo.GetRDSUsage(ctx, instanceID, start, end)
}

func (s *billingService) CalculateLambdaUsage(ctx context.Context, functionID string, start, end time.Time) (LambdaUsageResponse, error) {
	return s.repo.GetLambdaUsage(ctx, functionID, start, end)
}

func (s *billingService) CalculateS3Usage(ctx context.Context, bucketID string, start, end time.Time) (S3UsageResponse, error) {
	return s.repo.GetS3Usage(ctx, bucketID, start, end)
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
