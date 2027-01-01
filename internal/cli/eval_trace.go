package cli

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/leaf/evalsession"
	"github.com/cpave3/legato/internal/service"
)

// EvalTraceText is legato eval trace's text: each step, each of its
// attempts, and every signal with its coverage. A signal that is not known
// says so and why, never 0.
func EvalTraceText(trace *service.RunTrace) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Run %s  %s  %s", trace.RunID, trace.Workflow, trace.Status)
	if trace.TrialMode != "" {
		fmt.Fprintf(&b, "  trial %s", trace.TrialMode)
	}
	b.WriteString("\n")
	if len(trace.Steps) == 0 {
		b.WriteString("No step has started.\n")
	}
	for _, step := range trace.Steps {
		fmt.Fprintf(&b, "\n%s  %s  retries %s\n", step.Path, step.Status, countText(step.Retries))
		for _, a := range step.Attempts {
			fmt.Fprintf(&b, "  attempt %d  %s", a.Number, a.Status)
			if a.ExecutionID != "" {
				fmt.Fprintf(&b, "  execution %s", a.ExecutionID)
			}
			if len(a.ChildRuns) > 0 {
				fmt.Fprintf(&b, "  runs %s", strings.Join(a.ChildRuns, ", "))
			}
			b.WriteString("\n")
			writeSums(&b, "    ", a.TraceSums)
			if r := a.Session; r != nil {
				writeSession(&b, r)
			}
			fmt.Fprintf(&b, "    agent %s  version %s  tier %s  models %s\n", stringText(a.AgentTool), stringText(a.ToolVersion), tierText(a.Tier), signalText(a.Models, func(m []string) string {
				if len(m) == 0 {
					return "none"
				}
				return strings.Join(m, ", ")
			}))
		}
		if len(step.Attempts) > 1 {
			b.WriteString("  step total\n")
			writeSums(&b, "    ", step.Total)
		}
	}
	return b.String()
}

func writeSums(b *strings.Builder, indent string, s service.TraceSums) {
	fmt.Fprintf(b, "%swall %s  working %s  waiting %s  error %s\n", indent, msText(s.WallMS), msText(s.WorkingMS), msText(s.WaitingMS), msText(s.ErrorMS))
	fmt.Fprintf(b, "%stokens %s  cost %s\n", indent, signalText(s.Tokens, tokensText), signalText(s.CostUSD, func(v float64) string { return fmt.Sprintf("$%.2f", v) }))
	fmt.Fprintf(b, "%stool calls %s\n", indent, signalText(s.ToolCalls, toolCallsText))
	fmt.Fprintf(b, "%sstalls %s  heals %s  nudges %s\n", indent, countText(s.Stalls), countText(s.Heals), countText(s.Nudges))
	fmt.Fprintf(b, "%shook blocks %s  permission prompts %s  broker refusals %s  plans %s\n", indent, countText(s.HookBlocks), countText(s.PermissionPrompts), countText(s.BrokerRefusals), countText(s.Plans))
}

// signalText is a signal's value as show gives it, with its coverage when
// it is not captured in full; one with no value is its coverage alone.
func signalText[T any](s service.Signal[T], show func(T) string) string {
	words := strings.ReplaceAll(s.Coverage.State, "_", " ")
	if s.Coverage.Reason != "" {
		words += " (" + s.Coverage.Reason + ")"
	}
	if s.Value == nil {
		return words
	}
	if s.Coverage.State == service.CoverageCaptured {
		return show(*s.Value)
	}
	return show(*s.Value) + " " + words
}

func countText(s service.Signal[int64]) string {
	return signalText(s, func(v int64) string { return fmt.Sprint(v) })
}

func msText(s service.Signal[int64]) string {
	return signalText(s, func(v int64) string {
		return (time.Duration(v) * time.Millisecond).Round(100 * time.Millisecond).String()
	})
}

func stringText(s service.Signal[string]) string {
	return signalText(s, func(v string) string { return v })
}

func tierText(s service.Signal[string]) string {
	return signalText(s, func(v string) string {
		if v == "" {
			return "base"
		}
		return v
	})
}

func tokensText(t service.TraceTokens) string {
	parts := make([]string, 0, len(t.Models))
	for _, m := range t.Models {
		parts = append(parts, fmt.Sprintf("%s %d", m.Model, m.Total))
	}
	text := fmt.Sprintf("%d (%d requests", t.Total, t.Requests)
	if len(parts) > 0 {
		text += "; " + strings.Join(parts, ", ")
	}
	return text + ")"
}

func toolCallsText(c service.TraceToolCalls) string {
	names := make([]string, 0, len(c.ByName))
	for name := range c.ByName {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s %d", name, c.ByName[name]))
	}
	text := fmt.Sprintf("%d", c.Total)
	if c.Errors > 0 {
		text += fmt.Sprintf(" (%d failed)", c.Errors)
	}
	if len(parts) > 0 {
		text += ": " + strings.Join(parts, ", ")
	}
	return text
}

func writeSession(b *strings.Builder, r *evalsession.Report) {
	size := func(s *evalsession.Size) string {
		if s == nil {
			return "unavailable"
		}
		return fmt.Sprintf("%d %s", s.Tokens, s.Source)
	}
	requested := "default"
	if r.Requested != nil {
		requested = fmt.Sprint(*r.Requested)
	}
	fmt.Fprintf(b, "    window requested %s  observed %d  capacity %d  reserve %d  turns %d  reopens %d  compactions %d\n", requested, r.Observed, r.Capacity, r.Reserve, r.Turns, r.Reopens, len(r.Compactions))
	for _, c := range r.Compactions {
		fmt.Fprintf(b, "      %dms  %s -> %s  next input %s\n", c.DurationMS, size(c.Before), size(c.After), size(c.NextInput))
	}
	if r.Verified != nil {
		elapsed := "unavailable"
		if r.FirstVerifiedMS != nil {
			elapsed = fmt.Sprintf("%dms", *r.FirstVerifiedMS)
		}
		fmt.Fprintf(b, "    verified %t  first verified edit %s\n", *r.Verified, elapsed)
	}
}
