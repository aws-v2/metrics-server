package application

import (
	"encoding/json"
	"testing"
)

func TestInvoiceResponseJSON(t *testing.T) {
	invoice := InvoiceResponse{
		ID:          "inv_123",
		Number:      "INV-123",
		Date:        "2026-12-03",
		AmountMinor: 1250,
		Amount:      "USD 12.50",
		Currency:    "USD",
		Status:      "paid",
		PDFURL:      "https://example.test/invoice.pdf",
		HostedURL:   "https://example.test/invoice",
	}

	got, err := json.Marshal(invoice)
	if err != nil {
		t.Fatalf("json.Marshal(invoice) error = %v", err)
	}
	const want = `{"id":"inv_123","number":"INV-123","date":"2026-12-03","amountMinor":1250,"amount":"USD 12.50","currency":"USD","status":"paid","pdfUrl":"https://example.test/invoice.pdf","hostedUrl":"https://example.test/invoice"}`
	if string(got) != want {
		t.Errorf("json.Marshal(invoice) = %s, want %s", got, want)
	}
}

func TestFormatInvoiceAmount(t *testing.T) {
	tests := []struct {
		name        string
		amountMinor int64
		currency    string
		want        string
	}{
		{name: "positive", amountMinor: 1250, currency: "USD", want: "USD 12.50"},
		{name: "negative", amountMinor: -5, currency: "eur", want: "EUR -0.05"},
		{name: "minimum int64", amountMinor: -9223372036854775808, currency: "USD", want: "USD -92233720368547758.08"},
		{name: "zero decimal currency", amountMinor: 1250, currency: "JPY", want: "JPY 1250"},
		{name: "three decimal currency", amountMinor: 1235, currency: "KWD", want: "KWD 1.235"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatInvoiceAmount(tt.amountMinor, tt.currency); got != tt.want {
				t.Errorf("formatInvoiceAmount(%d, %q) = %q, want %q", tt.amountMinor, tt.currency, got, tt.want)
			}
		})
	}
}
