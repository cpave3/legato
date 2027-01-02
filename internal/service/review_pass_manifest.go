package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// A review pass's manifest (LEG-1075): what its review stages decided,
// recorded with the pass when it starts (review_loop_passes.manifest),
// with the prompt its reviewer was given (review_loop_passes.prompt). A
// refused submission adds its Submission rules' problems, and the Finding
// post-processors add the findings they dropped. See docs/ai/database.md
// § Loop record.

// ReviewPassManifest is a pass's manifest, as JSON.
type ReviewPassManifest struct {
	// Preset and Digest are the review preset the pass ran under, and
	// Modules its modules with their versions, in stage order.
	Preset  string                 `json:"preset"`
	Digest  string                 `json:"digest"`
	Modules []ReviewManifestModule `json:"modules"`
	// PresetChanged names, when the pass's digest is not its baseline
	// pass's, the digest it had and the module versions that changed.
	PresetChanged *ReviewManifestPresetChange `json:"preset_changed,omitempty"`
	Skip          ReviewManifestSkip          `json:"skip"`
	Baseline      ReviewManifestBaseline      `json:"baseline"`
	Widening      ReviewManifestWidening      `json:"widening"`
	// Files are every file of each layer's diff as the File annotators
	// classified it (none with legato-v1, which has no annotators).
	Files []ReviewManifestFile `json:"files"`
	// SizeTier is the change's size as the size-tier Prompt section put it
	// (LEG-1083); absent when the preset has no size-tier section.
	SizeTier  *ReviewManifestSizeTier `json:"size_tier,omitempty"`
	Partition []ReviewManifestGroup   `json:"partition"`
	Prompt    ReviewManifestPrompt    `json:"prompt"`
	// Parts are the pass's review parts when its Partition gave several
	// (LEG-1098), each with its own prompt; Prompt is then the record of
	// them all, as the pass's prompt holds them. Absent with one part.
	Parts []ReviewManifestPart `json:"parts,omitempty"`
	// Rules are the problems of each refused submission, by module.
	Rules []ReviewManifestRule `json:"rules"`
	// Dropped are the findings the Finding post-processors left out.
	Dropped []ReviewManifestDrop `json:"dropped"`
	// BodyLines are the lines the Finding post-processors added to the
	// review bodies, by module and pull request, which the posts read back
	// (LEG-1084); absent when they added none (legato-v1).
	BodyLines []ReviewManifestBodyLine `json:"body_lines,omitempty"`
	// Publisher is the Publisher that stood in for the preset's, and why:
	// capture in a pure trial (LEG-1088); nil when the preset's ran.
	Publisher *ReviewManifestReason `json:"publisher,omitempty"`
	// Requirements are the task's requirements as the pass read them at
	// its start, with what changed since the version compared with and
	// why the source could not be read (LEG-1119); a later pass compares
	// with these. Absent for a pass from before, or with no task.
	Requirements *ReviewRequirements `json:"requirements,omitempty"`
}

// ReviewManifestModule is one module of a preset at its version.
type ReviewManifestModule struct {
	Stage   string `json:"stage"`
	Module  string `json:"module"`
	Version int    `json:"version"`
}

// ReviewManifestPresetChange is how the pass's preset differs from its
// baseline pass's: the digest that pass had, and each module whose version
// changed (From or To 0: not in that preset). Modules is nil when the
// baseline pass has no manifest to compare with.
type ReviewManifestPresetChange struct {
	From    string                       `json:"from"`
	Modules []ReviewManifestModuleChange `json:"modules,omitempty"`
}

// ReviewManifestModuleChange is one module whose version changed.
type ReviewManifestModuleChange struct {
	Stage  string `json:"stage"`
	Module string `json:"module"`
	From   int    `json:"from"`
	To     int    `json:"to"`
}

// ReviewManifestSkip is the Skip stage's decision: whether the pass was
// skipped (a carry), the module that decided (each module's name, joined,
// when none skipped), and why.
type ReviewManifestSkip struct {
	Skipped bool   `json:"skipped"`
	Module  string `json:"module"`
	Reason  string `json:"reason"`
}

// ReviewManifestBaseline is the pass reviewed against, and the module
// that decided it.
type ReviewManifestBaseline struct {
	Pass   int    `json:"pass"`
	Module string `json:"module"`
	// Changed is the changed set the Baseline module gave, each file with
	// its reason (new, changed, gone), by pull request; absent when it
	// gave none (legato-v1). The pass's prompt and its D3 check read it
	// back from here (reviewedSince).
	Changed []ReviewChangedFiles `json:"changed,omitempty"`
	// Uncompared are the pull requests the Baseline module could not
	// compare (the fingerprints module's); every layer when it compared
	// none, which leaves Changed absent.
	Uncompared []int `json:"uncompared,omitempty"`
}

// ReviewManifestWidening is whether the pass was widened to the whole
// change, with each widening module's reason.
type ReviewManifestWidening struct {
	Full    bool                   `json:"full"`
	Reasons []ReviewManifestReason `json:"reasons"`
}

// ReviewManifestReason is a module's reason.
type ReviewManifestReason struct {
	Module string `json:"module"`
	Reason string `json:"reason"`
}

// ReviewManifestFile is one file of a layer's diff (ReviewFile, which it
// converts from: the two keep the same fields): its pull request, path,
// status (added, modified, deleted), lines added and deleted, whether it
// is binary and changed since the baseline pass, and its class (review
// or skim), tags and reasons, each reason naming its module.
type ReviewManifestFile struct {
	PR                   int      `json:"pr"`
	Path                 string   `json:"path"`
	Status               string   `json:"status"`
	Added                int      `json:"added"`
	Deleted              int      `json:"deleted"`
	Binary               bool     `json:"binary,omitempty"`
	ChangedSinceBaseline bool     `json:"changed_since_baseline"`
	Class                string   `json:"class"`
	Tags                 []string `json:"tags"`
	Reasons              []string `json:"reasons"`
}

// ReviewManifestSizeTier is a change's size tier (normal, large, huge),
// from the lines (added and deleted) and files to review, with the files
// to skim, which it leaves out.
type ReviewManifestSizeTier struct {
	Tier    string `json:"tier"`
	Lines   int    `json:"lines"`
	Files   int    `json:"files"`
	Skimmed int    `json:"skimmed"`
}

// ReviewManifestGroup is one reviewer's share: its pull requests and
// files (none: every file of them).
type ReviewManifestGroup struct {
	Group string   `json:"group"`
	PRs   []int    `json:"prs"`
	Paths []string `json:"paths"`
}

// manifestGroup is a group as the manifest records it.
func manifestGroup(g ReviewGroup) ReviewManifestGroup {
	group := ReviewManifestGroup{Group: g.Name, PRs: g.PRs, Paths: g.Files}
	if group.PRs == nil {
		group.PRs = []int{}
	}
	if group.Paths == nil {
		group.Paths = []string{}
	}
	return group
}

// ReviewManifestPart is one review part of a pass of several (LEG-1098):
// its number, its reviewer's slot and latest execution, its group's
// pull requests and files, and its own prompt.
type ReviewManifestPart struct {
	Part      int    `json:"part"`
	Slot      string `json:"slot"`
	Execution string `json:"execution,omitempty"`
	// Key is the part's group key, the sorted first-level directories of
	// its files (LEG-1099); absent for a group that names no files.
	Key []string `json:"key,omitempty"`
	// Resumes is the baseline pass's part whose conversation this part
	// carries over, having its group key; 0 (absent) starts it fresh.
	// Resumed says its reviewer did resume one: a part that would resume
	// starts fresh when no conversation was saved, or when another
	// reviewer saved the slot's since. A re-brief after a death keeps it.
	Resumes int  `json:"resumes_part,omitempty"`
	Resumed bool `json:"resumed,omitempty"`
	ReviewManifestGroup
	Prompt ReviewManifestPrompt `json:"prompt"`
	// SizeTier is the part's size as the size-tier section told its
	// reviewer; absent without that section.
	SizeTier *ReviewManifestSizeTier `json:"size_tier,omitempty"`
}

// ReviewManifestPrompt is the prompt's size and hash, whole and by
// section.
type ReviewManifestPrompt struct {
	Sections []ReviewManifestSection `json:"sections"`
	Bytes    int                     `json:"bytes"`
	SHA256   string                  `json:"sha256"`
}

// ReviewManifestSection is one Prompt section's size and hash.
type ReviewManifestSection struct {
	Module string `json:"module"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// ReviewManifestRule is one Submission rule's problems with a refused
// submission, the Submission-th refused.
type ReviewManifestRule struct {
	Submission int      `json:"submission"`
	Module     string   `json:"module"`
	Problems   []string `json:"problems"`
}

// ReviewManifestDrop is a finding a Finding post-processor left out.
type ReviewManifestDrop struct {
	Module  string `json:"module"`
	Finding string `json:"finding"`
	Reason  string `json:"reason"`
}

// ReviewManifestBodyLine is a line a Finding post-processor added to one
// pull request's review body.
type ReviewManifestBodyLine struct {
	Module string `json:"module"`
	PR     int    `json:"pr"`
	Text   string `json:"text"`
}

// manifestBodyLines are a module's body lines as the manifest records
// them, each on one line.
func manifestBodyLines(module string, lines []ReviewBodyLine) []ReviewManifestBodyLine {
	var out []ReviewManifestBodyLine
	for _, l := range lines {
		text := strings.Join(strings.Fields(l.Text), " ")
		if text != "" {
			out = append(out, ReviewManifestBodyLine{Module: module, PR: l.PR, Text: text})
		}
	}
	return out
}

// passBodyLines are the body lines a pass's manifest holds for one pull
// request, in order, after what it says of the requirements (LEG-1119);
// none for a pass with no manifest.
func passBodyLines(p store.HandoffReviewPass, pr int) []string {
	_, m := passManifestDigest(p)
	if m == nil {
		return nil
	}
	var out []string
	if m.Requirements != nil {
		if line := m.Requirements.Line(); line != "" {
			out = append(out, line)
		}
	}
	for _, l := range m.BodyLines {
		if l.PR == pr {
			out = append(out, l.Text)
		}
	}
	return out
}

// newPassManifest is a manifest of a pass run under preset, its stages'
// results not yet in.
func newPassManifest(preset ResolvedReviewPreset) ReviewPassManifest {
	m := ReviewPassManifest{Preset: preset.Name, Digest: preset.Digest(), Modules: []ReviewManifestModule{},
		Widening: ReviewManifestWidening{Reasons: []ReviewManifestReason{}}, Files: []ReviewManifestFile{},
		Partition: []ReviewManifestGroup{}, Prompt: ReviewManifestPrompt{Sections: []ReviewManifestSection{}},
		Rules: []ReviewManifestRule{}, Dropped: []ReviewManifestDrop{}}
	for _, stage := range ReviewStages {
		for _, mod := range preset.Modules(stage) {
			m.Modules = append(m.Modules, ReviewManifestModule{Stage: string(stage), Module: mod.Name, Version: mod.Version})
		}
	}
	return m
}

// stageModuleNames are a stage's modules' names, joined.
func stageModuleNames(preset ResolvedReviewPreset, stage ReviewStage) string {
	var names []string
	for _, m := range preset.Modules(stage) {
		names = append(names, m.Name)
	}
	return strings.Join(names, ", ")
}

// startManifest is the manifest of a pass as it starts: what the Skip,
// Baseline, Widening, File annotators and Partition stages decided, and
// what changed in the preset since its baseline pass.
func (s *ReviewPassService) startManifest(ctx context.Context, preset ResolvedReviewPreset, taskID string, skip passSkip, plan reviewPassPlan) ReviewPassManifest {
	m := newPassManifest(preset)
	m.Skip = ReviewManifestSkip{Module: skip.Module}
	m.Baseline = ReviewManifestBaseline{Pass: plan.Baseline.Pass, Module: preset.Module(ReviewBaselineStage).Name,
		Changed: plan.Baseline.Changed, Uncompared: plan.Baseline.Uncompared}
	m.Widening.Full = plan.Widening.Full
	m.Widening.Reasons = append(m.Widening.Reasons, plan.WideningReasons...)
	m.Files = append(m.Files, manifestFiles(plan.Files)...)
	m.SizeTier = planSizeTier(preset, plan)
	for _, g := range plan.Groups {
		m.Partition = append(m.Partition, manifestGroup(g))
	}
	if rec, err := s.db.CurrentReviewLoop(ctx, taskID); err == nil && rec != nil {
		if _, trial := TrialReviewRun(rec.Repo); trial {
			m.Publisher = &ReviewManifestReason{Module: ReviewPublisherCapture, Reason: "a pure trial's reviews are captured, never posted"}
		}
	}
	if plan.Baseline.Pass > 0 {
		// codeeval-ignore lost-errors/log-and-continue: preset_changed only explains a digest change; a baseline pass it cannot read leaves it out, and the pass goes on
		if base, err := s.db.GetHandoffReviewPass(ctx, taskID, plan.Baseline.Pass); err == nil {
			digest, prior := passManifestDigest(*base)
			m.PresetChanged = presetChange(m, digest, prior)
		}
	}
	return m
}

// passManifestDigest is the digest a pass ran under, from its manifest
// when it has one (returned too), else as recorded (legato-v1's for a
// pass from before review presets).
func passManifestDigest(p store.HandoffReviewPass) (string, *ReviewPassManifest) {
	if p.Manifest != nil {
		var m ReviewPassManifest
		// codeeval-ignore lost-errors/fallback: a manifest that does not decode falls back to the digest recorded on the pass row
		if json.Unmarshal([]byte(*p.Manifest), &m) == nil && m.Digest != "" {
			return m.Digest, &m
		}
	}
	if p.PresetDigest != nil {
		return *p.PresetDigest, nil
	}
	return legatoV1Resolved().Digest(), nil
}

// presetChange is how cur's preset differs from a baseline pass's, whose
// digest was from and whose manifest is base (nil: none); nil when the
// digests are the same.
func presetChange(cur ReviewPassManifest, from string, base *ReviewPassManifest) *ReviewManifestPresetChange {
	if from == cur.Digest {
		return nil
	}
	change := &ReviewManifestPresetChange{From: from}
	if base == nil {
		return change
	}
	type key struct{ stage, module string }
	now := map[key]int{}
	for _, m := range cur.Modules {
		now[key{m.Stage, m.Module}] = m.Version
	}
	was := map[key]int{}
	for _, m := range base.Modules {
		k := key{m.Stage, m.Module}
		was[k] = m.Version
		if now[k] != m.Version {
			change.Modules = append(change.Modules, ReviewManifestModuleChange{Stage: m.Stage, Module: m.Module, From: m.Version, To: now[k]})
		}
	}
	for _, m := range cur.Modules {
		if _, ok := was[key{m.Stage, m.Module}]; !ok {
			change.Modules = append(change.Modules, ReviewManifestModuleChange{Stage: m.Stage, Module: m.Module, To: m.Version})
		}
	}
	return change
}

// reviewBrief is a reviewer's prompt with each of its sections.
type reviewBrief struct {
	Text     string
	Sections []ReviewManifestSection
}

// manifestPrompt is the manifest's account of a prompt.
func manifestPrompt(b reviewBrief) ReviewManifestPrompt {
	sections := b.Sections
	if sections == nil {
		sections = []ReviewManifestSection{}
	}
	return ReviewManifestPrompt{Sections: sections, Bytes: len(b.Text), SHA256: sha256Hex(b.Text)}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// encodeManifest is a manifest as the pass records it.
func encodeManifest(m ReviewPassManifest) (*string, error) {
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	out := string(raw)
	return &out, nil
}

// recordPrompt records a started pass's prompt in its manifest and with
// the pass, so a re-brief sends exactly these bytes.
func (s *ReviewPassService) recordPrompt(ctx context.Context, taskID string, pass int, m ReviewPassManifest, brief reviewBrief) error {
	m.Prompt = manifestPrompt(brief)
	manifest, err := encodeManifest(m)
	if err != nil {
		return err
	}
	return s.db.SetHandoffReviewPassManifest(ctx, taskID, pass, *manifest, &brief.Text)
}

// addToManifest edits a pass's recorded manifest. A pass from before
// manifests has none to add to and is left so.
func (s *ReviewPassService) addToManifest(ctx context.Context, pass store.HandoffReviewPass, edit func(*ReviewPassManifest)) error {
	if pass.Manifest == nil {
		return nil
	}
	var m ReviewPassManifest
	if err := json.Unmarshal([]byte(*pass.Manifest), &m); err != nil {
		return fmt.Errorf("pass %d's manifest: %w", pass.Pass, err)
	}
	edit(&m)
	manifest, err := encodeManifest(m)
	if err != nil {
		return err
	}
	return s.db.SetHandoffReviewPassManifest(ctx, pass.TaskID, pass.Pass, *manifest, nil)
}

// noteRefusal adds a refused submission's problems, by rule, to its
// pass's manifest. What cannot be recorded is logged: the refusal still
// reaches the reviewer.
func (s *ReviewPassService) noteRefusal(ctx context.Context, pass store.HandoffReviewPass, rules []ReviewManifestRule) {
	err := s.addToManifest(ctx, pass, func(m *ReviewPassManifest) {
		n := 1
		if len(m.Rules) > 0 {
			n = m.Rules[len(m.Rules)-1].Submission + 1
		}
		for _, r := range rules {
			r.Submission = n
			m.Rules = append(m.Rules, r)
		}
	})
	// codeeval-ignore lost-errors/log-and-continue: the refusal is what the reviewer must see; the manifest is the record of it, and a write it missed loses only that record
	if err != nil {
		log.Printf("review passes: %s: recording pass %d's refused submission in its manifest: %v", pass.TaskID, pass.Pass, err)
	}
}

// droppedFindings are the findings of before a post-processor left out of
// after, by pull request and title (a finding it changed is not dropped).
func droppedFindings(module string, before, after []SubmittedFinding) []ReviewManifestDrop {
	kept := map[string]int{}
	for _, f := range after {
		kept[findingKey(f)]++
	}
	var out []ReviewManifestDrop
	for _, f := range before {
		k := findingKey(f)
		if kept[k] > 0 {
			kept[k]--
			continue
		}
		out = append(out, ReviewManifestDrop{Module: module, Finding: k})
	}
	return out
}

func findingKey(f SubmittedFinding) string {
	return fmt.Sprintf("#%d: %s", f.PR, strings.TrimSpace(f.Title))
}
