package board

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/theme"
)

// CardData holds the data needed to render a card.
type CardData struct {
	Key              string
	Title            string
	Priority         string
	IssueType        string
	Provider         string // "jira", "github", "burnlite", or "" for local
	Warning          bool
	AgentActive      bool          // true if any agent session is running for this task
	AgentState       string        // "working", "waiting", "error", or "" (idle/no agent)
	WorkingDuration  time.Duration // cumulative working time
	WaitingDuration  time.Duration // cumulative waiting time
	WorkspaceName    string        // workspace name (populated in "All" view)
	WorkspaceColor   string        // workspace color hex (populated in "All" view)
	PullRequests     []PRStateData // the task's PRs in stack order, bottom first
	SwarmStats       SwarmStats    // sub-task aggregate; zero value = no swarm
	ReviewUnreviewed int           // unreviewed review-tour steps
	ReviewReady      bool          // agent marked the tour ready for review
	HasWorktree      bool          // task has an associated worktree
	// Away is set when the task is away on a worker instance: it stays in
	// the column it left, and only the worker can change it.
	Away *service.AwayTask
	// SlotAgents are the task's running named slots (a reviewer), each a
	// chip on the strip beside the main slot's state.
	SlotAgents []service.SlotAgentSummary
	// Engram is the engram the task's running agent runs as, "" for none.
	Engram string
	// Steward is how the steward of the review loop the task's agent
	// authors stands (service.CardStewarding, CardStewardHeld,
	// CardStewardStuck), "" for none: a chip on the strip.
	Steward string
}

// AwayRefusal is what the TUI says when the person tries to change a task
// that is away on a worker: the TUI has no handoff actions, so it sends
// them to the web UI.
func AwayRefusal(taskID, worker string) string {
	return fmt.Sprintf("%s is away on %s: return or recall it from the web UI", taskID, worker)
}

// AwayWorker names the worker an away task is on.
func AwayWorker(away *service.AwayTask) string {
	if away.WorkerName != "" {
		return away.WorkerName
	}
	return away.WorkerInstanceID
}

// AwayState words the worker's state of a handoff as last heard, whatever
// state it is; "sent" when nothing was heard yet.
func AwayState(away *service.AwayTask) string {
	if away.Review != nil && away.State != "done" {
		if summary := away.Review.Summary(); summary != "" {
			return summary
		}
	}
	if away.State == "" {
		return "sent"
	}
	return strings.ReplaceAll(away.State, "_", " ")
}

// SwarmStats holds aggregate sub-task counts for a swarm parent card.
type SwarmStats struct {
	Total    int
	Done     int
	InReview int
	Building int
	Queued   int
	Rejected int
}

// HasSwarm reports whether the card is a swarm parent (has any sub-tasks).
func (s SwarmStats) HasSwarm() bool { return s.Total > 0 }

// formatDuration formats a duration as a human-readable string.
// Returns "", "<1m", "Xm", or "Xh Ym".
func formatDuration(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	totalMinutes := int(d.Minutes())
	if totalMinutes < 1 {
		return "<1m"
	}
	hours := totalMinutes / 60
	minutes := totalMinutes % 60
	if hours == 0 {
		return fmt.Sprintf("%dm", minutes)
	}
	if minutes == 0 {
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dh %dm", hours, minutes)
}

func colored(color lipgloss.Color, text string) string {
	return lipgloss.NewStyle().Foreground(color).Render(text)
}

var metaSeparator = colored(theme.TextFaint, " · ")

// agentStrip is the line at the foot of a card that reports its agent.
type agentStrip struct {
	state string // names the color and the tint; "" for a quiet strip
	mark  string
	text  string
	right string
}

// stripFor returns the strip of a card, and false for a card with nothing to
// report: no agent now and none before.
func stripFor(card CardData, icons theme.Icons) (agentStrip, bool) {
	strip, ok := mainStripFor(card, icons)
	if (len(card.SlotAgents) == 0 && card.Steward == "") || card.Away != nil {
		return strip, ok
	}
	chips := make([]string, 0, len(card.SlotAgents)+1)
	for _, slot := range card.SlotAgents {
		chips = append(chips, slot.Slot+" · "+slotStateText(slot.State))
	}
	switch card.Steward {
	case service.CardStewarding:
		chips = append(chips, "stewarding")
	case service.CardStewardHeld, service.CardStewardStuck:
		chips = append(chips, "steward · "+card.Steward)
	}
	if !ok {
		strip = agentStrip{state: "", mark: icons.AgentIdle}
	}
	if card.Steward == service.CardStewardStuck && (strip.state == "" || strip.state == "working" || strip.state == "background") {
		// A stuck steward waits on the operator (its Attention item).
		strip.state, strip.mark = "waiting", icons.AgentWaiting
	}
	if strip.text != "" {
		strip.text += "  "
	}
	strip.text += "[" + strings.Join(chips, "] [") + "]"
	return strip, true
}

// slotStateText is how a chip names a slot's agent's state.
func slotStateText(state string) string {
	switch state {
	case "working":
		return "running"
	case "waiting":
		return "needs you"
	case "":
		return "idle"
	}
	return state
}

// mainStripFor is the strip of the card's main slot.
func mainStripFor(card CardData, icons theme.Icons) (agentStrip, bool) {
	if card.Away != nil {
		// No agent runs here for an away task; its strip says where it is.
		state := ""
		if card.Away.State == "failed" {
			state = "error"
		}
		if card.Away.Review.Stuck() {
			state = "waiting"
		}
		return agentStrip{state, "↗", "away on " + AwayWorker(card.Away), AwayState(card.Away)}, true
	}
	switch card.AgentState {
	case "working":
		return agentStrip{"working", icons.AgentWorking, "running", formatDuration(card.WorkingDuration)}, true
	case "waiting":
		return agentStrip{"waiting", icons.AgentWaiting, "needs you", formatDuration(card.WaitingDuration)}, true
	case "background":
		// Its turn ended with a shell or subagent of its own still running.
		return agentStrip{"background", icons.AgentBackground, "background", formatDuration(card.WorkingDuration)}, true
	case "error":
		return agentStrip{"error", icons.Warning, "error", ""}, true
	case "mixed":
		return agentStrip{"mixed", icons.AgentMixed, "mixed", ""}, true
	}
	if card.ReviewReady {
		return agentStrip{"done", icons.AgentDone, "ready for review", ""}, true
	}
	if card.AgentActive {
		return agentStrip{"", icons.AgentIdle, "idle", formatDuration(card.WorkingDuration)}, true
	}
	return agentStrip{}, false
}

func (s agentStrip) render(width int) string {
	left := " " + colored(theme.StateColor(s.state), s.mark) + " " + colored(theme.TextPrimary, s.text)
	right := ""
	if s.right != "" {
		right = colored(theme.TextSecondary, s.right) + " "
	}
	return theme.Fill(theme.Spread(left, right, width), width, theme.StateTint(s.state))
}

// historyLine reports the time agents spent on a card that has none now.
func historyLine(card CardData, icons theme.Icons) string {
	var parts []string
	if d := formatDuration(card.WorkingDuration); d != "" {
		parts = append(parts, colored(theme.TextFaint, icons.AgentWorked+" ")+colored(theme.TextSecondary, d))
	}
	if d := formatDuration(card.WaitingDuration); d != "" {
		parts = append(parts, colored(theme.TextFaint, icons.AgentWaiting+" ")+colored(theme.TextSecondary, d))
	}
	return strings.Join(parts, metaSeparator)
}

// pullRequestParts names where a card's pull requests stand: one PR is its
// verdict ("CI failing: web"), then how many comments it has; several are
// each named by number with theirs, in stack order.
func pullRequestParts(card CardData, icons theme.Icons) []string {
	switch len(card.PullRequests) {
	case 0:
		return nil
	case 1:
		return prStateParts(card.PullRequests[0], icons)
	}
	parts := make([]string, 0, len(card.PullRequests))
	for _, pr := range card.PullRequests {
		parts = append(parts, strings.Join(append([]string{colored(theme.TextPrimary, fmt.Sprintf("#%d", pr.PRNumber))}, prStateParts(pr, icons)...), " "))
	}
	return parts
}

// prStateParts names where one pull request stands, as its verdict does.
func prStateParts(pr PRStateData, icons theme.Icons) []string {
	var parts []string
	if pr.Label != "" {
		parts = append(parts, colored(prToneColor(pr.Tone), strings.TrimSpace(prToneIcon(pr.Tone, icons)+" "+pr.Label)))
	}
	if pr.CommentCount == 1 {
		parts = append(parts, colored(theme.TextSecondary, "1 comment"))
	} else if pr.CommentCount > 1 {
		parts = append(parts, colored(theme.TextSecondary, fmt.Sprintf("%d comments", pr.CommentCount)))
	}
	return parts
}

// prToneColor is the colour of a verdict's tone.
func prToneColor(tone string) lipgloss.Color {
	switch tone {
	case "live", "done":
		return theme.Green
	case "error":
		return theme.Red
	case "needs":
		return theme.Yellow
	}
	return theme.TextSecondary
}

// prToneIcon is the glyph of a verdict's tone.
func prToneIcon(tone string, icons theme.Icons) string {
	switch tone {
	case "live", "done":
		return icons.CIPass
	case "error":
		return icons.CIFail
	case "needs":
		return icons.CIPending
	}
	return icons.PRDraft
}

// taskParts names what kind of task a card is and where it belongs.
func taskParts(card CardData) []string {
	var parts []string
	if card.IssueType != "" {
		color := theme.TextSecondary
		if strings.EqualFold(card.IssueType, "bug") {
			color = theme.Red
		}
		parts = append(parts, colored(color, strings.ToLower(card.IssueType)))
	}
	if card.WorkspaceName != "" {
		color := theme.TextSecondary
		if card.WorkspaceColor != "" {
			color = lipgloss.Color(card.WorkspaceColor)
		}
		parts = append(parts, colored(color, card.WorkspaceName))
	}
	if card.SwarmStats.HasSwarm() {
		parts = append(parts, colored(theme.Accent, fmt.Sprintf("%d/%d ◊", card.SwarmStats.Done, card.SwarmStats.Total)))
	}
	if card.ReviewUnreviewed > 0 {
		parts = append(parts, colored(theme.Yellow, fmt.Sprintf("⏵%d", card.ReviewUnreviewed)))
	}
	return parts
}

// sourceLabel says where a task comes from.
func sourceLabel(card CardData, icons theme.Icons) string {
	if card.Provider == "" {
		return colored(theme.TextFaint, "local")
	}
	if icon := icons.Provider(card.Provider); icon != "" {
		return colored(theme.TextSecondary, icon+" "+card.Provider)
	}
	return colored(theme.TextSecondary, card.Provider)
}

// priorityMark is the sign a card opens with: an arrow in the priority's
// color, or a faint dot for a task with none.
func priorityMark(priority string) string {
	switch priority {
	case "High", "Highest", "Medium":
		return colored(theme.PriorityColor(priority), "▲")
	case "Low", "Lowest":
		return colored(theme.PriorityColor(priority), "▼")
	default:
		return colored(theme.TextFaint, "·")
	}
}

// RenderCard renders one card as a block exactly width columns wide.
//
// The first and the last line of the block are the card's frame. They are
// drawn only for the selected card and are blank otherwise, so a card takes
// the same room either way; a column lays the last line of one card over the
// first line of the next.
func RenderCard(card CardData, width int, selected bool, column string, icons theme.Icons) string {
	// One column at each side for the frame, and one inside it as padding.
	fill := width - 2
	if fill < 6 {
		fill = 6
	}
	text := fill - 2
	done := strings.EqualFold(column, "Done")

	key := priorityMark(card.Priority) + " " + colored(theme.TextSecondary, card.Key)
	if card.HasWorktree {
		key += " " + colored(theme.Accent, icons.Worktree)
	}
	if card.Warning {
		key += " " + lipgloss.NewStyle().Foreground(theme.Red).Bold(true).Render(icons.Warning)
	}
	keyLine := theme.Spread(key, sourceLabel(card, icons), text)

	titleStyle := lipgloss.NewStyle().Foreground(theme.TextPrimary).Bold(true)
	if done {
		titleStyle = lipgloss.NewStyle().Foreground(theme.TextSecondary).Strikethrough(true)
	}
	titleLine := titleStyle.Render(truncateTitle(card.Title, text))

	// What the task is and the state of its pull request share a line when
	// both fit; otherwise the pull request has the next line to itself.
	lines := []string{keyLine, titleLine}
	task, pr := taskParts(card), pullRequestParts(card, icons)
	if joined := strings.Join(append(append([]string{}, task...), pr...), metaSeparator); lipgloss.Width(joined) <= text || len(task) == 0 || len(pr) == 0 {
		lines = append(lines, joined)
	} else {
		lines = append(lines, strings.Join(task, metaSeparator), strings.Join(pr, metaSeparator))
	}

	bg := theme.Card
	if selected {
		bg = theme.CardActive
	}
	rows := make([]string, 0, len(lines)+1)
	for _, line := range lines {
		rows = append(rows, theme.Fill(" "+line, fill, bg))
	}
	if strip, ok := stripFor(card, icons); ok {
		rows = append(rows, strip.render(fill))
	} else if history := historyLine(card, icons); history != "" {
		rows = append(rows, theme.Fill(" "+history, fill, bg))
	}

	if !selected {
		blank := strings.Repeat(" ", fill+2)
		out := make([]string, 0, len(rows)+2)
		out = append(out, blank)
		for _, row := range rows {
			out = append(out, " "+row+" ")
		}
		return strings.Join(append(out, blank), "\n")
	}

	frame := lipgloss.NewStyle().Foreground(theme.Accent)
	side := frame.Render("│")
	out := make([]string, 0, len(rows)+2)
	out = append(out, frame.Render("╭"+strings.Repeat("─", fill)+"╮"))
	for _, row := range rows {
		out = append(out, side+row+side)
	}
	return strings.Join(append(out, frame.Render("╰"+strings.Repeat("─", fill)+"╯")), "\n")
}

// truncateTitle cuts a title to maxWidth columns, ending it with an ellipsis
// when something was cut.
func truncateTitle(s string, maxWidth int) string {
	if maxWidth < 1 {
		return ""
	}
	return ansi.Truncate(s, maxWidth, "…")
}
