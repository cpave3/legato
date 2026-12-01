package board

import (
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/theme"
)

// The state of a card's work (service.CardWork), as the engine has it: the
// board works none out.

// SetWork sets each card's work, by key; a card with none shows none.
func (m *Model) SetWork(work map[string]*service.CardWork) {
	for column, cards := range m.cards {
		for i := range cards {
			cards[i].Work = work[cards[i].Key]
		}
		m.cards[column] = cards
	}
	// A card with a state is a line taller.
	m.computeMaxVisible()
	m.syncScrollOffset()
}

// Work is a card's work, nil for none.
func (m Model) Work(key string) *service.CardWork {
	for _, cards := range m.cards {
		for i := range cards {
			if cards[i].Key == key {
				return cards[i].Work
			}
		}
	}
	return nil
}

// workStrip is the line that says the state of a card's work, and false for
// a card with none, or one in no lane (done before today).
func workStrip(card CardData, icons theme.Icons) (agentStrip, bool) {
	if card.Work == nil || card.Work.Lane == "" {
		return agentStrip{}, false
	}
	look := WorkLook(card.Work, icons)
	return agentStrip{state: look.State, mark: look.Mark, text: WorkText(card.Work), right: workRight(card.Work)}, true
}

// Look is how a state is drawn: the state of the theme whose colour and tint
// it has, and its sign.
type Look struct{ State, Mark string }

// WorkLook is how a lane is drawn, the same on every view.
func WorkLook(work *service.CardWork, icons theme.Icons) Look {
	switch work.Lane {
	case service.WorkLaneNeedsYou:
		return Look{"waiting", icons.AgentWaiting}
	case service.WorkLaneStalled:
		if work.State == service.WorkStalledHealing {
			return Look{"done", icons.AgentMixed}
		}
		return Look{"error", icons.Warning}
	case service.WorkLaneBlocked:
		return Look{"", "⊘"}
	case service.WorkLaneDone:
		return Look{"done", icons.AgentDone}
	}
	return Look{"working", "▸"}
}

// WorkText is a state in words, and why: "Needs you · Asks you: Which key?".
// A reason that opens with the state is not told twice.
func WorkText(work *service.CardWork) string {
	words := work.StateWords()
	switch {
	case work.Reason == "":
		return words
	case strings.HasPrefix(work.Reason, words):
		return work.Reason
	}
	return words + " · " + work.Reason
}

// WorkLine is WorkText where nothing beside it says that a source it rests on
// is behind.
func WorkLine(work *service.CardWork) string {
	if work.LastKnown() {
		return "Last known · " + WorkText(work)
	}
	return WorkText(work)
}

// WorkVerb is what the operator can do, "" for nothing: to look, where it is
// only last known.
func WorkVerb(work *service.CardWork) string {
	switch {
	case work.Decision == nil:
		return ""
	case work.Decision.LastKnown:
		return "Check"
	}
	return work.Decision.Verb
}

// workRight is since when the operator can decide, else when the work last
// moved; and that it is last known while a source it rests on is behind.
func workRight(work *service.CardWork) string {
	at := work.LastProgressAt
	if work.Decision != nil && !work.Decision.Since.IsZero() {
		at = work.Decision.Since
	}
	age := ""
	if !at.IsZero() {
		age = formatDuration(time.Since(at))
	}
	if work.LastKnown() {
		return ansi.Truncate("last known "+age, 18, "")
	}
	return age
}

// workRows describe a card's work in the panel beside the board, in lines no
// wider than width.
func workRows(card CardData, width int, icons theme.Icons) []string {
	strip, ok := workStrip(card, icons)
	if !ok {
		return nil
	}
	state := colored(theme.StateColor(strip.state), strip.mark) + " " + colored(theme.TextPrimary, card.Work.StateWords()) + " " + colored(theme.TextSecondary, strip.right)
	lines := []string{theme.Spread(colored(theme.TextSecondary, "work"), state, width)}
	for _, line := range strings.Split(ansi.Wrap(card.Work.Reason, width, ""), "\n") {
		lines = append(lines, colored(theme.TextSecondary, line))
	}
	if verb := WorkVerb(card.Work); verb != "" {
		lines = append(lines, theme.Spread(colored(theme.TextSecondary, "you can"), colored(theme.Amber, verb), width))
	}
	return lines
}
