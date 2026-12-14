package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// Review parts (LEG-1098): a pass whose Partition gives several groups is
// reviewed by several reviewers, one per part, each in its own reviewer
// slot (reviewer-<n>) with its own execution and prompt, recorded in
// review_pass_parts. The pass stays one row: one in flight, counted once
// against max_concurrent. Each part's submit_review is checked against
// its own pull requests and the earlier blocking findings it rules; once
// every part has submitted, their submissions are merged into the pass's
// one result (mergeReviewParts) and posted as one review per pull request.
// A part whose reviewer dies is run again alone. A pass of one part (as
// legato-v1's always is) has no part rows and runs as before.
//
// startPass, Submit and watchReviewer each come here in one call when the
// pass has several parts; killReviewers is every reviewer of a loop.

// reviewPartSlot is the reviewer slot of part n (from 1) of a pass of
// parts parts: SlotReviewer for a pass of one, reviewer-<n> otherwise.
func reviewPartSlot(n, parts int) string {
	if parts <= 1 {
		return SlotReviewer
	}
	return SlotReviewer + "-" + strconv.Itoa(n)
}

// reviewPartOwner is the part (index into groups) that rules an earlier
// finding on pr at path: the first whose group holds the path (a group
// with no files holds every file of its pull requests), else the first
// that holds the pull request, else the first.
func reviewPartOwner(groups []ReviewGroup, pr int, path string) int {
	first := -1
	for i, g := range groups {
		if !slices.Contains(g.PRs, pr) {
			continue
		}
		if len(g.Files) == 0 || (path != "" && slices.Contains(g.Files, path)) {
			return i
		}
		if first < 0 {
			first = i
		}
	}
	return max(first, 0)
}

// groupLayers are the layers of g's pull requests, in the pass's order.
func groupLayers(layers []store.HandoffReviewPR, g ReviewGroup) []store.HandoffReviewPR {
	var out []store.HandoffReviewPR
	for _, pr := range layers {
		if slices.Contains(g.PRs, pr.Number) {
			out = append(out, pr)
		}
	}
	return out
}

// partEarlier is what earlier passes left that part i is briefed on: the
// heads of its pull requests, the comments on them (and those on none),
// and the earlier blocking findings it rules.
func partEarlier(e ReviewEarlier, groups []ReviewGroup, i int) ReviewEarlier {
	out := ReviewEarlier{Heads: groupLayers(e.Heads, groups[i])}
	for _, c := range e.Comments {
		if c.PR == 0 || slices.Contains(groups[i].PRs, c.PR) {
			out.Comments = append(out.Comments, c)
		}
	}
	for _, f := range e.Open {
		if reviewPartOwner(groups, f.PR, f.Path) == i {
			out.Open = append(out.Open, f)
		}
	}
	return out
}

// partFindings are the earlier blocking findings part i rules.
func partFindings(earlier []store.HandoffReviewFinding, groups []ReviewGroup, i int) []store.HandoffReviewFinding {
	var out []store.HandoffReviewFinding
	for _, f := range earlier {
		if reviewPartOwner(groups, f.PR, f.Path) == i {
			out = append(out, f)
		}
	}
	return out
}

// mergeReviewParts is the pass's one submission from its parts' (subs[i]
// is groups[i]'s): findings and rulings concatenated in part order, and
// each summary under its group's heading. The verdict follows from them
// as it does from one reviewer's.
func mergeReviewParts(groups []ReviewGroup, subs []ReviewSubmission) ReviewSubmission {
	var out ReviewSubmission
	var summaries []string
	for i, sub := range subs {
		out.Findings = append(out.Findings, sub.Findings...)
		out.Rulings = append(out.Rulings, sub.Rulings...)
		if summary := strings.TrimSpace(sub.Summary); summary != "" {
			summaries = append(summaries, "### "+partHeading(groups[i], i)+"\n\n"+summary)
		}
	}
	out.Summary = strings.Join(summaries, "\n\n")
	return out
}

// partHeading is part i's group's name, or its number for a group with
// none.
func partHeading(g ReviewGroup, i int) string {
	if g.Name != "" {
		return g.Name
	}
	return fmt.Sprintf("Part %d", i+1)
}

// passPrompts are a pass's prompts: Brief is the one reviewer's, or, for a
// pass of several parts, the record of them all (joinPartPrompts) with
// Parts each part's own.
type passPrompts struct {
	Brief reviewBrief
	Parts []reviewBrief
}

// decidePrompts writes the prompts of a pass decidePassStart decided:
// startBrief's for one part, else one per part, each briefed on its own
// pull requests and the earlier findings it rules.
func (s *ReviewPassService) decidePrompts(ctx context.Context, l ReviewLoop, st passStart, rebases map[int]RebaseComparison) (passPrompts, error) {
	if len(st.Plan.Groups) <= 1 {
		brief, err := s.startBrief(ctx, l, st, rebases)
		return passPrompts{Brief: brief}, err
	}
	var out passPrompts
	for i := range st.Plan.Groups {
		brief, err := s.partBrief(ctx, l, st, rebases, i)
		if err != nil {
			return passPrompts{}, err
		}
		out.Parts = append(out.Parts, brief)
	}
	out.Brief = reviewBrief{Text: joinPartPrompts(st.Plan.Groups, out.Parts)}
	return out, nil
}

// partBrief is part i's prompt: startBrief's, on its group's layers and
// what earlier passes left for it.
func (s *ReviewPassService) partBrief(ctx context.Context, l ReviewLoop, st passStart, rebases map[int]RebaseComparison, i int) (reviewBrief, error) {
	groups := st.Plan.Groups
	since, widening := reviewedSince(st.Record, nil)
	in, err := s.promptInputSince(ctx, l, st.Pass, groupLayers(st.Layers, groups[i]), st.Settings, rebases, since, widening)
	if err != nil {
		return reviewBrief{}, err
	}
	in.Group, in.Files = groups[i], st.Plan.Files
	in.Earlier = partEarlier(in.Earlier, groups, i)
	brief, err := joinReviewPromptSections(ctx, st.Preset, in)
	if err != nil {
		return reviewBrief{}, err
	}
	return withPartScope(brief, groups, i), nil
}

// reviewPartSection is the manifest's name for the section every part's
// brief ends with (partScopeSection), which no module writes.
const reviewPartSection = "review-part"

// withPartScope is a part's brief with its part's scope at the end.
func withPartScope(b reviewBrief, groups []ReviewGroup, i int) reviewBrief {
	text := partScopeSection(groups, i)
	b.Text += text
	b.Sections = append(b.Sections, ReviewManifestSection{Module: reviewPartSection, Bytes: len(text), SHA256: sha256Hex(text)})
	return b
}

// joinPartPrompts is the record of a pass's parts' prompts, which the pass
// keeps as its prompt: each under a heading naming its part.
func joinPartPrompts(groups []ReviewGroup, briefs []reviewBrief) string {
	var b strings.Builder
	for i, brief := range briefs {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "# Review part %d of %d: %s\n\n%s", i+1, len(briefs), partHeading(groups[i], i), brief.Text)
	}
	return b.String()
}

// withPrompts is m with a pass's prompts in it, and each part's slot,
// group and prompt.
func withPrompts(m ReviewPassManifest, st passStart, p passPrompts) ReviewPassManifest {
	groups := st.Plan.Groups
	m.Prompt = manifestPrompt(p.Brief)
	m.Parts = nil
	for i, brief := range p.Parts {
		m.Parts = append(m.Parts, ReviewManifestPart{Part: i + 1, Slot: st.Carry[i].Slot, Key: st.Carry[i].Key, Resumes: st.Carry[i].From,
			ReviewManifestGroup: manifestGroup(groups[i]), Prompt: manifestPrompt(brief),
			SizeTier: partSizeTier(st.Preset, st.Plan.Files, groups[i])})
	}
	return m
}

// partsRun is what starting a part's reviewer needs of its pass.
type partsRun struct {
	l        ReviewLoop
	pass     int
	dir      string
	settings ReviewPassSettings
	preset   ResolvedReviewPreset
	layers   []store.HandoffReviewPR
	card     string
	usage    *store.UsageSpan
	// resumes is, by part number, the baseline part's execution whose
	// conversation a carried-over part resumes.
	resumes map[int]string
}

// startParts starts a pass of several parts once it is written: it
// records the parts with their prompts, then starts each part's reviewer.
// A reviewer that cannot start makes the pass unable, as one reviewer's
// does.
func (s *ReviewPassService) startParts(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, st passStart, rebases map[int]RebaseComparison) error {
	prompts, err := s.decidePrompts(ctx, l, st, rebases)
	if err != nil {
		return s.unable(ctx, l, loop, st.Record, "Legato could not write the reviewers' briefs: "+err.Error())
	}
	parts, err := newReviewParts(st.Plan.Groups, st.Carry, prompts, s.now())
	if err == nil {
		err = s.db.SetReviewPassParts(ctx, l.TaskID, st.Pass, parts)
	}
	if err == nil {
		err = s.recordPrompt(ctx, l.TaskID, st.Pass, withPrompts(st.Manifest, st, prompts), prompts.Brief)
	}
	if err != nil {
		return s.unable(ctx, l, loop, st.Record, "Legato could not record the reviewers' briefs: "+err.Error())
	}
	run := partsRun{l: l, pass: st.Pass, dir: st.Record.Checkout, settings: st.Settings, preset: st.Preset, layers: st.Layers,
		card: s.reviewerTask(ctx, l.TaskID), usage: s.passUsage(ctx, loop.LoopID, st.Pass), resumes: map[int]string{}}
	for i := range parts {
		how := partFresh
		if st.Carry[i].From > 0 {
			how, run.resumes[parts[i].Part] = partResume, st.Carry[i].Execution
		}
		if err := s.startPart(ctx, run, &parts[i], st.Plan.Groups[i], how); err != nil {
			return s.unable(ctx, l, loop, st.Record, fmt.Sprintf("the reviewer of part %d could not start: %v", i+1, err))
		}
	}
	return nil
}

// newReviewParts are a pass's parts as they start: one per group, each
// with its slot (carry's) and prompt.
func newReviewParts(groups []ReviewGroup, carry []partCarry, prompts passPrompts, now string) ([]store.ReviewPassPart, error) {
	parts := make([]store.ReviewPassPart, len(groups))
	for i, g := range groups {
		raw, err := json.Marshal(g)
		if err != nil {
			return nil, err
		}
		parts[i] = store.ReviewPassPart{Part: i + 1, Slot: carry[i].Slot, Group: string(raw), State: ReviewPassReviewing,
			StartedAt: now, Prompt: prompts.Parts[i].Text}
	}
	return parts, nil
}

// partStart is how a part's reviewer starts.
type partStart int

const (
	// partFresh starts it fresh on its brief.
	partFresh partStart = iota
	// partResume resumes the conversation its slot saved, which the
	// baseline pass's part of the same group key left (LEG-1099); fresh
	// when there is none.
	partResume
	// partAgain briefs it once more, fresh, after its reviewer died.
	partAgain
)

// startPart starts one part's reviewer on its recorded prompt, as how
// says. It records the reviewer's execution with the part, and it and
// whether it resumed in the pass's manifest.
func (s *ReviewPassService) startPart(ctx context.Context, run partsRun, part *store.ReviewPassPart, g ReviewGroup, how partStart) error {
	in := ReviewRunnerInput{ReviewStageInput: s.stageInput(run.l, run.pass, groupLayers(run.layers, g), run.settings, run.dir), Group: g,
		Brief: part.Prompt, Card: run.card, Slot: part.Slot, Fresh: how == partFresh, Again: how == partAgain, Usage: run.usage, Agents: s.opts.Agents}
	if how == partResume {
		in.ResumeExecution = run.resumes[part.Part]
	}
	handle, err := runReviewer(ctx, run.preset, in)
	if err != nil {
		return err
	}
	part.ExecutionID, part.StartedAt = handle.ExecutionID, s.now()
	if err := s.db.UpdateReviewPassPart(ctx, run.l.TaskID, run.pass, *part); err != nil {
		return err
	}
	publishMilestone(s.opts.Bus, events.WorkMilestonePayload{TaskID: run.card, Slot: part.Slot,
		Stage: store.WorkStageReviewing, Reason: fmt.Sprintf("pass %d, part %d", run.pass, part.Part), Back: true})
	s.notePartExecution(ctx, run.l.TaskID, run.pass, *part, handle.Resumed)
	return nil
}

// notePartExecution records a part's latest reviewer in its pass's
// manifest. Resumed is kept once true: a re-brief after a death starts
// fresh but does not undo the record that the part resumed.
func (s *ReviewPassService) notePartExecution(ctx context.Context, taskID string, pass int, part store.ReviewPassPart, resumed bool) {
	rec, err := s.db.GetHandoffReviewPass(ctx, taskID, pass)
	if err == nil {
		err = s.addToManifest(ctx, *rec, func(m *ReviewPassManifest) {
			if i := part.Part - 1; i >= 0 && i < len(m.Parts) {
				m.Parts[i].Execution, m.Parts[i].Resumed = part.ExecutionID, m.Parts[i].Resumed || resumed
			}
		})
	}
	// codeeval-ignore lost-errors/log-and-continue: the part's row holds its execution, which routing reads; the manifest only records it, and a write it missed loses only that record
	if err != nil {
		log.Printf("review passes: %s: recording pass %d part %d's reviewer in its manifest: %v", taskID, pass, part.Part, err)
	}
}

// passParts are a pass's parts with their groups; none for a pass of one
// part.
func (s *ReviewPassService) passParts(ctx context.Context, taskID string, pass int) ([]store.ReviewPassPart, []ReviewGroup, error) {
	parts, err := s.db.ReviewPassParts(ctx, taskID, pass)
	if err != nil || len(parts) == 0 {
		return nil, nil, err
	}
	groups := make([]ReviewGroup, len(parts))
	for i, p := range parts {
		if err := json.Unmarshal([]byte(p.Group), &groups[i]); err != nil {
			return nil, nil, fmt.Errorf("pass %d part %d's group: %w", pass, p.Part, err)
		}
	}
	return parts, groups, nil
}

// submitPart takes one part's submission (Submit's for a pass of several
// parts): the part is found by its reviewer's execution, and its
// submission checked by the Submission rules against its own pull
// requests and the earlier findings it rules. The last part's merges every
// part's into the pass's result, which is accepted as one reviewer's is.
func (s *ReviewPassService) submitPart(ctx context.Context, taskID, executionID string, loop *store.HandoffReview, pass *store.HandoffReviewPass,
	sub ReviewSubmission) (ReviewSubmitResult, error) {
	parts, groups, err := s.passParts(ctx, taskID, pass.Pass)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	i, err := partOfReviewer(parts, executionID, pass.Pass)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	l, err := s.loop(ctx, taskID)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	if reason := strings.TrimSpace(sub.Unable); reason != "" {
		if err := s.unable(ctx, l, loop, *pass, fmt.Sprintf("the reviewer of part %d was unable to review: %s", i+1, reason)); err != nil {
			return ReviewSubmitResult{}, err
		}
		return ReviewSubmitResult{Message: "Legato recorded that you could not review, and posts nothing. You are done."}, nil
	}
	prs, err := s.db.ListHandoffReviewPRs(ctx, taskID, pass.Pass)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	if err := s.checkPart(ctx, l, pass, prs, groups, i, sub); err != nil {
		return ReviewSubmitResult{}, err
	}
	return s.partSubmitted(ctx, l, loop, pass, prs, parts, groups, i, sub)
}

// partOfReviewer is the part (an index) whose reviewer runs executionID,
// still reviewing: ErrNotTheReviewer when none has it.
func partOfReviewer(parts []store.ReviewPassPart, executionID string, pass int) (int, error) {
	i := slices.IndexFunc(parts, func(p store.ReviewPassPart) bool { return executionID != "" && p.ExecutionID == executionID })
	if i < 0 {
		return 0, ErrNotTheReviewer
	}
	if parts[i].State != ReviewPassReviewing {
		return 0, fmt.Errorf("part %d of pass %d already has its result", i+1, pass)
	}
	return i, nil
}

// checkPart refuses part i's submission when its Submission rules find
// problems, noting them in the pass's manifest.
func (s *ReviewPassService) checkPart(ctx context.Context, l ReviewLoop, pass *store.HandoffReviewPass, prs []store.HandoffReviewPR, groups []ReviewGroup, i int, sub ReviewSubmission) error {
	earlier, err := s.openBlocking(ctx, l.TaskID, pass.Pass)
	if err != nil {
		return err
	}
	problems, byRule, err := s.validate(ctx, l, pass, groupLayers(prs, groups[i]), partFindings(earlier, groups, i), sub)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		s.noteRefusal(ctx, *pass, byRule)
		return &ReviewSubmissionError{Problems: problems}
	}
	return nil
}

// partSubmitted keeps part i's accepted submission; once every part has
// one, the merged submission is the pass's. The last part's row is saved
// only once the merge is accepted, so a merge that fails leaves the part
// reviewing and its reviewer free to submit again, as one reviewer is.
func (s *ReviewPassService) partSubmitted(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, pass *store.HandoffReviewPass, prs []store.HandoffReviewPR,
	parts []store.ReviewPassPart, groups []ReviewGroup, i int, sub ReviewSubmission) (ReviewSubmitResult, error) {
	raw, err := json.Marshal(sub)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	parts[i].State, parts[i].Submission = ReviewPassSubmitted, string(raw)
	subs, done, err := partSubmissions(parts)
	if err != nil {
		return ReviewSubmitResult{}, err
	}
	if done {
		result, err := s.accept(ctx, l, loop, pass, prs, mergeReviewParts(groups, subs), parts[i].Slot)
		if err == nil {
			s.keepPart(ctx, l.TaskID, pass.Pass, parts[i])
		}
		return result, err
	}
	if err := s.db.UpdateReviewPassPart(ctx, l.TaskID, pass.Pass, parts[i]); err != nil {
		return ReviewSubmitResult{}, err
	}
	publishMilestone(s.opts.Bus, events.WorkMilestonePayload{TaskID: s.reviewerTask(ctx, l.TaskID), Slot: parts[i].Slot,
		Stage: store.WorkStageFinished, Reason: fmt.Sprintf("pass %d part %d submitted", pass.Pass, i+1)})
	s.changed(l.TaskID)
	return ReviewSubmitResult{Message: "Accepted: your part of the review is in. Legato posts the review once every part has submitted. You are done; end your turn."}, nil
}

// keepPart saves the last part's submission once the pass has its result.
func (s *ReviewPassService) keepPart(ctx context.Context, taskID string, pass int, part store.ReviewPassPart) {
	// codeeval-ignore lost-errors/log-and-continue: the pass row already holds the merged result, which is what posting and routing read; the part's row only records it
	if err := s.db.UpdateReviewPassPart(ctx, taskID, pass, part); err != nil {
		log.Printf("review passes: %s: recording pass %d part %d's submission: %v", taskID, pass, part.Part, err)
	}
}

// mergeParts accepts the merge of a pass whose parts have all submitted
// but whose merge was never accepted (a pass left so before the last
// part's row waited for it): watchParts tries it again.
func (s *ReviewPassService) mergeParts(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, pass store.HandoffReviewPass,
	parts []store.ReviewPassPart, groups []ReviewGroup, subs []ReviewSubmission) error {
	prs, err := s.db.ListHandoffReviewPRs(ctx, l.TaskID, pass.Pass)
	if err != nil {
		return err
	}
	_, err = s.accept(ctx, l, loop, &pass, prs, mergeReviewParts(groups, subs), parts[len(parts)-1].Slot)
	return err
}

// partSubmissions are the parts' submissions, and whether every part has
// one.
func partSubmissions(parts []store.ReviewPassPart) ([]ReviewSubmission, bool, error) {
	subs := make([]ReviewSubmission, len(parts))
	for i, p := range parts {
		if p.State != ReviewPassSubmitted {
			return nil, false, nil
		}
		if err := json.Unmarshal([]byte(p.Submission), &subs[i]); err != nil {
			return nil, false, fmt.Errorf("part %d's submission: %w", p.Part, err)
		}
	}
	return subs, true, nil
}

// watchParts is watchReviewer for a pass of several parts: a pass whose
// parts have all submitted is merged (mergeParts); a part's reviewer past
// its time makes the pass unable; one that ended without submitting is run
// again alone (partDied).
func (s *ReviewPassService) watchParts(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, pass store.HandoffReviewPass) error {
	parts, groups, err := s.passParts(ctx, l.TaskID, pass.Pass)
	if err != nil {
		return err
	}
	if subs, done, err := partSubmissions(parts); err != nil || done {
		if err != nil {
			return err
		}
		return s.mergeParts(ctx, l, loop, pass, parts, groups, subs)
	}
	card := s.reviewerTask(ctx, l.TaskID)
	for i := range parts {
		if parts[i].State != ReviewPassReviewing {
			continue
		}
		if limit := s.config().PassTimeout; limit > 0 && s.partPastTime(parts[i], limit) {
			return s.unable(ctx, l, loop, pass, fmt.Sprintf("the reviewer of part %d ran past %s", i+1, limit))
		}
		if !s.partReviewerRuns(ctx, card, parts[i]) {
			return s.partDied(ctx, l, loop, pass, &parts[i], groups[i])
		}
	}
	return nil
}

func (s *ReviewPassService) partPastTime(p store.ReviewPassPart, limit time.Duration) bool {
	started, _ := time.Parse(time.RFC3339, p.StartedAt)
	return s.opts.Now().Sub(started) > limit
}

// partDied runs a part whose reviewer exited without submitting once
// more, alone, on exactly its recorded prompt; the other parts and what
// they submitted are kept. A second death of the same part makes the pass
// unable, as one reviewer's does.
func (s *ReviewPassService) partDied(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, pass store.HandoffReviewPass, part *store.ReviewPassPart, g ReviewGroup) error {
	if part.Deaths > 0 {
		return s.unable(ctx, l, loop, pass, fmt.Sprintf("the reviewer of part %d of pass %d exited twice without submitting", part.Part, pass.Pass))
	}
	part.Deaths = 1
	log.Printf("review passes: %s: the reviewer of part %d of pass %d exited without submitting; running the part once more", l.TaskID, part.Part, pass.Pass)
	run, err := s.partsRunOf(ctx, l, loop, pass)
	if err == nil {
		err = s.startPart(ctx, run, part, g, partAgain)
	}
	if err != nil {
		return s.unable(ctx, l, loop, pass, fmt.Sprintf("the reviewer of part %d could not start again: %v", part.Part, err))
	}
	s.changed(l.TaskID)
	return nil
}

// partsRunOf is what starting a part's reviewer needs of a pass already
// written.
func (s *ReviewPassService) partsRunOf(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, pass store.HandoffReviewPass) (partsRun, error) {
	pinned, err := s.db.ListHandoffReviewPRs(ctx, l.TaskID, pass.Pass)
	if err != nil {
		return partsRun{}, err
	}
	settings, err := passSettings(pass, loopSettings(loop, s.config().Defaults))
	if err != nil {
		return partsRun{}, err
	}
	preset, err := s.passPreset(ctx, l.TaskID)
	if err != nil {
		return partsRun{}, err
	}
	return partsRun{l: l, pass: pass.Pass, dir: pass.Checkout, settings: settings, preset: preset, layers: pinned,
		card: s.reviewerTask(ctx, l.TaskID), usage: s.passUsage(ctx, loop.LoopID, pass.Pass)}, nil
}

// partSlots are the reviewer slots of the parts of the task's loop's
// current pass; none for a pass of one part.
func (s *ReviewPassService) partSlots(ctx context.Context, taskID string) []string {
	loop, err := s.db.GetHandoffReview(ctx, taskID)
	if err != nil || loop == nil || loop.Pass == 0 {
		return nil
	}
	return passPartSlots(ctx, s.db, taskID, loop.Pass)
}

// passPartSlots are the reviewer slots of a pass's parts.
func passPartSlots(ctx context.Context, db *store.Store, taskID string, pass int) []string {
	parts, err := db.ReviewPassParts(ctx, taskID, pass)
	if err != nil {
		return nil
	}
	slots := make([]string, 0, len(parts))
	for _, p := range parts {
		slots = append(slots, p.Slot)
	}
	return slots
}

// killReviewers stops every reviewer of the task's loop on card: the
// reviewer slot's, and each part's of its current pass.
func (s *ReviewPassService) killReviewers(ctx context.Context, card, taskID string) {
	_ = s.opts.Agents.KillAgentInSlot(ctx, card, SlotReviewer)
	for _, slot := range s.partSlots(ctx, taskID) {
		_ = s.opts.Agents.KillAgentInSlot(ctx, card, slot)
	}
}

// partsRunning says whether a reviewer of any of the pass's parts still
// runs; known is false for a pass of one part.
func (s *ReviewPassService) partsRunning(ctx context.Context, l ReviewLoop, pass store.HandoffReviewPass) (running, known bool) {
	parts, err := s.db.ReviewPassParts(ctx, l.TaskID, pass.Pass)
	if err != nil || len(parts) == 0 {
		return false, false
	}
	card := s.reviewerTask(ctx, l.TaskID)
	for _, p := range parts {
		if p.State != ReviewPassReviewing {
			continue
		}
		if s.partReviewerRuns(ctx, card, p) {
			return true, true
		}
	}
	return false, true
}

// partReviewerRuns says whether a part's reviewer still runs: its slot on
// card has an agent, and it is the part's execution (or the part names
// none yet), as reviewerRuns says of one reviewer.
func (s *ReviewPassService) partReviewerRuns(ctx context.Context, card string, p store.ReviewPassPart) bool {
	session, err := s.opts.Agents.GetAgentSessionInSlot(ctx, card, p.Slot)
	if err != nil || session == nil {
		return false
	}
	return p.ExecutionID == "" || session.ExecutionID == p.ExecutionID
}

// partCarry is how a part of a pass of several starts (LEG-1099): in Slot,
// resuming the conversation of part From of the baseline pass (0: fresh),
// whose group had the same Key, and which that part's reviewer, Execution,
// saved last.
type partCarry struct {
	Slot      string
	Key       []string
	From      int
	Execution string
}

// baselinePart is a part of the baseline pass, with its group and its
// latest reviewer's execution.
type baselinePart struct {
	Part      int
	Slot      string
	Group     ReviewGroup
	Execution string
}

// carryParts decides how each of groups' parts starts: a part whose group
// key is a baseline part's resumes it, in its slot; the others start fresh
// in the lowest-numbered slots (slotOf: a real pass's reviewer-<n>, a
// shadow pass's review-shadow-<variant>-<hash>-<n>) no resumable baseline part used,
// so the conversation a baseline part left stays its own for a later pass
// whose baseline is the same. A group with no key (it names no files)
// never resumes, so its slot is not kept.
func carryParts(groups []ReviewGroup, baseline []baselinePart, slotOf func(n int) string) []partCarry {
	out := make([]partCarry, len(groups))
	held := map[string]bool{}
	for _, b := range baseline {
		held[b.Slot] = len(reviewGroupKey(b.Group)) > 0
	}
	taken := map[string]bool{}
	for i, g := range groups {
		out[i].Key = reviewGroupKey(g)
		j := slices.IndexFunc(baseline, func(b baselinePart) bool {
			return len(out[i].Key) > 0 && !taken[b.Slot] && slices.Equal(reviewGroupKey(b.Group), out[i].Key)
		})
		if j >= 0 {
			out[i].Slot, out[i].From, out[i].Execution = baseline[j].Slot, baseline[j].Part, baseline[j].Execution
			taken[baseline[j].Slot] = true
		}
	}
	n := 1
	for i := range out {
		if out[i].Slot != "" {
			continue
		}
		for held[slotOf(n)] {
			n++
		}
		out[i].Slot = slotOf(n)
		held[out[i].Slot] = true
	}
	return out
}

// decideCarry is carryParts for a pass of several parts, against its
// baseline pass's parts; none for a pass of one part.
func (s *ReviewPassService) decideCarry(ctx context.Context, taskID string, baselinePass int, groups []ReviewGroup) ([]partCarry, error) {
	if len(groups) <= 1 {
		return nil, nil
	}
	var baseline []baselinePart
	if baselinePass > 0 {
		parts, bgroups, err := s.passParts(ctx, taskID, baselinePass)
		if err != nil {
			return nil, err
		}
		for i, p := range parts {
			baseline = append(baseline, baselinePart{Part: p.Part, Slot: p.Slot, Group: bgroups[i], Execution: p.ExecutionID})
		}
	}
	return carryParts(groups, baseline, func(n int) string { return reviewPartSlot(n, len(groups)) }), nil
}
