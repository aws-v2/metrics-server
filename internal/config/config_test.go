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
