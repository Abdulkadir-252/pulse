// Package server exposes Pulse over HTTP: probes, a JSON API, Prometheus metrics and a status page.
package server

import (
	"embed"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/Abdulkadir-252/pulse/internal/monitor"
)

//go:embed static
var staticFiles embed.FS

// Source is what the server needs from the monitor (an interface, so tests can fake it).
type Source interface {
	Snapshot() []monitor.Status
	IsReady() bool
}

// New returns the HTTP handler with logging and panic recovery.
func New(src Source, version string, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()

	// Liveness: the process is running and serving HTTP. Kubernetes restarts the pod if this fails.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// Readiness: every target has been checked once, so the data is meaningful.
	// Kubernetes only sends traffic to the pod after this returns 200.
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !src.IsReady() {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "starting", "reason": "first round of checks not finished"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})

	mux.HandleFunc("GET /api/targets", func(w http.ResponseWriter, _ *http.Request) {
		statuses := src.Snapshot()
		up := 0
		for _, s := range statuses {
			if s.Up {
				up++
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"version": version, "generatedAt": time.Now().UTC(), "total": len(statuses), "up": up, "targets": statuses,
		})
	})

	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		WriteMetrics(w, src.Snapshot(), version)
	})

	sub, _ := fs.Sub(staticFiles, "static")
	files := http.FileServerFS(sub)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		files.ServeHTTP(w, r)
	})

	return withRecovery(withLogging(mux, logger), logger)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func withLogging(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		// Probes and scrapes run every few seconds; keep them out of the info logs.
		level := slog.LevelInfo
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" || r.URL.Path == "/metrics" {
			level = slog.LevelDebug
		}
		logger.Log(r.Context(), level, "http request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "duration_ms", time.Since(start).Milliseconds())
	})
}

func withRecovery(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if err := recover(); err != nil {
				logger.Error("panic in handler", "error", err, "path", r.URL.Path)
				http.Error(w, "internal server error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}
