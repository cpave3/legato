package service

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// Review stages, review modules and review presets (LEG-1055, phase 0:
// LEG-1056; the terms are LEG-1061's). A review stage is a fixed point in
// every review pass where review modules decide one part of that pass; a
// review module is one way of doing a stage's part; a review preset is a
// named, versioned choice of a module and its options for every stage.
//
// The review pass runs through them: today's behaviour is the legato-v1
// modules (review_v1_*.go), and a loop freezes its preset when it opens.
//
// What a loop reviews is not a review stage: the loop's caller and its
// scope input decide it, and a preset never overrides it.

// ReviewStage names one of the ten review stages. Its value is the name
// the canonical form of a preset gives it, so it never changes. (Not an
// agent's stage, nor the ReviewStage* reports a caller is told of.)
type ReviewStage string

// The ten review stages, in the order a pass meets them.
const (
	ReviewSkipStage                  ReviewStage = "skip"
	ReviewBaselineStage              ReviewStage = "baseline"
	ReviewWideningStage              ReviewStage = "widening"
	ReviewFileAnnotatorsStage        ReviewStage = "file-annotators"
	ReviewPartitionStage             ReviewStage = "partition"
	ReviewPromptSectionsStage        ReviewStage = "prompt-sections"
	ReviewerRunnerStage              ReviewStage = "reviewer-runner"
	ReviewSubmissionRulesStage       ReviewStage = "submission-rules"
	ReviewFindingPostProcessorsStage ReviewStage = "finding-post-processors"
	ReviewPublisherStage             ReviewStage = "publisher"
)

// ReviewStages are every review stage, in the order a pass meets them,
// which is also their order in a preset's canonical form.
var ReviewStages = []ReviewStage{
	ReviewSkipStage,
	ReviewBaselineStage,
	ReviewWideningStage,
	ReviewFileAnnotatorsStage,
	ReviewPartitionStage,
	ReviewPromptSectionsStage,
	ReviewerRunnerStage,
	ReviewSubmissionRulesStage,
	ReviewFindingPostProcessorsStage,
	ReviewPublisherStage,
}

// ReviewStageKind says how many modules a review stage takes.
type ReviewStageKind int

const (
	// ReviewStageUnknown is the kind of a name that is no review stage.
	ReviewStageUnknown ReviewStageKind = iota
	// ReviewStageSingle takes exactly one module.
	ReviewStageSingle
	// ReviewStageList takes an ordered list of modules, combined by the
	// stage's own rule (the combine* functions below), possibly empty.
	ReviewStageList
)

// Kind is the review stage's kind; ReviewStageUnknown for a name that is
// none.
func (s ReviewStage) Kind() ReviewStageKind {
	switch s {
	case ReviewBaselineStage, ReviewPartitionStage, ReviewerRunnerStage, ReviewPublisherStage:
		return ReviewStageSingle
	case ReviewSkipStage, ReviewWideningStage, ReviewFileAnnotatorsStage, ReviewPromptSectionsStage,
		ReviewSubmissionRulesStage, ReviewFindingPostProcessorsStage:
		return ReviewStageList
	}
	return ReviewStageUnknown
}

// ---- What every review stage is given ----

// ReviewStageInput is what every review stage is given about the pass.
type ReviewStageInput struct {
	// Loop is the review loop.
	Loop ReviewLoop
	// Pass is the pass's number.
	Pass int
	// Layers are the loop's pull requests with the heads the pass pins,
	// bottom of the stack first. Before the pass starts (Skip) there are
	// none: the Skip input's PRs are the pull requests as read now.
	Layers []store.HandoffReviewPR
	// Settings are the pass's reviewer settings; none before the pass
	// starts (Skip), when they are not chosen yet.
	Settings ReviewPassSettings
	// Checkout reads the author's checkout, in the folder Dir.
	Checkout ReviewCheckout
	Dir      string
}

// ---- Skip (list) ----

// ReviewSkipInput is what a Skip module is given: the pass about to start,
// and each layer as GitHub has it now (with its base's tip).
type ReviewSkipInput struct {
	ReviewStageInput
	PRs []ReviewGitHubPR
	// Approved are the loop's layers by number when it is approved at its
	// last pass, each with the head the approval was confirmed at
	// (CleanHead); nil when it is not.
	Approved map[int]store.ReviewLoopPR
	// GitHub reads a pull request as GitHub has it now.
	GitHub ReviewPullReader
}

// ReviewPullReader reads one pull request from GitHub, with its state
// (open, closed or merged).
type ReviewPullReader interface {
	PullRequest(ctx context.Context, repo string, number int) (ReviewGitHubPR, string, error)
}

// ReviewSkipUnreadError is a Skip module that could not decide because
// GitHub did not answer for a pull request: the loop waits for the next
// tick, and neither skips nor starts the pass.
type ReviewSkipUnreadError struct {
	PR  int
	Err error
}

func (e *ReviewSkipUnreadError) Error() string {
	return fmt.Sprintf("GitHub did not answer for #%d: %v", e.PR, e.Err)
}

func (e *ReviewSkipUnreadError) Unwrap() error { return e.Err }

// ReviewSkipDecision is whether a pass is skipped, and why. Only decides:
// the review pass does what a skip means (a carry pins the heads, records
// the pass and posts). Rebases are the comparisons it made, by pull
// request, which a pass that is not skipped puts in its brief.
type ReviewSkipDecision struct {
	Skip    bool                     `json:"skip"`
	Reason  string                   `json:"reason,omitempty"`
	Rebases map[int]RebaseComparison `json:"rebases,omitempty"`
}

// ReviewSkipper is a Skip module.
type ReviewSkipper interface {
	Skip(ctx context.Context, in ReviewSkipInput) (ReviewSkipDecision, error)
}

// combineReviewSkips is the Skip stage's rule: the first module that skips
// wins. When none does, the comparisons of every module are kept, the
// first module's for a pull request two compared.
func combineReviewSkips(decisions []ReviewSkipDecision) ReviewSkipDecision {
	var out ReviewSkipDecision
	for _, d := range decisions {
		if d.Skip {
			return d
		}
		for pr, c := range d.Rebases {
			if _, ok := out.Rebases[pr]; ok {
				continue
			}
			if out.Rebases == nil {
				out.Rebases = map[int]RebaseComparison{}
			}
			out.Rebases[pr] = c
		}
	}
	return out
}

// ---- Baseline (single) ----

// ReviewBaselineInput is what the Baseline module is given: the loop's
// passes so far, the fingerprints this pass records, and what earlier
// passes recorded.
type ReviewBaselineInput struct {
	ReviewStageInput
	Passes []store.HandoffReviewPass
	// Fingerprints are this pass's files by patch ID, each pull request's
	// against its base SHA, as the pass records them (LEG-1096); none of
	// a pull request the checkout could not read, and none at all unless
	// the module is a ReviewFingerprintReader.
	Fingerprints []store.ReviewPassFingerprint
	// Recorded reads what an earlier pass recorded; nil reads nothing.
	Recorded ReviewPassRecords
}

// ReviewPassRecords reads what an earlier pass of the loop recorded: the
// pull requests it pinned and their fingerprints.
type ReviewPassRecords interface {
	ListHandoffReviewPRs(ctx context.Context, taskID string, pass int) ([]store.HandoffReviewPR, error)
	ReviewPassFingerprints(ctx context.Context, taskID string, pass int) ([]store.ReviewPassFingerprint, error)
}

// ReviewBaseline is the earlier pass a pass reviews the changes since,
// decided once when the pass starts and recorded on it; Pass 0 reviews in
// full.
type ReviewBaseline struct {
	Pass int `json:"pass"`
	// Changed are the files that changed since that pass by fingerprint,
	// by pull request (the fingerprints module, LEG-1097): the pass's
	// prompt lists them, and a blocking finding anywhere in one is on what
	// changed. A pull request not listed was not compared; empty, not nil,
	// when none was. Nil when the Baseline module compares no fingerprints
	// (legato-v1's).
	Changed []ReviewChangedFiles `json:"changed,omitempty"`
	// Uncompared are the pull requests the module could not compare, in
	// layer order: this pass, or the baseline pass that pinned it,
	// recorded no fingerprints of it.
	Uncompared []int `json:"uncompared,omitempty"`
}

// ReviewChangedFiles are one pull request's files that changed since the
// baseline pass by fingerprint, sorted by path; empty when none did.
type ReviewChangedFiles struct {
	PR    int                 `json:"pr"`
	Files []ReviewChangedFile `json:"files"`
}

// ReviewChangedFile is one file that changed since the baseline pass, and
// how: its patch is new, changed or gone.
type ReviewChangedFile struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Why a file is in the changed set: the pull request did not change it at
// the baseline pass (new), its patch differs (changed), or the pull
// request no longer changes it (gone).
const (
	ReviewChangedNew   = "new"
	ReviewChangedPatch = "changed"
	ReviewChangedGone  = "gone"
)

// changedFile says whether path is in a pull request's changed set.
func (b ReviewBaseline) changedFile(pr int, path string) bool {
	for _, c := range b.Changed {
		if c.PR != pr {
			continue
		}
		for _, f := range c.Files {
			if f.Path == path {
				return true
			}
		}
	}
	return false
}

// ReviewBaseliner is the Baseline module.
type ReviewBaseliner interface {
	Baseline(ctx context.Context, in ReviewBaselineInput) (ReviewBaseline, error)
}

// ReviewFingerprintReader is a Baseline module that compares this pass's
// fingerprints (ReviewBaselineInput.Fingerprints): a pass under it reads
// them before its row is written, to give them to Baseline. A pass under
// any other reads them only once its row is written, so a start refused
// runs no git for them, and its Baseline is given none.
type ReviewFingerprintReader interface {
	ReadsFingerprints()
}

// baselineReadsFingerprints says whether a preset's Baseline module is a
// ReviewFingerprintReader.
func baselineReadsFingerprints(preset ResolvedReviewPreset) bool {
	_, ok := preset.Module(ReviewBaselineStage).Impl.(ReviewFingerprintReader)
	return ok
}

// ---- Widening (list) ----

// ReviewWideningInput is what a Widening module is given: the baseline,
// and with one, what the pass and its baseline pass recorded to compare.
type ReviewWideningInput struct {
	ReviewStageInput
	Baseline ReviewBaseline
	// BaselineLayers are the baseline pass's pull requests as it pinned
	// them, each with its base branch; none with no baseline.
	BaselineLayers []store.HandoffReviewPR
	// Fingerprint is the pass's configuration fingerprint, and
	// BaselineFingerprint its baseline pass's (nil: it recorded none, or
	// there is no baseline).
	Fingerprint         ReviewConfigFingerprint
	BaselineFingerprint *ReviewConfigFingerprint
}

// ReviewWidening says whether a pass with a baseline reviews in full
// instead, and why.
type ReviewWidening struct {
	Full   bool   `json:"full"`
	Reason string `json:"reason,omitempty"`
}

// ReviewWidener is a Widening module.
type ReviewWidener interface {
	Widen(ctx context.Context, in ReviewWideningInput) (ReviewWidening, error)
}

// combineReviewWidenings is the Widening stage's rule: the pass is full if
// any module widens it; the reasons of those that do are joined in order.
func combineReviewWidenings(widenings []ReviewWidening) ReviewWidening {
	var out ReviewWidening
	var reasons []string
	for _, w := range widenings {
		if !w.Full {
			continue
		}
		out.Full = true
		if w.Reason != "" {
			reasons = append(reasons, w.Reason)
		}
	}
	out.Reason = strings.Join(reasons, "; ")
	return out
}

// ---- File annotators (list) ----

// The classes a file is given: review (the default) or skim. Review beats
// skim, and a test, a migration or a file path-risk tags is never skimmed.
const (
	ReviewFileClassReview = "review"
	ReviewFileClassSkim   = "skim"
)

// The status of a file in a layer's diff.
const (
	ReviewFileAdded    = "added"
	ReviewFileModified = "modified"
	ReviewFileDeleted  = "deleted"
)

// ReviewFile is one file of one layer's diff against that layer's own
// base, as the File annotators stage gives it: the numstat facts, whether
// it changed since the baseline pass, and what the annotators made of it.
// A file two layers change is in the list once for each.
type ReviewFile struct {
	PR      int    `json:"pr"`
	Path    string `json:"path"`
	Status  string `json:"status"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
	// Binary: git counts no lines of it (numstat's "-").
	Binary bool `json:"binary,omitempty"`
	// ChangedSinceBaseline: its content at the layer's head is not what it
	// was at the baseline pass's head of that layer. Every file is, on a
	// pass with no baseline or a layer the baseline did not pin.
	ChangedSinceBaseline bool `json:"changed_since_baseline"`
	// Class, Tags and Reasons are the annotators', combined: Class is
	// review or skim, each reason names its module.
	Class   string   `json:"class"`
	Tags    []string `json:"tags"`
	Reasons []string `json:"reasons"`
}

// ReviewFileInput is what a File annotator is given: the baseline, whether
// the pass is full, the file list (with no class, tags or reasons yet) and
// the module's own options.
type ReviewFileInput struct {
	ReviewStageInput
	Baseline ReviewBaseline
	Widening ReviewWidening
	// BaselineLayers are the baseline pass's pull requests with the heads
	// it pinned; none when there is no baseline.
	BaselineLayers []store.HandoffReviewPR
	// Files are every file of each layer's diff, layers in order, paths
	// sorted within a layer.
	Files []ReviewFile
	// Options are the module's options as its preset resolved them
	// (defaults filled in); a whole number may read back as a float64
	// from a frozen preset (reviewOptionInt).
	Options map[string]any
}

// ReviewFileAnnotation is what one annotator says of one file: a class
// ("" for none), tags and reasons. Annotators only classify: nothing is
// hidden from the reviewer.
type ReviewFileAnnotation struct {
	PR      int      `json:"pr"`
	Path    string   `json:"path"`
	Class   string   `json:"class,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	Reasons []string `json:"reasons,omitempty"`
}

// ReviewFileAnnotator is a File annotator module.
type ReviewFileAnnotator interface {
	Annotate(ctx context.Context, in ReviewFileInput) ([]ReviewFileAnnotation, error)
}

// combineReviewFiles is the File annotators stage's rule. Each file's tags
// are unioned and sorted; its reasons are kept in module order, each
// prefixed with its module's name (modules[i] is annotations[i]'s); its
// class is review when any module says review, else skim when any says
// skim, else review. A test or a migration is never skimmed, whatever a
// module says: its class is review, with the reason why. An annotation of
// a file not in the list is ignored.
func combineReviewFiles(files []ReviewFile, modules []string, annotations [][]ReviewFileAnnotation) []ReviewFile {
	type key struct {
		pr   int
		path string
	}
	out := make([]ReviewFile, len(files))
	at := map[key]int{}
	for i, f := range files {
		f.Tags, f.Reasons, f.Class = []string{}, []string{}, ""
		out[i] = f
		at[key{f.PR, f.Path}] = i
	}
	skim := make([]bool, len(files))
	for m, list := range annotations {
		for _, a := range list {
			i, ok := at[key{a.PR, a.Path}]
			if !ok {
				continue
			}
			f := &out[i]
			f.Tags = unionTags(f.Tags, a.Tags)
			for _, r := range a.Reasons {
				f.Reasons = append(f.Reasons, modules[m]+": "+r)
			}
			switch a.Class {
			case ReviewFileClassReview:
				f.Class = ReviewFileClassReview
			case ReviewFileClassSkim:
				skim[i] = true
			}
		}
	}
	for i := range out {
		f := &out[i]
		slices.Sort(f.Tags)
		if f.Class == ReviewFileClassReview || !skim[i] {
			f.Class = ReviewFileClassReview
			continue
		}
		if why := neverSkimmed(f.Path); why != "" {
			f.Class = ReviewFileClassReview
			f.Reasons = append(f.Reasons, "never skimmed: "+why)
			continue
		}
		f.Class = ReviewFileClassSkim
	}
	return out
}

// unionTags adds to have each tag it does not hold yet.
func unionTags(have, tags []string) []string {
	for _, tag := range tags {
		if !slices.Contains(have, tag) {
			have = append(have, tag)
		}
	}
	return have
}

// ---- Partition (single) ----

// ReviewPartitionInput is what the Partition module is given: the files
// as the File annotators left them (none when the preset has none).
type ReviewPartitionInput struct {
	ReviewStageInput
	Files []ReviewFile
	// Options are the module's options as its preset resolved them
	// (defaults filled in).
	Options map[string]any
}

// ReviewGroup is one review part's share of a pass: pull requests, and
// the files among them (nil for all).
type ReviewGroup struct {
	Name  string   `json:"name"`
	PRs   []int    `json:"prs"`
	Files []string `json:"files,omitempty"`
}

// ReviewPartition is how a pass is split among reviewers: one review part
// per group (LEG-1098).
type ReviewPartition struct {
	Groups []ReviewGroup `json:"groups"`
}

// ReviewPartitioner is the Partition module.
type ReviewPartitioner interface {
	Partition(ctx context.Context, in ReviewPartitionInput) (ReviewPartition, error)
}

// ---- Prompt sections (list) ----

// ReviewPromptInput is what a Prompt section is given to write its part of
// one group's brief.
type ReviewPromptInput struct {
	ReviewStageInput
	Group    ReviewGroup
	Baseline ReviewBaseline
	Widening ReviewWidening
	Files    []ReviewFile
	// Rebases are the Skip stage's comparisons, by pull request.
	Rebases map[int]RebaseComparison
	// Task is the loop's own task, nil when it is gone.
	Task *store.Task
	// Card is the board card a workflow run's loop reviews for, which the
	// brief gives in Task's place, and Run that run's ID; nil and ""
	// for a handoff's loop or a run's with no card.
	Card *store.Task
	Run  string
	// Requirements are the task's requirements as the pass read them at
	// its start (LEG-1119), which the task section gives in the card's
	// place; nil for a pass that read none (the card's copy is given).
	Requirements *ReviewRequirements
	// Subject is what the loop reviews, in its caller's words.
	Subject string
	// Overlay says the reviewer's checkout takes writes it throws away;
	// false, it is read-only.
	Overlay bool
	// Earlier is what passes up to the baseline left; empty on a pass
	// with no baseline.
	Earlier ReviewEarlier
	// Options are the section's options as its preset resolved them
	// (defaults filled in), set for each section in turn.
	Options map[string]any
}

// ReviewEarlier is what earlier passes left for a pass with a baseline:
// the heads the baseline pinned, the open comments from people and bots,
// and the earlier blocking findings still open, each with the author's
// answer ("" for none).
type ReviewEarlier struct {
	Heads    []store.HandoffReviewPR
	Comments []store.HandoffReviewItem
	Open     []ReviewOpenFinding
}

// ReviewOpenFinding is an earlier blocking finding still open, with the
// author's answer and its note as the brief gives them ("" for none).
type ReviewOpenFinding struct {
	store.HandoffReviewFinding
	Answer string
}

// ReviewPromptSection is a Prompt sections module: one section of the
// brief, "" for none. A section owns its own blank lines.
type ReviewPromptSection interface {
	Section(ctx context.Context, in ReviewPromptInput) (string, error)
}

// combineReviewPromptSections is the Prompt sections stage's rule: the
// sections joined in order, as they are.
func combineReviewPromptSections(sections []string) string {
	return strings.Join(sections, "")
}

// ---- Reviewer runner (single) ----

// ReviewRunnerInput is what the Reviewer runner is given: one group and
// its brief.
type ReviewRunnerInput struct {
	ReviewStageInput
	Group ReviewGroup
	Brief string
	// Card is the task whose reviewer slot the reviewer runs in.
	Card string
	// Again says the pass's reviewer exited without submitting: it is
	// briefed once more, at the same pins, and not resumed.
	Again bool
	// Slot is the reviewer slot it runs in: SlotReviewer when "", or a
	// review part's reviewer-<n> (LEG-1098).
	Slot string
	// Fresh says no saved conversation is resumed: a review part's
	// reviewer starts fresh on its brief unless it carries over the
	// baseline pass's part of the same group key, in that part's slot
	// (LEG-1099).
	Fresh bool
	// ResumeExecution, when set, is the baseline part's execution: the
	// part resumes the slot's conversation only when that execution saved
	// it last, else starts fresh (another group's reviewer used the slot
	// since; LEG-1099).
	ResumeExecution string
	// Usage is the span the reviewer's tokens are counted to.
	Usage *store.UsageSpan
	// Agents starts the reviewer.
	Agents ReviewerAgents
}

// ReviewerAgents is what a Reviewer runner asks of the agent service.
type ReviewerAgents interface {
	SpawnAgent(ctx context.Context, taskID string, width, height int, opts ...AgentSpawnOptions) error
	GetAgentSessionInSlot(ctx context.Context, taskID, slot string) (*store.AgentSession, error)
	GetTaskResumeSessionInSlot(ctx context.Context, taskID, slot, agentKind string) (*TaskResumeSession, error)
}

// ReviewerHandle is the reviewer a runner started, resumed or re-briefed.
// Its submission still arrives through submit_review.
type ReviewerHandle struct {
	ExecutionID string `json:"execution_id,omitempty"`
	Resumed     bool   `json:"resumed,omitempty"`
}

// ReviewerRunner is the Reviewer runner module.
type ReviewerRunner interface {
	StartReviewer(ctx context.Context, in ReviewRunnerInput) (ReviewerHandle, error)
}

// ---- Submission rules (list) ----

// ReviewSubmissionInput is what a Submission rule is given: the pass as
// recorded, the open blocking findings of earlier passes, the baseline and
// the submission.
type ReviewSubmissionInput struct {
	ReviewStageInput
	Record   store.HandoffReviewPass
	Earlier  []store.HandoffReviewFinding
	Baseline ReviewBaseline
	// BaselineLayers are the baseline pass's pull requests with the heads
	// it pinned; none when there is no baseline.
	BaselineLayers []store.HandoffReviewPR
	// Diffs reads a pull request's own diff on GitHub.
	Diffs      ReviewPullDiffs
	Submission ReviewSubmission
	// Unplaced are the findings, by index, that the rules before this one
	// marked as placed nowhere at the head (their place is already
	// refused). The stage fills it from their reports.
	Unplaced map[int]bool
}

// ReviewPullDiffs reads a pull request's own diff at its head: the line
// ranges of its head, first and last, by file; nil when GitHub could not
// say.
type ReviewPullDiffs interface {
	PullDiff(ctx context.Context, repo string, number int) (map[string][][2]int, error)
}

// ReviewSubmissionReport is what a Submission rule finds: the problems of
// the submission, and the findings, by index, it marks as placed nowhere,
// which the rules after it are given as Unplaced. PerFinding says its
// problems are each about one finding on its own, to be merged by finding
// with those of the rules beside it that say so too.
type ReviewSubmissionReport struct {
	Problems   []ReviewSubmissionProblem `json:"problems,omitempty"`
	PerFinding bool                      `json:"per_finding,omitempty"`
	Unplaced   []int                     `json:"unplaced,omitempty"`
}

// NoFinding is the finding of a problem with the submission as a whole.
const NoFinding = -1

// ReviewSubmissionProblem is one problem of a submission: the finding it
// is about, by index, or NoFinding, and what to fix.
type ReviewSubmissionProblem struct {
	Finding int    `json:"finding"`
	Text    string `json:"text"`
}

// ReviewSubmissionRule is a Submission rules module: what is wrong with a
// submission, none when nothing is.
type ReviewSubmissionRule interface {
	Check(ctx context.Context, in ReviewSubmissionInput) (ReviewSubmissionReport, error)
}

// runReviewSubmissionRules runs every rule in order, each given the
// findings the rules before it marked unplaced, and combines their
// problems; the first error stops it.
func runReviewSubmissionRules(ctx context.Context, rules []ReviewSubmissionRule, in ReviewSubmissionInput) ([]string, error) {
	problems, _, err := checkReviewSubmission(ctx, rules, in)
	return problems, err
}

// checkReviewSubmission is runReviewSubmissionRules with each rule's
// report, in order.
func checkReviewSubmission(ctx context.Context, rules []ReviewSubmissionRule, in ReviewSubmissionInput) ([]string, []ReviewSubmissionReport, error) {
	unplaced := maps.Clone(in.Unplaced)
	if unplaced == nil {
		unplaced = map[int]bool{}
	}
	var reports []ReviewSubmissionReport
	for _, rule := range rules {
		next := in
		next.Unplaced = maps.Clone(unplaced)
		report, err := rule.Check(ctx, next)
		if err != nil {
			return nil, nil, err
		}
		reports = append(reports, report)
		for _, i := range report.Unplaced {
			unplaced[i] = true
		}
	}
	return combineReviewSubmissionProblems(reports), reports, nil
}

// combineReviewSubmissionProblems is the Submission rules stage's rule:
// every rule runs, and their problems are concatenated in order, but the
// problems of adjacent PerFinding rules are merged: those of no finding
// first, then each finding's, in finding order and, within a finding, in
// rule order.
func combineReviewSubmissionProblems(reports []ReviewSubmissionReport) []string {
	var out []string
	for i := 0; i < len(reports); {
		j := i + 1
		for reports[i].PerFinding && j < len(reports) && reports[j].PerFinding {
			j++
		}
		out = append(out, mergeByFinding(reports[i:j])...)
		i = j
	}
	return out
}

// mergeByFinding is the problems of reports, merged by finding when there
// are several.
func mergeByFinding(reports []ReviewSubmissionReport) []string {
	var problems []ReviewSubmissionProblem
	for _, r := range reports {
		problems = append(problems, r.Problems...)
	}
	if len(reports) > 1 {
		slices.SortStableFunc(problems, func(a, b ReviewSubmissionProblem) int { return cmp.Compare(a.Finding, b.Finding) })
	}
	out := make([]string, 0, len(problems))
	for _, p := range problems {
		out = append(out, p.Text)
	}
	return out
}

// ---- Finding post-processors (list) ----

// ReviewFindingsInput is what a Finding post-processor is given: the
// findings as the module before it left them, and the pass's manifest.
type ReviewFindingsInput struct {
	ReviewStageInput
	Findings []SubmittedFinding
	// Manifest is the pass's manifest as recorded when it started (its
	// files, baseline and widening); nil for a pass from before manifests.
	Manifest *ReviewPassManifest
	// Earlier are the findings the loop's earlier passes posted, oldest
	// pass first, with their status (LEG-1101).
	Earlier []ReviewEarlierFinding
	// Repeated are the findings the modules before this one left out as
	// repeated nits.
	Repeated []ReviewRepeatedFinding
	// Options are the module's options as its preset resolved them.
	Options map[string]any
}

// ReviewEarlierFinding is a finding an earlier pass of the loop posted,
// with where it is and whether a later pass resolved it.
type ReviewEarlierFinding struct {
	ID        string
	Pass      int
	PR        int
	Severity  string
	Status    string
	Path      string
	StartLine int
	Line      int
	Side      string
}

// ReviewRepeatedFinding is a nit a Finding post-processor left out as a
// repeat of an earlier finding of the loop (Repeats, its ID): kept on the
// pass in status repeated, never posted (LEG-1101).
type ReviewRepeatedFinding struct {
	Finding SubmittedFinding `json:"finding"`
	Repeats string           `json:"repeats"`
}

// ReviewBodyLine is a line a Finding post-processor adds to one pull
// request's review body (LEG-1084).
type ReviewBodyLine struct {
	PR   int    `json:"pr"`
	Text string `json:"text"`
}

// ReviewFindingsOutput is what a Finding post-processor gives back: the
// findings, for the next module, and lines for the review bodies.
type ReviewFindingsOutput struct {
	Findings  []SubmittedFinding `json:"findings"`
	BodyLines []ReviewBodyLine   `json:"body_lines,omitempty"`
	// Repeated are the findings this module left out as repeated nits;
	// each is gone from Findings.
	Repeated []ReviewRepeatedFinding `json:"repeated,omitempty"`
}

// ReviewFindingPostProcessor is a Finding post-processors module: the
// findings it gives back go to the next module, in order.
type ReviewFindingPostProcessor interface {
	Process(ctx context.Context, in ReviewFindingsInput) (ReviewFindingsOutput, error)
}

// runReviewFindingPostProcessors is the Finding post-processors stage's
// rule: each module runs in order on the findings the one before it gave
// back, with its own options (options[i], when given), and the body lines
// and repeated nits are every module's, in module order; the first error
// stops it. seen, when not nil, is told what each module (by index) was
// given and gave back.
func runReviewFindingPostProcessors(ctx context.Context, modules []ReviewFindingPostProcessor, options []map[string]any, in ReviewFindingsInput,
	seen func(i int, before []SubmittedFinding, after ReviewFindingsOutput)) (ReviewFindingsOutput, error) {
	all := ReviewFindingsOutput{Findings: in.Findings}
	for i, m := range modules {
		next := in
		next.Findings, next.Repeated, next.Options = all.Findings, all.Repeated, nil
		if i < len(options) {
			next.Options = options[i]
		}
		out, err := m.Process(ctx, next)
		if err != nil {
			return ReviewFindingsOutput{}, err
		}
		if seen != nil {
			seen(i, all.Findings, out)
		}
		all.Findings = out.Findings
		all.BodyLines = append(all.BodyLines, out.BodyLines...)
		all.Repeated = append(all.Repeated, out.Repeated...)
	}
	return all, nil
}

// ---- Publisher (single) ----

// ReviewPublishInput is what the Publisher is given: one pull request's
// review, and GitHub as the reviewer App. Every review the loop posts goes
// through it: a pass's own reviews, and the later APPROVE once a clean
// pass's failing checks settle. The verdict, the X2 guard, markers,
// retries and bookkeeping are the loop's.
type ReviewPublishInput struct {
	ReviewStageInput
	Post   ReviewPost
	GitHub ReviewPostWriter
	// Capture records a review instead of posting it, for the capture
	// Publisher (review_capture.go); nil for a loop with no run.
	Capture ReviewCaptureSink
}

// ReviewPostWriter is the part of ReviewGitHub a Publisher writes through.
type ReviewPostWriter interface {
	PostReview(ctx context.Context, post ReviewPost) (PostedReview, error)
	FindReview(ctx context.Context, post ReviewPost) (PostedReview, bool, error)
}

// ReviewPublisherModule is the Publisher module: only the write. Find
// looks for a post by its marker before it is tried again.
type ReviewPublisherModule interface {
	Publish(ctx context.Context, in ReviewPublishInput) (PostedReview, error)
	Find(ctx context.Context, in ReviewPublishInput) (PostedReview, bool, error)
}

// reviewStageImplements says impl is a module of each review stage implements.
func reviewStageImplements(stage ReviewStage, impl any) bool {
	var ok bool
	switch stage {
	case ReviewSkipStage:
		_, ok = impl.(ReviewSkipper)
	case ReviewBaselineStage:
		_, ok = impl.(ReviewBaseliner)
	case ReviewWideningStage:
		_, ok = impl.(ReviewWidener)
	case ReviewFileAnnotatorsStage:
		_, ok = impl.(ReviewFileAnnotator)
	case ReviewPartitionStage:
		_, ok = impl.(ReviewPartitioner)
	case ReviewPromptSectionsStage:
		_, ok = impl.(ReviewPromptSection)
	case ReviewerRunnerStage:
		_, ok = impl.(ReviewerRunner)
	case ReviewSubmissionRulesStage:
		_, ok = impl.(ReviewSubmissionRule)
	case ReviewFindingPostProcessorsStage:
		_, ok = impl.(ReviewFindingPostProcessor)
	case ReviewPublisherStage:
		_, ok = impl.(ReviewPublisherModule)
	}
	return ok
}

// ---- Modules and the registry ----

// ReviewModuleRef names a module: its review stage and its name there.
type ReviewModuleRef struct {
	Stage ReviewStage
	Name  string
}

func (r ReviewModuleRef) String() string { return string(r.Stage) + "/" + r.Name }

// ReviewOptionsSchema is the options a module takes; empty for one that
// takes none, and a preset that gives it any is refused.
type ReviewOptionsSchema struct {
	Options []ReviewOption
}

// ReviewOptionKind is the kind of value an option takes.
type ReviewOptionKind string

// ReviewOptionWholeNumber is a whole number, at least the option's Min.
const ReviewOptionWholeNumber ReviewOptionKind = "whole_number"

// ReviewOptionFraction is a number above 0 and at most 1, such as
// repeat-nit's min_iou (LEG-1101); its Min is not read.
const ReviewOptionFraction ReviewOptionKind = "fraction"

// ReviewOption is one option a module takes: its name, kind, least value
// and default (an int for a whole number, a float64 for a fraction),
// which a preset that does not give it resolves to.
type ReviewOption struct {
	Name        string
	Kind        ReviewOptionKind
	Min         int
	Default     any
	Description string
}

// read is a value a preset gives the option as the option's kind, or why
// it is not one.
func (o ReviewOption) read(v any) (any, string) {
	if o.Kind == ReviewOptionFraction {
		if f, ok := optionFraction(v); ok && f > 0 && f <= 1 {
			return f, ""
		}
		return nil, "must be a number above 0 and at most 1"
	}
	if n, ok := optionWholeNumber(v); ok && n >= o.Min {
		return n, ""
	}
	return nil, fmt.Sprintf("must be a whole number from %d", o.Min)
}

// resolve checks a preset's options for a module against the schema and
// gives them with every default filled in, so the canonical form (and the
// digest) name the values the module runs with. It refuses an option the
// schema lacks (the first in sorted order) and a value of the wrong kind
// or out of its range; why is "" for an unknown option.
func (s ReviewOptionsSchema) resolve(given map[string]any) (map[string]any, string, string) {
	known := map[string]ReviewOption{}
	for _, o := range s.Options {
		known[o.Name] = o
	}
	out := map[string]any{}
	for _, name := range slices.Sorted(maps.Keys(given)) {
		o, ok := known[name]
		if !ok {
			return nil, name, ""
		}
		v, why := o.read(given[name])
		if why != "" {
			return nil, name, why
		}
		out[name] = v
	}
	for _, o := range s.Options {
		if _, ok := out[o.Name]; !ok {
			out[o.Name] = o.Default
		}
	}
	return out, "", ""
}

// optionWholeNumber reads a whole number as YAML (int) or JSON (float64) gives
// it.
func optionWholeNumber(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case uint64:
		return int(n), n <= math.MaxInt
	case float64:
		if n == math.Trunc(n) && math.Abs(n) <= 1<<53 {
			return int(n), true
		}
	}
	return 0, false
}

// optionFraction reads a number as YAML (int or float64) or JSON (float64)
// gives it.
func optionFraction(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float64:
		return n, !math.IsNaN(n)
	}
	return 0, false
}

// reviewOptionFraction is a module's fraction option as resolved, or def
// when it is not there (a stage run with no preset, as in a test).
func reviewOptionFraction(options map[string]any, name string, def float64) float64 {
	if f, ok := optionFraction(options[name]); ok {
		return f
	}
	return def
}

// reviewOptionInt is a module's whole-number option as resolved, or def
// when it is not there (a stage run with no preset, as in a test).
func reviewOptionInt(options map[string]any, name string, def int) int {
	if n, ok := optionWholeNumber(options[name]); ok {
		return n
	}
	return def
}

// ReviewModule is one review module as the registry keeps it.
type ReviewModule struct {
	Stage ReviewStage
	// Name is unique within its review stage.
	Name string
	// Version is a whole number from 1; a change in what the module does
	// bumps it, which changes every preset's digest that holds it.
	Version int
	// Deterministic says the module gives the same output for the same
	// input; the determinism harness holds it to that.
	Deterministic bool
	// Requires are modules a preset holding this one must hold too, and
	// Conflicts modules it must not.
	Requires  []ReviewModuleRef
	Conflicts []ReviewModuleRef
	// After are modules of its own list stage that, when a preset holds
	// them, must come before this one there: it reads what they give.
	// Not part of the canonical form.
	After         []ReviewModuleRef
	OptionsSchema ReviewOptionsSchema
	// Impl implements the review stage's interface (ReviewSkipper, ...);
	// nil while the module is a stub.
	Impl any
}

// Ref is the module's name with its review stage.
func (m ReviewModule) Ref() ReviewModuleRef { return ReviewModuleRef{Stage: m.Stage, Name: m.Name} }

// ReviewModuleRegistry keeps review modules by review stage.
type ReviewModuleRegistry struct {
	modules map[ReviewModuleRef]ReviewModule
	order   []ReviewModuleRef
}

// NewReviewModuleRegistry is an empty registry.
func NewReviewModuleRegistry() *ReviewModuleRegistry {
	return &ReviewModuleRegistry{modules: map[ReviewModuleRef]ReviewModule{}}
}

// Register adds a module. It refuses a review stage there is not, a module
// with no name or no version, a name its review stage already has, and an
// implementation that is not of its review stage.
func (r *ReviewModuleRegistry) Register(m ReviewModule) error {
	switch {
	case m.Stage.Kind() == ReviewStageUnknown:
		return fmt.Errorf("review module %q: %q is not a review stage", m.Name, m.Stage)
	case m.Name == "":
		return fmt.Errorf("a review module of review stage %s has no name", m.Stage)
	case m.Version < 1:
		return fmt.Errorf("review module %s: version %d is not a whole number from 1", m.Ref(), m.Version)
	case m.Impl != nil && !reviewStageImplements(m.Stage, m.Impl):
		return fmt.Errorf("review module %s: %T is not a module of review stage %s", m.Ref(), m.Impl, m.Stage)
	}
	if _, ok := r.modules[m.Ref()]; ok {
		return fmt.Errorf("review module %s is registered already", m.Ref())
	}
	r.modules[m.Ref()] = m
	r.order = append(r.order, m.Ref())
	return nil
}

// Lookup is a module by its review stage and name.
func (r *ReviewModuleRegistry) Lookup(stage ReviewStage, name string) (ReviewModule, bool) {
	m, ok := r.modules[ReviewModuleRef{Stage: stage, Name: name}]
	return m, ok
}

// Modules are every module, in the order they were registered.
func (r *ReviewModuleRegistry) Modules() []ReviewModule {
	out := make([]ReviewModule, 0, len(r.order))
	for _, ref := range r.order {
		out = append(out, r.modules[ref])
	}
	return out
}

// ---- Presets ----

// ReviewModuleChoice is a preset's choice of a module, with its options.
type ReviewModuleChoice struct {
	Module  string
	Options map[string]any
}

// ReviewPreset is a named, versioned choice of modules for every review
// stage. A review stage it leaves out has none.
type ReviewPreset struct {
	Name    string
	Version int
	Stages  map[ReviewStage][]ReviewModuleChoice
}

// ReviewPresetRefusal is why a preset was refused.
type ReviewPresetRefusal string

const (
	// ReviewPresetUnknownStage: the preset names a review stage there is
	// not.
	ReviewPresetUnknownStage ReviewPresetRefusal = "unknown_stage"
	// ReviewPresetNotOneModule: a single review stage does not have
	// exactly one module.
	ReviewPresetNotOneModule ReviewPresetRefusal = "not_one_module"
	// ReviewPresetUnknownModule: a module its review stage does not have.
	ReviewPresetUnknownModule ReviewPresetRefusal = "unknown_module"
	// ReviewPresetUnmetRequires: a module requires one the preset lacks.
	ReviewPresetUnmetRequires ReviewPresetRefusal = "unmet_requires"
	// ReviewPresetConflict: two of its modules conflict.
	ReviewPresetConflict ReviewPresetRefusal = "conflict"
	// ReviewPresetOptions: an option a module does not take, or a value
	// its schema refuses.
	ReviewPresetOptions ReviewPresetRefusal = "options"
	// ReviewPresetOrder: a module comes before one of its list stage it
	// must come after.
	ReviewPresetOrder ReviewPresetRefusal = "order"
)

// ReviewPresetError is a preset refused: why, and where.
type ReviewPresetError struct {
	Preset string
	Reason ReviewPresetRefusal
	Stage  ReviewStage
	// Module is the module refused, and Other the one it requires,
	// conflicts with or must come after; "" where none is.
	Module string
	Other  ReviewModuleRef
	// Count is how many modules a single review stage was given.
	Count int
	// Option is the option refused, for ReviewPresetOptions, and Why what
	// is wrong with its value ("" for an option the module does not take).
	Option string
	Why    string
}

func (e *ReviewPresetError) Error() string {
	prefix := fmt.Sprintf("review preset %q: ", e.Preset)
	switch e.Reason {
	case ReviewPresetUnknownStage:
		return prefix + fmt.Sprintf("%q is not a review stage", e.Stage)
	case ReviewPresetNotOneModule:
		return prefix + fmt.Sprintf("review stage %s takes exactly one module, not %d", e.Stage, e.Count)
	case ReviewPresetUnknownModule:
		return prefix + fmt.Sprintf("review stage %s has no module %q", e.Stage, e.Module)
	case ReviewPresetUnmetRequires:
		return prefix + fmt.Sprintf("module %s/%s requires %s, which the preset does not hold", e.Stage, e.Module, e.Other)
	case ReviewPresetConflict:
		return prefix + fmt.Sprintf("module %s/%s conflicts with %s", e.Stage, e.Module, e.Other)
	case ReviewPresetOrder:
		return prefix + fmt.Sprintf("module %s/%s must come after %s", e.Stage, e.Module, e.Other)
	case ReviewPresetOptions:
		if e.Why != "" {
			return prefix + fmt.Sprintf("module %s/%s: option %q %s", e.Stage, e.Module, e.Option, e.Why)
		}
		return prefix + fmt.Sprintf("module %s/%s: unknown option %q", e.Stage, e.Module, e.Option)
	}
	return prefix + string(e.Reason)
}

// ResolvedReviewModule is a module a preset chose, with its options.
type ResolvedReviewModule struct {
	ReviewModule
	Options map[string]any
}

// ResolvedReviewPreset is a preset checked against a registry: a module of
// it for each single review stage, a list for each list stage.
type ResolvedReviewPreset struct {
	Name      string
	Version   int
	stages    map[ReviewStage][]ResolvedReviewModule
	canonical []byte
}

// Module is a single review stage's module.
func (p ResolvedReviewPreset) Module(stage ReviewStage) ResolvedReviewModule {
	if ms := p.stages[stage]; len(ms) == 1 && stage.Kind() == ReviewStageSingle {
		return ms[0]
	}
	return ResolvedReviewModule{}
}

// Modules are a review stage's modules, in order.
func (p ResolvedReviewPreset) Modules(stage ReviewStage) []ResolvedReviewModule {
	return slices.Clone(p.stages[stage])
}

// Resolve checks a preset against the registry. It is refused
// (*ReviewPresetError) when it names a review stage there is not, a single
// review stage does not have exactly one module, a module is unknown to its
// review stage or given options its schema refuses, a module's requires is
// not met, two of its modules conflict, or a module comes before one of its
// list stage it must come after (After); the first such found, review
// stages in order.
func (r *ReviewModuleRegistry) Resolve(p ReviewPreset) (ResolvedReviewPreset, error) {
	out := ResolvedReviewPreset{Name: p.Name, Version: p.Version, stages: map[ReviewStage][]ResolvedReviewModule{}}
	err := firstUnknownStage(p)
	held := map[ReviewModuleRef]bool{}
	for _, stage := range ReviewStages {
		if err != nil {
			break
		}
		out.stages[stage], err = r.resolveStage(stage, p.Stages[stage], held)
	}
	if err == nil {
		err = out.checkRelations(held)
	}
	if e, ok := err.(*ReviewPresetError); ok {
		e.Preset = p.Name
		return ResolvedReviewPreset{}, e
	}
	canonical, err := out.encode()
	if err != nil {
		return ResolvedReviewPreset{}, fmt.Errorf("review preset %q: canonical form: %w", p.Name, err)
	}
	out.canonical = canonical
	return out, nil
}

// firstUnknownStage refuses a preset that names a review stage there is not,
// naming the first in sorted order.
func firstUnknownStage(p ReviewPreset) error {
	var unknown []string
	for stage := range p.Stages {
		if stage.Kind() == ReviewStageUnknown {
			unknown = append(unknown, string(stage))
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	slices.Sort(unknown)
	return &ReviewPresetError{Reason: ReviewPresetUnknownStage, Stage: ReviewStage(unknown[0])}
}

// resolveStage looks up one review stage's modules, marking each in held.
func (r *ReviewModuleRegistry) resolveStage(stage ReviewStage, choices []ReviewModuleChoice, held map[ReviewModuleRef]bool) ([]ResolvedReviewModule, error) {
	if stage.Kind() == ReviewStageSingle && len(choices) != 1 {
		return nil, &ReviewPresetError{Reason: ReviewPresetNotOneModule, Stage: stage, Count: len(choices)}
	}
	resolved := []ResolvedReviewModule{}
	for _, c := range choices {
		m, ok := r.Lookup(stage, c.Module)
		if !ok {
			return nil, &ReviewPresetError{Reason: ReviewPresetUnknownModule, Stage: stage, Module: c.Module}
		}
		options, bad, why := m.OptionsSchema.resolve(c.Options)
		if bad != "" {
			return nil, &ReviewPresetError{Reason: ReviewPresetOptions, Stage: stage, Module: c.Module, Option: bad, Why: why}
		}
		resolved = append(resolved, ResolvedReviewModule{ReviewModule: m, Options: options})
		held[m.Ref()] = true
	}
	return resolved, nil
}

// checkRelations refuses a module whose requires is not held, that
// conflicts with one held, or that comes before one it must come after,
// review stages in order.
func (p ResolvedReviewPreset) checkRelations(held map[ReviewModuleRef]bool) error {
	for _, stage := range ReviewStages {
		for i, m := range p.stages[stage] {
			if err := m.checkRelations(stage, held); err != nil {
				return err
			}
			if err := m.checkOrder(stage, p.stages[stage][i+1:]); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkOrder refuses a module that one it must come after follows.
func (m ResolvedReviewModule) checkOrder(stage ReviewStage, later []ResolvedReviewModule) error {
	for _, l := range later {
		if slices.Contains(m.After, l.Ref()) {
			return &ReviewPresetError{Reason: ReviewPresetOrder, Stage: stage, Module: m.Name, Other: l.Ref()}
		}
	}
	return nil
}

func (m ResolvedReviewModule) checkRelations(stage ReviewStage, held map[ReviewModuleRef]bool) error {
	for _, need := range m.Requires {
		if !held[need] {
			return &ReviewPresetError{Reason: ReviewPresetUnmetRequires, Stage: stage, Module: m.Name, Other: need}
		}
	}
	for _, rival := range m.Conflicts {
		if held[rival] {
			return &ReviewPresetError{Reason: ReviewPresetConflict, Stage: stage, Module: m.Name, Other: rival}
		}
	}
	return nil
}

// ---- Canonical form and digest ----

// Canonical is the preset's canonical form: compact JSON with sorted keys,
// HTML left unescaped. It holds the preset's name and version, then every
// review stage in the order of ReviewStages, the empty ones included, so
// adding a module elsewhere never changes a preset's form:
//
//	{"name":"…","stages":[{"module":{"module":"…","options":{},"version":1},"stage":"baseline"},
//	 {"modules":[…],"stage":"skip"},…],"version":1}
//
// A single review stage has "module", a list stage "modules".
func (p ResolvedReviewPreset) Canonical() []byte { return slices.Clone(p.canonical) }

// encode makes the canonical form.
func (p ResolvedReviewPreset) encode() ([]byte, error) {
	entry := func(m ResolvedReviewModule) map[string]any {
		options := m.Options
		if options == nil {
			options = map[string]any{}
		}
		return map[string]any{"module": m.Name, "version": m.Version, "options": options}
	}
	stages := make([]any, 0, len(ReviewStages))
	for _, stage := range ReviewStages {
		s := map[string]any{"stage": string(stage)}
		if stage.Kind() == ReviewStageSingle {
			s["module"] = entry(p.Module(stage))
		} else {
			list := []any{}
			for _, m := range p.stages[stage] {
				list = append(list, entry(m))
			}
			s["modules"] = list
		}
		stages = append(stages, s)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	// encoding/json writes a map's keys sorted.
	if err := enc.Encode(map[string]any{"name": p.Name, "version": p.Version, "stages": stages}); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// Digest is "sha256:<hex>" of the canonical form.
func (p ResolvedReviewPreset) Digest() string {
	sum := sha256.Sum256(p.canonical)
	return "sha256:" + hex.EncodeToString(sum[:])
}
