# Pulse — HTTP uptime monitor for Kubernetes

[![CI/CD](https://github.com/Abdulkadir-252/pulse/actions/workflows/ci.yml/badge.svg)](https://github.com/Abdulkadir-252/pulse/actions/workflows/ci.yml)

**Live demo:** https://pulse-9odx.onrender.com (free hosting: the first visit after a quiet spell takes about a minute)

Pulse checks your HTTP endpoints on a schedule and reports whether they are up, how fast they answer and their recent uptime — as a JSON API, a live status page and **Prometheus metrics**. It is a small Go service built the way production services are run: containerised, deployed to Kubernetes, observable, and shipped by a CI/CD pipeline.

```
             ┌──────────── Pulse pod (×2) ─────────────┐
targets ◄────┤ monitor: one goroutine per target        │
(HTTP GET)   │   timeout, latency histogram, history    │
             │ HTTP server :8080                        │◄── Kubernetes probes  /healthz /readyz
             │   /api/targets  /metrics  / (status UI)  │◄── Prometheus scrape  /metrics
             └──────────────────────────────────────────┘◄── you (Service → port-forward/Ingress)
```

## Features

- **Concurrent checks** — one goroutine per target with its own interval and timeout; redirects are not followed, so a redirect to a login page cannot look "up" by accident.
- **Status page** with an overall banner and a bar for each of the last 60 checks, usable on a phone and with a screen reader.
- **Prometheus metrics** written in the text exposition format by hand (no dependencies): `pulse_target_up`, `pulse_target_uptime_ratio`, `pulse_checks_total`, `pulse_check_failures_total` and a `pulse_check_duration_seconds` histogram.
- **Kubernetes-ready** — liveness (`/healthz`) and readiness (`/readyz`, true only after the first round of checks) probes, graceful shutdown on `SIGTERM`, JSON structured logs (`log/slog`) that log state changes rather than every check.
- **Zero dependencies** — standard library only (Go 1.26+).
- **Strict config validation** — unknown fields, duplicate names, bad URLs and timeouts longer than the interval are all reported at once.

## Production practices

| Area | What is done |
|---|---|
| Container | Multi-stage build → **distroless** static image: no shell, no package manager, runs as **non-root** (UID 65532), built-in `HEALTHCHECK`. |
| Kubernetes | 2 replicas, rolling updates with `maxUnavailable: 0`, PodDisruptionBudget, resource requests/limits, **read-only root filesystem**, all Linux capabilities dropped, seccomp `RuntimeDefault`, no service-account token, namespace enforcing the **restricted Pod Security Standard**. Managed with **Kustomize** (base + overlay). |
| CI | gofmt, `go vet`, tests with the **race detector** and coverage, **govulncheck**, a graceful-shutdown test (sends `SIGTERM`, expects a clean exit). |
| Security scanning | **Trivy** scans the image and fails the build on fixable HIGH/CRITICAL CVEs. Third-party actions are pinned to commit SHAs. |
| CD | Every push spins up a real **Kubernetes cluster (kind)** in CI, deploys the manifests, waits for readiness, smoke-tests through the Service and performs a zero-downtime rolling restart. On `main` the image is published to **GitHub Container Registry**. |

## Configuration

```json
{
  "interval": "30s",
  "timeout": "5s",
  "targets": [
    { "name": "github", "url": "https://github.com" },
    { "name": "teapot", "url": "https://httpbin.org/status/418", "expectedStatus": 418, "interval": "1m" }
  ]
}
```

`method` may be `GET` (default) or `HEAD` — checks never change anything. Without `expectedStatus`, any 2xx/3xx is "up". Environment variables: `PULSE_CONFIG`, `PULSE_ADDR` (default `:8080`), `PULSE_LOG_LEVEL` (`debug`, `info`, `warn`, `error`).

## Run it

```bash
# Locally (Go 1.26+)
go run ./cmd/pulse -config config.example.json      # http://localhost:8080

# Docker
docker build -t pulse .
docker run -p 8080:8080 pulse

# Kubernetes (kind)
make kind-up deploy
kubectl -n pulse port-forward service/pulse 8080:80
```

## API

| Endpoint | Purpose |
|---|---|
| `GET /` | Status page (refreshes every 10 s) |
| `GET /api/targets` | JSON status of every target |
| `GET /metrics` | Prometheus metrics |
| `GET /healthz` | Liveness probe |
| `GET /readyz` | Readiness probe (503 until the first round of checks is done) |

## Tests

```bash
go test -race -cover ./...   # config, monitor (real HTTP test servers: up, 503, timeout, redirect, refused) and server
```

## Next steps

- Alerting (Alertmanager rules or a webhook on state change).
- Persist history (currently in memory, per pod) and de-duplicate checks across replicas with leader election.
- A Helm chart and a Grafana dashboard.

---

Built with AI-assisted development.
