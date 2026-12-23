// Command pulse monitors HTTP endpoints and exposes their status, metrics and probes.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Abdulkadir-252/pulse/internal/config"
	"github.com/Abdulkadir-252/pulse/internal/monitor"
	"github.com/Abdulkadir-252/pulse/internal/server"
)

// version is set at build time: go build -ldflags "-X main.version=1.0.0"
var version = "dev"

func main() {
	configPath := flag.String("config", envOr("PULSE_CONFIG", "config.json"), "path to the JSON config file")
	addr := flag.String("addr", envOr("PULSE_ADDR", ":8080"), "listen address")
	healthcheck := flag.Bool("healthcheck", false, "call /healthz on -addr and exit 0 if healthy (for Docker HEALTHCHECK)")
	flag.Parse()

	if *healthcheck {
		os.Exit(runHealthcheck(*addr))
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel()}))
	if err := run(*configPath, *addr, logger); err != nil {
		logger.Error("pulse stopped with an error", "error", err)
		os.Exit(1)
	}
}

func run(configPath, addr string, logger *slog.Logger) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	logger.Info("starting pulse", "version", version, "targets", len(cfg.Targets), "addr", addr)

	// Kubernetes sends SIGTERM before stopping a pod; Ctrl-C sends SIGINT.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Listen before the first checks run: Pulse may be one of its own targets.
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("http server: %w", err)
	}

	mon := monitor.New(cfg, nil, logger)
	monitorDone := make(chan struct{})
	go func() {
		mon.Run(ctx)
		close(monitorDone)
	}()

	srv := &http.Server{
		Handler:           server.New(mon, version, logger),
		ReadHeaderTimeout: 5 * time.Second, // protects against slow-header (Slowloris) clients
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(listener) }()

	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
	case <-ctx.Done():
		logger.Info("shutdown signal received, draining connections")
	}

	// Graceful shutdown: finish in-flight requests, then stop the checkers.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	stop()
	<-monitorDone
	logger.Info("pulse stopped cleanly")
	return nil
}

func runHealthcheck(addr string) int {
	host := addr
	if len(host) > 0 && host[0] == ':' {
		host = "127.0.0.1" + host
	}
	client := &http.Client{Timeout: 3 * time.Second}
	res, err := client.Get("http://" + host + "/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, "unhealthy:", err)
		return 1
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "unhealthy: status", res.StatusCode)
		return 1
	}
	return 0
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func logLevel() slog.Level {
	var l slog.Level
	if err := l.UnmarshalText([]byte(envOr("PULSE_LOG_LEVEL", "info"))); err != nil {
		return slog.LevelInfo
	}
	return l
}
