package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

var ErrInvalidDeliveryReceipt = errors.New("invalid invoice delivery receipt")

type InvoiceDeliveryRepository interface {
	RecordInvoiceDelivery(ctx context.Context, tenantID, invoiceID string, success bool, deliveryError string) (InvoiceDocument, error)
}

type InvoiceDeliveryService struct {
	repo InvoiceDeliveryRepository
}

func NewInvoiceDeliveryService(repo InvoiceDeliveryRepository) *InvoiceDeliveryService {
	return &InvoiceDeliveryService{repo: repo}
}

func (s *InvoiceDeliveryService) RecordReceipt(ctx context.Context, tenantID, invoiceID string, success bool, deliveryError string) (InvoiceDocument, error) {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(tenantID) != tenantID ||
		strings.TrimSpace(invoiceID) == "" || strings.TrimSpace(invoiceID) != invoiceID {
		return InvoiceDocument{}, ErrInvalidDeliveryReceipt
	}
	if len(deliveryError) > 2000 {
		return InvoiceDocument{}, fmt.Errorf("%w: error detail exceeds 2000 characters", ErrInvalidDeliveryReceipt)
	}
	if success {
		deliveryError = ""
	}
	invoice, err := s.repo.RecordInvoiceDelivery(ctx, tenantID, invoiceID, success, deliveryError)
	if err != nil {
		return InvoiceDocument{}, fmt.Errorf("record invoice delivery receipt: %w", err)
	}
	return invoice, nil
}
