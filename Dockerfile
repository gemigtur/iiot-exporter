FROM golang:1.26-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/iiot-exporter ./cmd/iiot-exporter

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/iiot-exporter /iiot-exporter
EXPOSE 9686
ENTRYPOINT ["/iiot-exporter"]
CMD ["-config", "/etc/iiot-exporter/config.yaml"]
