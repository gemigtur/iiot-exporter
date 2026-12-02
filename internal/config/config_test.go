package config

import (
	"testing"
	"time"
)

func TestParseValidConfigAndDefaults(t *testing.T) {
	yamlData := `
server:
  metric_prefix: factory
opcua:
  - name: plc1
    endpoint: opc.tcp://10.0.0.10:4840
    tags:
      - node_id: ns=2;s=Temp
        name: temperature_celsius
        help: Oven temperature
        labels:
          line: "1"
      - node_id: ns=2;s=Alarms
        name: alarm_overheat
        extract_bit: 2
        labels:
          line: "1"
mqtt:
  - name: broker1
    broker: tcp://10.0.0.20:1883
    tags:
      - topic: factory/line1/parts
        json_path: payload.count
        name: parts_total
        type: counter
        labels:
          line: "1"
`
	cfg, err := Parse([]byte(yamlData))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.Server.Listen != ":9686" {
		t.Errorf("expected default listen :9686, got %q", cfg.Server.Listen)
	}
	if cfg.Server.MetricsPath != "/metrics" {
		t.Errorf("expected default metrics_path /metrics, got %q", cfg.Server.MetricsPath)
	}
	if cfg.OPCUA[0].PublishInterval != time.Second {
		t.Errorf("expected default publish_interval 1s, got %v", cfg.OPCUA[0].PublishInterval)
	}
	if cfg.OPCUA[0].Tags[0].Type != MetricTypeGauge {
		t.Errorf("expected default tag type gauge, got %q", cfg.OPCUA[0].Tags[0].Type)
	}
	if cfg.MQTT[0].ClientID != "iiot-exporter-broker1" {
		t.Errorf("expected default client_id, got %q", cfg.MQTT[0].ClientID)
	}
	if cfg.FullMetricName("temperature_celsius") != "factory_temperature_celsius" {
		t.Errorf("unexpected full metric name: %q", cfg.FullMetricName("temperature_celsius"))
	}
}

func TestParseValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "no servers",
			yaml: `server: { listen: ":9686" }`,
		},
		{
			name: "invalid metric name",
			yaml: `
mqtt:
  - name: b1
    broker: tcp://localhost:1883
    tags:
      - topic: a/b
        name: 123-invalid
`,
		},
		{
			name: "conflicting metric type across shared name",
			yaml: `
mqtt:
  - name: b1
    broker: tcp://localhost:1883
    tags:
      - topic: a/1
        name: shared_metric
        type: gauge
        labels: { id: "1" }
      - topic: a/2
        name: shared_metric
        type: counter
        labels: { id: "2" }
`,
		},
		{
			name: "conflicting label keys across shared name",
			yaml: `
mqtt:
  - name: b1
    broker: tcp://localhost:1883
    tags:
      - topic: a/1
        name: shared_metric
        labels: { line: "1" }
      - topic: a/2
        name: shared_metric
        labels: { unit: "2" }
`,
		},
		{
			name: "duplicate server names",
			yaml: `
opcua:
  - name: plc1
    endpoint: opc.tcp://10.0.0.1:4840
    tags:
      - node_id: ns=2;s=A
        name: metric_a
  - name: plc1
    endpoint: opc.tcp://10.0.0.2:4840
    tags:
      - node_id: ns=2;s=B
        name: metric_b
`,
		},
		{
			name: "unknown yaml field rejected",
			yaml: `
mqtt:
  - name: b1
    broker: tcp://localhost:1883
    typo_field: true
    tags:
      - topic: a/1
        name: metric_a
`,
		},
		{
			name: "divide_by zero rejected",
			yaml: `
opcua:
  - name: plc1
    endpoint: opc.tcp://10.0.0.1:4840
    tags:
      - node_id: ns=2;s=Temp
        name: oven_temp
        divide_by: 0
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse([]byte(tc.yaml)); err == nil {
				t.Fatalf("expected validation error for %s, got nil", tc.name)
			}
		})
	}
}
