package usage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"
)

const SchemaVersion = "1.0"

var ErrInvalidEvent = errors.New("invalid usage event")
var ErrEventIDConflict = errors.New("usage event_id was already used for a different event")

type Event struct {
	SchemaVersion string          `json:"schema_version"`
	Service       string          `json:"service"`
	SourceService string          `json:"source_service"`
	OwnerID       string          `json:"owner_id"`
	EventID       string          `json:"event_id"`
	Timestamp     string          `json:"timestamp"`
	Data          json.RawMessage `json:"data"`
}

type Record struct {
	SchemaVersion  string          `db:"-"`
	Service        string          `db:"service"`
	SourceService  string          `db:"-"`
	OwnerID        string          `db:"owner_id"`
	EventID        string          `db:"event_id"`
	ResourceID     string          `db:"resource_id"`
	OccurredAt     time.Time       `db:"occurred_at"`
	Metric         string          `db:"metric"`
	MetricType     string          `db:"-"`
	SourceQuantity float64         `db:"-"`
	SourceUnit     string          `db:"-"`
	BillableQty    float64         `db:"billable_quantity"`
	BillableUnit   string          `db:"billable_unit"`
	SourceEvent    json.RawMessage `db:"source_event"`
}

type metricData struct {
	Metric         string   `json:"metric"`
	Quantity       *float64 `json:"quantity"`
	Unit           string   `json:"unit"`
	IntervalSecond *float64 `json:"interval_seconds,omitempty"`
	ResourceID     string   `json:"resource_id,omitempty"`
	MemoryMB       *float64 `json:"memory_mb,omitempty"`
}

type metricDefinition struct {
	kind       string
	sourceUnit string
	billUnit   string
	scale      float64
}

var metricDefinitions = map[string]map[string]metricDefinition{
	"ec2": {
		"instance_runtime": {kind: "interval", sourceUnit: "seconds", billUnit: "instance_hours", scale: 1.0 / 3600},
	},
	"s3": {
		"storage_bytes": {kind: "gauge", sourceUnit: "bytes", billUnit: "gigabyte_hours", scale: 1.0 / 3_600_000_000_000},
		"request_count": {kind: "counter", sourceUnit: "count", billUnit: "requests", scale: 1},
	},
	"rds": {
		"instance_runtime": {kind: "interval", sourceUnit: "seconds", billUnit: "instance_hours", scale: 1.0 / 3600},
		"storage_bytes":    {kind: "gauge", sourceUnit: "bytes", billUnit: "gigabyte_hours", scale: 1.0 / 3_600_000_000_000},
	},
	"lambda": {
		"invocations":      {kind: "counter", sourceUnit: "count", billUnit: "invocations", scale: 1},
		"compute_duration": {kind: "interval", sourceUnit: "milliseconds", billUnit: "gigabyte_seconds", scale: 1.0 / 1000},
	},
	"sagemaker": {
		"instance_runtime": {kind: "interval", sourceUnit: "seconds", billUnit: "instance_hours", scale: 1.0 / 3600},
	},
	"api-gateway": {
		"request_count":       {kind: "counter", sourceUnit: "count", billUnit: "requests", scale: 1},
		"data_transfer_bytes": {kind: "counter", sourceUnit: "bytes", billUnit: "gigabytes", scale: 1.0 / 1_000_000_000},
	},
}

func Normalize(event Event, rawEvent []byte) (Record, error) {
	if event.SchemaVersion != SchemaVersion {
		return Record{}, invalid("unsupported schema_version %q", event.SchemaVersion)
	}
	if _, ok := metricDefinitions[event.Service]; !ok {
		return Record{}, invalid("unsupported service %q", event.Service)
	}
	if !validIdentifier(event.SourceService, 128) {
		return Record{}, invalid("source_service is required and must be an identifier")
	}
	if !validIdentifier(event.OwnerID, 200) {
		return Record{}, invalid("owner_id is required and must be an identifier")
	}
	if !validIdentifier(event.EventID, 200) {
		return Record{}, invalid("event_id is required and must be an identifier")
	}

	occurredAt, err := time.Parse(time.RFC3339Nano, event.Timestamp)
	if err != nil {
		return Record{}, invalid("timestamp must be RFC3339: %v", err)
	}
	if occurredAt.After(time.Now().Add(5 * time.Minute)) {
		return Record{}, invalid("timestamp cannot be more than five minutes in the future")
	}

	decoder := json.NewDecoder(bytes.NewReader(event.Data))
	var data metricData
	if err := decoder.Decode(&data); err != nil {
		return Record{}, invalid("data must contain a supported metric, quantity, and unit: %v", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return Record{}, invalid("data must contain one JSON object")
	}
	if data.Quantity == nil || !finite(*data.Quantity) || *data.Quantity < 0 {
		return Record{}, invalid("quantity must be a finite non-negative number")
	}
	if strings.TrimSpace(data.Metric) == "" || strings.TrimSpace(data.Unit) == "" {
		return Record{}, invalid("metric and unit are required")
	}
	definition, ok := metricDefinitions[event.Service][data.Metric]
	if !ok {
		return Record{}, invalid("metric %q is not supported for service %q", data.Metric, event.Service)
	}
	if data.Unit != definition.sourceUnit {
		return Record{}, invalid("metric %q requires unit %q", data.Metric, definition.sourceUnit)
	}

	billable := *data.Quantity * definition.scale
	switch definition.kind {
	case "gauge":
		if data.IntervalSecond == nil || !finite(*data.IntervalSecond) || *data.IntervalSecond <= 0 {
			return Record{}, invalid("gauge metric %q requires a positive finite interval_seconds", data.Metric)
		}
		billable *= *data.IntervalSecond
	case "counter", "interval":
		if data.IntervalSecond != nil {
			return Record{}, invalid("interval_seconds is only valid for gauge metrics")
		}
		if definition.kind == "counter" && math.Trunc(*data.Quantity) != *data.Quantity {
			return Record{}, invalid("counter metric %q must have a whole-number quantity", data.Metric)
		}
	default:
		return Record{}, fmt.Errorf("unsupported metric kind %q", definition.kind)
	}
	if event.Service == "lambda" && data.Metric == "compute_duration" {
		if data.MemoryMB == nil || !finite(*data.MemoryMB) || *data.MemoryMB <= 0 {
			return Record{}, invalid("lambda compute_duration requires a positive finite memory_mb")
		}
		billable *= *data.MemoryMB / 1024
	} else if data.MemoryMB != nil {
		return Record{}, invalid("memory_mb is only valid for lambda compute_duration")
	}
	if !finite(billable) {
		return Record{}, invalid("normalized billable quantity is not finite")
	}

	if len(rawEvent) == 0 {
		rawEvent, err = json.Marshal(event)
		if err != nil {
			return Record{}, fmt.Errorf("encode usage event: %w", err)
		}
	}
	return Record{
		SchemaVersion:  event.SchemaVersion,
		Service:        event.Service,
		SourceService:  event.SourceService,
		OwnerID:        event.OwnerID,
		EventID:        event.EventID,
		ResourceID:     data.ResourceID,
		OccurredAt:     occurredAt.UTC(),
		Metric:         data.Metric,
		MetricType:     definition.kind,
		SourceQuantity: *data.Quantity,
		SourceUnit:     data.Unit,
		BillableQty:    billable,
		BillableUnit:   definition.billUnit,
		SourceEvent:    rawEvent,
	}, nil
}

func validIdentifier(value string, maxLength int) bool {
	if value == "" || len(value) > maxLength || strings.TrimSpace(value) != value {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z') &&
			!(r >= 'A' && r <= 'Z') &&
			!(r >= '0' && r <= '9') &&
			r != '-' && r != '_' && r != '.' && r != ':' {
			return false
		}
	}
	return true
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidEvent, fmt.Sprintf(format, args...))
}
