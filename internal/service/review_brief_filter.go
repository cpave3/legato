package service

import (
	"log"
	"regexp"
	"strings"
)

// The guard after the briefer (LEG-726): an item of a brief is about the
// change, so one whose subject is the pipeline or the pull request's own
// state (CI, checks, mergeability, required reviews, merge order) is
// dropped before the brief is stored. It is a backstop of the briefer's
// rules, and a dropped item is never seen, so it errs to keeping: a change
// to CI or to branch protection is a real subject, and a pattern must match
// the whole title, as a state of this pull request or an instruction to
// wait on one.

const (
	// briefCI is the pipeline as such a title names it, with the words for
	// which check: "Go and web CI", "all the required checks".
	briefCI = `(?:(?:that|the|all|any|required|remaining|pending|flaky|failing|failed|cancelled|and|go|web|docs|lint|unit|integration|e2e|race|packages|test|tests|build|pr|pr's|pull request's),? )*` +
		`(?:ci|ci (?:checks?|jobs?|runs?)|checks?|jobs?|pipelines?)`
	// briefMain is the base a branch conflicts with; briefThisPR the pull
	// request itself.
	briefMain   = `(?:main|master|(?:its|the) base(?: branch)?)`
	briefThisPR = `(?:(?:the|this) )?(?:pr|pull request|branch|stack|#\d+)`
	// briefPasses is how the pipeline ends.
	briefPasses = `(?:pass(?:es|ed)?|(?:is|are|goes|go|turns?) green|(?:finish(?:es|ed)?|complet(?:es?|ed)|succeeds?|succeeded|runs?|ran)(?: successfully)?)`
	// briefTail is what may follow: before merging, at the approved head.
	briefTail = `(?: (?:before (?:the )?merg(?:e|ing)|first|at (?:the |this )?(?:approved )?head|on (?:this|the) (?:pr|pull request|approved head|head|stack)))*[.!]?`
	// briefMergeRef is what "merge after" waits on.
	briefMergeRef = `(?:(?:pr )?#\d+|[a-z]{2,}-\d+|` + briefCI + `|the (?:other|lower|parent|base) (?:pr|pull request|layer))(?: (?:lands|merges|is merged|has merged|` + briefPasses + `))?`
)

// briefPipelinePattern is a pattern of a whole title, lower case.
func briefPipelinePattern(pattern string) *regexp.Regexp {
	return regexp.MustCompile(`^(?:` + pattern + `)` + briefTail + `$`)
}

var briefPipelinePatterns = []*regexp.Regexp{
	// Wait for CI; re-run the flaky e2e job.
	briefPipelinePattern(`(?:wait(?:ing)? (?:for|on)|await(?:ing)?) ` + briefCI + `(?: to ` + briefPasses + `)?`),
	briefPipelinePattern(`(?:re-?run|retry) (?:the )?(?:flaky|failing|failed|cancelled|ci) (?:[\w-]+ )?` + briefCI),
	// Confirm Go and web CI finish successfully before merging.
	briefPipelinePattern(`(?:confirm|verify|check|ensure|make sure)(?: that)? ` + briefCI + ` ` + briefPasses),
	briefPipelinePattern(`(?:confirm|verify|check|ensure|make sure)(?: that)? ` + briefCI + ` (?:is|are|has|have) (?:passing|passed|finished|green)`),
	// Go CI was still pending at the approved head.
	briefPipelinePattern(briefCI + ` (?:is|are|was|were) (?:(?:still|currently) )?(?:pending|running|queued|in progress|failing|red|flaky|unfinished)`),
	briefPipelinePattern(briefCI + ` (?:was|were|got) (?:cancelled|canceled)`),
	briefPipelinePattern(briefCI + ` (?:has|have) (?:still )?not (?:yet )?(?:finished|completed|passed)(?: yet)?`),
	briefPipelinePattern(`(?:flaky|failing|pending|unfinished|cancelled) (?:[\w-]+ ){0,2}(?:ci|checks?|jobs?|pipelines?) on (?:this|the) (?:pr|pull request|head|approved head)`),
	// Resolve conflicts with main; the branch is out of date.
	briefPipelinePattern(`resolve (?:the |any )?(?:merge )?conflicts(?: with ` + briefMain + `)?`),
	briefPipelinePattern(briefThisPR + ` (?:has (?:merge )?conflicts(?: with ` + briefMain + `)?|conflicts with ` + briefMain + `|is (?:not |un)?mergeable|is (?:out of date with|behind) ` + briefMain + `)`),
	briefPipelinePattern(`(?:confirm|verify|check|ensure|make sure)(?: that)? ` + briefThisPR + ` (?:is|stays) mergeable`),
	// Merge after #500; do not merge until CI passes.
	briefPipelinePattern(`merge(?: ` + briefThisPR + `)?(?: only)? (?:after|once) ` + briefMergeRef),
	briefPipelinePattern(`(?:do not merge|don't merge|hold (?:off )?(?:on )?(?:the )?merg(?:e|ing))(?: ` + briefThisPR + `)? until ` + briefMergeRef),
	briefPipelinePattern(`(?:confirm|verify|check) the merge order of (?:the|this) (?:stack|prs|pull requests)`),
	// A required review is still missing.
	briefPipelinePattern(`branch protection (?:still (?:requires|needs) (?:an?|another) (?:approving )?(?:review|approval)|blocks (?:this pr|this pull request|the merge|merging))`),
	briefPipelinePattern(`(?:` + briefThisPR + ` )?(?:still )?needs an? (?:approving|required|codeowners?) (?:review|approval)`),
	briefPipelinePattern(`(?:an? |the )?required (?:review|approval) is still (?:missing|pending|outstanding)`),
}

// briefItemIsPipelineState says whether an item's subject is the pipeline
// or the pull request's own state. An item from a finding of the review or
// a triage question is about the change whatever its words.
func briefItemIsPipelineState(item SubmittedBriefItem) bool {
	switch strings.TrimSpace(item.Source.Type) {
	case BriefSourceFinding, BriefSourceTriage:
		return false
	}
	return briefTitleIsPipelineState(item.Title)
}

func briefTitleIsPipelineState(title string) bool {
	title = strings.ToLower(strings.TrimSpace(title))
	for _, pattern := range briefPipelinePatterns {
		if pattern.MatchString(title) {
			return true
		}
	}
	return false
}

// nothingLeft is a brief's nothing when the guard dropped its every item.
const nothingLeft = "every item was about CI or the pull request's state, which is not about the change"

// dropPipelineItems is a submission without the items about the pipeline,
// and those items. One left with no item says nothing needs the operator.
func dropPipelineItems(sub BriefSubmission) (BriefSubmission, []SubmittedBriefItem) {
	var kept, dropped []SubmittedBriefItem
	for _, item := range sub.Items {
		if briefItemIsPipelineState(item) {
			dropped = append(dropped, item)
		} else {
			kept = append(kept, item)
		}
	}
	if len(dropped) == 0 {
		return sub, nil
	}
	sub.Items = kept
	if len(kept) == 0 && strings.TrimSpace(sub.Nothing) == "" {
		sub.Nothing = nothingLeft
	}
	return sub, dropped
}

// logDroppedItems logs the items the guard dropped from a brief.
func logDroppedItems(briefID string, dropped []SubmittedBriefItem) {
	for _, item := range dropped {
		log.Printf("review passes: brief %s: dropped an item about CI or the pull request's state, not the change: %q (%s)", briefID, item.Title, item.Kind)
	}
}
