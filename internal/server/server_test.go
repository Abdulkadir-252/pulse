package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Abdulkadir-252/pulse/internal/monitor"
)

type fakeSource struct {
	ready    bool
	statuses []monitor.Status
}

func (f *fakeSource) Snapshot() []monitor.Status { return f.statuses }
func (f *fakeSource) IsReady() bool              { return f.ready }

func sample() []monitor.Status {
	buckets := make([]uint64, len(monitor.LatencyBuckets))
	for i := range buckets {
		buckets[i] = uint64(i + 1)
	}
	return []monitor.Status{
		{Name: "api", URL: "https://api.example.com/health", Up: true, Checked: true, Checks: 10, Uptime: 1, BucketCounts: buckets, LatencySum: 1.5, LastCheck: time.Unix(0, 0)},
		{Name: `we"ird\name`, URL: "https://x.example", Up: false, Checked: true, Checks: 4, Failures: 4, BucketCounts: make([]uint64, len(monitor.LatencyBuckets))},
	}
}

func do(t *testing.T, h http.Handler, path string) (*http.Response, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	res := rec.Result()
	body, _ := io.ReadAll(res.Body)
	return res, string(body)
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestProbes(t *testing.T) {
	src := &fakeSource{}
	h := New(src, "test", quiet)
	if res, _ := do(t, h, "/healthz"); res.StatusCode != 200 {
		t.Errorf("healthz = %d", res.StatusCode)
	}
	if res, _ := do(t, h, "/readyz"); res.StatusCode != 503 {
		t.Errorf("readyz before first checks = %d, want 503", res.StatusCode)
	}
	src.ready = true
	if res, _ := do(t, h, "/readyz"); res.StatusCode != 200 {
		t.Errorf("readyz after first checks = %d, want 200", res.StatusCode)
	}
}

func TestTargetsAPI(t *testing.T) {
	h := New(&fakeSource{ready: true, statuses: sample()}, "1.2.3", quiet)
	res, body := do(t, h, "/api/targets")
	if ct := res.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type %q", ct)
	}
	var data struct {
		Version string `json:"version"`
		Total   int    `json:"total"`
		Up      int    `json:"up"`
		Targets []map[string]any
	}
	if err := json.Unmarshal([]byte(body), &data); err != nil {
		t.Fatal(err)
	}
	if data.Version != "1.2.3" || data.Total != 2 || data.Up != 1 || data.Targets[0]["name"] != "api" {
		t.Errorf("unexpected payload: %s", body)
	}
	if strings.Contains(body, "BucketCounts") {
		t.Error("internal histogram fields leaked into the API")
	}
}

func TestMetricsFormat(t *testing.T) {
	h := New(&fakeSource{statuses: sample()}, "1.2.3", quiet)
	res, body := do(t, h, "/metrics")
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/plain; version=0.0.4") {
		t.Errorf("content type %q", res.Header.Get("Content-Type"))
	}
	for _, want := range []string{
		`pulse_build_info{version="1.2.3"} 1`,
		`pulse_target_up{target="api",url="https://api.example.com/health"} 1`,
		`pulse_target_up{target="we\"ird\\name",url="https://x.example"} 0`,
		`pulse_check_failures_total{target="we\"ird\\name"} 4`,
		`pulse_check_duration_seconds_bucket{target="api",le="0.05"} 1`,
		`pulse_check_duration_seconds_bucket{target="api",le="+Inf"} 10`,
		`pulse_check_duration_seconds_sum{target="api"} 1.5`,
		"# TYPE pulse_check_duration_seconds histogram",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q", want)
		}
	}
}

func TestStatusPageHasSecurityHeaders(t *testing.T) {
	res, body := do(t, New(&fakeSource{}, "x", quiet), "/")
	if res.StatusCode != 200 || !strings.Contains(body, "<title>Pulse") {
		t.Fatalf("status page: %d %q", res.StatusCode, body[:min(len(body), 80)])
	}
	if !strings.Contains(res.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("security headers missing")
	}
}

func TestUnknownMethodRejected(t *testing.T) {
	rec := httptest.NewRecorder()
	New(&fakeSource{}, "x", quiet).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/targets", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /api/targets = %d, want 405", rec.Code)
	}
}
