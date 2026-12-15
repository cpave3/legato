package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestPlanChangeUsesTheSettingsRoutesAndTheirClasses(t *testing.T) {
	t.Parallel()
	s := newLookupFixture(t, "")
	ctx := context.Background()
	for _, tc := range []struct {
		ref, value, class, path string
	}{
		{"agents.reviews", `false`, "change", "/api/config/settings/agents.reviews"},
		{"agents.sandbox.enabled", `true`, "risky", "/api/config/settings/agents.sandbox.enabled"},
		{"usage.profiles/Economy", `{"agent":"codex"}`, "change", "/api/config/lists/usage.profiles/Economy"},
	} {
		plan, err := s.PlanChange(ctx, tc.ref, json.RawMessage(tc.value), SettingActionSet)
		if err != nil {
			t.Fatalf("%s: %v", tc.ref, err)
		}
		if plan.Class != tc.class || plan.ConfigEdit || len(plan.Calls) != 1 || plan.Calls[0].Kind != CallAPI || plan.Calls[0].Method != "PUT" || plan.Calls[0].Path != tc.path {
			t.Fatalf("%s: %+v", tc.ref, plan)
		}
		var body struct{ Value json.RawMessage }
		if json.Unmarshal(plan.Calls[0].Body, &body) != nil || len(body.Value) == 0 {
			t.Fatalf("%s: body %s", tc.ref, plan.Calls[0].Body)
		}
	}
	// Nothing was written.
	if v, _ := s.Get(ctx, "agents.reviews"); v.Source != SettingFromDefault {
		t.Fatalf("planning wrote the setting: %+v", v)
	}
}

func TestPlanChangeRefusesAnInvalidValueFirst(t *testing.T) {
	t.Parallel()
	s := newLookupFixture(t, "")
	ctx := context.Background()
	for ref, value := range map[string]string{"agents.reviews": `"maybe"`, "icons": `"emoji"`, "usage.profiles/Economy": `{"agent":"codex","reviewer":{"agent":"codex","tier":"nope"}}`} {
		if _, err := s.PlanChange(ctx, ref, json.RawMessage(value), SettingActionSet); err == nil {
			t.Errorf("%s = %s was planned", ref, value)
		}
	}
	if _, err := s.PlanChange(ctx, "usage.profiles", json.RawMessage(`{}`), SettingActionSet); err == nil {
		t.Error("a whole list was planned")
	}
}

func TestPlanChangeSendsWhatConfigYAMLPinsToAConfigEdit(t *testing.T) {
	t.Parallel()
	s := newLookupFixture(t, lookupConfig+"usage:\n  profiles:\n    - name: Pinned\n      agent: codex\n")
	ctx := context.Background()
	// A restart is offered only for a key read at start: usage profiles
	// apply while Legato runs (LEG-1106).
	for _, tc := range []struct {
		ref, value, key string
		restart         bool
	}{
		{"review_passes.reviewer.agent", `"codex"`, "review_passes.reviewer.agent", true},
		{"usage.profiles/Pinned", `{"agent":"chimera"}`, "usage.profiles[name=Pinned]", false},
		{"usage.profiles/Pinned.reviewer", `{"agent":"chimera"}`, "usage.profiles[name=Pinned].reviewer", false},
		{"web.port", `"4000"`, "web.port", true},
	} {
		plan, err := s.PlanChange(ctx, tc.ref, json.RawMessage(tc.value), SettingActionSet)
		if err != nil {
			t.Fatalf("%s: %v", tc.ref, err)
		}
		if !plan.ConfigEdit || plan.Why == "" || plan.Calls[0].Kind != CallConfigEdit || plan.Calls[0].Edits[0].Key != tc.key || (plan.Calls[len(plan.Calls)-1].Kind == CallRestart) != tc.restart {
			t.Fatalf("%s: %+v", tc.ref, plan)
		}
	}
	plan, err := s.PlanChange(ctx, "review_passes.reviewer.agent", nil, SettingActionReset)
	if err != nil || !plan.ConfigEdit || !plan.Calls[0].Edits[0].Remove || plan.Calls[1].Method != "DELETE" {
		t.Fatalf("reset of a pinned key: %+v, %v", plan, err)
	}
}

func TestPlanChangeResetsAndDeletesThroughTheRoutes(t *testing.T) {
	t.Parallel()
	s := newLookupFixture(t, "")
	ctx := context.Background()
	if err := s.SetEntry(ctx, "usage.profiles", "Economy", json.RawMessage(`{"agent":"codex"}`), "web"); err != nil {
		t.Fatal(err)
	}
	reset, err := s.PlanChange(ctx, "agents.reviews", nil, SettingActionReset)
	if err != nil || len(reset.Calls) != 1 || reset.Calls[0].Method != "DELETE" || reset.Calls[0].Path != "/api/config/settings/agents.reviews" {
		t.Fatalf("reset %+v, %v", reset, err)
	}
	del, err := s.PlanChange(ctx, "usage.profiles/Economy", nil, SettingActionDelete)
	if err != nil || len(del.Calls) != 1 || del.Calls[0].Method != "DELETE" || del.Calls[0].Path != "/api/config/lists/usage.profiles/Economy" {
		t.Fatalf("delete %+v, %v", del, err)
	}
}

// A field inside an entry is set by writing the whole entry, and the plan
// shows it before and after.
func TestPlanChangeSetsAFieldInsideAnEntry(t *testing.T) {
	t.Parallel()
	s := newLookupFixture(t, "")
	ctx := context.Background()
	if err := s.SetEntry(ctx, "usage.profiles", "Economy", json.RawMessage(`{"agent":"codex","reviewer":{"agent":"codex"}}`), "web"); err != nil {
		t.Fatal(err)
	}
	plan, err := s.PlanChange(ctx, "usage.profiles/Economy.reviewer.agent", json.RawMessage(`"chimera"`), SettingActionSet)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Kind != SettingKindField || plan.Calls[0].Path != "/api/config/lists/usage.profiles/Economy" {
		t.Fatalf("plan %+v", plan)
	}
	var body struct {
		Value struct {
			Agent    string                 `json:"agent"`
			Reviewer struct{ Agent string } `json:"reviewer"`
		} `json:"value"`
	}
	if err := json.Unmarshal(plan.Calls[0].Body, &body); err != nil || body.Value.Agent != "codex" || body.Value.Reviewer.Agent != "chimera" {
		t.Fatalf("body %s", plan.Calls[0].Body)
	}
	if !strings.Contains(plan.Diff, `-    "agent": "codex"`) || !strings.Contains(plan.Diff, `+    "agent": "chimera"`) {
		t.Fatalf("diff:\n%s", plan.Diff)
	}
}

// Removing a pinned entry from config.yaml keeps it in the database (a
// move), so the plan then deletes that copy; an ordered list's entry is
// not kept, so there is nothing to delete and the plan does not try.
func TestPlanChangeDeletesAPinnedEntryOnlyWhereTheEditKeepsIt(t *testing.T) {
	t.Parallel()
	s := newLookupFixture(t, "usage:\n  profiles:\n    - name: Pinned\n      agent: codex\nreeve:\n  rules:\n    - pattern: z.file\n      level: approve\n")
	ctx := context.Background()
	moved, err := s.PlanChange(ctx, "usage.profiles/Pinned", nil, SettingActionDelete)
	// No restart: usage profiles apply while Legato runs.
	if err != nil || len(moved.Calls) != 2 || moved.Calls[1].Method != "DELETE" {
		t.Fatalf("pinned profile: %+v, %v", moved.Calls, err)
	}
	ordered, err := s.PlanChange(ctx, "reeve.rules/z.file", nil, SettingActionDelete)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range ordered.Calls {
		if c.Kind == CallAPI {
			t.Fatalf("an ordered list's pinned entry plans a delete that would answer 404: %+v", ordered.Calls)
		}
	}
	if len(ordered.Calls) != 1 || !ordered.Calls[0].Edits[0].Remove {
		t.Fatalf("ordered: %+v", ordered.Calls)
	}
}

func TestPlanChangeRefusesTheHiddenPlaceholder(t *testing.T) {
	t.Parallel()
	s := newLookupFixture(t, "")
	ctx := context.Background()
	if _, err := s.PlanChange(ctx, "usage.profiles/Economy", json.RawMessage(`{"agent":"codex","token":"(hidden)"}`), SettingActionSet); err == nil {
		t.Fatal("a value holding (hidden) was planned")
	}
	if namesSecret("https://user:tok@example.com") || !namesSecret("legato://x") || !namesSecret(HiddenValue) || namesSecret("(something)") {
		t.Fatal("namesSecret")
	}
}

func TestAShownPlanHidesSecretsInItsCalls(t *testing.T) {
	t.Parallel()
	plan := SettingChange{Calls: []ChangeCall{{Kind: CallAPI, Body: json.RawMessage(`{"value":{"api_key":"raw-key","name":"x"}}`)}}}
	shown := plan.Shown()
	if strings.Contains(string(shown.Calls[0].Body), "raw-key") || !strings.Contains(string(plan.Calls[0].Body), "raw-key") {
		t.Fatalf("shown %s, plan %s", shown.Calls[0].Body, plan.Calls[0].Body)
	}
}
