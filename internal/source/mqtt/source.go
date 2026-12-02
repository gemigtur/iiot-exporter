package mqtt

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log/slog"
	"os"
	"sort"

	paho "github.com/eclipse/paho.mqtt.golang"

	"iiot-exporter/internal/config"
	"iiot-exporter/internal/metrics"
	"iiot-exporter/internal/source"
)

const Protocol = "mqtt"

type boundTag struct {
	cfg    config.MQTTTagConfig
	metric metrics.TagMetric
}

// Source subscribes to topics on a single MQTT broker and updates Prometheus metrics on change.
type Source struct {
	cfg           config.MQTTServerConfig
	tagsByTopic   map[string][]boundTag
	topics        []string
	serverMetrics *metrics.ServerMetrics
	logger        *slog.Logger
}

// New creates an MQTT Source and registers its server and tag metrics.
func New(
	globalCfg *config.Config,
	serverCfg config.MQTTServerConfig,
	reg *metrics.Registry,
	logger *slog.Logger,
) (*Source, error) {
	tagsByTopic := make(map[string][]boundTag)
	for _, tagCfg := range serverCfg.Tags {
		fullName := globalCfg.FullMetricName(tagCfg.Name)
		tm, err := reg.RegisterTag(fullName, tagCfg.TagMeta)
		if err != nil {
			return nil, fmt.Errorf("mqtt[%q] tag %q: %w", serverCfg.Name, tagCfg.Name, err)
		}
		tagsByTopic[tagCfg.Topic] = append(tagsByTopic[tagCfg.Topic], boundTag{
			cfg:    tagCfg,
			metric: tm,
		})
	}

	topics := make([]string, 0, len(tagsByTopic))
	for topic := range tagsByTopic {
		topics = append(topics, topic)
	}
	sort.Strings(topics)

	return &Source{
		cfg:           serverCfg,
		tagsByTopic:   tagsByTopic,
		topics:        topics,
		serverMetrics: reg.RegisterServer(Protocol, serverCfg.Name),
		logger:        logger.With("protocol", Protocol, "server", serverCfg.Name),
	}, nil
}

func (s *Source) Name() string     { return s.cfg.Name }
func (s *Source) Protocol() string { return Protocol }

// Run connects to the MQTT broker, subscribes to configured topics, and runs until ctx is cancelled.
func (s *Source) Run(ctx context.Context) {
	opts, err := s.buildClientOptions()
	if err != nil {
		s.serverMetrics.IncErrors()
		s.logger.Error("invalid mqtt client options", "error", err)
		return
	}

	client := paho.NewClient(opts)
	s.logger.Info("connecting to mqtt broker", "broker", s.cfg.Broker, "topics", len(s.topics))

	connectToken := client.Connect()
	select {
	case <-ctx.Done():
		client.Disconnect(250)
		return
	case <-connectToken.Done():
		if err := connectToken.Error(); err != nil {
			s.serverMetrics.IncErrors()
			s.logger.Error("mqtt connect failed", "error", err)
		}
	}

	<-ctx.Done()
	s.logger.Info("disconnecting from mqtt broker")
	client.Disconnect(250)
	s.serverMetrics.SetConnected(false)
	s.serverMetrics.SetSubscribedItems(0)
}

func (s *Source) buildClientOptions() (*paho.ClientOptions, error) {
	opts := paho.NewClientOptions().
		AddBroker(s.cfg.Broker).
		SetClientID(s.cfg.ClientID).
		SetKeepAlive(s.cfg.KeepAlive).
		SetCleanSession(*s.cfg.CleanSession).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetConnectRetryInterval(s.cfg.ReconnectInterval).
		SetMaxReconnectInterval(s.cfg.ReconnectInterval)

	if s.cfg.Username != "" {
		opts.SetUsername(s.cfg.Username)
		opts.SetPassword(s.cfg.Password)
	}

	if s.cfg.TLS != nil {
		tlsCfg, err := buildTLSConfig(s.cfg.TLS)
		if err != nil {
			return nil, err
		}
		opts.SetTLSConfig(tlsCfg)
	}

	opts.SetOnConnectHandler(func(c paho.Client) {
		s.serverMetrics.SetConnected(true)
		s.logger.Info("connected to mqtt broker", "broker", s.cfg.Broker)
		s.subscribeAll(c)
	})

	opts.SetConnectionLostHandler(func(_ paho.Client, err error) {
		s.serverMetrics.SetConnected(false)
		s.serverMetrics.SetSubscribedItems(0)
		s.serverMetrics.IncErrors()
		s.logger.Warn("mqtt connection lost", "error", err)
	})

	opts.SetReconnectingHandler(func(_ paho.Client, _ *paho.ClientOptions) {
		s.serverMetrics.IncReconnects()
		s.logger.Info("reconnecting to mqtt broker")
	})

	return opts, nil
}

func (s *Source) subscribeAll(client paho.Client) {
	subscribed := 0
	for _, topicFilter := range s.topics {
		filter := topicFilter
		token := client.Subscribe(filter, s.cfg.QoS, func(_ paho.Client, msg paho.Message) {
			s.handleMessage(filter, msg.Topic(), msg.Payload())
		})
		token.Wait()
		if err := token.Error(); err != nil {
			s.serverMetrics.IncErrors()
			s.logger.Error("failed to subscribe to mqtt topic", "topic", filter, "error", err)
			continue
		}
		subscribed++
		s.logger.Debug("subscribed to mqtt topic", "topic", filter, "qos", s.cfg.QoS)
	}
	s.serverMetrics.SetSubscribedItems(subscribed)
	s.logger.Info("mqtt subscriptions active", "subscribed", subscribed, "configured", len(s.topics))
}

func (s *Source) handleMessage(topicFilter, actualTopic string, payload []byte) {
	s.serverMetrics.IncMessages()

	for _, tag := range s.tagsByTopic[topicFilter] {
		raw, err := source.ParsePayload(payload, tag.cfg.JSONPath)
		if err != nil {
			s.serverMetrics.IncErrors()
			s.logger.Warn("failed to parse mqtt payload",
				"topic", actualTopic,
				"metric", tag.cfg.Name,
				"json_path", tag.cfg.JSONPath,
				"error", err,
			)
			continue
		}

		var val float64
		if tag.cfg.ExtractBit != nil {
			val, err = source.ExtractBit(raw, *tag.cfg.ExtractBit)
		} else {
			val, err = source.ToFloat64(raw)
		}
		if err == nil {
			val, err = source.ApplyTransform(val, tag.cfg.Scale, tag.cfg.DivideBy, tag.cfg.Offset)
		}
		if err != nil {
			s.serverMetrics.IncErrors()
			s.logger.Warn("failed to convert mqtt value",
				"topic", actualTopic,
				"metric", tag.cfg.Name,
				"error", err,
			)
			continue
		}

		tag.metric.Update(val)
		s.logger.Debug("updated metric from mqtt",
			"topic", actualTopic,
			"metric", tag.cfg.Name,
			"value", val,
		)
	}
}

func buildTLSConfig(cfg *config.MQTTTLSConfig) (*tls.Config, error) {
	tlsCfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: cfg.InsecureSkipVerify,
	}

	if cfg.CAFile != "" {
		caPEM, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("read tls ca_file %q: %w", cfg.CAFile, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caPEM) {
			return nil, fmt.Errorf("parse tls ca_file %q: no certificates found", cfg.CAFile)
		}
		tlsCfg.RootCAs = pool
	}

	if cfg.CertFile != "" && cfg.KeyFile != "" {
		cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("load tls client keypair: %w", err)
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
	}

	return tlsCfg, nil
}
