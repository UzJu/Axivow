package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoadAppliesServerTimeoutDefaults(t *testing.T) {
	c, err := Load(writeTemp(t, validYAML))
	if err != nil {
		t.Fatal(err)
	}
	if c.Limits.ServerReadTimeout.Std() != 30*time.Second {
		t.Fatalf("serverReadTimeout = %s", c.Limits.ServerReadTimeout.Std())
	}
	if c.Limits.ServerIdleTimeout.Std() != 120*time.Second {
		t.Fatalf("serverIdleTimeout = %s", c.Limits.ServerIdleTimeout.Std())
	}
}

func TestLoadParsesServerTimeouts(t *testing.T) {
	c, err := Load(writeTemp(t, validYAML+`
limits:
  serverReadTimeout: 25s
  serverIdleTimeout: 90s
`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Limits.ServerReadTimeout.Std() != 25*time.Second || c.Limits.ServerIdleTimeout.Std() != 90*time.Second {
		t.Fatalf("timeouts = %s/%s", c.Limits.ServerReadTimeout.Std(), c.Limits.ServerIdleTimeout.Std())
	}
}

func TestLoadRejectsInvalidServerTimeouts(t *testing.T) {
	cases := map[string]string{
		"read_negative":  "  serverReadTimeout: -1s\n",
		"idle_negative":  "  serverIdleTimeout: -1s\n",
		"read_zero_neg":  "  serverReadTimeout: -500ms\n",
		"idle_zero_neg":  "  serverIdleTimeout: -500ms\n",
		"read_bad_value": "  serverReadTimeout: \"soon\"\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(writeTemp(t, validYAML+"limits:\n"+body)); err == nil {
				t.Fatal("want validation error")
			}
		})
	}
}

func TestLoadRejectsNonPositiveCapacityLimits(t *testing.T) {
	cases := map[string]string{
		"request_body":    "  maxRequestBodyBytes: -1\n",
		"response_buffer": "  maxResponseBufferBytes: -1\n",
		"strict_buffer":   "  maxStrictBufferBytes: -1\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(writeTemp(t, validYAML+"limits:\n"+body)); err == nil {
				t.Fatal("want validation error")
			}
		})
	}
}

func TestLoadRejectsInspectLargerThanRequest(t *testing.T) {
	body := validYAML + "limits:\n  maxRequestBodyBytes: 1024\n  maxInspectBodyBytes: 2048\n"
	if _, err := Load(writeTemp(t, body)); err == nil || !strings.Contains(err.Error(), "maxInspectBodyBytes") {
		t.Fatalf("want maxInspectBodyBytes error, got %v", err)
	}
}
