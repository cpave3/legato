package review

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/hotkey"
	"github.com/cpave3/legato/internal/tui/theme"
)

// A review loop's brief opened from the queue (sn1xq0e4): the brief, read
// only as in a tour, above the changes of the loop's pull requests at the
// brief's heads. Items are acted on in the web UI; here the operator reads
// it and completes or removes the entry.

func (m *Model) loadBrief(loopID string) tea.Cmd {
	m.loopID = loopID
	svc := m.svc
	return func() tea.Msg {
		ctx := context.Background()
		entry, err := svc.BriefEntry(ctx, loopID)
		if err != nil {
			return BriefLoadedMsg{Err: err}
		}
		diff, diffErr := svc.BriefDiff(ctx, loopID)
		return BriefLoadedMsg{Entry: entry, Diff: diff, DiffErr: diffErr}
	}
}

func (m Model) handleBriefAction(action hotkey.ActionID) (Model, tea.Cmd) {
	switch action {
	case hotkey.ActionReviewDown:
		m.viewport.ScrollDown(1)
	case hotkey.ActionReviewUp:
		m.viewport.ScrollUp(1)
	case hotkey.ActionReviewHalfDown:
		m.viewport.HalfPageDown()
	case hotkey.ActionReviewHalfUp:
		m.viewport.HalfPageUp()
	case hotkey.ActionReviewTop:
		m.viewport.GotoTop()
	case hotkey.ActionReviewBottom:
		m.viewport.GotoBottom()
	case hotkey.ActionReviewComplete:
		if n := m.openBriefItems(); n > 0 {
			m.confirmingComplete, m.confirmingCount = m.brief.Brief.ID, n
			return m, nil
		}
		return m, m.completeBrief("")
	case hotkey.ActionReviewDelete:
		m.confirmingDelete = true
	case hotkey.ActionBack:
		m.mode = modeQueue
		m.brief = nil
		return m, m.loadQueue()
	}
	return m, nil
}

// openBriefItems is how many items of the open brief the operator has
// neither acknowledged nor flagged.
func (m Model) openBriefItems() int {
	n := 0
	if m.brief != nil && m.brief.Brief != nil {
		for _, item := range m.brief.Brief.Items {
			if item.Change != service.BriefChangeResolved && item.Outcome != service.BriefAcknowledged && item.Outcome != service.BriefFlagged {
				n++
			}
		}
	}
	return n
}

// handleCompleteKey answers "Acknowledge the N open items and complete?".
func (m Model) handleCompleteKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.String() {
	case "y":
		asked := m.confirmingComplete
		m.confirmingComplete = ""
		return m, m.completeBrief(asked)
	case "n", "esc":
		m.confirmingComplete = ""
	}
	return m, nil
}

// completeBrief completes the open brief; acknowledge names it when the
// operator confirmed its open items.
func (m *Model) completeBrief(acknowledge string) tea.Cmd {
	svc, loopID := m.svc, m.loopID
	m.mode, m.brief = modeQueue, nil
	return func() tea.Msg {
		info := "brief completed"
		err := svc.CompleteBrief(context.Background(), loopID, acknowledge)
		if err != nil {
			info = ""
		}
		return ActionDoneMsg{Info: info, Err: err}
	}
}

func (m *Model) removeBrief(loopID string) tea.Cmd {
	svc := m.svc
	m.mode, m.brief = modeQueue, nil
	return func() tea.Msg {
		n, err := svc.RemoveBriefs(context.Background(), []string{loopID})
		info := "brief removed from the queue"
		switch {
		case err != nil:
			info = ""
		case n == 0:
			info = "the review loop waits on the brief's items: it stays in the queue"
		}
		return ActionDoneMsg{Info: info, Err: err}
	}
}

// briefLines are a brief as the TUI lists it: a heading with how many items
// need the operator, then each item not resolved (its kind, title and why),
// or that nothing needs them. None without a brief. The web UI is where
// items are acted on.
func briefLines(brief *service.ReviewBriefView) []string {
	if brief == nil {
		return nil
	}
	switch brief.State {
	case service.BriefCollecting, service.BriefBriefing:
		return []string{"BRIEF  the briefer is writing it"}
	case service.BriefFailed:
		return []string{"BRIEF  could not be written: " + brief.Reason}
	case service.BriefStale:
		return []string{"BRIEF  pushed to since it was written; a new one follows the review"}
	}
	if brief.Count == 0 {
		return []string{"BRIEF  nothing needs you"}
	}
	word := "things need you"
	if brief.Count == 1 {
		word = "thing needs you"
	}
	lines := []string{fmt.Sprintf("BRIEF  %d %s · act on them in the web UI", brief.Count, word)}
	for _, item := range brief.Items {
		if item.Change == service.BriefChangeResolved {
			continue
		}
		mark := "•"
		if item.Outcome != "" {
			mark = "✓"
		}
		lines = append(lines, fmt.Sprintf("%s %s: %s — %s", mark, item.KindLabel, item.Title, item.WhyHuman))
	}
	return lines
}

// BriefEntryLines are the open brief entry's lines (BriefLines of a tour's
// brief, for a brief opened from the queue).
func (m Model) BriefEntryLines() []string {
	if m.brief == nil {
		return nil
	}
	return briefLines(m.brief.Brief)
}

func renderBriefLines(lines []string, width int) string {
	if len(lines) == 0 {
		return ""
	}
	titleStyle := lipgloss.NewStyle().Foreground(theme.AccentPurple).Bold(true)
	dimStyle := lipgloss.NewStyle().Foreground(theme.TextSecondary)
	out := []string{titleStyle.Render(truncate(lines[0], width-4))}
	for _, line := range lines[1:] {
		out = append(out, dimStyle.Render(truncate(line, width-4)))
	}
	return strings.Join(out, "\n")
}

// refreshBriefViewport puts the loop's pull requests' changes in the
// viewport, each under its pull request.
func (m *Model) refreshBriefViewport() {
	m.viewport.Width = max(20, m.width-4)
	m.viewport.Height = m.paneHeight()
	titleStyle := lipgloss.NewStyle().Foreground(theme.TextPrimary).Bold(true)
	dimStyle := lipgloss.NewStyle().Foreground(theme.TextTertiary)
	var sections []string
	if m.briefDiffErr != "" {
		sections = append(sections, dimStyle.Render("Remaining changes: "+m.briefDiffErr))
	}
	for _, layer := range m.briefDiff {
		head := titleStyle.Render(fmt.Sprintf("PR #%d", layer.PR))
		if layer.Title != "" {
			head += " " + layer.Title
		}
		if layer.Head != "" {
			head += dimStyle.Render("  " + shortSHA(layer.Head))
		}
		sections = append(sections, head)
		if layer.Error != "" {
			sections = append(sections, dimStyle.Render(layer.Error))
			continue
		}
		if len(layer.Files) == 0 {
			sections = append(sections, dimStyle.Render("(no changes)"))
			continue
		}
		diff, _ := renderDiff(layer.Files, nil, m.viewport.Width)
		sections = append(sections, diff)
	}
	m.viewport.SetContent(strings.Join(sections, "\n\n"))
}

func (m Model) viewBrief() string {
	titleStyle := lipgloss.NewStyle().Foreground(theme.AccentPurple).Bold(true)
	dimStyle := lipgloss.NewStyle().Foreground(theme.TextTertiary)
	entry := m.brief
	header := titleStyle.Render("REVIEW BRIEF ") + entry.Title
	state := entry.Summary
	if entry.Brief != nil && entry.Brief.Revision > 1 {
		state += fmt.Sprintf(" · revision %d", entry.Brief.Revision)
	}
	if entry.LoopState != "" && entry.LoopState != "open" {
		state += " · loop " + entry.LoopState
	}
	if entry.QueueDone {
		state += " · out of the queue"
	}
	header += dimStyle.Render("  " + state)
	if brief := renderBriefLines(m.BriefEntryLines(), m.width); brief != "" {
		header += "\n" + brief
	}
	footer := m.renderBriefFooter()
	bodyHeight := max(4, m.height-lipgloss.Height(header)-lipgloss.Height(footer))
	m.viewport.Height = bodyHeight
	content := lipgloss.JoinVertical(lipgloss.Left, header, m.viewport.View(), footer)
	return lipgloss.NewStyle().Width(m.width).Padding(0, 1).Render(cropLines(content, m.height))
}

func (m Model) renderBriefFooter() string {
	dimStyle := lipgloss.NewStyle().Foreground(theme.TextTertiary)
	if m.confirmingDelete {
		return lipgloss.NewStyle().Foreground(theme.SyncError).Bold(true).
			Render("Remove this brief from the review queue? The brief and its loop stay. y confirm · n/esc cancel")
	}
	if m.confirmingComplete != "" {
		word := "items"
		if m.confirmingCount == 1 {
			word = "item"
		}
		return lipgloss.NewStyle().Foreground(theme.SyncError).Bold(true).
			Render(fmt.Sprintf("Acknowledge the %d open %s and complete? y confirm · n/esc cancel", m.confirmingCount, word))
	}
	line := m.hotkeyFooter(hotkey.ModeBrief)
	if m.info != "" {
		line = m.info + " · " + line
	}
	if m.err != nil {
		line = m.err.Error() + " · " + line
	}
	return dimStyle.Render(truncate(line, m.width-4))
}
