package application

import (
	"context"
	"fmt"
	"time"

	"metrics-gateway/internal/billing"
	"metrics-gateway/internal/usage"
)

type UsageBillingRepository interface {
	FindCompletedBillingRun(ctx context.Context, tenantID string, start, end time.Time) (runID string, found bool, err error)
	LoadUsageForPeriod(ctx context.Context, tenantID string, start, end time.Time) ([]usage.Record, error)
	LoadPricingRules(ctx context.Context, start, end time.Time) ([]billing.PricingRule, error)
	PersistBillingRun(ctx context.Context, tenantID string, start, end time.Time, charges []billing.Charge) (runID string, created bool, err error)
}

type BillingRunResult struct {
	ID      string
	Created bool
	Charges []billing.Charge
}

type BillingEngine struct {
	repo UsageBillingRepository
}

func NewBillingEngine(repo UsageBillingRepository) *BillingEngine {
	return &BillingEngine{repo: repo}
}

// GenerateCharges turns one tenant's usage in a half-open billing period into
// immutable, rule-priced charge records.
func (e *BillingEngine) GenerateCharges(ctx context.Context, tenantID string, start, end time.Time) (BillingRunResult, error) {
	if tenantID == "" || !isUTCMidnight(start) || !isUTCMidnight(end) || !start.Before(end) {
		return BillingRunResult{}, fmt.Errorf("tenant and UTC-midnight billing period boundaries are required")
	}
	runID, found, err := e.repo.FindCompletedBillingRun(ctx, tenantID, start, end)
	if err != nil {
		return BillingRunResult{}, fmt.Errorf("check existing billing run: %w", err)
	}
	if found {
		return BillingRunResult{ID: runID}, nil
	}
	records, err := e.repo.LoadUsageForPeriod(ctx, tenantID, start, end)
	if err != nil {
		return BillingRunResult{}, fmt.Errorf("load usage for billing period: %w", err)
	}
	rules, err := e.repo.LoadPricingRules(ctx, start, end)
	if err != nil {
		return BillingRunResult{}, fmt.Errorf("load pricing rules: %w", err)
	}
	charges, err := billing.CalculateCharges(tenantID, start, end, records, rules)
	if err != nil {
		return BillingRunResult{}, fmt.Errorf("calculate usage charges: %w", err)
	}
	runID, created, err := e.repo.PersistBillingRun(ctx, tenantID, start, end, charges)
	if err != nil {
		return BillingRunResult{}, fmt.Errorf("persist billing run: %w", err)
	}
	if !created {
		charges = nil
	}
	return BillingRunResult{ID: runID, Created: created, Charges: charges}, nil
}

func MonthlyBillingPeriod(year int, month time.Month) (time.Time, time.Time) {
	start := time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
	return start, start.AddDate(0, 1, 0)
}

func isUTCMidnight(value time.Time) bool {
	utc := value.UTC()
	return value.Location() == time.UTC &&
		utc.Hour() == 0 && utc.Minute() == 0 && utc.Second() == 0 && utc.Nanosecond() == 0
}
