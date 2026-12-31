package service

import (
	"context"
	"log"
	"slices"
	"sort"
	"strings"

	"github.com/cpave3/legato/internal/engine/version"
)

// The handoff features a build supports, by name. A main reads them from a
// worker's /api/meta (handoff_features) and its advert, and refuses or
// degrades per feature, instead of the protocol version changing with each
// (see docs/ai/integrations.md § What a worker advertises).
const (
	// HandoffFeaturePushedBranch: a handoff may start from a branch
	// already on GitHub (kind pushed-branch).
	HandoffFeaturePushedBranch = "pushed_branch"
	// HandoffFeatureTicket: a handoff may carry its ticket's text (ticket).
	HandoffFeatureTicket = "ticket"
	// HandoffFeatureReviewOverride: a handoff may override the worker's
	// review passes (review).
	HandoffFeatureReviewOverride = "review_override"
	// HandoffFeatureReviewPreset: a handoff's review override may name one
	// of the worker's review presets (review.preset), and its advert lists
	// them.
	HandoffFeatureReviewPreset = "review_preset"
	// HandoffFeatureReturn: Return, Recall and Archive bring a task back.
	HandoffFeatureReturn = "return"
	// HandoffFeatureDrop: Drop, Leave and Take back.
	HandoffFeatureDrop = "drop"
	// HandoffFeatureEvents: the live Events stream and Pull.
	HandoffFeatureEvents = "events"
	// HandoffFeatureCapabilities: the capabilities route, this advert.
	HandoffFeatureCapabilities = "capabilities"
	// HandoffFeatureBase: a new branch may start from a base branch other
	// than the default (base).
	HandoffFeatureBase = "base"
	// HandoffFeatureAccount accepts logical agent account IDs.
	HandoffFeatureAccount = "account"
	// HandoffFeatureManagedHooks: a handoff may turn the worker's managed
	// hooks off for its agent (hooks_off), and the advert lists them.
	HandoffFeatureManagedHooks = "managed_hooks"
	// HandoffFeatureModel: a handoff may choose an explicit launch model for
	// its agent (model), and the advert lists each agent's model capabilities.
	HandoffFeatureModel = "model"
)

// HandoffFeatures are the handoff features this build supports.
func HandoffFeatures() []string {
	return []string{
		HandoffFeatureAccount, HandoffFeatureBase, HandoffFeatureCapabilities, HandoffFeatureDrop, HandoffFeatureEvents, HandoffFeatureManagedHooks, HandoffFeatureModel, HandoffFeaturePushedBranch,
		HandoffFeatureReturn, HandoffFeatureReviewOverride, HandoffFeatureReviewPreset, HandoffFeatureTicket, HandoffFeatureWorkflow,
	}
}

// legacyFeatures are the features of a worker that lists none: one built
// before features were advertised, which speaks protocol 2 and took these
// fields from these releases on. A build from source ("dev") or of unknown
// version is taken to have them all.
var legacyFeatures = []struct {
	feature, since string
}{
	{HandoffFeaturePushedBranch, "v0.7.0"},
	{HandoffFeatureTicket, "v0.7.2"},
	{HandoffFeatureReviewOverride, "v0.9.0"},
}

// workerFeatures are the handoff features a worker's /api/meta says it
// has: its list, or for a worker that lists none, those its release had.
func workerFeatures(meta WorkerMeta) []string {
	if len(meta.HandoffFeatures) > 0 {
		return meta.HandoffFeatures
	}
	var out []string
	for _, f := range legacyFeatures {
		if !version.IsStable(meta.Version) || !version.Newer(f.since, meta.Version) {
			out = append(out, f.feature)
		}
	}
	return out
}

// HandoffCapabilitiesPath is the worker's route for its advert. Only a
// paired main's handoff token reaches it: the lists in it are not for a
// stranger on the network.
const HandoffCapabilitiesPath = "/api/integrations/handoff/capabilities"

// HandoffAdvert is what a worker says it can do for a handoff: what the
// agent a main hands it work for will have. A main keeps it on the worker's
// record (Worker.Advert), read at pairing and on each connection.
type HandoffAdvert struct {
	// Version is the worker's version (vX.Y.Z, or dev), and Commit its
	// commit when the build knows it.
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
	// Features are the handoff features it supports (HandoffFeatures).
	Features []string `json:"features"`
	// Sandbox says whether its agents can run in Legato's sandbox; a
	// worker without it refuses every handoff.
	Sandbox bool `json:"sandbox"`
	// Agents are the agent tools it knows, and DefaultAgent the one a
	// handoff that names none gets.
	Agents       []HandoffAdvertAgent `json:"agents"`
	DefaultAgent string               `json:"default_agent,omitempty"`
	// MCPTools says whether its agents get Legato's tools
	// (agents.mcp.enabled): add_task_note, submit_review and the rest.
	MCPTools bool `json:"mcp_tools"`
	// MCPConnections names its MCP connections that are on.
	MCPConnections []string `json:"mcp_connections"`
	// Skills names its Legato-managed skills that are on and usable.
	Skills []string `json:"skills"`
	// Repositories are the owner/name patterns its GitHub credentials
	// list (settings.repositories): what it can clone. Null when the
	// worker cannot say (no source), which a main does not second-guess;
	// empty when it has no GitHub credential.
	Repositories []string `json:"repositories"`
	// Refuses says why the worker would refuse every handoff now, each
	// with what to do; empty when it can take them.
	Refuses []string `json:"refuses,omitempty"`
	// ReviewPasses is the worker's review passes with the skills a main's
	// override may name; nil while they are off. /api/meta gives them
	// without the skill names.
	ReviewPasses *ReviewPassesAdvert `json:"review_passes,omitempty"`
	// Workflows are its handoff workflows (LEG-722), which a handoff may
	// name; empty when it has none, absent from an older worker.
	Workflows []HandoffAdvertWorkflow `json:"workflows"`
	// ManagedHooks are the managed hooks its agents get, each with the
	// agent tools it runs in; empty when it has none, absent from an older
	// worker.
	ManagedHooks []HandoffAdvertHook `json:"managed_hooks"`
}

// HandoffAdvertHook is one of a worker's managed hooks that a handoff may
// turn off for its agent.
type HandoffAdvertHook struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	AgentTools  []string `json:"agent_tools"`
}

// Why a worker refuses every handoff, with what to do. A worker says them
// in its advert; a main without an advert reads the sandbox from /api/meta.
const (
	refusesNoSandbox  = "its agents cannot run in Legato's sandbox, which needs agents.sandbox.enabled and its backend: bubblewrap (bwrap) on PATH on Linux, sandbox-exec on macOS"
	refusesNoColumns  = "its board has no columns: run legato columns sync there, or restart legato serve, which seeds them"
	refusesNoMCPTools = "its agents get no Legato tools, which a handed-off agent records its work with: turn on agents.mcp.enabled there"
)

// HandoffAdvertAgent is one agent tool a worker knows: whether its command
// is installed on the host, its tiers, whether it can run with its
// permission prompts off, and its launch-time model capabilities.
type HandoffAdvertAgent struct {
	Name       string                    `json:"name"`
	Installed  bool                      `json:"installed"`
	Tiers      []string                  `json:"tiers"`
	PromptsOff bool                      `json:"prompts_off"`
	Models     *AdapterModelCapabilities `json:"models,omitempty"`
}

// CanClone says whether the worker's GitHub credentials list a repository:
// owner/name, or owner/* for every repository of the owner, ignoring case.
// A nil advert (an older worker), or one that cannot list its
// repositories, is not second-guessed: the worker refuses for itself.
func (a *HandoffAdvert) CanClone(repo string) bool {
	if a == nil || a.Repositories == nil {
		return true
	}
	want := strings.ToLower(strings.TrimSpace(repo))
	owner, _, _ := strings.Cut(want, "/")
	for _, pattern := range a.Repositories {
		p := strings.ToLower(pattern)
		if p == want || p == owner+"/*" {
			return true
		}
	}
	return false
}

// Has says whether the advert lists a feature.
func (a *HandoffAdvert) Has(feature string) bool {
	return a != nil && slices.Contains(a.Features, feature)
}

// HandoffAdvertSources are where a worker's advert comes from, besides its
// agent service and sandbox. Each is asked at every advert; a nil one adds
// nothing (an agent tool counts as installed when Installed is nil).
type HandoffAdvertSources struct {
	// Installed says whether an agent tool's command is on this host.
	Installed func(kind string) bool
	// Tiers are an agent tool's configured tiers.
	Tiers func(kind string) []string
	// MCPTools says whether agents get Legato's tools.
	MCPTools func() bool
	// MCPConnections names the MCP connections that are on.
	MCPConnections func(ctx context.Context) ([]string, error)
	// Skills names the Legato-managed skills that are on and usable.
	Skills func(ctx context.Context) ([]string, error)
	// ManagedHooks lists the managed hooks of the managed-hooks folder.
	ManagedHooks func(ctx context.Context) ([]ManagedHookListing, error)
	// Repositories are the patterns the GitHub credentials list.
	Repositories func() []string
	// ReviewPasses is the review passes advert, nil while they are off.
	ReviewPasses func() *ReviewPassesAdvert
}

// mcpToolsOff says the worker's agents would get no Legato MCP tools; false
// when it cannot tell (no source).
func (s *HandoffWorkerService) mcpToolsOff() bool {
	s.advertMu.Lock()
	tools := s.advert.MCPTools
	s.advertMu.Unlock()
	return tools != nil && !tools()
}

// SetAdvertSources sets where the advert's lists come from.
func (s *HandoffWorkerService) SetAdvertSources(src HandoffAdvertSources) {
	s.advertMu.Lock()
	defer s.advertMu.Unlock()
	s.advert = src
}

// Advert is what this worker can do for a handoff, as it stands now. A
// source that fails is logged and left out: the advert is never refused.
func (s *HandoffWorkerService) Advert(ctx context.Context) HandoffAdvert {
	s.advertMu.Lock()
	src := s.advert
	s.advertMu.Unlock()
	advert := HandoffAdvert{
		Version: version.String(), Commit: version.Commit(), Features: HandoffFeatures(),
		Sandbox: s.opts.Sandbox != nil && s.opts.Sandbox(),
		Agents:  []HandoffAdvertAgent{}, MCPConnections: []string{}, Skills: []string{},
	}
	if s.opts.Agents != nil {
		advert.DefaultAgent = s.opts.Agents.DefaultAdapter()
		names := s.opts.Agents.RegisteredAdapters()
		if d := advert.DefaultAgent; d != "" && !slices.Contains(names, d) {
			names = append(names, d)
		}
		for _, name := range names {
			agent := HandoffAdvertAgent{Name: name, Installed: src.Installed == nil || src.Installed(name), Tiers: []string{}}
			adapter := s.opts.Agents.AdapterFor(name)
			_, agent.PromptsOff = adapter.(PromptsOffAdapter)
			if src.Tiers != nil {
				agent.Tiers = sortedCopy(src.Tiers(name))
			}
			if capAdapter, ok := adapter.(ModelCapabilityAdapter); ok {
				caps := capAdapter.ModelCapabilities(ctx, "")
				agent.Models = &caps
			}
			advert.Agents = append(advert.Agents, agent)
		}
		sort.Slice(advert.Agents, func(i, j int) bool { return advert.Agents[i].Name < advert.Agents[j].Name })
	}
	if src.MCPTools != nil {
		advert.MCPTools = src.MCPTools()
	}
	advert.MCPConnections = advertList(ctx, "mcp connections", src.MCPConnections)
	advert.Skills = advertList(ctx, "skills", src.Skills)
	if src.Repositories != nil {
		advert.Repositories = sortedCopy(src.Repositories())
	}
	if src.ReviewPasses != nil {
		advert.ReviewPasses = src.ReviewPasses()
	}
	advert.Workflows = s.advertWorkflows(ctx)
	advert.ManagedHooks = s.advertManagedHooks(ctx, src)
	if !advert.Sandbox {
		advert.Refuses = append(advert.Refuses, refusesNoSandbox)
	}
	if _, err := s.newTaskColumn(ctx); err != nil {
		advert.Refuses = append(advert.Refuses, refusesNoColumns)
	}
	if !advert.MCPTools {
		advert.Refuses = append(advert.Refuses, refusesNoMCPTools)
	}
	return advert
}

// advertManagedHooks are the managed hooks a handed-off agent may get: on
// for every agent, usable, and run by a tool it knows; never nil.
func (s *HandoffWorkerService) advertManagedHooks(ctx context.Context, src HandoffAdvertSources) []HandoffAdvertHook {
	out := []HandoffAdvertHook{}
	lookup, ok := s.opts.Agents.(AdapterLookup)
	if src.ManagedHooks == nil || !ok {
		return out
	}
	list, err := src.ManagedHooks(ctx)
	if err != nil {
		log.Printf("handoff advert: managed hooks: %v", err)
		return out
	}
	supported := ManagedHookTools(lookup)
	for _, hook := range list {
		tools := slices.DeleteFunc(slices.Clone(supported), func(tool string) bool { return !hook.runsIn(tool) })
		if len(tools) > 0 {
			out = append(out, HandoffAdvertHook{Name: hook.Name, Description: hook.Description, AgentTools: tools})
		}
	}
	return out
}

func advertList(ctx context.Context, what string, list func(context.Context) ([]string, error)) []string {
	if list == nil {
		return []string{}
	}
	names, err := list(ctx)
	if err != nil {
		log.Printf("handoff advert: %s: %v", what, err)
		return []string{}
	}
	return sortedCopy(names)
}

// sortedCopy is list sorted, without repeats; never nil.
func sortedCopy(list []string) []string {
	out := append([]string{}, list...)
	sort.Strings(out)
	return slices.Compact(out)
}
