// Package monitor checks HTTP endpoints on a schedule and keeps their recent history.
package monitor

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/Abdulkadir-252/pulse/internal/config"
)

// HistorySize is how many recent checks count towards the uptime ratio.
const HistorySize = 100

// LatencyBuckets are the Prometheus histogram bucket bounds, in seconds.
var LatencyBuckets = []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// Result is the outcome of one check.
type Result struct {
	At      time.Time
	Up      bool
	Status  int
	Latency time.Duration
	Err     string
}

// Check is one past check, as shown in a target's history.
type Check struct {
	At        time.Time `json:"at"`
	Up        bool      `json:"up"`
	LatencyMs float64   `json:"latencyMs"`
}

// Status is a read-only copy of a target's state, safe to hand to other goroutines.
type Status struct {
	Name                string    `json:"name"`
	URL                 string    `json:"url"`
	Up                  bool      `json:"up"`
	Checked             bool      `json:"checked"`
	LastCheck           time.Time `json:"lastCheck"`
	LastStatusCode      int       `json:"lastStatusCode"`
	LastLatencyMs       float64   `json:"lastLatencyMs"`
	LastError           string    `json:"lastError,omitempty"`
	ConsecutiveFailures int       `json:"consecutiveFailures"`
	Checks              uint64    `json:"checks"`
	Failures            uint64    `json:"failures"`
	Uptime              float64   `json:"uptime"` // 0..1 over the last HistorySize checks
	// The last HistorySize checks, oldest first.
	History []Check `json:"history"`
	// Histogram for Prometheus: cumulative counts per bucket, plus sum and count.
	BucketCounts []uint64 `json:"-"`
	LatencySum   float64  `json:"-"`
}

type state struct {
	target  config.Target
	last    Result
	checked bool
	streak  int
	checks  uint64
	fails   uint64
	history []Check // ring buffer
	next    int
	buckets []uint64
	sum     float64
}

// Monitor owns all targets. Every exported method is safe for concurrent use.
type Monitor struct {
	client *http.Client
	logger *slog.Logger
	now    func() time.Time

	mu      sync.RWMutex
	states  map[string]*state
	order   []string
	pending int // targets not yet checked once
	ready   chan struct{}
}

// New builds a monitor. client may be nil (a sensible default is used).
func New(cfg *config.Config, client *http.Client, logger *slog.Logger) *Monitor {
	if client == nil {
		client = &http.Client{
			// Do not follow redirects: a 301 to a login page should not count as "up" by accident.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	m := &Monitor{client: client, logger: logger, now: time.Now, states: map[string]*state{}, ready: make(chan struct{})}
	for _, t := range cfg.Targets {
		m.states[t.Name] = &state{target: t, history: make([]Check, 0, HistorySize), buckets: make([]uint64, len(LatencyBuckets))}
		m.order = append(m.order, t.Name)
	}
	m.pending = len(m.order)
	if m.pending == 0 {
		close(m.ready)
	}
	return m
}

// Run checks every target immediately, then on its own interval, until ctx is cancelled.
func (m *Monitor) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, name := range m.order {
		t := m.states[name].target
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(time.Duration(t.Interval))
			defer ticker.Stop()
			for {
				m.record(t.Name, m.Check(ctx, t))
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}
	wg.Wait()
}

// Check performs one request against t. It never panics and always returns a Result.
func (m *Monitor) Check(ctx context.Context, t config.Target) Result {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(t.Timeout))
	defer cancel()
	start := m.now()
	res := Result{At: start}

	req, err := http.NewRequestWithContext(ctx, t.Method, t.URL, nil)
	if err != nil {
		res.Err = err.Error()
		return res
	}
	req.Header.Set("User-Agent", "pulse-monitor/1.0")
	resp, err := m.client.Do(req)
	res.Latency = time.Since(start)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			res.Err = fmt.Sprintf("timed out after %s", time.Duration(t.Timeout))
		} else {
			res.Err = err.Error()
		}
		return res
	}
	// Read (a bounded amount of) the body so the connection can be reused.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	res.Status = resp.StatusCode
	if t.ExpectedStatus != 0 {
		res.Up = resp.StatusCode == t.ExpectedStatus
	} else {
		res.Up = resp.StatusCode >= 200 && resp.StatusCode < 400
	}
	if !res.Up {
		res.Err = fmt.Sprintf("unexpected status %d", resp.StatusCode)
	}
	return res
}

func (m *Monitor) record(name string, r Result) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.states[name]
	if !ok {
		return
	}
	wasUp, first := s.last.Up, !s.checked
	s.last, s.checks = r, s.checks+1
	if r.Up {
		s.streak = 0
	} else {
		s.streak++
		s.fails++
	}
	entry := Check{At: r.At, Up: r.Up, LatencyMs: milliseconds(r.Latency)}
	if len(s.history) < HistorySize {
		s.history = append(s.history, entry)
	} else {
		s.history[s.next] = entry
	}
	s.next = (s.next + 1) % HistorySize
	secs := r.Latency.Seconds()
	s.sum += secs
	for i, bound := range LatencyBuckets {
		if secs <= bound {
			s.buckets[i]++
		}
	}
	if first {
		s.checked = true
		m.pending--
		if m.pending == 0 {
			close(m.ready)
		}
	}
	// Log state changes, not every check, so logs stay useful.
	if first || wasUp != r.Up {
		level, msg := slog.LevelInfo, "target is up"
		if !r.Up {
			level, msg = slog.LevelWarn, "target is down"
		}
		m.logger.Log(context.Background(), level, msg, "target", name, "status", r.Status, "latency_ms", r.Latency.Milliseconds(), "error", r.Err)
	}
}

func milliseconds(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// inOrder copies the ring buffer, oldest check first. The caller must hold the lock.
func (s *state) inOrder() []Check {
	out := make([]Check, 0, len(s.history))
	if len(s.history) == HistorySize {
		out = append(out, s.history[s.next:]...)
		return append(out, s.history[:s.next]...)
	}
	return append(out, s.history...)
}

// Ready is closed once every target has been checked at least once.
func (m *Monitor) Ready() <-chan struct{} { return m.ready }

// IsReady reports whether every target has been checked once.
func (m *Monitor) IsReady() bool {
	select {
	case <-m.ready:
		return true
	default:
		return false
	}
}

// Snapshot returns every target's status, sorted by name.
func (m *Monitor) Snapshot() []Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Status, 0, len(m.states))
	for _, s := range m.states {
		up := 0
		for _, c := range s.history {
			if c.Up {
				up++
			}
		}
		uptime := 0.0
		if len(s.history) > 0 {
			uptime = float64(up) / float64(len(s.history))
		}
		out = append(out, Status{
			Name: s.target.Name, URL: s.target.URL, Up: s.last.Up, Checked: s.checked,
			LastCheck: s.last.At, LastStatusCode: s.last.Status,
			LastLatencyMs: milliseconds(s.last.Latency), LastError: s.last.Err,
			ConsecutiveFailures: s.streak, Checks: s.checks, Failures: s.fails, Uptime: uptime,
			History: s.inOrder(), BucketCounts: append([]uint64(nil), s.buckets...), LatencySum: s.sum,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
