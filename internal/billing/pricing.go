package billing

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"metrics-gateway/internal/usage"
)

var (
	ErrMissingPricingRule = errors.New("no pricing rule matches usage")
	ErrAmbiguousPricing   = errors.New("multiple pricing rules match usage")
)

var decimalPricePattern = regexp.MustCompile(`^[0-9]+(?:\.[0-9]{1,8})?$`)

type PricingRule struct {
	ID                   string            `db:"id"`
	Service              string            `db:"service"`
	Metric               string            `db:"metric"`
	Unit                 string            `db:"unit"`
	UnitPrice            string            `db:"unit_price"`
	Currency             string            `db:"currency"`
	EffectiveAt          time.Time         `db:"effective_at"`
	ExpiresAt            *time.Time        `db:"expires_at"`
	DimensionFilters     map[string]string `db:"-"`
	DimensionFiltersJSON string            `db:"dimension_filters_json"`
}

type Charge struct {
	ID                string
	TenantID          string
	ResourceID        string
	Service           string
	Metric            string
	Quantity          float64
	Unit              string
	UnitPrice         string
	Currency          string
	AmountMinor       int64
	PricingRuleID     string
	PricingDimensions map[string]string
	Description       string
	UsageEventIDs     []string
}

type chargeKey struct {
	resourceID    string
	service       string
	metric        string
	unit          string
	pricingRuleID string
}

type chargeAggregate struct {
	quantity      float64
	rule          PricingRule
	usageEventIDs []string
}

// CalculateCharges applies the single effective rule for each usage event,
// then aggregates by tenant, resource, metric, unit, and pricing rule.
func CalculateCharges(tenantID string, periodStart, periodEnd time.Time, records []usage.Record, rules []PricingRule) ([]Charge, error) {
	if tenantID == "" || !periodStart.Before(periodEnd) {
		return nil, fmt.Errorf("tenant and a non-empty billing period are required")
	}
	start := periodStart.UTC()
	end := periodEnd.UTC()
	aggregates := make(map[chargeKey]chargeAggregate)

	for _, record := range records {
		if record.OwnerID != tenantID || record.OccurredAt.Before(start) || !record.OccurredAt.Before(end) {
			continue
		}
		if !finite(record.BillableQty) || record.BillableQty < 0 {
			return nil, fmt.Errorf("event %q has an invalid billable quantity", record.EventID)
		}
		rule, err := findRule(record, rules)
		if err != nil {
			return nil, fmt.Errorf("event %q: %w", record.EventID, err)
		}
		key := chargeKey{
			resourceID: record.ResourceID, service: record.Service,
			metric: record.Metric, unit: record.BillableUnit, pricingRuleID: rule.ID,
		}
		aggregate := aggregates[key]
		aggregate.quantity += record.BillableQty
		if !finite(aggregate.quantity) {
			return nil, fmt.Errorf("aggregate for %q/%q overflowed", record.Service, record.Metric)
		}
		aggregate.rule = rule
		aggregate.usageEventIDs = append(aggregate.usageEventIDs, record.EventID)
		aggregates[key] = aggregate
	}

	charges := make([]Charge, 0, len(aggregates))
	for key, aggregate := range aggregates {
		amountMinor, err := calculateAmountMinor(aggregate.quantity, aggregate.rule.UnitPrice, aggregate.rule.Currency)
		if err != nil {
			return nil, fmt.Errorf("calculate %s/%s charge: %w", key.service, key.metric, err)
		}
		charges = append(charges, Charge{
			TenantID: tenantID, ResourceID: key.resourceID,
			Service: key.service, Metric: key.metric, Quantity: aggregate.quantity,
			Unit: key.unit, UnitPrice: aggregate.rule.UnitPrice,
			Currency: aggregate.rule.Currency, AmountMinor: amountMinor,
			PricingRuleID:     aggregate.rule.ID,
			PricingDimensions: aggregate.rule.DimensionFilters,
			Description:       chargeDescription(key.service, key.metric, key.resourceID),
			UsageEventIDs:     aggregate.usageEventIDs,
		})
	}
	sort.Slice(charges, func(i, j int) bool {
		a, b := charges[i], charges[j]
		if a.ResourceID != b.ResourceID {
			return a.ResourceID < b.ResourceID
		}
		if a.Service != b.Service {
			return a.Service < b.Service
		}
		if a.Metric != b.Metric {
			return a.Metric < b.Metric
		}
		return a.PricingRuleID < b.PricingRuleID
	})
	return charges, nil
}

func findRule(record usage.Record, rules []PricingRule) (PricingRule, error) {
	dimensions, err := eventDimensions(record.SourceEvent)
	if err != nil {
		return PricingRule{}, err
	}
	dimensions["tenant_id"] = record.OwnerID
	var match *PricingRule
	bestSpecificity := -1
	for i := range rules {
		rule := &rules[i]
		if rule.Service != record.Service || rule.Metric != record.Metric || rule.Unit != record.BillableUnit {
			continue
		}
		if record.OccurredAt.Before(rule.EffectiveAt) || (rule.ExpiresAt != nil && !record.OccurredAt.Before(*rule.ExpiresAt)) {
			continue
		}
		if err := decodeRuleDimensions(rule); err != nil {
			return PricingRule{}, err
		}
		if !dimensionsMatch(dimensions, rule.DimensionFilters) {
			continue
		}
		specificity := len(rule.DimensionFilters)
		if specificity < bestSpecificity {
			continue
		}
		if specificity == bestSpecificity {
			return PricingRule{}, ErrAmbiguousPricing
		}
		match = rule
		bestSpecificity = specificity
	}
	if match == nil {
		return PricingRule{}, ErrMissingPricingRule
	}
	if match.ID == "" || !decimalPricePattern.MatchString(match.UnitPrice) {
		return PricingRule{}, fmt.Errorf("pricing rule has invalid ID or unit price")
	}
	price, ok := new(big.Rat).SetString(match.UnitPrice)
	if !ok || price.Sign() < 0 {
		return PricingRule{}, fmt.Errorf("pricing rule has invalid unit price")
	}
	if !validCurrency(match.Currency) {
		return PricingRule{}, fmt.Errorf("pricing rule has invalid currency")
	}
	return *match, nil
}

func decodeRuleDimensions(rule *PricingRule) error {
	if rule.DimensionFilters != nil {
		return nil
	}
	if rule.DimensionFiltersJSON == "" {
		rule.DimensionFilters = map[string]string{}
		return nil
	}
	if err := json.Unmarshal([]byte(rule.DimensionFiltersJSON), &rule.DimensionFilters); err != nil {
		return fmt.Errorf("pricing rule %s has invalid dimension filters: %w", rule.ID, err)
	}
	if rule.DimensionFilters == nil {
		rule.DimensionFilters = map[string]string{}
	}
	return nil
}

func eventDimensions(rawEvent []byte) (map[string]string, error) {
	if len(rawEvent) == 0 {
		return map[string]string{}, nil
	}
	var event struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rawEvent, &event); err != nil {
		return nil, fmt.Errorf("decode source usage event: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(event.Data))
	decoder.UseNumber()
	var rawDimensions map[string]any
	if err := decoder.Decode(&rawDimensions); err != nil {
		return nil, fmt.Errorf("decode usage dimensions: %w", err)
	}
	dimensions := make(map[string]string, len(rawDimensions))
	for key, value := range rawDimensions {
		switch v := value.(type) {
		case string:
			dimensions[key] = v
		case json.Number:
			dimensions[key] = v.String()
		case bool:
			dimensions[key] = strconv.FormatBool(v)
		}
	}
	return dimensions, nil
}

func dimensionsMatch(actual, required map[string]string) bool {
	for key, expected := range required {
		if actual[key] != expected {
			return false
		}
	}
	return true
}

func calculateAmountMinor(quantity float64, unitPrice, currency string) (int64, error) {
	if !finite(quantity) || quantity < 0 || !decimalPricePattern.MatchString(unitPrice) || !validCurrency(currency) {
		return 0, fmt.Errorf("invalid quantity, unit price, or currency")
	}
	quantityRat, ok := new(big.Rat).SetString(strconv.FormatFloat(quantity, 'f', -1, 64))
	if !ok {
		return 0, fmt.Errorf("invalid quantity")
	}
	priceRat, ok := new(big.Rat).SetString(unitPrice)
	if !ok || priceRat.Sign() < 0 {
		return 0, fmt.Errorf("invalid unit price")
	}
	product := new(big.Rat).Mul(quantityRat, priceRat)
	exponent := currencyExponent(currency)
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(exponent)), nil)
	scaledNumerator := new(big.Int).Mul(product.Num(), scale)
	rounded, remainder := new(big.Int), new(big.Int)
	rounded.QuoRem(scaledNumerator, product.Denom(), remainder)
	if new(big.Int).Mul(remainder, big.NewInt(2)).Cmp(product.Denom()) >= 0 {
		rounded.Add(rounded, big.NewInt(1))
	}
	if !rounded.IsInt64() {
		return 0, fmt.Errorf("charge amount overflows the supported currency range")
	}
	return rounded.Int64(), nil
}

func currencyExponent(currency string) int {
	switch currency {
	case "BHD", "IQD", "JOD", "KWD", "LYD", "OMR", "TND":
		return 3
	case "CLP", "ISK", "JPY", "KRW", "PYG", "UGX", "VND", "XAF", "XOF", "XPF":
		return 0
	default:
		return 2
	}
}

func MinorUnitExponent(currency string) int {
	return currencyExponent(strings.ToUpper(currency))
}

func validCurrency(currency string) bool {
	if len(currency) != 3 || currency != strings.ToUpper(currency) {
		return false
	}
	for _, r := range currency {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func chargeDescription(service, metric, resourceID string) string {
	description := service + " " + strings.ReplaceAll(metric, "_", " ")
	if resourceID != "" {
		description += " - " + resourceID
	}
	return description
}
