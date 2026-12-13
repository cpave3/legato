package handofftest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// LEG-1075: each pass records a manifest of what its review stages
// decided, and the full prompt its reviewer was given.

func manifestOf(t *testing.T, p store.HandoffReviewPass) service.ReviewPassManifest {
	t.Helper()
	if p.Manifest == nil {
		t.Fatalf("pass %d recorded no manifest", p.Pass)
	}
	var m service.ReviewPassManifest
	if err := json.Unmarshal([]byte(*p.Manifest), &m); err != nil {
		t.Fatalf("pass %d's manifest %s: %v", p.Pass, *p.Manifest, err)
	}
	return m
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func TestALegatoV1PassStoresItsManifestAndTheGoldenPrompt(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	r.worker.ReviewGitHub.Describe(7, "Bound the login retries", "The retries had no bound.\n\n## Testing\n\nRan the login tests ten times.")
	r.finish(t)
	pass := r.pass(t, 1)
	if pass.Prompt == nil {
		t.Fatal("pass 1 stored no prompt")
	}
	brief := lastBrief(t, r.worker)
	if *pass.Prompt != brief {
		t.Fatalf("the stored prompt is not the brief the reviewer was given:\n--- stored\n%s\n--- given\n%s", *pass.Prompt, brief)
	}
	assertGolden(t, "brief-pass-1-handoff", scrub(*pass.Prompt, r.names()))

	m := manifestOf(t, pass)
	v1, err := service.BuiltinReviewModules().Resolve(service.LegatoV1ReviewPreset())
	if err != nil {
		t.Fatal(err)
	}
	if m.Preset != "legato-v1" || m.Digest != v1.Digest() || m.PresetChanged != nil {
		t.Errorf("preset %q digest %q changed %+v; want legato-v1 %s", m.Preset, m.Digest, m.PresetChanged, v1.Digest())
	}
	if m.Skip != (service.ReviewManifestSkip{Module: "rebase-carry"}) {
		t.Errorf("skip = %+v", m.Skip)
	}
	if !reflect.DeepEqual(m.Baseline, service.ReviewManifestBaseline{Pass: 0, Module: "last-posted-pass"}) {
		t.Errorf("baseline = %+v", m.Baseline)
	}
	if m.Widening.Full || len(m.Widening.Reasons) != 0 || len(m.Files) != 0 {
		t.Errorf("widening %+v files %+v; legato-v1 widens and annotates nothing", m.Widening, m.Files)
	}
	if len(m.Partition) != 1 || m.Partition[0].Group != "all" || len(m.Partition[0].PRs) != 1 || m.Partition[0].PRs[0] != 7 {
		t.Errorf("partition = %+v", m.Partition)
	}
	if len(m.Prompt.Sections) != 10 || m.Prompt.Bytes != len(brief) || m.Prompt.SHA256 != sum(brief) {
		t.Fatalf("prompt = %+v; want 10 sections, %d bytes", m.Prompt, len(brief))
	}
	total := 0
	for _, s := range m.Prompt.Sections {
		total += s.Bytes
	}
	if total != len(brief) || m.Prompt.Sections[0].Module != "header" {
		t.Errorf("sections = %+v (%d bytes in all)", m.Prompt.Sections, total)
	}
	if len(m.Modules) == 0 || len(m.Rules) != 0 || len(m.Dropped) != 0 {
		t.Errorf("modules %+v rules %+v dropped %+v", m.Modules, m.Rules, m.Dropped)
	}
}

func TestARefusedSubmissionsProblemsAreInTheManifest(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	r.finish(t)
	_, err := r.submit(t, service.ReviewSubmission{Summary: "A bug.", Findings: []service.SubmittedFinding{
		{PR: 7, Severity: "blocking", Title: "No scenario", Body: "x"},
	}})
	var refused *service.ReviewSubmissionError
	if !errors.As(err, &refused) {
		t.Fatalf("err = %v; want a refusal", err)
	}
	m := manifestOf(t, r.pass(t, 1))
	var problems []string
	for _, rule := range m.Rules {
		if rule.Submission != 1 {
			t.Errorf("rule %+v; want submission 1", rule)
		}
		if rule.Module == "shape" {
			problems = append(problems, rule.Problems...)
		}
	}
	if len(problems) == 0 || len(problems) != len(refused.Problems) {
		t.Fatalf("rules = %+v; want shape's problems %q", m.Rules, refused.Problems)
	}
	// A second refusal is added, the first kept.
	_, err = r.submit(t, service.ReviewSubmission{Summary: " "})
	if !errors.As(err, &refused) {
		t.Fatalf("err = %v; want a refusal", err)
	}
	m = manifestOf(t, r.pass(t, 1))
	if last := m.Rules[len(m.Rules)-1]; last.Submission != 2 || m.Rules[0].Submission != 1 {
		t.Fatalf("rules = %+v", m.Rules)
	}
	// An accepted submission adds no rules, and keeps them.
	if _, err := r.submit(t, service.ReviewSubmission{Summary: "Looks right."}); err != nil {
		t.Fatal(err)
	}
	if after := manifestOf(t, r.pass(t, 1)); len(after.Rules) != len(m.Rules) || after.Prompt.SHA256 == "" {
		t.Fatalf("after acceptance rules = %+v prompt %+v", after.Rules, after.Prompt)
	}
}

func TestAReviewerThatDiedIsSentExactlyTheStoredPrompt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := newReviewed(t, ReviewPassOptions{})
	r.finish(t)
	pass := r.pass(t, 1)
	// What the brief would say now changes, and the stored prompt is marked:
	// the re-brief sends the stored bytes, not a brief written again.
	r.worker.ReviewGitHub.Describe(7, "A title written since", "A description written since.")
	stored := *pass.Prompt + "<!-- stored -->\n"
	if err := r.worker.Store.SetHandoffReviewPassManifest(ctx, r.card, 1, *pass.Manifest, &stored); err != nil {
		t.Fatal(err)
	}
	if err := r.worker.Agents.(service.SlotAgents).KillAgentInSlot(ctx, r.card, service.SlotReviewer); err != nil {
		t.Fatal(err)
	}
	spawned := len(r.worker.Tmux.Spawned())
	r.tick()
	if len(r.worker.Tmux.Spawned()) == spawned {
		t.Fatal("the reviewer was not started again")
	}
	if got := lastBrief(t, r.worker); got != stored {
		t.Fatalf("the re-brief is not the stored prompt:\n--- stored\n%s\n--- sent\n%s", stored, got)
	}
}
