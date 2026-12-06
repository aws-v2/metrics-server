package config

import "testing"

func TestLoadNATSPrefix(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{name: "default", value: "", want: "dev.v1"},
		{name: "configured", value: "staging.v1", want: "staging.v1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("NATS_PREFIX", tt.value)

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.NATS.Prefix != tt.want {
				t.Errorf("Load().NATS.Prefix = %q, want %q", cfg.NATS.Prefix, tt.want)
			}
		})
	}
}

func TestLoadUsageHTTPConfig(t *testing.T) {
	t.Setenv("HTTP_ADDR", "127.0.0.1:8090")
	t.Setenv("USAGE_INGEST_TOKEN", "test-token")
	t.Setenv("BILLING_HTTP_TOKEN", "billing-token")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.HTTPAddr != "127.0.0.1:8090" {
		t.Errorf("Load().HTTPAddr = %q, want %q", cfg.HTTPAddr, "127.0.0.1:8090")
	}
	if cfg.UsageIngestToken != "test-token" {
		t.Errorf("Load().UsageIngestToken = %q, want configured token", cfg.UsageIngestToken)
	}
	if cfg.BillingHTTPToken != "billing-token" {
		t.Errorf("Load().BillingHTTPToken = %q, want configured token", cfg.BillingHTTPToken)
	}
}
