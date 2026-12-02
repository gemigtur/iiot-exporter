package metrics

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"iiot-exporter/internal/config"
)

func TestRegistryServerAndTagMetrics(t *testing.T) {
	reg := NewRegistry()

	sm := reg.RegisterServer("opcua", "plc-1")
	sm.SetConnected(true)
	sm.SetSubscribedItems(3)
	sm.IncMessages()
	sm.IncErrors()
	sm.IncReconnects()

	if got := testutil.ToFloat64(reg.serverConnected.WithLabelValues("opcua", "plc-1")); got != 1 {
		t.Errorf("connected = %v, want 1", got)
	}
	if got := testutil.ToFloat64(reg.serverSubscribedItems.WithLabelValues("opcua", "plc-1")); got != 3 {
		t.Errorf("subscribed_items = %v, want 3", got)
	}
	if got := testutil.ToFloat64(reg.serverErrorsTotal.WithLabelValues("opcua", "plc-1")); got != 1 {
		t.Errorf("errors_total = %v, want 1", got)
	}
	if got := testutil.ToFloat64(reg.serverReconnectsTotal.WithLabelValues("opcua", "plc-1")); got != 1 {
		t.Errorf("reconnects_total = %v, want 1", got)
	}
	if got := testutil.ToFloat64(reg.serverMessagesTotal.WithLabelValues("opcua", "plc-1")); got != 1 {
		t.Errorf("messages_total = %v, want 1", got)
	}

	// Shared metric name with distinct label values.
	g1, err := reg.RegisterTag("temp_c", config.TagMeta{
		Name:   "temp_c",
		Help:   "Temperature",
		Type:   config.MetricTypeGauge,
		Labels: map[string]string{"line": "1"},
	})
	if err != nil {
		t.Fatalf("register g1: %v", err)
	}
	g2, err := reg.RegisterTag("temp_c", config.TagMeta{
		Name:   "temp_c",
		Help:   "Temperature",
		Type:   config.MetricTypeGauge,
		Labels: map[string]string{"line": "2"},
	})
	if err != nil {
		t.Fatalf("register g2: %v", err)
	}

	g1.Update(21.5)
	g2.Update(24.0)

	if got := testutil.ToFloat64(reg.gaugeVecs["temp_c"].WithLabelValues("1")); got != 21.5 {
		t.Errorf("line 1 temp = %v, want 21.5", got)
	}
	if got := testutil.ToFloat64(reg.gaugeVecs["temp_c"].WithLabelValues("2")); got != 24.0 {
		t.Errorf("line 2 temp = %v, want 24.0", got)
	}
}

func TestCounterTagMetricHandlesResets(t *testing.T) {
	reg := NewRegistry()
	c, err := reg.RegisterTag("parts_total", config.TagMeta{
		Name: "parts_total",
		Help: "Parts produced",
		Type: config.MetricTypeCounter,
	})
	if err != nil {
		t.Fatalf("register counter: %v", err)
	}

	c.Update(100) // initial reading -> 100
	c.Update(125) // +25 -> 125
	c.Update(125) // unchanged -> 125
	c.Update(10)  // device reset -> +10 -> 135
	c.Update(15)  // +5 -> 140

	if got := testutil.ToFloat64(reg.counters["parts_total"]); got != 140 {
		t.Errorf("counter = %v, want 140", got)
	}
}
