package server

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/Abdulkadir-252/pulse/internal/monitor"
)

// escapeLabel escapes a Prometheus label value (backslash, double quote, newline).
func escapeLabel(v string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(v)
}

func fmtFloat(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }

// WriteMetrics writes the Prometheus text exposition format (version 0.0.4) by hand.
// It is a small, stable format, so Pulse needs no metrics library.
func WriteMetrics(w io.Writer, statuses []monitor.Status, version string) {
	p := func(format string, a ...any) { fmt.Fprintf(w, format, a...) }

	p("# HELP pulse_build_info Build information.\n# TYPE pulse_build_info gauge\n")
	p("pulse_build_info{version=\"%s\"} 1\n", escapeLabel(version))

	p("# HELP pulse_target_up Whether the last check succeeded (1) or failed (0).\n# TYPE pulse_target_up gauge\n")
	for _, s := range statuses {
		up := 0
		if s.Up {
			up = 1
		}
		p("pulse_target_up{target=\"%s\",url=\"%s\"} %d\n", escapeLabel(s.Name), escapeLabel(s.URL), up)
	}

	p("# HELP pulse_target_uptime_ratio Share of successful checks among the last %d.\n# TYPE pulse_target_uptime_ratio gauge\n", monitor.HistorySize)
	for _, s := range statuses {
		p("pulse_target_uptime_ratio{target=\"%s\"} %s\n", escapeLabel(s.Name), fmtFloat(s.Uptime))
	}

	p("# HELP pulse_checks_total Checks performed.\n# TYPE pulse_checks_total counter\n")
	for _, s := range statuses {
		p("pulse_checks_total{target=\"%s\"} %d\n", escapeLabel(s.Name), s.Checks)
	}

	p("# HELP pulse_check_failures_total Checks that failed.\n# TYPE pulse_check_failures_total counter\n")
	for _, s := range statuses {
		p("pulse_check_failures_total{target=\"%s\"} %d\n", escapeLabel(s.Name), s.Failures)
	}

	p("# HELP pulse_check_duration_seconds Time taken by each check.\n# TYPE pulse_check_duration_seconds histogram\n")
	for _, s := range statuses {
		name := escapeLabel(s.Name)
		for i, bound := range monitor.LatencyBuckets {
			p("pulse_check_duration_seconds_bucket{target=\"%s\",le=\"%s\"} %d\n", name, fmtFloat(bound), s.BucketCounts[i])
		}
		p("pulse_check_duration_seconds_bucket{target=\"%s\",le=\"+Inf\"} %d\n", name, s.Checks)
		p("pulse_check_duration_seconds_sum{target=\"%s\"} %s\n", name, fmtFloat(s.LatencySum))
		p("pulse_check_duration_seconds_count{target=\"%s\"} %d\n", name, s.Checks)
	}
}
