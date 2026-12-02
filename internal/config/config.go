package config

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	MetricTypeGauge   MetricType = "gauge"
	MetricTypeCounter MetricType = "counter"
)

var (
	metricNameRe = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)
	labelNameRe  = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
)

type MetricType string

type Config struct {
	Server ServerConfig        `yaml:"server"`
	OPCUA  []OPCUAServerConfig `yaml:"opcua"`
	MQTT   []MQTTServerConfig  `yaml:"mqtt"`
}

type ServerConfig struct {
	Listen       string `yaml:"listen"`
	MetricsPath  string `yaml:"metrics_path"`
	MetricPrefix string `yaml:"metric_prefix"`
	LogLevel     string `yaml:"log_level"`
}

type TagMeta struct {
	Name       string            `yaml:"name"`
	Help       string            `yaml:"help"`
	Type       MetricType        `yaml:"type"`
	Labels     map[string]string `yaml:"labels"`
	ExtractBit *int              `yaml:"extract_bit,omitempty"`
	Scale      *float64          `yaml:"scale,omitempty"`
	DivideBy   *float64          `yaml:"divide_by,omitempty"`
	Offset     *float64          `yaml:"offset,omitempty"`
}

type OPCUAServerConfig struct {
	Name              string           `yaml:"name"`
	Endpoint          string           `yaml:"endpoint"`
	SecurityPolicy    string           `yaml:"security_policy"`
	SecurityMode      string           `yaml:"security_mode"`
	Username          string           `yaml:"username"`
	Password          string           `yaml:"password"`
	CertFile          string           `yaml:"cert_file"`
	KeyFile           string           `yaml:"key_file"`
	PublishInterval   time.Duration    `yaml:"publish_interval"`
	SamplingInterval  time.Duration    `yaml:"sampling_interval"`
	ReconnectInterval time.Duration    `yaml:"reconnect_interval"`
	Tags              []OPCUATagConfig `yaml:"tags"`
}

type OPCUATagConfig struct {
	NodeID  string `yaml:"node_id"`
	TagMeta `yaml:",inline"`
}

type MQTTServerConfig struct {
	Name              string          `yaml:"name"`
	Broker            string          `yaml:"broker"`
	ClientID          string          `yaml:"client_id"`
	Username          string          `yaml:"username"`
	Password          string          `yaml:"password"`
	QoS               byte            `yaml:"qos"`
	KeepAlive         time.Duration   `yaml:"keep_alive"`
	ReconnectInterval time.Duration   `yaml:"reconnect_interval"`
	CleanSession      *bool           `yaml:"clean_session"`
	TLS               *MQTTTLSConfig  `yaml:"tls"`
	Tags              []MQTTTagConfig `yaml:"tags"`
}

type MQTTTLSConfig struct {
	CAFile             string `yaml:"ca_file"`
	CertFile           string `yaml:"cert_file"`
	KeyFile            string `yaml:"key_file"`
	InsecureSkipVerify bool   `yaml:"insecure_skip_verify"`
}

type MQTTTagConfig struct {
	Topic    string `yaml:"topic"`
	JSONPath string `yaml:"json_path"`
	TagMeta  `yaml:",inline"`
}

// Load reads, applies defaults to, and validates a YAML configuration file.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	return Parse(data)
}

// Parse unmarshals, applies defaults to, and validates YAML configuration bytes.
func Parse(data []byte) (*Config, error) {
	var cfg Config
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse config yaml: %w", err)
	}

	cfg.applyDefaults()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// FullMetricName applies the optional global metric_prefix to a tag metric name.
func (c *Config) FullMetricName(name string) string {
	if c.Server.MetricPrefix == "" {
		return name
	}
	return strings.TrimSuffix(c.Server.MetricPrefix, "_") + "_" + name
}

func (c *Config) applyDefaults() {
	if c.Server.Listen == "" {
		c.Server.Listen = ":9686"
	}
	if c.Server.MetricsPath == "" {
		c.Server.MetricsPath = "/metrics"
	}
	if !strings.HasPrefix(c.Server.MetricsPath, "/") {
		c.Server.MetricsPath = "/" + c.Server.MetricsPath
	}
	if c.Server.LogLevel == "" {
		c.Server.LogLevel = "info"
	}

	for i := range c.OPCUA {
		s := &c.OPCUA[i]
		if s.PublishInterval <= 0 {
			s.PublishInterval = time.Second
		}
		if s.ReconnectInterval <= 0 {
			s.ReconnectInterval = 5 * time.Second
		}
		for j := range s.Tags {
			applyTagDefaults(&s.Tags[j].TagMeta, fmt.Sprintf("OPC UA node %s from %s", s.Tags[j].NodeID, s.Name))
		}
	}

	for i := range c.MQTT {
		s := &c.MQTT[i]
		if s.ClientID == "" && s.Name != "" {
			s.ClientID = "iiot-exporter-" + s.Name
		}
		if s.KeepAlive <= 0 {
			s.KeepAlive = 30 * time.Second
		}
		if s.ReconnectInterval <= 0 {
			s.ReconnectInterval = 5 * time.Second
		}
		if s.CleanSession == nil {
			v := true
			s.CleanSession = &v
		}
		for j := range s.Tags {
			applyTagDefaults(&s.Tags[j].TagMeta, fmt.Sprintf("MQTT topic %s from %s", s.Tags[j].Topic, s.Name))
		}
	}
}

func applyTagDefaults(t *TagMeta, defaultHelp string) {
	if t.Type == "" {
		t.Type = MetricTypeGauge
	}
	if t.Help == "" {
		t.Help = defaultHelp
	}
}

type metricSignature struct {
	metricType MetricType
	labelKeys  string
}

func (c *Config) validate() error {
	if len(c.OPCUA) == 0 && len(c.MQTT) == 0 {
		return fmt.Errorf("config must define at least one opcua or mqtt server")
	}

	if c.Server.MetricPrefix != "" && !metricNameRe.MatchString(c.Server.MetricPrefix) {
		return fmt.Errorf("invalid server.metric_prefix %q", c.Server.MetricPrefix)
	}

	switch strings.ToLower(c.Server.LogLevel) {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("invalid server.log_level %q (expected debug, info, warn, or error)", c.Server.LogLevel)
	}

	seenMetrics := make(map[string]metricSignature)

	opcuaNames := make(map[string]struct{}, len(c.OPCUA))
	for i, s := range c.OPCUA {
		if strings.TrimSpace(s.Name) == "" {
			return fmt.Errorf("opcua[%d]: name is required", i)
		}
		if _, dup := opcuaNames[s.Name]; dup {
			return fmt.Errorf("opcua[%d]: duplicate server name %q", i, s.Name)
		}
		opcuaNames[s.Name] = struct{}{}

		if strings.TrimSpace(s.Endpoint) == "" {
			return fmt.Errorf("opcua[%q]: endpoint is required", s.Name)
		}
		if (s.CertFile == "") != (s.KeyFile == "") {
			return fmt.Errorf("opcua[%q]: cert_file and key_file must both be set", s.Name)
		}
		if len(s.Tags) == 0 {
			return fmt.Errorf("opcua[%q]: at least one tag is required", s.Name)
		}

		for j, t := range s.Tags {
			if strings.TrimSpace(t.NodeID) == "" {
				return fmt.Errorf("opcua[%q].tags[%d]: node_id is required", s.Name, j)
			}
			if err := c.validateTag(fmt.Sprintf("opcua[%q].tags[%d]", s.Name, j), t.TagMeta, seenMetrics); err != nil {
				return err
			}
		}
	}

	mqttNames := make(map[string]struct{}, len(c.MQTT))
	for i, s := range c.MQTT {
		if strings.TrimSpace(s.Name) == "" {
			return fmt.Errorf("mqtt[%d]: name is required", i)
		}
		if _, dup := mqttNames[s.Name]; dup {
			return fmt.Errorf("mqtt[%d]: duplicate server name %q", i, s.Name)
		}
		mqttNames[s.Name] = struct{}{}

		if strings.TrimSpace(s.Broker) == "" {
			return fmt.Errorf("mqtt[%q]: broker is required", s.Name)
		}
		if s.QoS > 2 {
			return fmt.Errorf("mqtt[%q]: qos must be 0, 1, or 2", s.Name)
		}
		if s.TLS != nil && (s.TLS.CertFile == "") != (s.TLS.KeyFile == "") {
			return fmt.Errorf("mqtt[%q]: tls.cert_file and tls.key_file must both be set", s.Name)
		}
		if len(s.Tags) == 0 {
			return fmt.Errorf("mqtt[%q]: at least one tag is required", s.Name)
		}

		for j, t := range s.Tags {
			if strings.TrimSpace(t.Topic) == "" {
				return fmt.Errorf("mqtt[%q].tags[%d]: topic is required", s.Name, j)
			}
			if err := c.validateTag(fmt.Sprintf("mqtt[%q].tags[%d]", s.Name, j), t.TagMeta, seenMetrics); err != nil {
				return err
			}
		}
	}

	return nil
}

func (c *Config) validateTag(ctx string, t TagMeta, seen map[string]metricSignature) error {
	if strings.TrimSpace(t.Name) == "" {
		return fmt.Errorf("%s: name is required", ctx)
	}
	fullName := c.FullMetricName(t.Name)
	if !metricNameRe.MatchString(fullName) {
		return fmt.Errorf("%s: invalid prometheus metric name %q", ctx, fullName)
	}

	switch t.Type {
	case MetricTypeGauge, MetricTypeCounter:
	default:
		return fmt.Errorf("%s: invalid type %q (expected gauge or counter)", ctx, t.Type)
	}

	if t.ExtractBit != nil && (*t.ExtractBit < 0 || *t.ExtractBit > 63) {
		return fmt.Errorf("%s: extract_bit must be between 0 and 63", ctx)
	}
	if t.Scale != nil && (math.IsNaN(*t.Scale) || math.IsInf(*t.Scale, 0)) {
		return fmt.Errorf("%s: scale must be a finite number", ctx)
	}
	if t.DivideBy != nil {
		if math.IsNaN(*t.DivideBy) || math.IsInf(*t.DivideBy, 0) || *t.DivideBy == 0 {
			return fmt.Errorf("%s: divide_by must be a finite non-zero number", ctx)
		}
	}
	if t.Offset != nil && (math.IsNaN(*t.Offset) || math.IsInf(*t.Offset, 0)) {
		return fmt.Errorf("%s: offset must be a finite number", ctx)
	}

	keys := make([]string, 0, len(t.Labels))
	for k := range t.Labels {
		if !labelNameRe.MatchString(k) || strings.HasPrefix(k, "__") {
			return fmt.Errorf("%s: invalid label name %q", ctx, k)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	sig := metricSignature{
		metricType: t.Type,
		labelKeys:  strings.Join(keys, ","),
	}
	if prev, ok := seen[fullName]; ok {
		if prev.metricType != sig.metricType {
			return fmt.Errorf("%s: metric %q already registered with type %q (cannot re-register as %q)", ctx, fullName, prev.metricType, sig.metricType)
		}
		if prev.labelKeys != sig.labelKeys {
			return fmt.Errorf("%s: metric %q label keys [%s] do not match previously registered [%s]", ctx, fullName, sig.labelKeys, prev.labelKeys)
		}
	} else {
		seen[fullName] = sig
	}

	return nil
}
