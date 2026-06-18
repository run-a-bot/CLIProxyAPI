package telemetry

import (
	"context"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

func TestNewProviderResourceMerge(t *testing.T) {
	cfg := config.TelemetryConfig{
		Enabled:        true,
		ServiceName:    "test-service",
		ServiceVersion: "1.0.0",
		Traces: config.TelemetrySignalConfig{
			Enabled: false,
		},
		Metrics: config.TelemetryMetricsConfig{
			Enabled: false,
		},
	}
	p, err := NewProvider(context.Background(), cfg)
	if err != nil {
		t.Fatalf("failed to create provider: %v", err)
	}
	if p == nil {
		t.Fatal("expected provider to be non-nil")
	}
}

func TestMetricReaderOptions(t *testing.T) {
	opts, err := metricReaderOptions(config.TelemetryConfig{})
	if err != nil {
		t.Fatalf("empty export interval error = %v", err)
	}
	if len(opts) != 0 {
		t.Fatalf("empty export interval opts = %d, want 0 (SDK default)", len(opts))
	}

	opts, err = metricReaderOptions(config.TelemetryConfig{
		Metrics: config.TelemetryMetricsConfig{ExportInterval: "45s"},
	})
	if err != nil {
		t.Fatalf("valid export interval error = %v", err)
	}
	if len(opts) != 1 {
		t.Fatalf("valid export interval opts = %d, want 1", len(opts))
	}

	if _, err := metricReaderOptions(config.TelemetryConfig{
		Metrics: config.TelemetryMetricsConfig{ExportInterval: "0s"},
	}); err == nil {
		t.Fatal("zero export interval error = nil, want error")
	}
}
