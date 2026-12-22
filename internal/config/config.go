// Package config loads and validates the list of endpoints Pulse monitors.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

// Duration is a time.Duration that reads from JSON strings such as "30s" or "1m".
type Duration time.Duration

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf(`duration must be a string like "30s": %w`, err)
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(time.Duration(d).String()) }

// Target is one HTTP endpoint to check.
type Target struct {
	Name           string   `json:"name"`
	URL            string   `json:"url"`
	Method         string   `json:"method,omitempty"`         // default GET
	ExpectedStatus int      `json:"expectedStatus,omitempty"` // 0 = any 2xx or 3xx
	Interval       Duration `json:"interval,omitempty"`       // default: Config.Interval
	Timeout        Duration `json:"timeout,omitempty"`        // default: Config.Timeout
}

// Config is the whole file.
type Config struct {
	Interval Duration `json:"interval"`
	Timeout  Duration `json:"timeout"`
	Targets  []Target `json:"targets"`
}

const (
	DefaultInterval = 30 * time.Second
	DefaultTimeout  = 5 * time.Second
	MinInterval     = time.Second
)

// Load reads a JSON config file. In Kubernetes it is mounted from a ConfigMap.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	return Parse(data)
}

// Parse decodes, applies defaults and validates. Unknown fields are rejected so typos fail fast.
func Parse(data []byte) (*Config, error) {
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	var c Config
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	c.applyDefaults()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *Config) applyDefaults() {
	if c.Interval == 0 {
		c.Interval = Duration(DefaultInterval)
	}
	if c.Timeout == 0 {
		c.Timeout = Duration(DefaultTimeout)
	}
	for i := range c.Targets {
		t := &c.Targets[i]
		if t.Method == "" {
			t.Method = "GET"
		}
		t.Method = strings.ToUpper(t.Method)
		if t.Interval == 0 {
			t.Interval = c.Interval
		}
		if t.Timeout == 0 {
			t.Timeout = c.Timeout
		}
	}
}

// Validate returns every problem at once, so a bad ConfigMap is fixed in one go.
func (c *Config) Validate() error {
	var errs []error
	if len(c.Targets) == 0 {
		errs = append(errs, errors.New("config has no targets"))
	}
	seen := map[string]bool{}
	for i, t := range c.Targets {
		where := fmt.Sprintf("targets[%d] (%q)", i, t.Name)
		if strings.TrimSpace(t.Name) == "" {
			errs = append(errs, fmt.Errorf("targets[%d]: name is required", i))
		} else if seen[t.Name] {
			errs = append(errs, fmt.Errorf("%s: duplicate name", where))
		}
		seen[t.Name] = true
		u, err := url.Parse(t.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, fmt.Errorf("%s: url must be an absolute http(s) URL", where))
		}
		switch t.Method {
		case "GET", "HEAD":
		default:
			errs = append(errs, fmt.Errorf("%s: method must be GET or HEAD (checks must not change anything)", where))
		}
		if t.ExpectedStatus != 0 && (t.ExpectedStatus < 100 || t.ExpectedStatus > 599) {
			errs = append(errs, fmt.Errorf("%s: expectedStatus %d is not an HTTP status", where, t.ExpectedStatus))
		}
		if time.Duration(t.Interval) < MinInterval {
			errs = append(errs, fmt.Errorf("%s: interval must be at least %s", where, MinInterval))
		}
		if t.Timeout <= 0 || t.Timeout >= t.Interval {
			errs = append(errs, fmt.Errorf("%s: timeout must be positive and shorter than the interval", where))
		}
	}
	return errors.Join(errs...)
}
