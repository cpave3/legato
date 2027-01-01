package workflow

import (
	"slices"
	"strings"
)

// TraceField is one field of the trace a scorer reads under trace.: its
// path, its unit, and whether it is a cost metric a threshold scorer may
// turn into a score (spec LEG-905 § Scorers, LEG-912). At a step a scorer
// reads the step's final attempt; at run, the run's steps added up. The
// eval service fills each from the run's trace, with its coverage.
type TraceField struct {
	Path string `json:"path"`
	// Unit is a number's (s, tokens, count, usd), "" for text or a list.
	Unit   string `json:"unit,omitempty"`
	Metric bool   `json:"metric,omitempty"`
}

// TraceToolCallsByName opens the path of one tool's call count:
// trace.tool_calls.by_name.<normalized name>, such as legato/report_stage.
const TraceToolCallsByName = "trace.tool_calls.by_name."

var traceFields = []TraceField{
	{Path: "trace.compactions", Unit: "count", Metric: true},
	{Path: "trace.compaction_s", Unit: "s", Metric: true},
	{Path: "trace.reopens", Unit: "count", Metric: true},
	{Path: "trace.first_verified_s", Unit: "s", Metric: true},
	{Path: "trace.verified", Unit: "count", Metric: true},
	{Path: "trace.requested_window", Unit: "tokens", Metric: true},
	{Path: "trace.observed_window", Unit: "tokens", Metric: true},
	{Path: "trace.context_before", Unit: "tokens", Metric: true},
	{Path: "trace.context_after", Unit: "tokens", Metric: true},
	{Path: "trace.next_input", Unit: "tokens", Metric: true},

	{Path: "trace.wall_s", Unit: "s", Metric: true},
	{Path: "trace.working_s", Unit: "s", Metric: true},
	{Path: "trace.waiting_s", Unit: "s", Metric: true},
	{Path: "trace.error_s", Unit: "s", Metric: true},
	{Path: "trace.tokens.total", Unit: "tokens", Metric: true},
	{Path: "trace.tokens.input", Unit: "tokens", Metric: true},
	{Path: "trace.tokens.output", Unit: "tokens", Metric: true},
	{Path: "trace.tokens.cache_read", Unit: "tokens", Metric: true},
	{Path: "trace.tokens.cache_write", Unit: "tokens", Metric: true},
	{Path: "trace.tokens.requests", Unit: "count", Metric: true},
	{Path: "trace.cost_usd", Unit: "usd", Metric: true},
	{Path: "trace.tool_calls.total", Unit: "count", Metric: true},
	{Path: "trace.tool_calls.errors", Unit: "count", Metric: true},
	{Path: "trace.retries", Unit: "count", Metric: true},
	{Path: "trace.heals", Unit: "count"},
	{Path: "trace.nudges", Unit: "count"},
	{Path: "trace.stalls", Unit: "count"},
	{Path: "trace.hook_blocks", Unit: "count"},
	{Path: "trace.permission_prompts", Unit: "count"},
	{Path: "trace.broker_refusals", Unit: "count"},
	{Path: "trace.plans", Unit: "count"},
	{Path: "trace.agent_tool"},
	{Path: "trace.tool_version"},
	{Path: "trace.tier"},
	{Path: "trace.models"},
}

// TraceFields are the fields of the trace a scorer may read, besides one
// tool's count (TraceToolCallsByName).
func TraceFields() []TraceField { return slices.Clone(traceFields) }

// TraceFieldOf is the trace field a path reads: one of TraceFields, or a
// tool's count under TraceToolCallsByName.
func TraceFieldOf(path string) (TraceField, bool) {
	for _, field := range traceFields {
		if field.Path == path {
			return field, true
		}
	}
	if name, ok := strings.CutPrefix(path, TraceToolCallsByName); ok && name != "" {
		return TraceField{Path: path, Unit: "count"}, true
	}
	return TraceField{}, false
}

func tracePaths() []string {
	out := make([]string, len(traceFields))
	for i, field := range traceFields {
		out[i] = field.Path
	}
	return out
}

// traceFieldOfNames is the trace field the leading names of a path read:
// the longest that is one, so trace.tool_calls.by_name.x reads x's count.
func traceFieldOfNames(names []string) (TraceField, bool) {
	if len(names) > 2 && strings.Join(names[:3], ".")+"." == TraceToolCallsByName {
		return TraceFieldOf(strings.Join(names, "."))
	}
	for n := len(names); n >= 2; n-- {
		if field, ok := TraceFieldOf(strings.Join(names[:n], ".")); ok {
			return field, len(names) == n
		}
	}
	return TraceField{}, false
}
