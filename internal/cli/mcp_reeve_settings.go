package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/cpave3/legato/internal/engine/mcpserver"
	"github.com/cpave3/legato/internal/service"
)

type reeveSettingsInput struct {
	Action string `json:"action" jsonschema:"search, get, set, reset, delete or explain"`
	Query  string `json:"query,omitempty" jsonschema:"for search: words of a key, title or description, as reviewer or usage profile"`
	Ref    string `json:"ref,omitempty" jsonschema:"for get, set, reset, delete and explain: a setting's key (review_passes.reviewer.agent), a list (usage.profiles), an entry (usage.profiles/Economy) or a field inside one (usage.profiles/Economy.reviewer)"`
	Value  any    `json:"value,omitempty" jsonschema:"for set: the new value as JSON (a string, number, boolean, list or object)"`
	Repo   string `json:"repo,omitempty" jsonschema:"for explain: the repository, owner/name, whose usage profile applies"`
	Loop   string `json:"loop,omitempty" jsonschema:"for explain of review_passes.reviewer: a review loop's ID, or its card's task ID"`
	Reason string `json:"reason,omitempty" jsonschema:"for set, reset and delete: one line saying why, shown to the operator"`
}

func (m *mcpTools) reeveSettings() mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{
		Name: "settings", Title: "Find, read, change and explain Legato's settings",
		Description: "Legato's own settings, without the docs or the database. " +
			"search finds settings, lists of entries (usage profiles, rules, credentials), entries and the fields inside them by name or description, each with its value, where it comes from (default, config.yaml with its line, or set here, by whom and when), its class and its page. " +
			"get reads one in full; a list with every entry. " +
			"set changes one: it checks the value first, then proposes the change at the setting's own class through the settings routes, and replies with a before and after diff; what config.yaml pins becomes a config.yaml edit, and it says so. reset puts a setting back to its default; delete removes an entry. " +
			"explain says which value wins for settings that combine (review_passes.reviewer: a loop's override, the usage profile's reviewer, config; agents.default_tool: the usage profile, the setting, the default), for repo and loop. Secrets show only by name.",
	}, func(ctx context.Context, in reeveSettingsInput) (mcpserver.Result, error) {
		if err := m.mustBeReeve(ctx); err != nil {
			return mcpserver.Result{}, err
		}
		switch strings.ToLower(strings.TrimSpace(in.Action)) {
		case "search":
			return m.settingsSearch(ctx, in.Query)
		case "get":
			return m.settingsGet(ctx, in.Ref)
		case "set":
			if in.Value == nil {
				return mcpserver.Result{}, fmt.Errorf("give a value to set")
			}
			return m.settingsChange(ctx, in, service.SettingActionSet)
		case "reset":
			return m.settingsChange(ctx, in, service.SettingActionReset)
		case "delete":
			return m.settingsChange(ctx, in, service.SettingActionDelete)
		case "explain":
			return m.settingsExplain(ctx, in)
		}
		return mcpserver.Result{}, fmt.Errorf("action %q: use search, get, set, reset, delete or explain", in.Action)
	})
}

// settingsCall calls one of the settings read routes and decodes its
// answer, or says what the route refused.
func (m *mcpTools) settingsCall(ctx context.Context, method, path string, body any, out any) error {
	var raw json.RawMessage
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	status, data, err := m.callAPI(ctx, method, path, raw)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		var refusal struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &refusal) == nil && refusal.Error != "" {
			return fmt.Errorf("%s", refusal.Error)
		}
		return fmt.Errorf("%s %s: %d %s", method, path, status, strings.TrimSpace(string(data)))
	}
	return json.Unmarshal(data, out)
}

func (m *mcpTools) settingsSearch(ctx context.Context, query string) (mcpserver.Result, error) {
	if strings.TrimSpace(query) == "" {
		return mcpserver.Result{}, fmt.Errorf("give a query to search for")
	}
	var out struct {
		Hits []service.SettingHit `json:"hits"`
	}
	if err := m.settingsCall(ctx, http.MethodGet, "/api/config/search?q="+url.QueryEscape(query)+"&limit=20", nil, &out); err != nil {
		return mcpserver.Result{}, err
	}
	if len(out.Hits) == 0 {
		return mcpserver.Result{Text: "No setting matches " + query + "."}, nil
	}
	var b strings.Builder
	for _, h := range out.Hits {
		writeSettingHit(&b, h)
	}
	b.WriteString("\nChange one with action set and its ref; explain says which value wins for settings that combine.\n")
	return mcpserver.Result{Text: b.String(), Data: out}, nil
}

func (m *mcpTools) settingsGet(ctx context.Context, ref string) (mcpserver.Result, error) {
	if strings.TrimSpace(ref) == "" {
		return mcpserver.Result{}, fmt.Errorf("give the ref to read")
	}
	var d service.SettingDetail
	if err := m.settingsCall(ctx, http.MethodGet, "/api/config/describe?ref="+url.QueryEscape(ref), nil, &d); err != nil {
		return mcpserver.Result{}, err
	}
	var b strings.Builder
	writeSettingHit(&b, d.SettingHit)
	writeDetail(&b, d)
	writeEntries(&b, d)
	return mcpserver.Result{Text: b.String(), Data: d}, nil
}

// writeDetail writes what get adds to a hit: its type, default, the value
// Legato runs with, its fields and what it combines with.
func writeDetail(b *strings.Builder, d service.SettingDetail) {
	if d.ValueKind != "" {
		fmt.Fprintf(b, "  type: %s", d.ValueKind)
		if len(d.Enum) > 0 {
			fmt.Fprintf(b, " (one of %s)", strings.Join(d.Enum, ", "))
		}
		b.WriteString("\n")
	}
	if d.Default != nil {
		fmt.Fprintf(b, "  default: %s\n", compactJSON(d.Default))
	}
	if d.StartedValue != nil {
		fmt.Fprintf(b, "  Legato runs with %s until it restarts\n", compactJSON(d.StartedValue))
	}
	if len(d.Fields) > 0 {
		fmt.Fprintf(b, "  fields: %s\n", strings.Join(d.Fields, ", "))
	}
	if d.Explain != "" {
		fmt.Fprintf(b, "  combines with other settings: explain %s says which wins\n", d.Explain)
	}
}

// writeEntries writes a list's entries.
func writeEntries(b *strings.Builder, d service.SettingDetail) {
	if d.Kind != service.SettingKindList {
		return
	}
	if len(d.Entries) == 0 {
		b.WriteString("\nNo entries.\n")
		return
	}
	b.WriteString("\nEntries:\n")
	for _, e := range d.Entries {
		writeSettingHit(b, e)
	}
}

// settingsChange checks the change through the check route, then proposes
// the planned calls as a change set: the settings routes at the setting's
// own class, or a config.yaml edit for what the file pins.
func (m *mcpTools) settingsChange(ctx context.Context, in reeveSettingsInput, action string) (mcpserver.Result, error) {
	if strings.TrimSpace(in.Ref) == "" {
		return mcpserver.Result{}, fmt.Errorf("give the ref to change")
	}
	if m.opts.Reeve.ChangeSets == nil {
		return mcpserver.Result{}, fmt.Errorf("this Legato takes no change sets here")
	}
	body := map[string]any{"ref": in.Ref, "action": action}
	if action == service.SettingActionSet {
		body["value"] = in.Value
	}
	var plan service.SettingChange
	if err := m.settingsCall(ctx, http.MethodPost, "/api/config/check", body, &plan); err != nil {
		return mcpserver.Result{}, fmt.Errorf("not proposed: %w", err)
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		reason = fmt.Sprintf("%s %s", action, plan.Ref)
	}
	res, err := m.propose(ctx, reason, plan.Calls)
	if err != nil {
		return mcpserver.Result{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s (class %s)", action, plan.Ref, plan.Class)
	if plan.ConfigEdit {
		fmt.Fprintf(&b, ": %s", plan.Why)
	}
	b.WriteString(".\n")
	if plan.Diff != "" {
		fmt.Fprintf(&b, "\n```diff\n%s```\n", plan.Diff)
	} else {
		fmt.Fprintf(&b, "Before: %s\nAfter: %s\n", compactJSON(plan.Before), compactJSON(plan.After))
	}
	b.WriteString("\n" + res.Text)
	return mcpserver.Result{Text: b.String(), Data: map[string]any{"plan": plan.Shown(), "change_set": res.Data}}, nil
}

func (m *mcpTools) settingsExplain(ctx context.Context, in reeveSettingsInput) (mcpserver.Result, error) {
	key := firstLine(strings.TrimSpace(in.Ref), strings.TrimSpace(in.Query))
	if key == "" {
		return mcpserver.Result{}, fmt.Errorf("give the key to explain, as review_passes.reviewer")
	}
	q := url.Values{"key": {key}}
	if in.Repo != "" {
		q.Set("repo", in.Repo)
	}
	if in.Loop != "" {
		q.Set("loop", in.Loop)
	}
	var x service.SettingExplanation
	if err := m.settingsCall(ctx, http.MethodGet, "/api/config/explain?"+q.Encode(), nil, &x); err != nil {
		return mcpserver.Result{}, err
	}
	return mcpserver.Result{Text: FormatExplanation(x), Data: x}, nil
}

// FormatExplanation is an explanation as text: the value that wins, then
// each candidate in the order they are taken, the winner marked.
func FormatExplanation(x service.SettingExplanation) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s", x.Key)
	if x.Repo != "" {
		fmt.Fprintf(&b, " for %s", x.Repo)
	}
	if x.Loop != "" {
		fmt.Fprintf(&b, ", loop %s", x.Loop)
	}
	fmt.Fprintf(&b, ": %s\n\nIn the order they are taken, highest first:\n", x.Effective)
	for i, c := range x.Candidates {
		mark := "not used"
		switch {
		case c.Won:
			mark = "WON"
		case c.Applied:
			mark = "applied"
		}
		fmt.Fprintf(&b, "%d. [%s] %s: %s", i+1, mark, c.Title, c.Value)
		if c.Note != "" {
			fmt.Fprintf(&b, " (%s)", c.Note)
		}
		b.WriteString("\n")
	}
	for _, n := range x.Notes {
		fmt.Fprintf(&b, "\n%s", n)
	}
	b.WriteString("\n")
	return b.String()
}

// writeSettingHit writes one hit on a line, with where its value comes
// from, its class, its description and its page.
func writeSettingHit(b *strings.Builder, h service.SettingHit) {
	fmt.Fprintf(b, "- %s", h.Ref)
	if h.Value != nil {
		fmt.Fprintf(b, " = %s", compactJSON(h.Value))
	}
	fmt.Fprintf(b, "  [%s]\n", strings.Join(SettingFacts(h), "; "))
	if h.Help != "" {
		fmt.Fprintf(b, "  %s\n", clipLine(h.Help, 300))
	}
}

// SettingFacts are a hit's source and class as short phrases.
func SettingFacts(h service.SettingHit) []string {
	facts := []string{}
	if source := sourceFact(h); source != "" {
		facts = append(facts, source)
	}
	if h.Kind != service.SettingKindSetting {
		facts = append(facts, h.Kind)
	}
	if h.FileOnly {
		facts = append(facts, "file-only")
	} else if h.Class != "" {
		facts = append(facts, "class "+h.Class)
	}
	for _, f := range []struct {
		on   bool
		fact string
	}{{h.Mode == "restart", "applies at restart"}, {h.PendingRestart, "changed, waits for a restart"}, {h.SecretStatus != "", "secret " + h.SecretStatus}, {h.Docs != "", h.Docs}} {
		if f.on {
			facts = append(facts, f.fact)
		}
	}
	return facts
}

// sourceFact says where a hit's value comes from.
func sourceFact(h service.SettingHit) string {
	switch h.Source {
	case service.SettingFromFile:
		source := "config.yaml"
		if h.FileLine > 0 {
			source += fmt.Sprintf(" line %d", h.FileLine)
		}
		if h.Pinned {
			source += ", pinned"
		}
		return source
	case service.SettingFromDatabase:
		source := "set here"
		if h.UpdatedBy != "" {
			source += " by " + h.UpdatedBy
		}
		if h.UpdatedAt != "" {
			source += " at " + h.UpdatedAt
		}
		return source
	case service.SettingFromDefault:
		return "default"
	}
	return ""
}

func compactJSON(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(data)
}
