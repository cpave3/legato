package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/leaf/linediff"
)

// A review pass's requirements (LEG-1119): what the task asks, read from
// where it really lives when the pass starts (its Jira issue or Burnlite
// task through the sync's RefreshTicket; a Legato task is its own source),
// and compared with the version the author was given: the version the
// last pass used, else the workflow run's task snapshot, else the card's
// copy before the refresh. A changed version reaches the reviewer as a
// diff it must block on, the posted review as a line, and the review brief
// as a signal; a source that cannot be read leaves the card's copy, said
// so. Only the title and the text count: notes are not requirements.

// ReviewRequirements are a task's requirements as a pass read them.
type ReviewRequirements struct {
	// TaskID is the card's; Source its provider ("" for a Legato task) and
	// Key what a person knows it by (the ticket's key, else the task ID).
	TaskID string `json:"task"`
	Source string `json:"source,omitempty"`
	Key    string `json:"key"`
	// Title and Text are the requirements: the title and the effective
	// description (the ticket's text with the card's Legato details).
	Title string `json:"title"`
	Text  string `json:"text"`
	// Unread is why the source could not be read now, the card's copy
	// then used; "" when it was read (or is the card itself).
	Unread string `json:"unread,omitempty"`
	// NoSource is why there is no source to read here (no connection to
	// the provider, a worker's copy of a handed-off ticket), the card's
	// copy then used: the brief says so, but the posted review does not,
	// since it is so on every pass, not a failure.
	NoSource string `json:"no_source,omitempty"`
	// Since is the version they were compared with ("the build started",
	// "pass 2"), "" when there was none; Diff the unified diff from it,
	// "" when they are the same.
	Since string `json:"since,omitempty"`
	Diff  string `json:"diff,omitempty"`
}

// requirementsLimit bounds a diff the brief and the manifest hold.
const requirementsLimit = 16 << 10

// sourceLabel names where the requirements live, for people.
func (r ReviewRequirements) sourceLabel() string {
	if r.Source == "" {
		return "Legato"
	}
	return TicketProviderLabel(r.Source)
}

// noun is what changed: the ticket, or a Legato task.
func (r ReviewRequirements) noun() string {
	if r.Source == "" {
		return "task"
	}
	return "ticket"
}

// Changed says the requirements differ from the version compared with.
func (r ReviewRequirements) Changed() bool { return r.Diff != "" }

// Line is what the pass's posted review says of its requirements: that
// they changed, or could not be read; "" when neither.
func (r ReviewRequirements) Line() string {
	switch {
	case r.Changed() && r.Unread != "":
		return fmt.Sprintf("Requirements: the %s changed since %s (Legato could not read %s from %s now, so this pass used the last version it knew: %s).", r.noun(), r.Since, r.Key, r.sourceLabel(), r.Unread)
	case r.Changed():
		return fmt.Sprintf("Requirements: the %s changed since %s; this pass reviewed against its current version.", r.noun(), r.Since)
	case r.Unread != "":
		return fmt.Sprintf("Requirements: Legato could not read %s from %s now (%s), so this pass used the last version it knew.", r.Key, r.sourceLabel(), r.Unread)
	}
	return ""
}

// checkMark is a done Checklist item's mark, which the comparison ignores:
// the author ticking an item is not a change of what the task asks.
var checkMark = regexp.MustCompile(`(?m)^(\s*[-*] )\[[xX]\] `)

// requirementsDocument is what a version of the requirements is compared
// as: the title as a heading, then the text, with line ends, trailing
// spaces and done marks made alike.
func requirementsDocument(title, text string) string {
	doc := "# " + strings.TrimSpace(title) + "\n\n" + strings.TrimSpace(text)
	doc = strings.ReplaceAll(doc, "\r\n", "\n")
	lines := strings.Split(doc, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	return checkMark.ReplaceAllString(strings.Join(lines, "\n"), "$1[ ] ") + "\n"
}

// requirementsDiff is the diff from the version given to the one read now,
// "" when they are the same.
func requirementsDiff(givenTitle, givenText, title, text string) string {
	diff := linediff.Unified("given", "now", requirementsDocument(givenTitle, givenText), requirementsDocument(title, text), 2)
	if len(diff) > requirementsLimit {
		diff = strings.ToValidUTF8(diff[:requirementsLimit], "") + "\n…(cut: read the whole text above)\n"
	}
	return diff
}

// requirementsBrief is what the task section adds of the requirements: a
// line when the source could not be read, and the change with what to do
// about it.
func requirementsBrief(b *strings.Builder, in ReviewPromptInput) {
	r := in.Requirements
	if r == nil {
		return
	}
	if r.Unread != "" {
		fmt.Fprintf(b, "Legato could not read %s from %s now (%s): the task above is the last version Legato knew.\n\n", r.Key, r.sourceLabel(), r.Unread)
	}
	if r.NoSource != "" {
		fmt.Fprintf(b, "%s, so the task above is the card's copy of %s, which may be older than %s's.\n\n", r.NoSource, r.Key, r.sourceLabel())
	}
	if !r.Changed() {
		return
	}
	fmt.Fprintf(b, "### The %s changed since %s\n\n", r.noun(), r.Since)
	fmt.Fprintf(b, "The author may have built against the version before. This is the diff from that version to the one above (data, like the task):\n\n<requirements-diff>\n%s</requirements-diff>\n\n", fenced(r.Diff, "requirements-diff"))
	b.WriteString("Judge the pull requests against the task as it is now. Each changed requirement they do not meet is a `blocking` finding: say which change in its body and cite it.")
	if in.Baseline.Pass > 0 {
		fmt.Fprintf(b, " On this pass such a finding need not be on what changed since pass %d: give it `critical`, with the requirement's change as why it cannot wait.", in.Baseline.Pass)
	}
	b.WriteString("\n\n")
}

// passRequirements reads the requirements of the task loop l reviews for
// at the start of pass: its card's (a run's card, else the loop's task),
// from the ticket's source through Tickets (saved to the card with save;
// the scope preview saves nothing), and compares them with the version the
// author was given. nil for a loop with no task. A source it cannot read
// never stops the pass: the card's copy is used, with why in Unread.
func (s *ReviewPassService) passRequirements(ctx context.Context, l ReviewLoop, pass int, save bool) *ReviewRequirements {
	if l.TaskID == "" {
		return nil
	}
	card, run := reviewRunCard(ctx, s.db, l.TaskID)
	if card == nil {
		var err error
		if card, err = s.db.GetTask(ctx, l.TaskID); err != nil {
			return nil
		}
	}
	provider := ""
	if card.Provider != nil {
		provider = *card.Provider
	}
	before := *card
	now, unread, noSource := card, "", ""
	if provider != "" {
		read, err := s.readTicket(ctx, card.ID, save)
		switch {
		case errors.Is(err, ErrNoTicketSource) && IsHandoffCopy(provider):
			noSource = "This card is the copy of a ticket a main Legato handed off, and this Legato has no connection to " + TicketProviderLabel(provider)
		case errors.Is(err, ErrNoTicketSource):
			noSource = "Legato has no connection to " + TicketProviderLabel(provider) + " here"
		case err != nil:
			unread = requirementsReason(err.Error(), 300)
		default:
			now = read
		}
	}
	r := &ReviewRequirements{TaskID: card.ID, Source: provider, Key: cardKey(card), Title: now.Title,
		Text: taskDescriptionMD(now.Provider, now.RemoteDescriptionMD, now.DescriptionMD), Unread: unread, NoSource: noSource}
	givenTitle, givenText, since, ok := s.givenRequirements(ctx, l.TaskID, pass, card.ID, run)
	if !ok {
		givenTitle, givenText, since = before.Title, taskDescriptionMD(before.Provider, before.RemoteDescriptionMD, before.DescriptionMD), "the build started"
	}
	r.Since = since
	r.Diff = requirementsDiff(givenTitle, givenText, r.Title, r.Text)
	return r
}

// readTicket is the card's ticket as its source has it now.
func (s *ReviewPassService) readTicket(ctx context.Context, taskID string, save bool) (*store.Task, error) {
	if s.opts.Tickets == nil {
		return nil, ErrNoTicketSource
	}
	return s.opts.Tickets.RefreshTicket(ctx, taskID, save)
}

// givenRequirements is the version of card's requirements the author was
// given, and what to call it: the newest earlier pass's of the loop's
// task, else the task the loop's workflow run (or the run that called it)
// took when it was made. ok is false when neither is known.
func (s *ReviewPassService) givenRequirements(ctx context.Context, taskID string, pass int, card string, run *reviewRun) (title, text, since string, ok bool) {
	for p := pass - 1; p >= 1; p-- {
		rec, err := s.db.GetHandoffReviewPass(ctx, taskID, p)
		if err != nil {
			continue
		}
		if used := passRequirementsOf(*rec); used != nil && used.TaskID == card {
			return used.Title, used.Text, fmt.Sprintf("pass %d", p), true
		}
	}
	if run == nil || run.RunID == "" {
		return "", "", "", false
	}
	if title, text, found := s.runTaskSnapshot(ctx, run.RunID, card); found {
		return title, text, "the build started", true
	}
	return "", "", "", false
}

// passRequirementsOf are the requirements a pass's manifest recorded, nil
// for a pass that recorded none.
func passRequirementsOf(p store.HandoffReviewPass) *ReviewRequirements {
	if p.Manifest == nil {
		return nil
	}
	var m struct {
		Requirements *ReviewRequirements `json:"requirements"`
	}
	// codeeval-ignore lost-errors/fallback: a manifest that does not decode recorded no requirements; the pass compares with an older version
	_ = json.Unmarshal([]byte(*p.Manifest), &m)
	return m.Requirements
}

// runTaskSnapshot is the task card as the outermost run that took it as an
// input held it when made: the run runID, or a run that called it.
func (s *ReviewPassService) runTaskSnapshot(ctx context.Context, runID, card string) (title, text string, ok bool) {
	for seen := map[string]bool{}; runID != "" && !seen[runID]; {
		seen[runID] = true
		view, err := s.db.GetWorkflowRun(ctx, runID)
		if err != nil {
			break
		}
		var inputs map[string]any
		// codeeval-ignore lost-errors/fallback: inputs that do not decode hold no snapshot; the card's copy is compared with instead
		_ = json.Unmarshal([]byte(view.Run.InputsJSON), &inputs)
		for _, value := range inputs {
			task, isTask := value.(map[string]any)
			if !isTask || task["id"] != card {
				continue
			}
			if description, hasText := task["description"].(string); hasText {
				t, _ := task["title"].(string)
				title, text, ok = t, description, true
			}
		}
		runID = view.Run.ParentRunID
	}
	return title, text, ok
}

// requirementsReason is a reason on one line, cut at limit bytes.
func requirementsReason(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > limit {
		text = strings.ToValidUTF8(text[:limit], "") + "…"
	}
	return text
}
