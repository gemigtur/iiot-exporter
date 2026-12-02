package opcua

import (
	"io"
	"log/slog"
	"testing"

	"github.com/gopcua/opcua/ua"

	"iiot-exporter/internal/config"
	"iiot-exporter/internal/metrics"
)

func TestHandleDataChangeAndBitExtraction(t *testing.T) {
	bit1 := 1
	bit3 := 3
	cfg := &config.Config{
		OPCUA: []config.OPCUAServerConfig{
			{
				Name:     "plc-1",
				Endpoint: "opc.tcp://localhost:4840",
				Tags: []config.OPCUATagConfig{
					{
						NodeID: "ns=2;s=StatusWord",
						TagMeta: config.TagMeta{
							Name:       "plc_motor_running",
							Help:       "Motor running bit",
							Type:       config.MetricTypeGauge,
							ExtractBit: &bit1,
						},
					},
					{
						NodeID: "ns=2;s=StatusWord",
						TagMeta: config.TagMeta{
							Name:       "plc_overheat_alarm",
							Help:       "Overheat alarm bit",
							Type:       config.MetricTypeGauge,
							ExtractBit: &bit3,
						},
					},
				},
			},
		},
	}

	reg := metrics.NewRegistry()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	src, err := New(cfg, cfg.OPCUA[0], reg, logger)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	if len(src.nodes) != 1 {
		t.Fatalf("expected shared node_id to deduplicate into 1 monitored node, got %d", len(src.nodes))
	}

	// 0b0010 = 2 -> bit 1 is 1, bit 3 is 0
	src.handleDataChange(&ua.MonitoredItemNotification{
		ClientHandle: src.nodes[0].handle,
		Value: &ua.DataValue{
			Status: ua.StatusOK,
			Value:  ua.MustVariant(uint16(2)),
		},
	})

	mfs, err := reg.Gatherer().Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}

	got := make(map[string]float64)
	for _, mf := range mfs {
		switch mf.GetName() {
		case "plc_motor_running", "plc_overheat_alarm":
			got[mf.GetName()] = mf.GetMetric()[0].GetGauge().GetValue()
		case "iiot_exporter_server_messages_total":
			got[mf.GetName()] = mf.GetMetric()[0].GetCounter().GetValue()
		}
	}

	if got["plc_motor_running"] != 1 {
		t.Errorf("plc_motor_running = %v, want 1", got["plc_motor_running"])
	}
	if got["plc_overheat_alarm"] != 0 {
		t.Errorf("plc_overheat_alarm = %v, want 0", got["plc_overheat_alarm"])
	}
	if got["iiot_exporter_server_messages_total"] != 1 {
		t.Errorf("messages_total = %v, want 1", got["iiot_exporter_server_messages_total"])
	}
}

func TestHandleDataChangeWithScaling(t *testing.T) {
	div := 10.0
	cfg := &config.Config{
		OPCUA: []config.OPCUAServerConfig{
			{
				Name:     "plc-1",
				Endpoint: "opc.tcp://localhost:4840",
				Tags: []config.OPCUATagConfig{
					{
						NodeID: "ns=2;s=OvenTemp",
						TagMeta: config.TagMeta{
							Name:     "oven_temperature_celsius",
							Help:     "Oven temperature in Celsius",
							Type:     config.MetricTypeGauge,
							DivideBy: &div,
						},
					},
				},
			},
		},
	}

	reg := metrics.NewRegistry()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	src, err := New(cfg, cfg.OPCUA[0], reg, logger)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	src.handleDataChange(&ua.MonitoredItemNotification{
		ClientHandle: src.nodes[0].handle,
		Value: &ua.DataValue{
			Status: ua.StatusOK,
			Value:  ua.MustVariant(int16(803)),
		},
	})

	mfs, err := reg.Gatherer().Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	for _, mf := range mfs {
		if mf.GetName() == "oven_temperature_celsius" {
			if got := mf.GetMetric()[0].GetGauge().GetValue(); got != 80.3 {
				t.Fatalf("oven_temperature_celsius = %v, want 80.3", got)
			}
			return
		}
	}
	t.Fatal("oven_temperature_celsius metric not found")
}
