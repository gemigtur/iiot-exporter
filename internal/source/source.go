package source

import "context"

// Source represents an independent industrial protocol connector (OPC UA, MQTT, etc.).
type Source interface {
	Name() string
	Protocol() string
	Run(ctx context.Context)
}
