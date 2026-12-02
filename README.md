# iiot-exporter

Event-driven IIoT Prometheus / VictoriaMetrics exporter written in Go supporting multiple **OPC UA** servers and **MQTT** brokers simultaneously via subscriptions (on value change, no polling loops).

## Features

- **Multiple OPC UA & MQTT servers** in a single YAML config file
- **Subscription-based updates** (OPC UA monitored items + MQTT topic subscriptions)
- **Rich tag configuration**: metric `name`, `help`, `type` (`gauge` / `counter`), custom `labels`, value scaling (`divide_by`, `scale`, `offset`), `extract_bit` for bitmasks, and `json_path` for MQTT JSON payloads
- **Safe monotonic counters**: automatically tracks deltas and handles PLC/device counter resets
- **Per-server health metrics** exposed alongside your tags on `/metrics`:
  - `iiot_exporter_server_connected{protocol, server}`
  - `iiot_exporter_server_subscribed_items{protocol, server}`
  - `iiot_exporter_server_errors_total{protocol, server}`
  - `iiot_exporter_server_reconnects_total{protocol, server}`
  - `iiot_exporter_server_messages_total{protocol, server}`
  - `iiot_exporter_server_last_message_timestamp_seconds{protocol, server}`

## Project Structure

```text
cmd/iiot-exporter/main.go        # Entrypoint, HTTP /metrics & /healthz, graceful shutdown
internal/config/                 # YAML schema, defaults, and strict validation
internal/metrics/                # Prometheus registry, tag metrics, server health metrics
internal/source/                 # Shared Source interface and value/payload converters
internal/source/opcua/           # OPC UA client, monitored-item subscriptions & reconnect loop
internal/source/mqtt/            # MQTT client, topic subscriptions, TLS & reconnect handling
config.example.yaml              # Annotated example configuration
```

## Quick Start

```bash
cp config.example.yaml config.yaml
# Edit config.yaml with your OPC UA endpoints and/or MQTT brokers

go run ./cmd/iiot-exporter -config config.yaml
```

Override log level for debugging:

```bash
go run ./cmd/iiot-exporter -config config.yaml -log-level debug
```

Endpoints:
- `http://localhost:9686/metrics` — Prometheus / VictoriaMetrics scrape endpoint
- `http://localhost:9686/healthz` — Liveness probe

## Build & Test

```bash
go test ./...
go build -o iiot-exporter ./cmd/iiot-exporter
```

## Docker Compose

```bash
cp config.example.yaml config.yaml
# Edit config.yaml with your OPC UA endpoints and/or MQTT brokers

docker compose up -d --build
docker compose logs -f
```

