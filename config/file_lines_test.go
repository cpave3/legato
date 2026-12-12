package config

import "testing"

func TestFileLines(t *testing.T) {
	t.Parallel()
	data := []byte(`review_passes:
  enabled: true
  reviewer:
    agent: chimera
    model: manticore/glm-go
usage:
  profiles:
    - name: Economy
      agent: codex
    - name: Full
      agent: claude-code
adapters:
  codex:
    tiers: {}
`)
	c := &Config{lines: fileLines(data)}
	for _, tc := range []struct {
		key  string
		want int
	}{
		{"review_passes.reviewer.agent", 4},
		{"review_passes.reviewer.model", 5},
		{"review_passes.reviewer.tier", 3},
		{"jira.base_url", 0},
	} {
		if got := c.FileLine(tc.key); got != tc.want {
			t.Errorf("FileLine(%s) = %d, want %d", tc.key, got, tc.want)
		}
	}
	if got := c.FileEntryLine("usage.profiles", "full"); got != 10 {
		t.Errorf("entry line %d, want 10", got)
	}
	if got := c.FileEntryLine("adapters", "codex"); got != 13 {
		t.Errorf("map entry line %d, want 13", got)
	}
}

func TestEntryFields(t *testing.T) {
	t.Parallel()
	got := EntryFields("usage.profiles")
	want := map[string]bool{"name": true, "agent": true, "reviewer": true, "reviewer.agent": true, "reviewer.tier": true, "reviewer.account": true}
	for _, f := range got {
		delete(want, f)
	}
	if len(want) > 0 {
		t.Fatalf("EntryFields(usage.profiles) = %v, missing %v", got, want)
	}
	if EntryFields("nope") != nil {
		t.Fatal("an unknown list has fields")
	}
}
