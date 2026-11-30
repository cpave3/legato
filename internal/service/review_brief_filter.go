package service

import (
	"log"
	"regexp"
	"strings"
)

// The guard after the briefer (LEG-726): an item of a brief is about the
// change, so one whose subject is the pipeline or the pull request's own
// state (CI, checks, mergeability, required reviews, merge order) is
// dropped before the brief is stored, however the briefer put it. It is a
// backstop of the briefer's rules: a change to CI is a real subject, so
// the patterns read only an item's title and only name a state or an
// instruction to wait on one.

const (
	// briefCIWord is a word for the pipeline; briefPRWord for what merges.
	briefCIWord = `(?:ci|checks?|pipelines?|workflow runs?|builds?|jobs?)`
	briefPRWord = `(?:pr|pull request|branch|stack|#\d+)`
	// briefMergeRef is what "merge after" waits on.
	briefMergeRef = `(?:#\d+|[a-z]{2,}-\d+|ci\b|checks?\b|the (?:other|lower|parent|base|stack)\b)`
)

// briefPipelinePatterns are the titles of items about the pipeline or the
// pull request's state, lower case.
var briefPipelinePatterns = []*regexp.Regexp{
	// Wait for CI; re-run the flaky e2e job.
	regexp.MustCompile(`^(?:wait(?:ing)?(?: for| on)?|await(?:ing)?|re-?run|retry)\b.{0,40}\b` + briefCIWord + `\b`),
	// Confirm Go and web CI finish successfully before merging.
	regexp.MustCompile(`^(?:confirm|verify|check|ensure|make sure|see)\b.{0,50}\b` + briefCIWord + `\b.{0,30}\b(?:pass(?:es|ed)?|green|finish(?:es|ed)?|complet(?:es?|ed)|succeeds?|succeeded|successful(?:ly)?)\b`),
	// Go CI was still pending at the approved head.
	regexp.MustCompile(`\b` + briefCIWord + `\b.{0,20}\b(?:still|currently|not yet) (?:pending|running|queued|in progress|failing|red|unfinished)\b`),
	regexp.MustCompile(`\b` + briefCIWord + `\b (?:is|are|was|were) (?:pending|running|queued|in progress|failing|red|flaky|unfinished)\b`),
	regexp.MustCompile(`\b` + briefCIWord + `\b (?:was|got|were) (?:cancelled|canceled|skipped|re-?run)\b`),
	regexp.MustCompile(`\b` + briefCIWord + `\b (?:has|have) (?:not|never) (?:finished|completed|passed|run)\b`),
	regexp.MustCompile(`^(?:flaky|failing|pending|unfinished|red|cancelled)\b.{0,30}\b` + briefCIWord + `\b (?:on|at|for) (?:this|the) (?:pr|pull request|approved head|head|stack)\b`),
	// Resolve conflicts with main; the branch is out of date.
	regexp.MustCompile(`^resolve (?:the |any )?(?:merge )?conflicts\b`),
	regexp.MustCompile(`\b` + briefPRWord + `\b.{0,20}\b(?:conflicts? with|is (?:not |un)?mergeable|is out of date|is behind)\b`),
	// Merge after #500; do not merge until CI passes.
	regexp.MustCompile(`^merge\b.{0,20}\b(?:after|once|when|before) ` + briefMergeRef),
	regexp.MustCompile(`^(?:do not merge|don't merge|hold (?:off )?(?:the |on )?merg(?:e|ing))\b.{0,20}\b(?:until|before) ` + briefMergeRef),
	regexp.MustCompile(`^(?:confirm|verify|check|keep)\b.{0,20}\bmerge order of (?:the |this )?(?:stack|prs|pull requests)\b`),
	// Branch protection requires another approval.
	regexp.MustCompile(`\bbranch protection (?:requires|blocks|prevents|still)\b`),
	regexp.MustCompile(`\b(?:needs?|awaiting|waiting (?:for|on)) (?:an?|the|another|one)? ?(?:approving|required|codeowners?) (?:review|approval)\b`),
	regexp.MustCompile(`\brequired (?:reviews?|approvals?|checks?) (?:is|are|has|have) (?:still |not )?(?:missing|pending|outstanding|finished|passed)\b`),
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
