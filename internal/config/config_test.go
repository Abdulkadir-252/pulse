package config

import (
	"strings"
	"testing"
	"time"
)

func TestParseAppliesDefaults(t *testing.T) {
	c, err := Parse([]byte(`{"targets":[{"name":"api","url":"https://example.com/health"},
		{"name":"web","url":"http://example.com","method":"head","interval":"10s","timeout":"2s","expectedStatus":204}]}`))
	if err != nil {
		t.Fatal(err)
	}
	api, web := c.Targets[0], c.Targets[1]
	if api.Method != "GET" || time.Duration(api.Interval) != DefaultInterval || time.Duration(api.Timeout) != DefaultTimeout {
		t.Errorf("defaults not applied: %+v", api)
	}
	if web.Method != "HEAD" || time.Duration(web.Interval) != 10*time.Second || web.ExpectedStatus != 204 {
		t.Errorf("overrides lost: %+v", web)
	}
}

func TestValidateReportsEveryProblem(t *testing.T) {
	_, err := Parse([]byte(`{"interval":"10s","targets":[
		{"name":"a","url":"ftp://x"},
		{"name":"a","url":"https://ok.example","method":"POST"},
		{"name":"","url":"https://ok.example","timeout":"20s"},
		{"name":"b","url":"https://ok.example","expectedStatus":999}]}`))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"absolute http(s) URL", "duplicate name", "GET or HEAD", "name is required", "shorter than the interval", "not an HTTP status"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error is missing %q:\n%v", want, err)
		}
	}
}

func TestParseRejectsTyposAndEmptyConfig(t *testing.T) {
	if _, err := Parse([]byte(`{"targetz":[]}`)); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Errorf("unknown field not rejected: %v", err)
	}
	if _, err := Parse([]byte(`{"targets":[]}`)); err == nil {
		t.Error("empty target list accepted")
	}
	if _, err := Parse([]byte(`{"interval":30,"targets":[]}`)); err == nil {
		t.Error("numeric duration accepted")
	}
}
