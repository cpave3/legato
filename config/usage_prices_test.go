package config

import (
	"strings"
	"testing"
)

func TestAPriceIsFoundForAModelAsToolsNameIt(t *testing.T) {
	t.Parallel()
	var u UsageConfig
	for model, input := range map[string]float64{
		"claude-opus-5-5": 4, "claude-opus-5": 5, "claude-opus-5-5[1m]": 4, "claude-haiku-4-5-20251001": 1,
		"anthropic/claude-sonnet-5-5": 2, "us.anthropic.claude-fable-5-2": 8,
	} {
		if p, ok := u.Price(model); !ok || p.Input != input {
			t.Errorf("price of %s = %+v, %t; want input %v", model, p, ok, input)
		}
	}
	// Never a guess: a model no price is known for has none.
	for _, model := range []string{"", "gpt-5", "manticore/gpt", "claude-opus-9", "claude-opus-5-6"} {
		if p, ok := u.Price(model); ok {
			t.Errorf("price of %q = %+v, want none", model, p)
		}
	}
}

func TestAPriceInTheConfigurationAddsToOrReplacesADefault(t *testing.T) {
	cfg, err := LoadBytes([]byte(`usage:
  prices:
    - {model: gpt-5, input: 1.25, output: 10, cache_read: 0.125}
    - {model: claude-opus-5-5, input: 3, output: 15}
`))
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := cfg.Usage.Price("manticore/gpt-5"); !ok || p.Output != 10 || p.CacheRead != 0.125 {
		t.Errorf("gpt-5 = %+v, %t", p, ok)
	}
	// What an entry leaves out follows its input price, as the API's own
	// multipliers do.
	if p, _ := cfg.Usage.Price("claude-opus-5-5"); p.Input != 3 || p.CacheRead != 0.3 || p.CacheWrite != 3.75 || p.CacheWrite1h != 6 {
		t.Errorf("claude-opus-5-5 = %+v", p)
	}
	for name, yaml := range map[string]string{
		"no model":      "{input: 1, output: 2}",
		"negative":      "{model: m, input: -1, output: 2}",
		"unknown field": "{model: m, input: 1, output: 2, outptu: 3}",
		"twice":         "{model: m, input: 1, output: 2}, {model: M, input: 1, output: 2}",
	} {
		if _, err := LoadBytes([]byte("usage:\n  prices: [" + yaml + "]\n")); err == nil || !strings.Contains(err.Error(), "usage.prices") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestUsageRetentionDefaultsAndBounds(t *testing.T) {
	t.Parallel()
	var u UsageConfig
	if u.Retention.Events() != 90 || u.Retention.Rollups() != 365 {
		t.Fatalf("defaults = %d, %d", u.Retention.Events(), u.Retention.Rollups())
	}
	u.Retention.EventDays, u.Retention.RollupDays = 30, 10
	// Rollups are made from events, so they are never kept for less.
	if u.Retention.Events() != 30 || u.Retention.Rollups() != 30 {
		t.Fatalf("set = %d, %d", u.Retention.Events(), u.Retention.Rollups())
	}
	for _, key := range []string{"usage.retention.event_days", "usage.retention.rollup_days"} {
		s, ok := LookupSetting(key)
		if !ok || s.Check == nil || s.Check(-1) == nil || s.Check(0) != nil || s.Check(30) != nil {
			t.Errorf("%s is not a setting that refuses -1: %+v", key, s)
		}
	}
}
