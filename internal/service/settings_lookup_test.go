package service

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/storetest"
)

// newLookupFixture is a settings service over its own database and a
// config.yaml held in memory, so tests run in parallel.
func newLookupFixture(t *testing.T, file string) *SettingsService {
	t.Helper()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := NewSettingsService(db, func() (*config.Config, error) { return config.LoadBytes([]byte(file)) })
	s.SetReference("## Review passes\n\n| `review_passes.reviewer.agent` | string | none | The reviewer's tool. |\n\n## Subscription usage\n\n`usage.profiles` are named defaults for new work.\n")
	return s
}

const lookupConfig = `review_passes:
  reviewer:
    agent: chimera
    model: manticore/glm-go
`

func refsOf(hits []SettingHit) []string {
	var out []string
	for _, h := range hits {
		out = append(out, h.Ref)
	}
	return out
}

func indexOf(refs []string, ref string) int {
	for i, r := range refs {
		if r == ref {
			return i
		}
	}
	return -1
}

func TestSearchRanksTheReviewerSettingsFirst(t *testing.T) {
	t.Parallel()
	s := newLookupFixture(t, lookupConfig)
	ctx := context.Background()
	if err := s.SetEntry(ctx, "usage.profiles", "Economy", json.RawMessage(`{"agent":"codex","reviewer":{"agent":"chimera"}}`), "web"); err != nil {
		t.Fatal(err)
	}
	hits, err := s.Search(ctx, "reviewer", 60)
	if err != nil {
		t.Fatal(err)
	}
	refs := refsOf(hits)
	agent, profile, related := indexOf(refs, "review_passes.reviewer.agent"), indexOf(refs, "usage.profiles/Economy.reviewer"), -1
	for i, h := range hits {
		if h.Kind == SettingKindRelated && related < 0 {
			related = i
		}
	}
	if agent != 0 || profile < 0 || related < 0 || !(agent < profile && profile < related) {
		t.Fatalf("want review_passes.reviewer.* first, then the profile's reviewer, then the overrides hint; got %v", refs)
	}
	for _, key := range []string{"review_passes.reviewer.account", "review_passes.reviewer.model", "review_passes.reviewer.tier", "review_passes.reviewer.skill"} {
		if i := indexOf(refs, key); i < 0 || i > profile {
			t.Fatalf("%s at %d, want before the profile's reviewer (%d): %v", key, i, profile, refs)
		}
	}
	// What a hit says of its value.
	h := hits[0]
	if h.Value != "chimera" || h.Source != SettingFromFile || h.FileLine != 3 || h.Class != "change" || h.Mode != "restart" ||
		h.Docs != "/legato/reference/configuration/#review-passes" || h.Help == "" {
		t.Fatalf("first hit %+v", h)
	}
	// The same query gives the same order every time.
	again, _ := s.Search(ctx, "reviewer", 60)
	if strings.Join(refsOf(again), ",") != strings.Join(refs, ",") {
		t.Fatal("search order changed between runs")
	}
}

func TestSearchPutsAnExactKeyFirst(t *testing.T) {
	t.Parallel()
	s := newLookupFixture(t, "")
	hits, err := s.Search(context.Background(), "agents.sandbox.enabled", 5)
	if err != nil || len(hits) == 0 || hits[0].Ref != "agents.sandbox.enabled" || hits[0].Match != "ref" {
		t.Fatalf("hits %v, %v", refsOf(hits), err)
	}
	// A word of the key beats the same word inside another.
	hits, _ = s.Search(context.Background(), "icons", 5)
	if hits[0].Ref != "icons" {
		t.Fatalf("icons: %v", refsOf(hits))
	}
}

func TestSearchFindsUsageProfilesAndTheirFields(t *testing.T) {
	t.Parallel()
	s := newLookupFixture(t, "")
	ctx := context.Background()
	hits, err := s.Search(ctx, "usage profile", 40)
	if err != nil {
		t.Fatal(err)
	}
	refs := refsOf(hits)
	if indexOf(refs, "usage.profiles") < 0 || indexOf(refs, "usage.profiles/*.reviewer") < 0 {
		t.Fatalf("usage profile: %v", refs)
	}
	// An empty list's fields are still found.
	hits, _ = s.Search(ctx, "profiles reviewer agent", 5)
	if indexOf(refsOf(hits), "usage.profiles/*.reviewer.agent") < 0 {
		t.Fatalf("profiles reviewer agent: %v", refsOf(hits))
	}
}

func TestSearchShowsFileOnlySettings(t *testing.T) {
	t.Parallel()
	s := newLookupFixture(t, "web:\n  port: \"4000\"\n")
	hits, err := s.Search(context.Background(), "web.port", 3)
	if err != nil || len(hits) == 0 {
		t.Fatal(err)
	}
	h := hits[0]
	if h.Ref != "web.port" || h.Kind != SettingKindFileOnly || !h.FileOnly || h.Value != "4000" || h.FileLine != 2 {
		t.Fatalf("web.port %+v", h)
	}
}

func TestSecretsNeverShow(t *testing.T) {
	t.Parallel()
	const sentinel = "sk-SENTINEL-do-not-show"
	s := newLookupFixture(t, "jira:\n  api_token: "+sentinel+"\nsecrets:\n  master_key: passphrase\n")
	ctx := context.Background()
	if err := s.Set(ctx, "usage.opencode.api_key", json.RawMessage(`"legato://opencode-go"`), "web"); err != nil {
		t.Fatal(err)
	}
	var all []any
	for _, q := range []string{"token", "api key", "secret", "master key", "jira"} {
		hits, err := s.Search(ctx, q, 100)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, hits)
	}
	for _, ref := range []string{"jira.api_token", "usage.opencode.api_key", "secrets.master_key"} {
		d, err := s.Describe(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, d)
	}
	out, _ := json.Marshal(all)
	if strings.Contains(string(out), sentinel) {
		t.Fatalf("a secret showed: %s", out)
	}
	if d, _ := s.Describe(ctx, "secrets.master_key"); d.Value != "set" {
		t.Fatalf("secrets.master_key shows %v, want set", d.Value)
	}
	if d, _ := s.Describe(ctx, "usage.opencode.api_key"); d.Value != "legato://opencode-go" {
		t.Fatalf("a secret's name should show: %+v", d.Value)
	}
	// Nested fields of entries, whatever list they are in.
	got := RedactSecrets(map[string]any{"name": "x", "secret": "abc", "auth": map[string]any{"api_key": "raw", "token": "legato://t"}, "list": []any{map[string]any{"password": "p"}}})
	data, _ := json.Marshal(got)
	for _, raw := range []string{`"abc"`, `"raw"`, `"p"`} {
		if strings.Contains(string(data), raw) {
			t.Fatalf("redacted %s", data)
		}
	}
	if !strings.Contains(string(data), "legato://t") {
		t.Fatalf("a reference should show: %s", data)
	}
}

func TestDescribeAListAnEntryAndAField(t *testing.T) {
	t.Parallel()
	s := newLookupFixture(t, "usage:\n  profiles:\n    - name: Pinned\n      agent: codex\n")
	ctx := context.Background()
	if err := s.SetEntry(ctx, "usage.profiles", "Economy", json.RawMessage(`{"agent":"codex","reviewer":{"agent":"chimera"}}`), "web"); err != nil {
		t.Fatal(err)
	}
	list, err := s.Describe(ctx, "usage.profiles")
	if err != nil || list.Kind != SettingKindList || len(list.Entries) != 2 || list.Explain != "agents.default_tool" {
		t.Fatalf("list %+v, %v", list, err)
	}
	if list.Entries[0].Ref != "usage.profiles/Pinned" || !list.Entries[0].Pinned || list.Entries[0].FileLine != 3 {
		t.Fatalf("pinned entry %+v", list.Entries[0])
	}
	field, err := s.Describe(ctx, "usage.profiles/Economy.reviewer.agent")
	if err != nil || field.Kind != SettingKindField || field.Value != "chimera" || field.Explain != "review_passes.reviewer" || field.Source != SettingFromDatabase {
		t.Fatalf("field %+v, %v", field, err)
	}
	if _, err := s.Describe(ctx, "no.such.setting"); err == nil {
		t.Fatal("an unknown ref described")
	}
}
