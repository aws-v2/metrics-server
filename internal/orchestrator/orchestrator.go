package orchestrator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"metrics-gateway/internal/usage"
)

var ErrMalformedUsageEvent = errors.New("malformed usage event")

type UsageStore interface {
	IngestUsage(ctx context.Context, record usage.Record) (bool, error)
}

type UsageOrchestrator struct {
	store UsageStore
}

func NewUsageOrchestrator(store UsageStore) *UsageOrchestrator {
	return &UsageOrchestrator{store: store}
}

func (o *UsageOrchestrator) Ingest(ctx context.Context, rawEvent []byte) (usage.Record, bool, error) {
	record, err := decodeUsageEvent(rawEvent)
	if err != nil {
		return usage.Record{}, false, err
	}
	inserted, err := o.store.IngestUsage(ctx, record)
	if err != nil {
		return usage.Record{}, false, err
	}
	return record, inserted, nil
}

func decodeUsageEvent(rawEvent []byte) (usage.Record, error) {
	decoder := json.NewDecoder(bytes.NewReader(rawEvent))
	decoder.DisallowUnknownFields()
	var event usage.Event
	if err := decoder.Decode(&event); err != nil {
		return usage.Record{}, fmt.Errorf("%w: %v", ErrMalformedUsageEvent, err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return usage.Record{}, fmt.Errorf("%w: request must contain one JSON object", ErrMalformedUsageEvent)
	}
	return usage.Normalize(event, rawEvent)
}
