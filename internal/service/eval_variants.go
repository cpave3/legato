package service

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/cpave3/legato/config"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// VariantCheckOptions are what the variant check reads, on every load.
type VariantCheckOptions struct {
	// Config is the effective configuration: adapters.<agent>.tiers, the
	// usage profiles and the accounts.
	Config func() (*config.Config, error)
	// Tools are the agent tools Legato can start (its adapters' names); nil
	// does not check a variant's tool by name.
	Tools func() []string
}

// VariantCheck is the eval check of variants against the configuration
// (LEG-918): a variant's tool must be one Legato can start, its tier (when
// it gives one) in adapters.<agent>.tiers, its profile a usage profile and
// its account one the tool can use. A model is the tool's to accept at
// spawn (LEG-1031). The engine has already refused a bare tier or model, a
// model beside a tier, and a variant that gives both a profile and a tool.
// A review-loop variant's review preset must be one the catalog resolves,
// and its tier or account without a tool is checked against
// review_passes.reviewer.agent's (LEG-1086).
func VariantCheck(opts VariantCheckOptions) workflowengine.EvalCheck {
	return func(e *workflowengine.Eval) []workflowengine.Diagnostic {
		var out []workflowengine.Diagnostic
		add := func(path, format string, args ...any) {
			out = append(out, e.Diagnostic(workflowengine.SeverityError, path, fmt.Sprintf(format, args...)))
		}
		varied := slices.ContainsFunc(e.Variants, func(v workflowengine.Variant) bool { return !v.IsBaseline() })
		if !varied || opts.Config == nil {
			return nil
		}
		cfg, err := opts.Config()
		if err != nil || cfg == nil {
			add("variants", "the variants cannot be checked: the configuration could not be read: %v", err)
			return out
		}
		var tools []string
		if opts.Tools != nil {
			tools = opts.Tools()
		}
		for i, v := range e.Variants {
			at := fmt.Sprintf("variants[%d]", i)
			if v.ReviewPreset != "" {
				// The catalog's presets, the saved ones included: an
				// unknown name, or one that cannot be used, with why.
				if _, err := ResolveReviewPresetIn(cfg, BuiltinReviewModules(), v.ReviewPreset); err != nil {
					add(at+".review_preset", "variant %q: %v", v.Name, err)
				}
			}
			agent := v.Agent
			if e.ReviewsLoop() && agent == "" && (v.Tier != "" || v.Account != "") {
				// The default reviewer's tier or account (LEG-1086).
				agent = cfg.ReviewPasses.Reviewer.Agent
				if agent == "" {
					add(at, "variant %q gives the reviewer a tier or an account without its agent, and review_passes.reviewer.agent names none", v.Name)
					continue
				}
			}
			switch {
			case v.Profile != "":
				if _, ok := UsageProfileNamed(cfg.Usage.Profiles, v.Profile); !ok {
					add(at+".profile", "%q is not a usage profile: usage.profiles has %s", v.Profile, listOrNone(profileNames(cfg.Usage.Profiles)))
				}
			case agent != "":
				if tools != nil && !slices.Contains(tools, agent) {
					add(at+".agent", "%q is not an agent tool Legato can start: it starts %s", agent, listOrNone(tools))
					continue
				}
				// No tier is the tool's base launch: its default model, or
				// the variant's model (LEG-1031).
				if _, ok := cfg.RuntimeAdapter(agent).Tiers[v.Tier]; v.Tier != "" && !ok {
					add(at+".tier", "tier %q is not configured for %s: adapters.%s.tiers has %s", v.Tier, agent, agent, listOrNone(tierNames(cfg.RuntimeAdapter(agent).Tiers)))
				}
				if err := cfg.ValidateAccountSelection(agent, v.Account); err != nil {
					add(at+".account", "variant %q: %v", v.Name, err)
				}
			}
		}
		return out
	}
}

func profileNames(profiles []config.UsageProfile) []string {
	names := make([]string, 0, len(profiles))
	for _, p := range profiles {
		names = append(names, p.Name)
	}
	return names
}

func tierNames(tiers map[string]config.TierConfig) []string {
	names := make([]string, 0, len(tiers))
	for name := range tiers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func listOrNone(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}
