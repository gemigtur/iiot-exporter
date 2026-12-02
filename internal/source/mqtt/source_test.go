package mqtt

import (
	"io"
	"log/slog"
	"testing"

	"iiot-exporter/internal/config"
	"iiot-exporter/internal/metrics"
)

func TestHandleMessageJSONAndErrors(t *testing.T) {
	cfg := &config.Config{
		MQTT: []config.MQTTServerConfig{
			{
				Name:   "broker-1",
				Broker: "tcp://localhost:1883",
				Tags: []config.MQTTTagConfig{
					{
						Topic:    "factory/line1/telemetry",
						JSONPath: "temp",
						TagMeta: config.TagMeta{
							Name: "line_temp_c",
							Help: "Line temperature",
							Type: config.MetricTypeGauge,
						},
					},
					{
						Topic:    "factory/line1/telemetry",
						JSONPath: "parts",
						TagMeta: config.TagMeta{
							Name: "line_parts_total",
							Help: "Produced parts",
							Type: config.MetricTypeCounter,
						},
					},
				},
			},
		},
	}

	reg := metrics.NewRegistry()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	src, err := New(cfg, cfg.MQTT[0], reg, logger)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	if len(src.topics) != 1 {
		t.Fatalf("expected 1 unique topic subscription, got %d", len(src.topics))
	}

	src.handleMessage("factory/line1/telemetry", "factory/line1/telemetry", []byte(`{"temp": 72.5, "parts": 10}`))
	src.handleMessage("factory/line1/telemetry", "factory/line1/telemetry", []byte(`{"temp": 73.0, "parts": 14}`))
	src.handleMessage("factory/line1/telemetry", "factory/line1/telemetry", []byte(`not-json`))

	mfs, err := reg.Gatherer().Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}

	got := make(map[string]float64)
	for _, mf := range mfs {
		switch mf.GetName() {
		case "line_temp_c":
			got[mf.GetName()] = mf.GetMetric()[0].GetGauge().GetValue()
		case "line_parts_total", "iiot_exporter_server_messages_total", "iiot_exporter_server_errors_total":
			got[mf.GetName()] = mf.GetMetric()[0].GetCounter().GetValue()
		}
	}

	if got["line_temp_c"] != 73.0 {
		t.Errorf("line_temp_c = %v, want 73.0", got["line_temp_c"])
	}
	if got["line_parts_total"] != 14 {
		t.Errorf("line_parts_total = %v, want 14", got["line_parts_total"])
	}
	if got["iiot_exporter_server_messages_total"] != 3 {
		t.Errorf("messages_total = %v, want 3", got["iiot_exporter_server_messages_total"])
	}
	if got["iiot_exporter_server_errors_total"] != 2 {
		t.Errorf("errors_total = %v, want 2 (one per tag on invalid JSON)", got["iiot_exporter_server_errors_total"])
	}
}
