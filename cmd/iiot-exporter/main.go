package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"iiot-exporter/internal/config"
	"iiot-exporter/internal/metrics"
	"iiot-exporter/internal/source"
	mqttsource "iiot-exporter/internal/source/mqtt"
	opcuasource "iiot-exporter/internal/source/opcua"
)

func main() {
	configPath := flag.String("config", "config.yaml", "Path to YAML configuration file")
	logLevelOverride := flag.String("log-level", "", "Override log level (debug, info, warn, error)")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "configuration error: %v\n", err)
		os.Exit(1)
	}

	levelStr := cfg.Server.LogLevel
	if *logLevelOverride != "" {
		levelStr = *logLevelOverride
	}
	logger := newLogger(levelStr)

	reg := metrics.NewRegistry()

	var sources []source.Source
	for _, sCfg := range cfg.OPCUA {
		src, err := opcuasource.New(cfg, sCfg, reg, logger)
		if err != nil {
			logger.Error("failed to initialize opcua source", "server", sCfg.Name, "error", err)
			os.Exit(1)
		}
		sources = append(sources, src)
	}
	for _, sCfg := range cfg.MQTT {
		src, err := mqttsource.New(cfg, sCfg, reg, logger)
		if err != nil {
			logger.Error("failed to initialize mqtt source", "server", sCfg.Name, "error", err)
			os.Exit(1)
		}
		sources = append(sources, src)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var wg sync.WaitGroup
	for _, src := range sources {
		wg.Add(1)
		go func(s source.Source) {
			defer wg.Done()
			s.Run(ctx)
		}(src)
	}

	mux := http.NewServeMux()
	mux.Handle(cfg.Server.MetricsPath, reg.Handler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, "<html><body><h1>iiot-exporter</h1><p><a href=%q>Metrics</a></p></body></html>\n", cfg.Server.MetricsPath)
	})

	httpServer := &http.Server{
		Addr:              cfg.Server.Listen,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("starting http server",
			"listen", cfg.Server.Listen,
			"metrics_path", cfg.Server.MetricsPath,
			"sources", len(sources),
		)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-errCh:
		if err != nil {
			logger.Error("http server failed", "error", err)
			stop()
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Warn("http server shutdown error", "error", err)
	}

	wg.Wait()
	logger.Info("iiot-exporter exited cleanly")
}

func newLogger(levelStr string) *slog.Logger {
	var level slog.Level
	switch strings.ToLower(levelStr) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: level,
	}))
}
