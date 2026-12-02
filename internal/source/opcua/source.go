package opcua

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	gopcua "github.com/gopcua/opcua"
	"github.com/gopcua/opcua/ua"

	"iiot-exporter/internal/config"
	"iiot-exporter/internal/metrics"
	"iiot-exporter/internal/source"
)

const Protocol = "opcua"

type boundTag struct {
	cfg    config.OPCUATagConfig
	metric metrics.TagMetric
}

type monitoredNode struct {
	handle uint32
	id     *ua.NodeID
	tags   []boundTag
}

// Source subscribes to monitored items on a single OPC UA server and updates metrics on change.
type Source struct {
	cfg           config.OPCUAServerConfig
	nodes         []*monitoredNode
	nodesByHandle map[uint32]*monitoredNode
	serverMetrics *metrics.ServerMetrics
	logger        *slog.Logger
}

// New creates an OPC UA Source, parses all configured node IDs, and registers server and tag metrics.
func New(
	globalCfg *config.Config,
	serverCfg config.OPCUAServerConfig,
	reg *metrics.Registry,
	logger *slog.Logger,
) (*Source, error) {
	nodesByID := make(map[string]*monitoredNode)
	nodesByHandle := make(map[uint32]*monitoredNode)
	var nodes []*monitoredNode
	var nextHandle uint32 = 1

	for _, tagCfg := range serverCfg.Tags {
		nodeID, err := ua.ParseNodeID(tagCfg.NodeID)
		if err != nil {
			return nil, fmt.Errorf("opcua[%q] tag %q invalid node_id %q: %w", serverCfg.Name, tagCfg.Name, tagCfg.NodeID, err)
		}

		fullName := globalCfg.FullMetricName(tagCfg.Name)
		tm, err := reg.RegisterTag(fullName, tagCfg.TagMeta)
		if err != nil {
			return nil, fmt.Errorf("opcua[%q] tag %q: %w", serverCfg.Name, tagCfg.Name, err)
		}

		key := nodeID.String()
		node, exists := nodesByID[key]
		if !exists {
			node = &monitoredNode{
				handle: nextHandle,
				id:     nodeID,
			}
			nextHandle++
			nodesByID[key] = node
			nodesByHandle[node.handle] = node
			nodes = append(nodes, node)
		}
		node.tags = append(node.tags, boundTag{
			cfg:    tagCfg,
			metric: tm,
		})
	}

	return &Source{
		cfg:           serverCfg,
		nodes:         nodes,
		nodesByHandle: nodesByHandle,
		serverMetrics: reg.RegisterServer(Protocol, serverCfg.Name),
		logger:        logger.With("protocol", Protocol, "server", serverCfg.Name),
	}, nil
}

func (s *Source) Name() string     { return s.cfg.Name }
func (s *Source) Protocol() string { return Protocol }

// Run maintains a subscription to the OPC UA server with automatic reconnection until ctx is cancelled.
func (s *Source) Run(ctx context.Context) {
	firstAttempt := true
	for {
		if !firstAttempt {
			s.serverMetrics.IncReconnects()
			s.logger.Info("reconnecting to opcua server", "endpoint", s.cfg.Endpoint)
		}
		firstAttempt = false

		err := s.connectAndSubscribe(ctx)
		s.serverMetrics.SetConnected(false)
		s.serverMetrics.SetSubscribedItems(0)

		if ctx.Err() != nil {
			s.logger.Info("opcua source stopped")
			return
		}

		if err != nil {
			s.serverMetrics.IncErrors()
			s.logger.Warn("opcua session ended", "error", err, "retry_in", s.cfg.ReconnectInterval)
		}

		select {
		case <-ctx.Done():
			s.logger.Info("opcua source stopped")
			return
		case <-time.After(s.cfg.ReconnectInterval):
		}
	}
}

func (s *Source) connectAndSubscribe(ctx context.Context) error {
	opts, err := s.buildClientOptions(ctx)
	if err != nil {
		return fmt.Errorf("build client options: %w", err)
	}

	client, err := gopcua.NewClient(s.cfg.Endpoint, opts...)
	if err != nil {
		return fmt.Errorf("create client: %w", err)
	}

	s.logger.Info("connecting to opcua server", "endpoint", s.cfg.Endpoint, "nodes", len(s.nodes))
	if err := client.Connect(ctx); err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Close(closeCtx)
	}()

	s.serverMetrics.SetConnected(true)
	s.logger.Info("connected to opcua server", "endpoint", s.cfg.Endpoint)

	notifyCh := make(chan *gopcua.PublishNotificationData, 256)
	sub, err := client.Subscribe(ctx, &gopcua.SubscriptionParameters{
		Interval: s.cfg.PublishInterval,
	}, notifyCh)
	if err != nil {
		return fmt.Errorf("create subscription: %w", err)
	}
	defer func() {
		cancelCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = sub.Cancel(cancelCtx)
	}()

	reqs := make([]*ua.MonitoredItemCreateRequest, 0, len(s.nodes))
	for _, n := range s.nodes {
		req := gopcua.NewMonitoredItemCreateRequestWithDefaults(n.id, ua.AttributeIDValue, n.handle)
		if s.cfg.SamplingInterval > 0 {
			req.RequestedParameters.SamplingInterval = float64(s.cfg.SamplingInterval.Milliseconds())
		}
		reqs = append(reqs, req)
	}

	res, err := sub.Monitor(ctx, ua.TimestampsToReturnBoth, reqs...)
	if err != nil {
		return fmt.Errorf("create monitored items: %w", err)
	}

	subscribed := 0
	for i, result := range res.Results {
		if result.StatusCode != ua.StatusOK {
			s.serverMetrics.IncErrors()
			s.logger.Error("failed to monitor opcua node",
				"node_id", s.nodes[i].id.String(),
				"status", result.StatusCode.Error(),
			)
			continue
		}
		subscribed++
	}
	s.serverMetrics.SetSubscribedItems(subscribed)
	s.logger.Info("opcua subscriptions active", "subscribed", subscribed, "configured", len(s.nodes))

	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-notifyCh:
			if !ok {
				return fmt.Errorf("subscription notification channel closed")
			}
			if msg.Error != nil {
				return fmt.Errorf("subscription notification error: %w", msg.Error)
			}
			if dcn, ok := msg.Value.(*ua.DataChangeNotification); ok {
				for _, item := range dcn.MonitoredItems {
					s.handleDataChange(item)
				}
			}
		}
	}
}

func (s *Source) handleDataChange(item *ua.MonitoredItemNotification) {
	node, ok := s.nodesByHandle[item.ClientHandle]
	if !ok {
		return
	}

	s.serverMetrics.IncMessages()

	if item.Value == nil {
		s.serverMetrics.IncErrors()
		s.logger.Warn("nil data value from opcua", "node_id", node.id.String())
		return
	}
	if item.Value.Status != ua.StatusOK {
		s.serverMetrics.IncErrors()
		s.logger.Warn("bad opcua data status", "node_id", node.id.String(), "status", item.Value.Status.Error())
		return
	}
	if item.Value.Value == nil {
		s.serverMetrics.IncErrors()
		s.logger.Warn("nil variant from opcua", "node_id", node.id.String())
		return
	}

	raw := item.Value.Value.Value()
	for _, tag := range node.tags {
		var (
			val float64
			err error
		)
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
			s.logger.Warn("failed to convert opcua value",
				"node_id", node.id.String(),
				"metric", tag.cfg.Name,
				"raw_type", fmt.Sprintf("%T", raw),
				"error", err,
			)
			continue
		}

		tag.metric.Update(val)
		s.logger.Debug("updated metric from opcua",
			"node_id", node.id.String(),
			"metric", tag.cfg.Name,
			"value", val,
		)
	}
}

func (s *Source) buildClientOptions(ctx context.Context) ([]gopcua.Option, error) {
	var opts []gopcua.Option

	policy := strings.TrimSpace(s.cfg.SecurityPolicy)
	modeStr := strings.TrimSpace(s.cfg.SecurityMode)
	hasSecurity := (policy != "" && !strings.EqualFold(policy, "None")) ||
		(modeStr != "" && !strings.EqualFold(modeStr, "None"))
	hasUserAuth := s.cfg.Username != ""
	hasCert := s.cfg.CertFile != "" && s.cfg.KeyFile != ""

	if hasCert {
		opts = append(opts,
			gopcua.CertificateFile(s.cfg.CertFile),
			gopcua.PrivateKeyFile(s.cfg.KeyFile),
		)
	}

	if hasSecurity || hasUserAuth {
		endpoints, err := gopcua.GetEndpoints(ctx, s.cfg.Endpoint)
		if err != nil {
			return nil, fmt.Errorf("get endpoints: %w", err)
		}

		mode := ua.MessageSecurityModeNone
		if modeStr != "" {
			mode = ua.MessageSecurityModeFromString(modeStr)
		}
		if policy == "" {
			policy = "None"
		}

		ep, err := gopcua.SelectEndpoint(endpoints, policy, mode)
		if err != nil {
			return nil, fmt.Errorf("select endpoint (policy=%s mode=%s): %w", policy, modeStr, err)
		}

		authType := ua.UserTokenTypeAnonymous
		if hasUserAuth {
			authType = ua.UserTokenTypeUserName
			opts = append(opts, gopcua.AuthUsername(s.cfg.Username, s.cfg.Password))
		}
		opts = append(opts, gopcua.SecurityFromEndpoint(ep, authType))
	}

	return opts, nil
}
