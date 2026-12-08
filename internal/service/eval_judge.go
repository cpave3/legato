package service

import (
	"fmt"
	"sort"

	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// JudgeCheckOptions are what the judge check reads, on every load.
type JudgeCheckOptions struct {
	// Adapters are the agent tools Legato can start, by name. Only their
	// capabilities are read, so bare adapters (no mods installed) serve.
	// nil leaves judges unchecked.
	Adapters func() map[string]AIToolAdapter
}

// JudgeCheck is the eval check of model scorers' judges (LEG-931, AC 48
// and 49): a judge's tool must be one Legato can start whose adapter
// reports the Judge capability, and a scorer that requires judge: {blind:
// full} refuses a tool that is only partly blind. Each refusal says why.
// The engine has already refused a judge without its agent and tier.
func JudgeCheck(opts JudgeCheckOptions) workflowengine.EvalCheck {
	return func(e *workflowengine.Eval) []workflowengine.Diagnostic {
		if opts.Adapters == nil {
			return nil
		}
		var adapters map[string]AIToolAdapter
		var out []workflowengine.Diagnostic
		add := func(path, format string, args ...any) {
			out = append(out, e.Diagnostic(workflowengine.SeverityError, path, fmt.Sprintf(format, args...)))
		}
		for i, s := range e.Scorers {
			if s.Kind != workflowengine.ScorerKindModel || s.Judge == nil || s.Judge.Agent == "" {
				continue
			}
			if adapters == nil {
				adapters = opts.Adapters()
			}
			at := fmt.Sprintf("scorers[%d].judge", i)
			adapter, ok := adapters[s.Judge.Agent]
			if !ok {
				add(at+".agent", "scorer %q: %q is not an agent tool Legato can start: it starts %s", s.Name, s.Judge.Agent, listOrNone(adapterNames(adapters)))
				continue
			}
			blindness, ok := JudgeOf(adapter)
			if !ok {
				add(at+".agent", "scorer %q: %s cannot judge: its adapter does not report the Judge capability (a blind session with only submit_score); tools that can: %s", s.Name, s.Judge.Agent, judgeToolList(adapters))
				continue
			}
			if s.Judge.Blind == workflowengine.JudgeBlindFull && !blindness.Full() {
				add(at+".blind", "scorer %q requires a fully blind judge, but %s is only partly blind (%s)", s.Name, s.Judge.Agent, blindness.Reason)
			}
		}
		return out
	}
}

func adapterNames(adapters map[string]AIToolAdapter) []string {
	names := make([]string, 0, len(adapters))
	for name := range adapters {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// judgeToolList names the tools that can judge with their blindness, such
// as "a (full), b (partial(reason))", or "none".
func judgeToolList(adapters map[string]AIToolAdapter) string {
	var names []string
	for _, tool := range JudgeTools(adapters) {
		names = append(names, fmt.Sprintf("%s (%s)", tool.Agent, JudgeBlindness{Level: tool.Blind, Reason: tool.Reason}))
	}
	return listOrNone(names)
}
