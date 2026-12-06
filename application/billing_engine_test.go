package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"metrics-gateway/internal/billing"
	"metrics-gateway/internal/usage"
)

type billingRepositoryStub struct {
	usageRecords []usage.Record
	rules        []billing.PricingRule
	runID        string
	created      bool
	persisted    []billing.Charge
	existingRun  string
	err          error
}

func (r *billingRepositoryStub) FindCompletedBillingRun(context.Context, string, time.Time, time.Time) (string, bool, error) {
	return r.existingRun, r.existingRun != "", r.err
}

func (r *billingRepositoryStub) LoadUsageForPeriod(context.Context, string, time.Time, time.Time) ([]usage.Record, error) {
	return r.usageRecords, r.err
}

func (r *billingRepositoryStub) LoadPricingRules(context.Context, time.Time, time.Time) ([]billing.PricingRule, error) {
	return r.rules, r.err
}

func (r *billingRepositoryStub) PersistBillingRun(_ context.Context, _ string, _, _ time.Time, charges []billing.Charge) (string, bool, error) {
	r.persisted = charges
	return r.runID, r.created, r.err
}

func TestBillingEngineGenerateCharges(t *testing.T) {
	start, end := MonthlyBillingPeriod(2026, time.December)
	repo := &billingRepositoryStub{
		usageRecords: []usage.Record{{
			EventID: "evt-1", OwnerID: "tenant-1", ResourceID: "i-001",
			Service: "ec2", Metric: "instance_runtime", BillableQty: 720,
			BillableUnit: "instance_hours", OccurredAt: start.Add(time.Hour),
		}},
		rules: []billing.PricingRule{{
			ID: "ec2-standard", Service: "ec2", Metric: "instance_runtime",
			Unit: "instance_hours", UnitPrice: "0.05", Currency: "USD",
			EffectiveAt: start.Add(-time.Hour),
		}},
		runID: "run-1", created: true,
	}

	result, err := NewBillingEngine(repo).GenerateCharges(context.Background(), "tenant-1", start, end)
	if err != nil {
		t.Fatalf("GenerateCharges() error = %v", err)
	}
	if result.ID != "run-1" || !result.Created || len(result.Charges) != 1 {
		t.Fatalf("GenerateCharges() result = %#v", result)
	}
	if result.Charges[0].AmountMinor != 3600 || len(repo.persisted) != 1 {
		t.Errorf("generated charge = %#v, persisted=%d", result.Charges[0], len(repo.persisted))
	}
}

func TestBillingEngineRejectsInvalidPeriodAndMissingRates(t *testing.T) {
	start, end := MonthlyBillingPeriod(2026, time.December)
	repo := &billingRepositoryStub{
		usageRecords: []usage.Record{{
			EventID: "evt-1", OwnerID: "tenant-1", Service: "lambda",
			Metric: "invocations", BillableQty: 1, BillableUnit: "invocations",
			OccurredAt: start,
		}},
		err: nil,
	}
	engine := NewBillingEngine(repo)
	_, err := engine.GenerateCharges(context.Background(), "tenant-1", start.Add(time.Hour), end)
	if err == nil {
		t.Fatal("GenerateCharges() accepted a non-midnight period start")
	}
	_, err = engine.GenerateCharges(context.Background(), "tenant-1", start, end)
	if !errors.Is(err, billing.ErrMissingPricingRule) {
		t.Fatalf("GenerateCharges() error = %v, want ErrMissingPricingRule", err)
	}
	if len(repo.persisted) != 0 {
		t.Fatal("billing run was persisted without a pricing rule")
	}
}

func TestMonthlyBillingPeriodUsesExclusiveNextMonthBoundary(t *testing.T) {
	start, end := MonthlyBillingPeriod(2026, time.December)
	if start.Format(time.RFC3339) != "2026-12-01T00:00:00Z" ||
		end.Format(time.RFC3339) != "2027-01-01T00:00:00Z" {
		t.Errorf("MonthlyBillingPeriod() = %s to %s", start, end)
	}
}
