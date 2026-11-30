package config

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// UsagePrice is what one model's tokens cost, in US dollars per million. A
// cache price left out follows the input price as the Claude API's do: a
// read 0.1 of it, a five-minute write 1.25, an hour-long write 2.
type UsagePrice struct {
	Model        string  `yaml:"model" json:"model"`
	Input        float64 `yaml:"input" json:"input"`
	Output       float64 `yaml:"output" json:"output"`
	CacheRead    float64 `yaml:"cache_read" json:"cache_read"`
	CacheWrite   float64 `yaml:"cache_write" json:"cache_write"`
	CacheWrite1h float64 `yaml:"cache_write_1h" json:"cache_write_1h"`
	// LongOver and LongFactor are a model priced by prompt length: a
	// request whose prompt is over LongOver tokens costs LongFactor times
	// as much. 0 for a model with one price.
	LongOver   int64   `yaml:"long_over" json:"long_over,omitempty"`
	LongFactor float64 `yaml:"long_factor" json:"long_factor,omitempty"`
}

// UsageFastFactor is what Claude's fast mode multiplies a price by.
const UsageFastFactor = 2

// UnmarshalYAML refuses a field it does not know, so a mistyped price is
// never silently 0.
func (p *UsagePrice) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.MappingNode {
		for i := 0; i < len(node.Content); i += 2 {
			switch key := node.Content[i].Value; key {
			case "model", "input", "output", "cache_read", "cache_write", "cache_write_1h", "long_over", "long_factor":
			default:
				return fmt.Errorf("usage.prices: unknown field %q", key)
			}
		}
	}
	type plain UsagePrice
	return node.Decode((*plain)(p))
}

func (p UsagePrice) filled() UsagePrice {
	if p.CacheRead == 0 {
		p.CacheRead = p.Input / 10
	}
	if p.CacheWrite == 0 {
		p.CacheWrite = p.Input * 1.25
	}
	if p.CacheWrite1h == 0 {
		p.CacheWrite1h = p.Input * 2
	}
	return p
}

// defaultUsagePrices are the Claude API's list prices, read from
// platform.claude.com/docs/en/about-claude/pricing on 2026-11-30.
var defaultUsagePrices = []UsagePrice{
	{Model: "claude-fable-5-2", Input: 8, Output: 40, CacheRead: 0.20},
	{Model: "claude-mythos-5-2", Input: 8, Output: 40, CacheRead: 0.20},
	{Model: "claude-fable-5-1", Input: 10, Output: 50, CacheRead: 0.25},
	{Model: "claude-mythos-5-1", Input: 10, Output: 50, CacheRead: 0.25},
	{Model: "claude-fable-5", Input: 10, Output: 50},
	{Model: "claude-mythos-5", Input: 10, Output: 50},
	{Model: "claude-opus-5-5", Input: 4, Output: 20, CacheRead: 0.20},
	{Model: "claude-opus-5", Input: 5, Output: 25},
	{Model: "claude-opus-4-8", Input: 5, Output: 25},
	{Model: "claude-opus-4-7", Input: 5, Output: 25},
	{Model: "claude-opus-4-6", Input: 5, Output: 25},
	{Model: "claude-opus-4-5", Input: 5, Output: 25},
	{Model: "claude-sonnet-5-5", Input: 2, Output: 10, CacheRead: 0.10},
	{Model: "claude-sonnet-5", Input: 2, Output: 10},
	{Model: "claude-sonnet-4-6", Input: 3, Output: 15},
	{Model: "claude-sonnet-4-5", Input: 3, Output: 15},
	{Model: "claude-haiku-5-5", Input: 0.10, Output: 0.50, LongOver: 100_000, LongFactor: 5},
	{Model: "claude-haiku-4-5", Input: 1, Output: 5},
}

// usageModelSuffix is what tools add to a model's own ID: a dated snapshot,
// a context size.
var usageModelSuffix = regexp.MustCompile(`([-@]\d{8})?(\[[^\]]*\])?$`)

// usageModel is a model's own ID in a tool's name for it: without the
// provider before it and what a tool adds after it.
func usageModel(model string) string {
	model = strings.ToLower(strings.TrimSpace(model))
	model = model[strings.LastIndex(model, "/")+1:]
	if i := strings.Index(model, "anthropic."); i >= 0 {
		model = model[i+len("anthropic."):]
	}
	return usageModelSuffix.ReplaceAllString(model, "")
}

// Price is what a model's tokens cost: usage.prices' entry for it, else the
// default; false when no price is known. A model is never priced as another.
func (u UsageConfig) Price(model string) (UsagePrice, bool) {
	name := usageModel(model)
	if name == "" {
		return UsagePrice{}, false
	}
	for _, prices := range [][]UsagePrice{u.Prices, defaultUsagePrices} {
		for _, p := range prices {
			if usageModel(p.Model) == name {
				return p.filled(), true
			}
		}
	}
	return UsagePrice{}, false
}

func checkUsagePrices(prices []UsagePrice) error {
	seen := map[string]bool{}
	for _, p := range prices {
		name := usageModel(p.Model)
		switch {
		case name == "":
			return errors.New("usage.prices: an entry needs a model")
		case seen[name]:
			return fmt.Errorf("usage.prices: %s is listed twice", p.Model)
		case min(p.Input, p.Output, p.CacheRead, p.CacheWrite, p.CacheWrite1h, p.LongFactor) < 0 || p.LongOver < 0:
			return fmt.Errorf("usage.prices: %s has a price below 0", p.Model)
		}
		seen[name] = true
	}
	return nil
}

// UsageRetentionConfig is how long token usage is kept.
type UsageRetentionConfig struct {
	// EventDays is how many days each model request is kept; after that
	// only its day's sums are. 0 is DefaultUsageEventDays.
	EventDays int `yaml:"event_days" json:"event_days"`
	// RollupDays is how many days those sums are kept. 0 is
	// DefaultUsageRollupDays.
	RollupDays int `yaml:"rollup_days" json:"rollup_days"`
}

// Token usage retention defaults, in days.
const (
	DefaultUsageEventDays  = 90
	DefaultUsageRollupDays = 365
)

// Events is how many days requests are kept.
func (r UsageRetentionConfig) Events() int {
	if r.EventDays > 0 {
		return r.EventDays
	}
	return DefaultUsageEventDays
}

// Rollups is how many days daily sums are kept, never fewer than the
// requests they are made from.
func (r UsageRetentionConfig) Rollups() int {
	days := DefaultUsageRollupDays
	if r.RollupDays > 0 {
		days = r.RollupDays
	}
	return max(days, r.Events())
}

func notNegative(v any) error {
	if v.(int) < 0 {
		return errors.New("must not be negative")
	}
	return nil
}

// checkUsage checks what usage.* says by itself, apart from its profiles.
func checkUsage(u UsageConfig) error {
	if err := checkUsagePollInterval(u.PollInterval); err != nil {
		return fmt.Errorf("usage.poll_interval: %w", err)
	}
	if err := checkUsagePrices(u.Prices); err != nil {
		return err
	}
	return checkRetention(u.Retention)
}

func checkRetention(r UsageRetentionConfig) error {
	if r.EventDays < 0 || r.RollupDays < 0 {
		return errors.New("usage.retention: days must not be negative")
	}
	return nil
}
