package metrics

import (
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"iiot-exporter/internal/config"
)

// TagMetric updates a single configured tag's Prometheus metric.
type TagMetric interface {
	Update(value float64)
}

// ServerMetrics exposes operational health metrics for a single connected server.
type ServerMetrics struct {
	connected       prometheus.Gauge
	subscribedItems prometheus.Gauge
	errorsTotal     prometheus.Counter
	reconnectsTotal prometheus.Counter
	messagesTotal   prometheus.Counter
	lastMessageTs   prometheus.Gauge
}

func (s *ServerMetrics) SetConnected(connected bool) {
	if connected {
		s.connected.Set(1)
	} else {
		s.connected.Set(0)
	}
}

func (s *ServerMetrics) SetSubscribedItems(n int) {
	s.subscribedItems.Set(float64(n))
}

func (s *ServerMetrics) IncErrors() {
	s.errorsTotal.Inc()
}

func (s *ServerMetrics) IncReconnects() {
	s.reconnectsTotal.Inc()
}

func (s *ServerMetrics) IncMessages() {
	s.messagesTotal.Inc()
	s.lastMessageTs.Set(float64(time.Now().UnixNano()) / 1e9)
}

// Registry owns the Prometheus registry, server health metrics, and user tag metrics.
type Registry struct {
	prom *prometheus.Registry

	serverConnected       *prometheus.GaugeVec
	serverSubscribedItems *prometheus.GaugeVec
	serverErrorsTotal     *prometheus.CounterVec
	serverReconnectsTotal *prometheus.CounterVec
	serverMessagesTotal   *prometheus.CounterVec
	serverLastMessageTs   *prometheus.GaugeVec

	mu          sync.Mutex
	gaugeVecs   map[string]*prometheus.GaugeVec
	counterVecs map[string]*prometheus.CounterVec
	gauges      map[string]prometheus.Gauge
	counters    map[string]prometheus.Counter
}

// NewRegistry creates a dedicated Prometheus registry with exporter health and Go runtime metrics.
func NewRegistry() *Registry {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	labels := []string{"protocol", "server"}

	r := &Registry{
		prom: reg,
		serverConnected: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "iiot_exporter",
			Name:      "server_connected",
			Help:      "Whether the exporter is currently connected to the server (1 = connected, 0 = disconnected).",
		}, labels),
		serverSubscribedItems: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "iiot_exporter",
			Name:      "server_subscribed_items",
			Help:      "Number of items or topics currently subscribed on the server.",
		}, labels),
		serverErrorsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "iiot_exporter",
			Name:      "server_errors_total",
			Help:      "Total number of errors encountered for the server.",
		}, labels),
		serverReconnectsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "iiot_exporter",
			Name:      "server_reconnects_total",
			Help:      "Total number of reconnection attempts for the server.",
		}, labels),
		serverMessagesTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "iiot_exporter",
			Name:      "server_messages_total",
			Help:      "Total number of value-change messages received from the server.",
		}, labels),
		serverLastMessageTs: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "iiot_exporter",
			Name:      "server_last_message_timestamp_seconds",
			Help:      "Unix timestamp in seconds of the last message received from the server.",
		}, labels),
		gaugeVecs:   make(map[string]*prometheus.GaugeVec),
		counterVecs: make(map[string]*prometheus.CounterVec),
		gauges:      make(map[string]prometheus.Gauge),
		counters:    make(map[string]prometheus.Counter),
	}

	reg.MustRegister(
		r.serverConnected,
		r.serverSubscribedItems,
		r.serverErrorsTotal,
		r.serverReconnectsTotal,
		r.serverMessagesTotal,
		r.serverLastMessageTs,
	)

	return r
}

// Handler returns the HTTP handler serving /metrics in Prometheus exposition format.
func (r *Registry) Handler() http.Handler {
	return promhttp.HandlerFor(r.prom, promhttp.HandlerOpts{
		EnableOpenMetrics: true,
	})
}

// Gatherer returns the underlying prometheus.Gatherer for testing or inspection.
func (r *Registry) Gatherer() prometheus.Gatherer {
	return r.prom
}

// RegisterServer initializes and returns the health metrics handle for a server.
func (r *Registry) RegisterServer(protocol, server string) *ServerMetrics {
	sm := &ServerMetrics{
		connected:       r.serverConnected.WithLabelValues(protocol, server),
		subscribedItems: r.serverSubscribedItems.WithLabelValues(protocol, server),
		errorsTotal:     r.serverErrorsTotal.WithLabelValues(protocol, server),
		reconnectsTotal: r.serverReconnectsTotal.WithLabelValues(protocol, server),
		messagesTotal:   r.serverMessagesTotal.WithLabelValues(protocol, server),
		lastMessageTs:   r.serverLastMessageTs.WithLabelValues(protocol, server),
	}
	sm.connected.Set(0)
	sm.subscribedItems.Set(0)
	return sm
}

// RegisterTag registers (or reuses a matching vector for) a configured tag metric.
func (r *Registry) RegisterTag(fullName string, meta config.TagMeta) (TagMetric, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	hasLabels := len(meta.Labels) > 0
	labelNames := sortedKeys(meta.Labels)

	switch meta.Type {
	case config.MetricTypeGauge:
		if hasLabels {
			vec, ok := r.gaugeVecs[fullName]
			if !ok {
				vec = prometheus.NewGaugeVec(prometheus.GaugeOpts{
					Name: fullName,
					Help: meta.Help,
				}, labelNames)
				if err := r.prom.Register(vec); err != nil {
					return nil, fmt.Errorf("register gauge vec %q: %w", fullName, err)
				}
				r.gaugeVecs[fullName] = vec
			}
			g, err := vec.GetMetricWith(meta.Labels)
			if err != nil {
				return nil, fmt.Errorf("resolve gauge %q labels: %w", fullName, err)
			}
			return &gaugeTagMetric{gauge: g}, nil
		}

		g, ok := r.gauges[fullName]
		if !ok {
			g = prometheus.NewGauge(prometheus.GaugeOpts{
				Name: fullName,
				Help: meta.Help,
			})
			if err := r.prom.Register(g); err != nil {
				return nil, fmt.Errorf("register gauge %q: %w", fullName, err)
			}
			r.gauges[fullName] = g
		}
		return &gaugeTagMetric{gauge: g}, nil

	case config.MetricTypeCounter:
		if hasLabels {
			vec, ok := r.counterVecs[fullName]
			if !ok {
				vec = prometheus.NewCounterVec(prometheus.CounterOpts{
					Name: fullName,
					Help: meta.Help,
				}, labelNames)
				if err := r.prom.Register(vec); err != nil {
					return nil, fmt.Errorf("register counter vec %q: %w", fullName, err)
				}
				r.counterVecs[fullName] = vec
			}
			c, err := vec.GetMetricWith(meta.Labels)
			if err != nil {
				return nil, fmt.Errorf("resolve counter %q labels: %w", fullName, err)
			}
			return &counterTagMetric{counter: c}, nil
		}

		c, ok := r.counters[fullName]
		if !ok {
			c = prometheus.NewCounter(prometheus.CounterOpts{
				Name: fullName,
				Help: meta.Help,
			})
			if err := r.prom.Register(c); err != nil {
				return nil, fmt.Errorf("register counter %q: %w", fullName, err)
			}
			r.counters[fullName] = c
		}
		return &counterTagMetric{counter: c}, nil

	default:
		return nil, fmt.Errorf("unsupported metric type %q for %q", meta.Type, fullName)
	}
}

type gaugeTagMetric struct {
	gauge prometheus.Gauge
}

func (g *gaugeTagMetric) Update(value float64) {
	g.gauge.Set(value)
}

// counterTagMetric converts monotonic device counter readings into safe Prometheus counter deltas.
// If the device counter resets (new value < previous value), the new value is added as the post-reset delta.
type counterTagMetric struct {
	mu          sync.Mutex
	counter     prometheus.Counter
	initialized bool
	lastValue   float64
}

func (c *counterTagMetric) Update(value float64) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.initialized {
		c.initialized = true
		c.lastValue = value
		if value > 0 {
			c.counter.Add(value)
		}
		return
	}

	if value >= c.lastValue {
		if delta := value - c.lastValue; delta > 0 {
			c.counter.Add(delta)
		}
	} else if value > 0 {
		c.counter.Add(value)
	}
	c.lastValue = value
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
