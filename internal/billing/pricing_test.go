package billing

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"metrics-gateway/internal/usage"
)

func TestCalculateChargesAggregatesUsageAndRoundsCurrency(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, 0)
	rule := PricingRule{
		ID: "ec2-hourly", Service: "ec2", Metric: "instance_runtime",
		Unit: "instance_hours", UnitPrice: "0.05", Currency: "USD",
		EffectiveAt: start.Add(-time.Hour),
	}
	records := []usage.Record{
		{EventID: "one", OwnerID: "tenant-1", ResourceID: "i-001", Service: "ec2", Metric: "instance_runtime", BillableQty: 300, BillableUnit: "instance_hours", OccurredAt: start},
		{EventID: "two", OwnerID: "tenant-1", ResourceID: "i-001", Service: "ec2", Metric: "instance_runtime", BillableQty: 420, BillableUnit: "instance_hours", OccurredAt: end.Add(-time.Second)},
		{EventID: "other-tenant", OwnerID: "tenant-2", ResourceID: "i-002", Service: "ec2", Metric: "instance_runtime", BillableQty: 900, BillableUnit: "instance_hours", OccurredAt: start},
		{EventID: "outside-period", OwnerID: "tenant-1", ResourceID: "i-001", Service: "ec2", Metric: "instance_runtime", BillableQty: 100, BillableUnit: "instance_hours", OccurredAt: end},
	}

	charges, err := CalculateCharges("tenant-1", start, end, records, []PricingRule{rule})
	if err != nil {
		t.Fatalf("CalculateCharges() error = %v", err)
	}
	if len(charges) != 1 {
		t.Fatalf("CalculateCharges() returned %d charges, want 1", len(charges))
	}
	charge := charges[0]
	if charge.Quantity != 720 || charge.AmountMinor != 3600 || charge.Currency != "USD" {
		t.Errorf("charge = quantity %v, amount %d %s; want 720, 3600 USD minor units", charge.Quantity, charge.AmountMinor, charge.Currency)
	}
	if charge.TenantID != "tenant-1" || charge.ResourceID != "i-001" || charge.PricingRuleID != rule.ID {
		t.Errorf("charge dimensions = %#v", charge)
	}
}

func TestCalculateChargesRejectsMissingAndAmbiguousPricing(t *testing.T) {
	at := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	record := usage.Record{
		EventID: "evt-1", OwnerID: "tenant-1", Service: "lambda",
		Metric: "invocations", BillableQty: 100, BillableUnit: "invocations",
		OccurredAt: at,
	}

	baseRule := PricingRule{
		ID: "lambda-rule", Service: "lambda", Metric: "invocations",
		Unit: "invocations", UnitPrice: "0.000002", Currency: "USD",
		EffectiveAt: at.Add(-time.Hour),
	}

	_, err := CalculateCharges("tenant-1", at.Add(-time.Hour), at.Add(time.Hour), []usage.Record{record}, nil)
	if !errors.Is(err, ErrMissingPricingRule) {
		t.Fatalf("CalculateCharges() error = %v, want ErrMissingPricingRule", err)
	}
	_, err = CalculateCharges("tenant-1", at.Add(-time.Hour), at.Add(time.Hour), []usage.Record{record}, []PricingRule{baseRule, baseRule})
	if !errors.Is(err, ErrAmbiguousPricing) {
		t.Fatalf("CalculateCharges() error = %v, want ErrAmbiguousPricing", err)
	}
}

func TestCalculateAmountMinorRoundsUsingCurrencyPrecision(t *testing.T) {
	tests := []struct {
		currency string
		price    string
		want     int64
	}{
		{currency: "USD", price: "0.005", want: 1},
		{currency: "JPY", price: "10.5", want: 11},
		{currency: "KWD", price: "1.2345", want: 1235},
	}
	for _, tt := range tests {
		t.Run(tt.currency, func(t *testing.T) {
			amount, err := calculateAmountMinor(1, tt.price, tt.currency)
			if err != nil {
				t.Fatalf("calculateAmountMinor() error = %v", err)
			}
			if amount != tt.want {
				t.Errorf("calculateAmountMinor() = %d, want %d", amount, tt.want)
			}
		})
	}
}

func TestCalculateChargesPrefersMostSpecificDimensionRule(t *testing.T) {
	at := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	record := usage.Record{
		EventID: "evt-1", OwnerID: "tenant-1", ResourceID: "i-001",
		Service: "ec2", Metric: "instance_runtime", BillableQty: 10,
		BillableUnit: "instance_hours", OccurredAt: at,
		SourceEvent: json.RawMessage(`{"data":{"instance_type":"c6i.large"}}`),
	}
	rules := []PricingRule{
		{
			ID: "ec2-default", Service: "ec2", Metric: "instance_runtime",
			Unit: "instance_hours", UnitPrice: "0.05", Currency: "USD",
			EffectiveAt: at.Add(-time.Hour),
		},
		{
			ID: "ec2-c6i", Service: "ec2", Metric: "instance_runtime",
			Unit: "instance_hours", UnitPrice: "0.10", Currency: "USD",
			EffectiveAt:      at.Add(-time.Hour),
			DimensionFilters: map[string]string{"instance_type": "c6i.large"},
		},
	}
	charges, err := CalculateCharges("tenant-1", at.Add(-time.Hour), at.Add(time.Hour), []usage.Record{record}, rules)
	if err != nil {
		t.Fatalf("CalculateCharges() error = %v", err)
	}
	if len(charges) != 1 || charges[0].PricingRuleID != "ec2-c6i" || charges[0].AmountMinor != 100 {
		t.Errorf("CalculateCharges() = %#v, want the dimension-specific rule and USD 1.00", charges)
	}
}
