package application

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"math"
	"sort"
	"strings"
	"time"

	"metrics-gateway/internal/billing"
)

var (
	ErrEmptyInvoicePeriod    = errors.New("billing period has no charges")
	ErrInvalidInvoiceRequest = errors.New("invalid invoice request")
)

type InvoiceItem struct {
	Description string  `json:"description"`
	Quantity    float64 `json:"quantity"`
	Unit        string  `json:"unit"`
	UnitPrice   string  `json:"unit_price"`
	Currency    string  `json:"currency"`
	AmountMinor int64   `json:"amount_minor"`
}

type InvoiceDocument struct {
	ID             string        `json:"id"`
	Number         string        `json:"number"`
	TenantID       string        `json:"tenant_id"`
	PeriodStart    time.Time     `json:"period_start"`
	PeriodEnd      time.Time     `json:"period_end"`
	IssueDate      time.Time     `json:"issue_date"`
	DueDate        *time.Time    `json:"due_date,omitempty"`
	Currency       string        `json:"currency"`
	Status         string        `json:"status"`
	DeliveryStatus string        `json:"delivery_status"`
	SubtotalMinor  int64         `json:"subtotal_minor"`
	TaxMinor       int64         `json:"tax_minor"`
	TotalDueMinor  int64         `json:"total_due_minor"`
	Items          []InvoiceItem `json:"items"`
}

type GeneratedInvoice struct {
	Invoice      InvoiceDocument `json:"invoice"`
	HTMLTemplate string          `json:"html_template"`
}

type InvoiceRepository interface {
	LoadChargesForRun(ctx context.Context, runID string) ([]billing.Charge, error)
	CreateOrGetInvoice(ctx context.Context, invoice InvoiceDocument, charges []billing.Charge) (InvoiceDocument, error)
}

type InvoiceGenerator struct {
	billingEngine *BillingEngine
	repo          InvoiceRepository
}

func NewInvoiceGenerator(engine *BillingEngine, repo InvoiceRepository) *InvoiceGenerator {
	return &InvoiceGenerator{billingEngine: engine, repo: repo}
}

func (g *InvoiceGenerator) CreateOrGet(ctx context.Context, tenantID string, periodStart, periodEnd time.Time, dueDate *time.Time) ([]GeneratedInvoice, error) {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(tenantID) != tenantID ||
		!isUTCMidnight(periodStart) || !isUTCMidnight(periodEnd) || !periodStart.Before(periodEnd) {
		return nil, fmt.Errorf("%w: tenant and UTC-midnight billing period boundaries are required", ErrInvalidInvoiceRequest)
	}
	if dueDate != nil && (!isUTCMidnight(*dueDate) || dueDate.Before(periodEnd)) {
		return nil, fmt.Errorf("%w: due_date must be UTC midnight on or after the billing period end", ErrInvalidInvoiceRequest)
	}
	run, err := g.billingEngine.GenerateCharges(ctx, tenantID, periodStart, periodEnd)
	if err != nil {
		return nil, fmt.Errorf("generate billing charges: %w", err)
	}
	charges, err := g.repo.LoadChargesForRun(ctx, run.ID)
	if err != nil {
		return nil, fmt.Errorf("load charges for invoice: %w", err)
	}
	if len(charges) == 0 {
		return nil, ErrEmptyInvoicePeriod
	}

	byCurrency := make(map[string][]billing.Charge)
	for _, charge := range charges {
		byCurrency[charge.Currency] = append(byCurrency[charge.Currency], charge)
	}
	currencies := make([]string, 0, len(byCurrency))
	for currency := range byCurrency {
		currencies = append(currencies, currency)
	}
	sort.Strings(currencies)

	invoices := make([]GeneratedInvoice, 0, len(currencies))
	for _, currency := range currencies {
		currencyCharges := byCurrency[currency]
		subtotal, err := sumChargeAmounts(currencyCharges)
		if err != nil {
			return nil, err
		}
		items := make([]InvoiceItem, 0, len(currencyCharges))
		for _, charge := range currencyCharges {
			items = append(items, InvoiceItem{
				Description: charge.Description, Quantity: charge.Quantity,
				Unit: charge.Unit, UnitPrice: charge.UnitPrice,
				Currency: currency, AmountMinor: charge.AmountMinor,
			})
		}
		invoice := InvoiceDocument{
			TenantID: tenantID, PeriodStart: periodStart, PeriodEnd: periodEnd,
			DueDate: dueDate, Currency: currency, Status: "finalized", DeliveryStatus: "pending",
			SubtotalMinor: subtotal, TaxMinor: 0, TotalDueMinor: subtotal, Items: items,
		}
		persisted, err := g.repo.CreateOrGetInvoice(ctx, invoice, currencyCharges)
		if err != nil {
			return nil, fmt.Errorf("persist %s invoice: %w", currency, err)
		}
		htmlDocument, err := renderInvoiceHTML(persisted)
		if err != nil {
			return nil, fmt.Errorf("render invoice %s: %w", persisted.Number, err)
		}
		invoices = append(invoices, GeneratedInvoice{Invoice: persisted, HTMLTemplate: htmlDocument})
	}
	return invoices, nil
}

func sumChargeAmounts(charges []billing.Charge) (int64, error) {
	var total int64
	for _, charge := range charges {
		if charge.AmountMinor < 0 || (charge.AmountMinor > 0 && total > math.MaxInt64-charge.AmountMinor) {
			return 0, fmt.Errorf("invoice subtotal exceeds supported currency range")
		}
		total += charge.AmountMinor
	}
	return total, nil
}

var invoiceHTMLTemplate = template.Must(template.New("invoice").Funcs(template.FuncMap{
	"money": formatInvoiceAmount,
	"date":  func(value time.Time) string { return value.Format("02 Jan 2006") },
	"periodEnd": func(value time.Time) time.Time {
		return value.AddDate(0, 0, -1)
	},
	"datePtr": func(value *time.Time) string {
		if value == nil {
			return ""
		}
		return value.Format("02 Jan 2006")
	},
}).Parse(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Invoice {{.Number}}</title></head>
<body style="margin:0;background:#f3f6fa;color:#17233b;font-family:Arial,Helvetica,sans-serif">
<table role="presentation" width="100%" cellspacing="0" cellpadding="0" style="background:#f3f6fa;padding:32px 12px">
<tr><td align="center">
<table role="presentation" width="640" cellspacing="0" cellpadding="0" style="max-width:640px;background:#fff;border-radius:12px;overflow:hidden">
<tr><td style="background:#14243a;padding:30px 36px;border-bottom:4px solid #22b8a7">
<div style="font-size:12px;letter-spacing:2px;color:#a8c4d5;text-transform:uppercase">Metrics Gateway</div>
<div style="font-size:28px;font-weight:700;color:#fff;margin-top:8px">Invoice</div>
</td></tr>
<tr><td style="padding:30px 36px">
<table role="presentation" width="100%" cellspacing="0" cellpadding="0"><tr>
<td><div style="font-size:12px;color:#68778d">INVOICE NUMBER</div><strong>{{.Number}}</strong></td>
<td align="right"><div style="font-size:12px;color:#68778d">BILLING PERIOD</div><strong>{{date .PeriodStart}} – {{date (periodEnd .PeriodEnd)}}</strong></td>
</tr><tr><td style="padding-top:18px"><div style="font-size:12px;color:#68778d">TENANT</div><strong>{{.TenantID}}</strong></td>
<td align="right" style="padding-top:18px"><div style="font-size:12px;color:#68778d">ISSUED</div><strong>{{date .IssueDate}}</strong></td></tr></table>
<table role="presentation" width="100%" cellspacing="0" cellpadding="0" style="margin-top:30px;border-collapse:collapse">
<thead><tr style="background:#edf3f7;color:#52647a;text-align:left;font-size:12px;text-transform:uppercase">
<th style="padding:12px">Description</th><th align="right" style="padding:12px">Amount</th></tr></thead>
<tbody>{{range .Items}}<tr><td style="padding:14px 12px;border-bottom:1px solid #e8edf2">{{.Description}}<br><span style="font-size:12px;color:#68778d">{{printf "%.6g" .Quantity}} {{.Unit}} × {{.Currency}} {{.UnitPrice}}</span></td>
<td align="right" style="padding:14px 12px;border-bottom:1px solid #e8edf2;white-space:nowrap">{{money .AmountMinor .Currency}}</td></tr>{{end}}</tbody></table>
<table role="presentation" width="100%" cellspacing="0" cellpadding="0" style="margin-top:18px">
<tr><td align="right" style="padding:6px;color:#68778d">Subtotal</td><td align="right" width="150" style="padding:6px">{{money .SubtotalMinor .Currency}}</td></tr>
<tr><td align="right" style="padding:6px;color:#68778d">Tax</td><td align="right" style="padding:6px">{{money .TaxMinor .Currency}}</td></tr>
<tr><td align="right" style="padding:14px 6px;border-top:2px solid #14243a;font-size:18px;font-weight:700">Total due</td>
<td align="right" style="padding:14px 6px;border-top:2px solid #14243a;font-size:20px;font-weight:700;color:#087f75">{{money .TotalDueMinor .Currency}}</td></tr>
</table>
{{if .DueDate}}<p style="margin-top:24px;color:#52647a;font-size:13px">Payment due {{datePtr .DueDate}}. Please contact your account administrator with any questions.</p>{{end}}
</td></tr><tr><td style="padding:18px 36px;background:#f8fafc;color:#8290a2;font-size:12px">Thank you. This invoice was issued electronically.</td></tr>
</table></td></tr></table></body></html>`))

func renderInvoiceHTML(invoice InvoiceDocument) (string, error) {
	var output bytes.Buffer
	if err := invoiceHTMLTemplate.Execute(&output, invoice); err != nil {
		return "", err
	}
	return output.String(), nil
}
