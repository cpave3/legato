package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// checkHeads names the heads checks were read on: "number:head" for each
// pull request, in order.
func checkHeads(prs []store.HandoffReviewPR) string {
	parts := make([]string, 0, len(prs))
	for _, pr := range prs {
		parts = append(parts, fmt.Sprintf("%d:%s", pr.Number, pr.HeadSHA))
	}
	return strings.Join(parts, ",")
}

// pollChecks reads the counted checks of a reviewed loop's pull
// requests, at their heads on GitHub now, when it is due. Before the first
// pass there is nothing to wait for. Call with s.mu held.
func (s *ReviewPassService) pollChecks(ctx context.Context, l ReviewLoop) {
	loop, err := s.db.GetHandoffReview(ctx, l.TaskID)
	if err != nil || loop == nil || loop.Pass == 0 || loop.Phase == ReviewPhaseStuck {
		return
	}
	interval := s.config().PollInterval
	if interval <= 0 {
		interval = time.Minute
	}
	if polled, err := time.Parse(time.RFC3339, loop.ChecksPolledAt); err == nil && s.opts.Now().Before(polled.Add(interval)) {
		return
	}
	if l.caller == nil {
		return
	}
	open, err := l.caller.OpenPRs(ctx, l)
	if err != nil || len(open) == 0 {
		return
	}
	prs := make([]store.HandoffReviewPR, 0, len(open))
	for _, pr := range open {
		prs = append(prs, store.HandoffReviewPR{TaskID: l.TaskID, Repo: l.Repo, Number: pr.Number, Branch: pr.Branch, Base: pr.Base, URL: pr.URL, HeadSHA: pr.HeadSHA})
	}
	pending := loop.ChecksPending
	if s.readChecks(ctx, l, loop, prs) || pending != loop.ChecksPending {
		err = s.saveChanged(ctx, loop)
	} else {
		err = s.save(ctx, loop)
	}
	if err != nil {
		log.Printf("review passes: %v", err)
	}
}

// readChecks reads the counted checks of prs' heads into loop and the
// items: a failing check is an item (a new version when it fails again on
// a later head after --fixed), a passing one closes its item, a pending one
// is counted. It says whether an item is new. The caller saves loop.
func (s *ReviewPassService) readChecks(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, prs []store.HandoffReviewPR) bool {
	interval := s.config().PollInterval
	if interval <= 0 {
		interval = time.Minute
	}
	items, err := s.db.ListHandoffReviewItems(ctx, l.TaskID)
	if err != nil {
		return false
	}
	byID := map[string]store.HandoffReviewItem{}
	for _, item := range items {
		byID[item.ID] = item
	}
	s.readLayerStatuses(ctx, l, prs)
	pending, fresh := 0, 0
	var changed []store.HandoffReviewItem
	for _, pr := range prs {
		var names []string
		checks, err := s.github(ctx, l.Repo).Checks(ctx, l.Repo, pr.Base, pr.HeadSHA, s.config().RequiredChecks)
		if err != nil {
			var limit *GitHubRateLimit
			if errors.As(err, &limit) {
				loop.ChecksPolledAt = limit.RetryAt.UTC().Add(-interval).Format(time.RFC3339)
			} else {
				log.Printf("review passes: reading the checks of %s#%d: %v", l.Repo, pr.Number, err)
			}
			return false
		}
		for _, c := range checks {
			names = append(names, c.Name)
			if c.State == CheckPending {
				pending++
				continue
			}
			id := fmt.Sprintf("k-%d-%s", pr.Number, c.Name)
			before, known := byID[id]
			item, write, isNew := s.applyCheck(l, loop, pr.Number, pr.HeadSHA, c, before, known)
			if isNew {
				fresh++
			}
			if write {
				changed = append(changed, item)
			}
		}
		changed = append(changed, goneChecks(items, pr.Number, pr.HeadSHA, names)...)
	}
	for _, item := range changed {
		if err := s.db.UpsertHandoffReviewItem(ctx, item); err != nil {
			log.Printf("review passes: %v", err)
		}
	}
	loop.ChecksPolledAt, loop.ChecksHeads, loop.ChecksPending = s.now(), checkHeads(prs), pending
	if fresh > 0 {
		loop.LastNewAt = s.now()
	}
	return fresh > 0
}

// readLayerStatuses reads where a loop's pull requests stand, for every
// surface (LEG-725), as often as its checks are read. A loop with a steward
// has its watch's reads.
func (s *ReviewPassService) readLayerStatuses(ctx context.Context, l ReviewLoop, prs []store.HandoffReviewPR) {
	github, ok := s.github(ctx, l.Repo).(ReviewWatchGitHub)
	if !ok || github == nil || len(prs) == 0 {
		return
	}
	if rec, err := s.db.CurrentReviewLoop(ctx, l.TaskID); err == nil && rec != nil && rec.Steward {
		return
	}
	numbers := make([]int, 0, len(prs))
	for _, pr := range prs {
		numbers = append(numbers, pr.Number)
	}
	at := s.opts.Now()
	session := github.WatchSession(l.Repo)
	defer session.Close()
	layers, err := session.Watch(ctx, numbers)
	if err != nil {
		log.Printf("review passes: %s: reading where %s stands: %v", l.TaskID, l.Repo, err)
		return
	}
	recordPRStatuses(ctx, s.db, s.opts.Bus, l.Repo, at, layers)
}

// applyCheck is what a counted check's state on a pull request's head
// makes of its item: a failing one is an item (new, or a new version when it
// fails again, or still fails on the commit --fixed named), a passing one
// closes its item unless a reply answered it. It says whether the item is
// to be written and whether it is new to handle.
func (s *ReviewPassService) applyCheck(l ReviewLoop, loop *store.HandoffReview, number int, head string, c CheckResult,
	item store.HandoffReviewItem, known bool) (store.HandoffReviewItem, bool, bool) {
	switch c.State {
	case CheckPassing:
		return passedCheck(item, known)
	case CheckFailingOnBase:
		return s.noteOnBase(l, loop, number, head, c, item, known)
	case CheckFailing:
		fresh := false
		switch {
		case !known:
			item = store.HandoffReviewItem{ID: fmt.Sprintf("k-%d-%s", number, c.Name), TaskID: l.TaskID, Kind: ItemCheck, Pass: loop.Pass, Repo: l.Repo, PR: number,
				Version: 1, Author: "GitHub", CreatedAt: s.now()}
			fresh = true
		case item.Closed, item.SourceID != head && item.Answer == AnswerFixed:
			// Failing again, or still failing on the commit that was to
			// fix it: a new version to handle.
			item.Version++
			item.Closed, item.Pass = false, loop.Pass
			item.Answer, item.AnswerNote, item.AnsweredAt, item.Posted, item.Delivered = "", "", "", false, false
			fresh = true
		}
		item.SourceID, item.URL = head, c.URL
		item.Title = fmt.Sprintf("Check %s: %s on %s", c.Name, c.Conclusion, short(head))
		item.Body = c.Summary
		if c.Excerpt != "" {
			item.Body = strings.TrimSpace(item.Body + "\n\n" + c.Excerpt)
		}
		return item, true, fresh
	}
	return item, false, false
}

// passedCheck is what a passing check makes of its item: an open one
// closes whatever answered it, a reply included, as a check item belongs to
// the head it failed on (LEG-719); and a note that the base fails it goes.
func passedCheck(item store.HandoffReviewItem, known bool) (store.HandoffReviewItem, bool, bool) {
	switch {
	case !known:
		return item, false, false
	case item.Closed && item.Answer == AnswerOnBase:
		item.Answer = ""
		return item, true, false
	case !item.Closed:
		item.Closed = true
		return item, true, false
	}
	return item, false, false
}

// settleWatchedChecks closes the open check items of a loop that a read of
// its layers shows settled at their heads now: the check passes, fails on
// the base too (noted as AnswerOnBase, LEG-711), or the head runs it no
// more (goneChecks; an explicit check the head has not reported is pending,
// as ReviewPublisher.Checks counts it, never gone). A passing check also
// clears an on-base note, as passedCheck does. It opens nothing and
// reopens nothing: a failing check
// is routed by the loop's polls and the steward's watch, which tell the
// author. The Shipping page's Refresh calls it, so an open loop's CI state
// is the current heads' (LEG-719). It takes s.mu.
func (s *ReviewPassService) settleWatchedChecks(ctx context.Context, loopID string, layers []PRWatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.db.ListReviewLoopItems(ctx, loopID)
	if err != nil {
		return err
	}
	configured := s.config().RequiredChecks
	for _, layer := range layers {
		if layer.State != "open" {
			continue
		}
		counted := countedWatchChecks(layer, configured)
		explicit := explicitChecks(layer.Checks, configured)
		states := make(map[string]string, len(counted))
		for _, c := range counted {
			states[c.Name] = c.State
		}
		for _, item := range items {
			if item.Kind != ItemCheck || item.PR != layer.Number {
				continue
			}
			name := checkName(item)
			state, ok := states[name]
			switch {
			case item.Closed && item.Answer == AnswerOnBase && ok && state == CheckPassing:
				item.Answer = ""
			case item.Closed:
				continue
			case ok && state == CheckPassing:
				item.Closed = true
			case ok && state == CheckFailingOnBase:
				item.Closed, item.Delivered, item.Answer, item.SourceID = true, true, AnswerOnBase, layer.HeadSHA
			case !ok && !slices.Contains(explicit, name) && !layer.ChecksTruncated && len(counted) > 0 && item.SourceID != layer.HeadSHA:
				item.Closed = true
			default:
				continue
			}
			if err := s.db.UpsertReviewLoopItem(ctx, item); err != nil {
				return err
			}
		}
	}
	return nil
}

// noteOnBase is what a check failing on the base too makes of its item:
// not the pull request's doing, so it is noted on a closed item, never sent
// to the author (LEG-711). It opens again, as failing again, once only the
// head fails it.
func (s *ReviewPassService) noteOnBase(l ReviewLoop, loop *store.HandoffReview, number int, head string, c CheckResult,
	item store.HandoffReviewItem, known bool) (store.HandoffReviewItem, bool, bool) {
	if known && item.Closed && item.Answer == AnswerOnBase && item.SourceID == head {
		return item, false, false
	}
	if !known {
		item = store.HandoffReviewItem{ID: fmt.Sprintf("k-%d-%s", number, c.Name), TaskID: l.TaskID, Kind: ItemCheck, Pass: loop.Pass, Repo: l.Repo, PR: number,
			Version: 1, Author: "GitHub", CreatedAt: s.now()}
	}
	item.Closed, item.Delivered, item.Answer = true, true, AnswerOnBase
	item.SourceID, item.URL = head, c.URL
	item.Title = fmt.Sprintf("Check %s: %s on %s, and on its base too", c.Name, c.Conclusion, short(head))
	return item, true, false
}

// checksHandled says whether the counted checks of a loop's last pass let
// the loop be done: read on the heads it reviewed, none pending, and
// each failing one answered by a reply.
func (s *ReviewPassService) checksHandled(ctx context.Context, loop *store.HandoffReview) bool {
	pinned, err := s.db.ListHandoffReviewPRs(ctx, loop.TaskID, loop.Pass)
	if err != nil || loop.ChecksHeads != checkHeads(pinned) || loop.ChecksPending > 0 {
		return false
	}
	items, err := s.db.ListHandoffReviewItems(ctx, loop.TaskID)
	if err != nil {
		return false
	}
	for _, item := range items {
		if item.Kind == ItemCheck && !item.Closed && item.Answer != AnswerReplied {
			return false
		}
	}
	return true
}

// checksReopen sends a clean loop back to its author when a counted check
// fails on the heads it reviewed: a check not answered, or answered
// --fixed with nothing pushed (which alone does not handle it). A check
// that failed on an older head and is not read failing at a reviewed head
// yet (it still runs there) is waited for, not sent back: the author owes
// nothing for it until it fails there (LEG-1115).
func (s *ReviewPassService) checksReopen(ctx context.Context, l ReviewLoop, loop *store.HandoffReview) error {
	pinned, err := s.db.ListHandoffReviewPRs(ctx, l.TaskID, loop.Pass)
	if err != nil || loop.ChecksHeads != checkHeads(pinned) {
		return err
	}
	heads := map[int]string{}
	for _, pr := range pinned {
		heads[pr.Number] = pr.HeadSHA
	}
	items, err := s.db.ListHandoffReviewItems(ctx, l.TaskID)
	if err != nil {
		return err
	}
	open := false
	for _, item := range items {
		if item.Kind != ItemCheck || item.Closed || item.Answer == AnswerReplied {
			continue
		}
		if heads[item.PR] != item.SourceID {
			continue // failed on an older head: not read failing at this one
		}
		if item.Answer == AnswerFixed {
			item.Answer, item.AnswerNote, item.AnsweredAt, item.Posted, item.Delivered = "", "", "", false, false
			if err := s.db.UpsertHandoffReviewItem(ctx, item); err != nil {
				return err
			}
		}
		open = true
	}
	if !open {
		return nil
	}
	loop.Phase, loop.DeliveredPass = ReviewPhaseWaitingForAuthor, loop.Pass
	s.backToAuthor(ctx, l)
	return s.saveChanged(ctx, loop)
}

// failingChecks says whether a counted check fails on a loop's pull
// requests and is not handled: not answered by a reply.
func (s *ReviewPassService) failingChecks(ctx context.Context, taskID string) bool {
	items, err := s.db.ListHandoffReviewItems(ctx, taskID)
	if err != nil {
		return false
	}
	for _, item := range items {
		if item.Kind == ItemCheck && !item.Closed && item.Answer != AnswerReplied {
			return true
		}
	}
	return false
}

// approveSettled approves, after a clean pass, each pull request the pass
// left at a comment review only for a failing counted check that is now
// handled: it passed, or the author answered it by a reply. A post that
// fails is an error: the loop is not approved until GitHub has the APPROVE
// (invariant 9), and the next try finds a review GitHub took by its marker.
func (s *ReviewPassService) approveSettled(ctx context.Context, l ReviewLoop, loop *store.HandoffReview) error {
	if loop.Phase != ReviewPhaseClean || loop.Pass == 0 {
		return nil
	}
	prs, err := s.db.ListHandoffReviewPRs(ctx, l.TaskID, loop.Pass)
	if err != nil {
		return err
	}
	findings, err := s.db.ListHandoffReviewFindings(ctx, l.TaskID)
	if err != nil {
		return err
	}
	items, err := s.db.ListHandoffReviewItems(ctx, l.TaskID)
	if err != nil {
		return err
	}
	pass, err := s.db.GetHandoffReviewPass(ctx, l.TaskID, loop.Pass)
	if err != nil {
		return err
	}
	settings, err := passSettings(*pass, loopSettings(loop, s.config().Defaults))
	if err != nil {
		return err
	}
	var publisher *passPublisher
	for _, pr := range prs {
		if pr.Event != ReviewComment || !prClean(loop.Pass, pr.Number, findings, items, true) {
			continue
		}
		if s.approvalHeld(ctx, loop.LoopID, pr.Number) {
			continue // held for the operator's sign-off: no later APPROVE
		}
		if ok, err := s.mayWrite(ctx, l, 0); !ok {
			return err
		}
		if publisher == nil {
			p, err := s.publisher(ctx, l, pass, prs, settings)
			if err != nil {
				return err
			}
			publisher = &p
		}
		if err := s.approveOnceSettled(ctx, l, loop, pass, pr, settings, *publisher); err != nil {
			return err
		}
	}
	return nil
}

// approveOnceSettled posts one pull request's later APPROVE through the
// pass's Publisher, as post writes the pass's own reviews.
func (s *ReviewPassService) approveOnceSettled(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, pass *store.HandoffReviewPass,
	pr store.HandoffReviewPR, settings ReviewPassSettings, publisher passPublisher) error {
	posted, err := publisher.publish(ctx, ReviewPost{Repo: pr.Repo, Number: pr.Number, CommitID: pr.HeadSHA, Event: ReviewApprove,
		Summary: "Its failing checks are settled.", Footer: reviewFooter(settings, loop.Pass),
		Marker: laterReviewMarker(*pass, pr.Number, LaterApprove)})
	if err != nil {
		return fmt.Errorf("approving %s#%d once its checks settled, trying again: %w", pr.Repo, pr.Number, err)
	}
	return s.db.SetHandoffReviewPRPosted(ctx, l.TaskID, loop.Pass, pr.Number, posted.ID, posted.URL, ReviewApprove)
}

// awaitedChecks names the counted checks a clean loop's approval waits on,
// each as "<check> at <head>": an open check item not answered by a reply,
// at the head its pass reviewed (LEG-1115). None when nothing is awaited.
func (s *ReviewPassService) awaitedChecks(ctx context.Context, loop *store.HandoffReview) []string {
	pinned, err := s.db.ListHandoffReviewPRs(ctx, loop.TaskID, loop.Pass)
	if err != nil {
		return nil
	}
	heads := map[int]string{}
	for _, pr := range pinned {
		heads[pr.Number] = pr.HeadSHA
	}
	items, err := s.db.ListHandoffReviewItems(ctx, loop.TaskID)
	if err != nil {
		return nil
	}
	var out []string
	for _, item := range items {
		if item.Kind != ItemCheck || item.Closed || item.Answer == AnswerReplied {
			continue
		}
		head := heads[item.PR]
		if head == "" {
			head = item.SourceID
		}
		name := strings.TrimPrefix(item.ID, fmt.Sprintf("k-%d-", item.PR))
		out = append(out, fmt.Sprintf("%s at %s", name, short(head)))
	}
	return out
}

// unapprovedSummary is what a clean loop not approved yet waits on, for its
// run page: the checks its approval waits for (held at a COMMENT for them,
// approved on GitHub once they settle; LEG-1115), else GitHub's heads.
func (s *ReviewPassService) unapprovedSummary(ctx context.Context, loop *store.HandoffReview) string {
	if checks := s.awaitedChecks(ctx, loop); len(checks) > 0 {
		return "Clean · waiting for " + plural(len(checks), "check", "checks") + " " + strings.Join(checks, ", ") + " before approving on GitHub"
	}
	return "Clean · waiting for GitHub to confirm the heads"
}
