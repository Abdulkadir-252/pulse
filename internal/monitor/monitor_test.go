package monitor

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Abdulkadir-252/pulse/internal/config"
)

func target(name, url string) config.Target {
	return config.Target{Name: name, URL: url, Method: "GET", Interval: config.Duration(time.Hour), Timeout: config.Duration(200 * time.Millisecond)}
}

func newMonitor(targets ...config.Target) *Monitor {
	return New(&config.Config{Targets: targets}, nil, nil)
}

func TestCheckUpDownAndExpectedStatus(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer ok.Close()
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer broken.Close()
	m := newMonitor()

	if r := m.Check(context.Background(), target("ok", ok.URL)); !r.Up || r.Status != 200 {
		t.Errorf("healthy endpoint reported down: %+v", r)
	}
	if r := m.Check(context.Background(), target("broken", broken.URL)); r.Up || r.Err != "unexpected status 503" {
		t.Errorf("503 reported up: %+v", r)
	}
	tg := target("expect-503", broken.URL)
	tg.ExpectedStatus = 503
	if r := m.Check(context.Background(), tg); !r.Up {
		t.Errorf("expectedStatus 503 not honoured: %+v", r)
	}
}

func TestCheckTimesOut(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	r := newMonitor().Check(context.Background(), target("slow", slow.URL))
	if r.Up || !strings.Contains(r.Err, "timed out") {
		t.Errorf("slow endpoint not timed out: %+v", r)
	}
}

func TestCheckDoesNotFollowRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/login", http.StatusFound)
	}))
	defer srv.Close()
	r := newMonitor().Check(context.Background(), target("redirect", srv.URL))
	if r.Status != http.StatusFound || !r.Up {
		t.Errorf("redirect should be reported as 302 (up), got %+v", r)
	}
}

func TestCheckUnreachableHost(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens there any more
	if r := newMonitor().Check(context.Background(), target("gone", url)); r.Up || r.Err == "" {
		t.Errorf("unreachable host reported up: %+v", r)
	}
}

func TestRecordTracksStreakUptimeAndHistogram(t *testing.T) {
	m := newMonitor(target("api", "http://example.invalid"))
	for _, up := range []bool{true, true, false, false, true, false} {
		m.record("api", Result{Up: up, Latency: 300 * time.Millisecond})
	}
	s := m.Snapshot()[0]
	if s.Checks != 6 || s.Failures != 3 || s.ConsecutiveFailures != 1 {
		t.Errorf("counters wrong: %+v", s)
	}
	if s.Uptime != 0.5 {
		t.Errorf("uptime = %v, want 0.5", s.Uptime)
	}
	// 300 ms lands in the 0.5 s bucket and every larger one, but not 0.25 s.
	if s.BucketCounts[2] != 0 || s.BucketCounts[3] != 6 || s.BucketCounts[len(LatencyBuckets)-1] != 6 {
		t.Errorf("histogram wrong: %v", s.BucketCounts)
	}
}

func TestUptimeUsesOnlyRecentHistory(t *testing.T) {
	m := newMonitor(target("api", "http://example.invalid"))
	for i := 0; i < HistorySize; i++ {
		m.record("api", Result{Up: false})
	}
	for i := 0; i < HistorySize/4; i++ {
		m.record("api", Result{Up: true})
	}
	if got := m.Snapshot()[0].Uptime; got != 0.25 {
		t.Errorf("uptime = %v, want 0.25 (old failures should roll off)", got)
	}
}

func TestHistoryIsOldestFirstAndBounded(t *testing.T) {
	m := newMonitor(target("api", "http://example.invalid"))
	if h := m.Snapshot()[0].History; h == nil || len(h) != 0 {
		t.Errorf("history before any check = %v, want an empty list", h)
	}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < HistorySize+30; i++ {
		m.record("api", Result{At: start.Add(time.Duration(i) * time.Minute), Up: i%2 == 0, Latency: time.Duration(i) * time.Millisecond})
	}
	h := m.Snapshot()[0].History
	if len(h) != HistorySize {
		t.Fatalf("history has %d checks, want %d", len(h), HistorySize)
	}
	for i, c := range h {
		n := i + 30 // the first 30 rolled off
		if !c.At.Equal(start.Add(time.Duration(n)*time.Minute)) || c.Up != (n%2 == 0) || c.LatencyMs != float64(n) {
			t.Fatalf("history[%d] = %+v, want check number %d", i, c, n)
		}
	}
	h[0].Up = !h[0].Up
	if m.Snapshot()[0].History[0].Up == h[0].Up {
		t.Error("changing a snapshot changed the monitor")
	}
}

func TestReadyAfterEveryTargetCheckedOnce(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	m := newMonitor(target("a", srv.URL), target("b", srv.URL))
	if m.IsReady() {
		t.Fatal("ready before any check")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	select {
	case <-m.Ready():
	case <-time.After(3 * time.Second):
		t.Fatal("never became ready")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}
	for _, s := range m.Snapshot() {
		if !s.Checked || !s.Up {
			t.Errorf("target %s not checked/up: %+v", s.Name, s)
		}
	}
}
