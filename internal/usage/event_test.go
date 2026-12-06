package usage

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestNormalize(t *testing.T) {
	tests := []struct {
		name     string
		event    Event
		wantQty  float64
		wantUnit string
		wantType string
		wantErr  bool
	}{
		{
			name:    "runtime converted to hours",
			event:   testEvent("ec2", `{"metric":"instance_runtime","quantity":7200,"unit":"seconds"}`),
			wantQty: 2, wantUnit: "instance_hours", wantType: "interval",
		},
		{
			name:    "storage gauge integrated over time",
			event:   testEvent("s3", `{"metric":"storage_bytes","quantity":1000000000,"unit":"bytes","interval_seconds":3600}`),
			wantQty: 1, wantUnit: "gigabyte_hours", wantType: "gauge",
		},
		{
			name:    "counter preserved as delta",
			event:   testEvent("lambda", `{"metric":"invocations","quantity":12,"unit":"count"}`),
			wantQty: 12, wantUnit: "invocations", wantType: "counter",
		},
		{
			name:    "lambda duration converted to seconds",
			event:   testEvent("lambda", `{"metric":"compute_duration","quantity":2500,"unit":"milliseconds","memory_mb":2048,"function":"resize"}`),
			wantQty: 5, wantUnit: "gigabyte_seconds", wantType: "interval",
		},
		{
			name:    "api gateway byte counter converted to gigabytes",
			event:   testEvent("api-gateway", `{"metric":"data_transfer_bytes","quantity":1000000000,"unit":"bytes"}`),
			wantQty: 1, wantUnit: "gigabytes", wantType: "counter",
		},
		{
			name:    "sagemaker runtime converted to hours",
			event:   testEvent("sagemaker", `{"metric":"instance_runtime","quantity":1800,"unit":"seconds"}`),
			wantQty: 0.5, wantUnit: "instance_hours", wantType: "interval",
		},
		{
			name:    "negative quantity rejected",
			event:   testEvent("lambda", `{"metric":"invocations","quantity":-1,"unit":"count"}`),
			wantErr: true,
		},
		{
			name:    "gauge without interval rejected",
			event:   testEvent("s3", `{"metric":"storage_bytes","quantity":100,"unit":"bytes"}`),
			wantErr: true,
		},
		{
			name:    "wrong source unit rejected",
			event:   testEvent("ec2", `{"metric":"instance_runtime","quantity":30,"unit":"minutes"}`),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			record, err := Normalize(tt.event, nil)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Normalize() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidEvent) {
					t.Fatalf("Normalize() error = %v, want ErrInvalidEvent", err)
				}
				return
			}
			if record.BillableQty != tt.wantQty || record.BillableUnit != tt.wantUnit || record.MetricType != tt.wantType {
				t.Errorf("Normalize() = (%v, %q, %q), want (%v, %q, %q)",
					record.BillableQty, record.BillableUnit, record.MetricType, tt.wantQty, tt.wantUnit, tt.wantType)
			}
		})
	}
}

func testEvent(service, data string) Event {
	return Event{
		SchemaVersion: SchemaVersion,
		Service:       service,
		SourceService: "metrics-agent",
		OwnerID:       "user-123",
		EventID:       "event-123",
		Timestamp:     "2026-12-06T12:00:00Z",
		Data:          json.RawMessage(data),
	}
}
