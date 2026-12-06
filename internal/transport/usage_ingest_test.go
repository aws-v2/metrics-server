package transport

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"metrics-gateway/internal/orchestrator"
	"metrics-gateway/internal/usage"
)

type usageStoreFunc func(context.Context, usage.Record) (bool, error)

func (f usageStoreFunc) IngestUsage(ctx context.Context, record usage.Record) (bool, error) {
	return f(ctx, record)
}

func TestUsageHTTPHandler(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	var stored usage.Record
	svc := orchestrator.NewUsageOrchestrator(usageStoreFunc(func(_ context.Context, record usage.Record) (bool, error) {
		stored = record
		return true, nil
	}))
	handler := NewUsageHTTPHandler(logger, svc, "test-secret")
	body := `{
		"schema_version":"1.0",
		"service":"s3",
		"source_service":"storage-worker",
		"owner_id":"user-123",
		"event_id":"event-123",
		"timestamp":"2026-12-06T12:00:00Z",
		"data":{"metric":"storage_bytes","quantity":1000000000,"unit":"bytes","interval_seconds":3600,"resource_id":"bucket/archive","bucket":"archive"}
	}`

	request := httptest.NewRequest(http.MethodPost, "/api/v1/metrics/usage", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer test-secret")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("ServeHTTP() status = %d, want %d: %s", response.Code, http.StatusCreated, response.Body)
	}
	if stored.BillableQty != 1 || stored.BillableUnit != "gigabyte_hours" || stored.ResourceID != "bucket/archive" {
		t.Errorf("stored billable usage = %v %q resource=%q, want 1 gigabyte_hours for bucket/archive", stored.BillableQty, stored.BillableUnit, stored.ResourceID)
	}
}

func TestUsageHTTPHandlerRejectsInvalidEventAndReportsPersistenceErrors(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	validBody := `{"schema_version":"1.0","service":"lambda","source_service":"worker","owner_id":"u-1","event_id":"e-1","timestamp":"2026-12-06T12:00:00Z","data":{"metric":"invocations","quantity":1,"unit":"count"}}`

	tests := []struct {
		name       string
		body       string
		storeError error
		wantStatus int
	}{
		{name: "negative quantity", body: strings.Replace(validBody, `"quantity":1`, `"quantity":-1`, 1), wantStatus: http.StatusBadRequest},
		{name: "event ID conflict", body: validBody, storeError: usage.ErrEventIDConflict, wantStatus: http.StatusConflict},
		{name: "database unavailable", body: validBody, storeError: errors.New("db down"), wantStatus: http.StatusServiceUnavailable},
		{name: "duplicate", body: validBody, wantStatus: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := orchestrator.NewUsageOrchestrator(usageStoreFunc(func(context.Context, usage.Record) (bool, error) {
				return false, tt.storeError
			}))
			handler := NewUsageHTTPHandler(logger, svc, "test-secret")
			request := httptest.NewRequest(http.MethodPost, "/api/v1/metrics/usage", strings.NewReader(tt.body))
			request.Header.Set("Authorization", "Bearer test-secret")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tt.wantStatus {
				t.Fatalf("ServeHTTP() status = %d, want %d", response.Code, tt.wantStatus)
			}
		})
	}
}

func TestUsageHTTPHandlerRequiresConfiguredBearerToken(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := usageStoreFunc(func(context.Context, usage.Record) (bool, error) {
		t.Fatal("store should not be called without authentication")
		return false, nil
	})
	svc := orchestrator.NewUsageOrchestrator(store)
	for _, tt := range []struct {
		name       string
		token      string
		authHeader string
		wantStatus int
	}{
		{name: "token not configured", wantStatus: http.StatusServiceUnavailable},
		{name: "missing token", token: "secret", wantStatus: http.StatusUnauthorized},
		{name: "wrong token", token: "secret", authHeader: "Bearer wrong", wantStatus: http.StatusUnauthorized},
	} {
		t.Run(tt.name, func(t *testing.T) {
			handler := NewUsageHTTPHandler(logger, svc, tt.token)
			request := httptest.NewRequest(http.MethodPost, "/api/v1/metrics/usage", strings.NewReader("{}"))
			if tt.authHeader != "" {
				request.Header.Set("Authorization", tt.authHeader)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tt.wantStatus {
				t.Fatalf("ServeHTTP() status = %d, want %d", response.Code, tt.wantStatus)
			}
		})
	}
}
