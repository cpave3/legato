package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// LEG-1082: the config-fingerprint and base-moved Widening modules.

func fingerprintInput(cur ReviewConfigFingerprint, base *ReviewConfigFingerprint) ReviewWideningInput {
	return ReviewWideningInput{ReviewStageInput: ReviewStageInput{Pass: 3}, Baseline: ReviewBaseline{Pass: 2},
		Fingerprint: cur, BaselineFingerprint: base}
}

func TestConfigFingerprintWidensWhenWhatTheReviewerRunsWithChanged(t *testing.T) {
	t.Parallel()
	was := ReviewConfigFingerprint{PresetDigest: "sha256:p", Agent: "claude-code", Model: "opus", Skill: "review-pr", SkillHash: "sha256:s1"}
	for _, tc := range []struct {
		name string
		edit func(*ReviewConfigFingerprint)
		want string
	}{
		{"nothing changed", func(*ReviewConfigFingerprint) {}, ""},
		{"the skill's files", func(f *ReviewConfigFingerprint) { f.SkillHash = "sha256:s2" }, "the skill review-pr changed since pass 2"},
		{"the skill", func(f *ReviewConfigFingerprint) { f.Skill, f.SkillHash = "3-tier-review", "sha256:s3" },
			"the reviewer's skill changed since pass 2 (review-pr to 3-tier-review)"},
		{"the preset", func(f *ReviewConfigFingerprint) { f.PresetDigest = "sha256:q" }, "the review preset changed since pass 2"},
		{"the tool and model", func(f *ReviewConfigFingerprint) { f.Agent, f.Model = "codex", "" },
			"the reviewer's tool changed since pass 2 (claude-code to codex); the reviewer's model changed since pass 2 (opus to none)"},
		{"the tier", func(f *ReviewConfigFingerprint) { f.Tier = "deep" }, "the reviewer's tier changed since pass 2 (none to deep)"},
		{"the account", func(f *ReviewConfigFingerprint) { f.Account = "work" }, "the reviewer's account changed since pass 2 (none to work)"},
	} {
		cur := was
		tc.edit(&cur)
		got, err := configFingerprintWidening{}.Widen(context.Background(), fingerprintInput(cur, &was))
		if err != nil {
			t.Fatal(err)
		}
		if got.Full != (tc.want != "") || got.Reason != tc.want {
			t.Errorf("%s: %+v, want reason %q", tc.name, got, tc.want)
		}
	}
}

func TestConfigFingerprintFailsClosedAndLeavesAFullPassAlone(t *testing.T) {
	t.Parallel()
	cur := ReviewConfigFingerprint{Agent: "claude-code"}
	got, _ := configFingerprintWidening{}.Widen(context.Background(), fingerprintInput(cur, nil))
	if !got.Full || got.Reason != "pass 2 recorded no configuration fingerprint to compare with" {
		t.Fatalf("a baseline with no fingerprint: %+v", got)
	}
	in := fingerprintInput(cur, nil)
	in.Baseline = ReviewBaseline{}
	if got, _ := (configFingerprintWidening{}).Widen(context.Background(), in); got.Full {
		t.Fatalf("a pass with no baseline widened: %+v", got)
	}
}

func baseMovedInput(now, then []store.HandoffReviewPR) ReviewWideningInput {
	return ReviewWideningInput{ReviewStageInput: ReviewStageInput{Pass: 3, Layers: now}, Baseline: ReviewBaseline{Pass: 2}, BaselineLayers: then}
}

func TestBaseMovedWidensOnlyWhenALayerWasRetargeted(t *testing.T) {
	t.Parallel()
	then := []store.HandoffReviewPR{{Number: 7, Base: "main", BaseSHA: "m1"}, {Number: 8, Base: "widgets", BaseSHA: "w1"}}
	for _, tc := range []struct {
		name string
		now  []store.HandoffReviewPR
		want string
	}{
		{"a plain push", []store.HandoffReviewPR{{Number: 7, Base: "main", BaseSHA: "m1"}, {Number: 8, Base: "widgets", BaseSHA: "w1"}}, ""},
		{"the merge-base moved", []store.HandoffReviewPR{{Number: 7, Base: "main", BaseSHA: "m2"}, {Number: 8, Base: "widgets", BaseSHA: "w2"}}, ""},
		{"a layer new since", []store.HandoffReviewPR{{Number: 7, Base: "main"}, {Number: 8, Base: "widgets"}, {Number: 9, Base: "use"}}, ""},
		{"retargeted", []store.HandoffReviewPR{{Number: 7, Base: "main"}, {Number: 8, Base: "main"}},
			"#8 was retargeted from widgets to main since pass 2"},
		{"both retargeted", []store.HandoffReviewPR{{Number: 7, Base: "release"}, {Number: 8, Base: "main"}},
			"#7 was retargeted from main to release since pass 2; #8 was retargeted from widgets to main since pass 2"},
	} {
		got, err := baseMovedWidening{}.Widen(context.Background(), baseMovedInput(tc.now, then))
		if err != nil {
			t.Fatal(err)
		}
		if got.Full != (tc.want != "") || got.Reason != tc.want {
			t.Errorf("%s: %+v, want reason %q", tc.name, got, tc.want)
		}
	}
	in := baseMovedInput([]store.HandoffReviewPR{{Number: 8, Base: "main"}}, then)
	in.Baseline = ReviewBaseline{}
	if got, _ := (baseMovedWidening{}).Widen(context.Background(), in); got.Full {
		t.Fatalf("a pass with no baseline widened: %+v", got)
	}
}

func TestTheWideningModulesAreBuiltInButNotInLegatoV1(t *testing.T) {
	t.Parallel()
	r := BuiltinReviewModules()
	for _, name := range []string{"config-fingerprint", "base-moved"} {
		m, ok := r.Lookup(ReviewWideningStage, name)
		if !ok || m.Version != 1 || !m.Deterministic || m.Impl == nil {
			t.Errorf("%s: %+v, %v", name, m, ok)
		}
	}
	if got := LegatoV1ReviewPreset().Stages[ReviewWideningStage]; len(got) != 0 {
		t.Fatalf("legato-v1 widens with %+v", got)
	}
}

// A widened pass is reviewed in full: its effective baseline is none, for
// the prompt and for D3, whatever baseline it recorded.
func TestAWidenedPassReviewsSinceNoBaseline(t *testing.T) {
	t.Parallel()
	two := 2
	manifest := func(full bool, reasons ...ReviewManifestReason) *string {
		m := ReviewPassManifest{Widening: ReviewManifestWidening{Full: full, Reasons: reasons}}
		s, err := encodeManifest(m)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	plain := store.HandoffReviewPass{Pass: 3, BaselinePass: &two, Manifest: manifest(false)}
	if since, w := reviewedSince(plain, nil); since.Pass != 2 || w.Full {
		t.Fatalf("a pass not widened: since %+v, %+v", since, w)
	}
	widened := store.HandoffReviewPass{Pass: 3, BaselinePass: &two, Manifest: manifest(true,
		ReviewManifestReason{Module: "config-fingerprint", Reason: "the skill review-pr changed since pass 2"},
		ReviewManifestReason{Module: "base-moved", Reason: "#8 was retargeted from widgets to main since pass 2"})}
	since, w := reviewedSince(widened, nil)
	if since.Pass != 0 || !w.Full || w.Reason != "the skill review-pr changed since pass 2; #8 was retargeted from widgets to main since pass 2" {
		t.Fatalf("a widened pass: since %+v, %+v", since, w)
	}
	// A pass from before (no baseline, no manifest) reads as legato-v1.
	old := store.HandoffReviewPass{Pass: 3}
	posted := []store.HandoffReviewPass{{Pass: 1, State: ReviewPassPosted}, old}
	if since, w := reviewedSince(old, posted); since.Pass != 1 || w.Full {
		t.Fatalf("a pass from before: since %+v, %+v", since, w)
	}
}

func TestAWidenedPromptSaysWhyAndStillAsksForRulings(t *testing.T) {
	t.Parallel()
	in := reviewPromptFixture(ReviewStageInput{Loop: ReviewLoop{TaskID: "loop-1", Repo: "acme/widgets"}, Pass: 2, Settings: ReviewPassSettings{Agent: "claude-code"}})
	in.Baseline = ReviewBaseline{}
	in.Widening = ReviewWidening{Full: true, Reason: "the skill review pr changed since pass 1"}
	in.Earlier.Heads = nil
	brief, err := joinReviewPromptSections(context.Background(), legatoV1(t), in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Legato widened it to review in full: the skill review pr changed since pass 1.",
		"Review the whole stack, every pull request in full, each against its own base",
		"## Earlier blocking findings to rule on",
		"## Comments from people and bots",
		"Rule on every earlier blocking finding listed above",
		"with your summary, findings and rulings",
	} {
		if !strings.Contains(brief.Text, want) {
			t.Errorf("the widened brief lacks %q:\n%s", want, brief.Text)
		}
	}
	for _, not := range []string{"## Since the last pass", "review what changed since pass", "Earlier passes reviewed the rest"} {
		if strings.Contains(brief.Text, not) {
			t.Errorf("the widened brief has %q:\n%s", not, brief.Text)
		}
	}
	// With no earlier finding open there is nothing to rule on.
	in.Earlier = ReviewEarlier{}
	brief, _ = joinReviewPromptSections(context.Background(), legatoV1(t), in)
	if strings.Contains(brief.Text, "rule on") || strings.Contains(brief.Text, "Rule on") {
		t.Errorf("a widened brief with nothing open asks for rulings:\n%s", brief.Text)
	}
}

func TestTheSkillHashFollowsTheSkillFoldersFiles(t *testing.T) {
	t.Parallel()
	home, managed := t.TempDir(), t.TempDir()
	write := func(path, content string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tool := filepath.Join(home, ".claude", "skills", "review-pr")
	write(filepath.Join(tool, "SKILL.md"), "---\nname: review-pr\n---\n")
	write(filepath.Join(managed, "mine", "SKILL.md"), "---\nname: mine\n---\n")
	hash := ReviewSkillHash(home, managed)
	ctx := context.Background()
	first, err := hash(ctx, ReviewPassSettings{Skill: "review-pr"})
	if err != nil || !strings.HasPrefix(first, "sha256:") {
		t.Fatalf("hash = %q, %v", first, err)
	}
	if again, _ := hash(ctx, ReviewPassSettings{Skill: "review-pr"}); again != first {
		t.Fatalf("the same folder hashed %q then %q", first, again)
	}
	write(filepath.Join(tool, "references", "bar.md"), "a new file")
	if changed, _ := hash(ctx, ReviewPassSettings{Skill: "review-pr"}); changed == first {
		t.Fatal("a new file left the hash as it was")
	}
	if got, err := hash(ctx, ReviewPassSettings{Skill: "mine"}); err != nil || !strings.HasPrefix(got, "sha256:") {
		t.Fatalf("a managed skill: %q, %v", got, err)
	}
	if got, err := hash(ctx, ReviewPassSettings{Skill: "nowhere"}); err != nil || got != "" {
		t.Fatalf("a skill not here: %q, %v", got, err)
	}
	if _, err := hash(ctx, ReviewPassSettings{Skill: "../escape"}); err == nil {
		t.Fatal("a skill name with a path was hashed")
	}
}

func TestTheSkillHashHashesTheCopyTheReviewerUses(t *testing.T) {
	t.Parallel()
	home, managed := t.TempDir(), t.TempDir()
	write := func(dir, content string) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	claude := filepath.Join(home, ".claude", "skills", "review")
	codex := filepath.Join(home, ".codex", "skills", "review")
	mine := filepath.Join(managed, "review")
	write(claude, "claude's copy")
	write(codex, "codex's copy")
	write(mine, "the managed copy")
	hash := ReviewSkillHash(home, managed)
	ctx := context.Background()
	of := func(dir string) string {
		h, err := hashSkillFolder(dir)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	for _, tc := range []struct {
		name     string
		settings ReviewPassSettings
		want     string
	}{
		{"a managed skill, for Claude Code", ReviewPassSettings{Agent: "claude-code", Skill: "review", SkillManaged: true}, of(mine)},
		{"a managed skill, for Codex", ReviewPassSettings{Agent: "codex", Skill: "review", SkillManaged: true}, of(mine)},
		{"Claude Code's own", ReviewPassSettings{Agent: "claude-code", Skill: "review"}, of(claude)},
		{"Codex's own, not Claude Code's", ReviewPassSettings{Agent: "codex", Skill: "review"}, of(codex)},
	} {
		got, err := hash(ctx, tc.settings)
		if err != nil || got != tc.want {
			t.Errorf("%s: hash = %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}
	// Codex does not read Claude Code's folder: a skill only there is not
	// the Codex reviewer's.
	write(filepath.Join(home, ".claude", "skills", "claude-only"), "x")
	if got, err := hash(ctx, ReviewPassSettings{Agent: "codex", Skill: "claude-only"}); err != nil || got != "" {
		t.Errorf("a Codex reviewer hashed Claude Code's skill: %q, %v", got, err)
	}
	// The managed copy changing changes the hash of a managed skill.
	before, _ := hash(ctx, ReviewPassSettings{Agent: "claude-code", Skill: "review", SkillManaged: true})
	write(mine, "the managed copy, edited")
	if after, _ := hash(ctx, ReviewPassSettings{Agent: "claude-code", Skill: "review", SkillManaged: true}); after == before {
		t.Error("editing the managed copy left a managed skill's hash as it was")
	}
}
