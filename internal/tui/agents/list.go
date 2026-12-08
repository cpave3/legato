package agents

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/board"
	"github.com/cpave3/legato/internal/tui/theme"
)

// section is one group of the agent list: what its agents are doing, in the
// order the list shows them.
type section int

const (
	sectionNeedsYou section = iota
	// sectionYourTurn is under Needs you: idle, its work not finished.
	sectionYourTurn
	sectionInterrupted
	sectionWorking
	sectionFinished
	sectionEnded
)

var sectionLabels = map[section]string{
	sectionNeedsYou:    "NEEDS YOU",
	sectionYourTurn:    "YOUR TURN",
	sectionInterrupted: "INTERRUPTED",
	sectionWorking:     "WORKING",
	sectionFinished:    "FINISHED",
	sectionEnded:       "ENDED",
}

var sectionColors = map[section]lipgloss.Color{
	sectionNeedsYou:    theme.Amber,
	sectionYourTurn:    theme.Amber,
	sectionInterrupted: theme.Amber,
	sectionWorking:     theme.Green,
	sectionFinished:    theme.Cyan,
	sectionEnded:       theme.TextSecondary,
}

// sectionOf places an agent in the list, by the glance every surface
// shares (service.Glance): an interrupted or ended agent apart.
func sectionOf(a service.AgentSession) section {
	switch {
	case a.Status == statusInterrupted:
		return sectionInterrupted
	case a.Status == "dead":
		return sectionEnded
	}
	switch a.Glance() {
	case service.GlanceNeedsYou:
		return sectionNeedsYou
	case service.GlanceWorking:
		return sectionWorking
	case service.GlanceFinished:
		return sectionFinished
	case service.GlanceYourTurn:
		return sectionYourTurn
	default:
		return sectionEnded
	}
}

// stageGlyphs are the stages' signs: a circle filled a quarter more at
// each stage.
var stageGlyphs = map[string]string{
	"exploring":    "○",
	"planning":     "◔",
	"implementing": "◑",
	"reviewing":    "◕",
	"finished":     "●",
}

// stageLine is an agent's stage with its glyph and why ("◑ implementing ·
// 6 files changed"), "" for an agent with no stage.
func stageLine(a service.AgentSession) string {
	glyph, ok := stageGlyphs[a.Stage]
	if !ok {
		return ""
	}
	line := glyph + " " + a.Stage
	if a.StageReason != "" {
		line += " · " + a.StageReason
	}
	return line
}

// workLine is the state of the agent's work item, beside its own, cut to
// width: "◆ Needs you · Asks you: Which key?". "" for an agent with
// none.
func (m Model) workLine(a service.AgentSession, width int) string {
	work := m.work[a.ExecutionID]
	if work == nil || work.Lane == "" {
		return ""
	}
	look := board.WorkLook(work, m.icons)
	return colored(theme.StateColor(look.State), look.Mark) + " " + colored(theme.TextSecondary, truncateID(board.WorkLine(work), width-2))
}

// workWords is the state of the agent's work item in words, none without one.
func (m Model) workWords(a service.AgentSession) []string {
	work := m.work[a.ExecutionID]
	if work == nil || work.Lane == "" {
		return nil
	}
	if work.LastKnown() {
		return []string{"Last known", work.StateWords()}
	}
	return []string{work.StateWords()}
}

// stateOf names what an agent is doing, in the theme's words.
func stateOf(a service.AgentSession) string {
	if a.Status == "dead" || a.Status == statusInterrupted {
		return a.Status
	}
	switch a.WaitingOnReeve() {
	case service.ReeveWaitOpen:
		return stateReeve
	case service.ReeveWaitUnanswered:
		return stateReeveUnanswered
	}
	// An agent with open operator items needs the operator, whatever its
	// agent tool says it does.
	return a.ShownActivity()
}

// An agent's wait on the Reeve, as a state of the list (LEG-613).
const (
	stateReeve           = "reeve"
	stateReeveUnanswered = "reeve_unanswered"
)

// stateWord is how a state is written out.
func stateWord(state string) string {
	switch state {
	case "working":
		return "running"
	case "waiting":
		return "needs you"
	case "background":
		return "background"
	case "error":
		return "error"
	case "dead":
		return "ended"
	case statusInterrupted:
		return "interrupted"
	case stateReeve:
		return "waiting on the Reeve"
	case stateReeveUnanswered:
		return "waiting on the Reeve"
	default:
		return "idle"
	}
}

// stateWord is how a state is written out in this list: a wait on the
// Reeve names this instance's Reeve, as the list gives it.
func (m Model) stateWord(state string) string {
	switch state {
	case stateReeve, stateReeveUnanswered:
		// Unanswered, it is listed under Needs you with the operator's
		// mark; the words still say what it waits on (LEG-623).
		return "waiting on " + m.ReeveName().Mid()
	}
	return stateWord(state)
}

func colored(color lipgloss.Color, text string) string {
	return lipgloss.NewStyle().Foreground(color).Render(text)
}

// stateMark is the sign an agent is listed with.
func (m Model) stateMark(a service.AgentSession) string {
	switch stateOf(a) {
	case "working":
		return theme.Spinner(m.spinner)
	case "waiting":
		return m.icons.AgentWaiting
	case "background":
		return m.icons.AgentBackground
	case "error":
		return m.icons.Warning
	case "dead":
		return m.icons.CIFail
	case statusInterrupted:
		return m.icons.Warning
	case stateReeve:
		return "◈"
	case stateReeveUnanswered:
		return m.icons.AgentWaiting
	default:
		return m.icons.AgentIdle
	}
}

// kindLabel names the tool an agent runs, and the engram it runs as:
// claude · hestia.
func kindLabel(a service.AgentSession) string {
	if a.Engram != "" {
		return toolLabel(a) + " · " + a.Engram
	}
	return toolLabel(a)
}

func toolLabel(a service.AgentSession) string {
	switch {
	case a.AgentKind == "claude-code":
		return "claude"
	case a.AgentKind != "":
		return a.AgentKind
	case a.Command != "":
		return a.Command
	default:
		return "shell"
	}
}

// evalTag marks an eval's agent (a trial's, a judge's) in the list, its
// header and its tile, as the web UI's agent lists do (LEG-923).
const evalTag = "Eval"

// unsandboxed is true when the sandbox is on and this agent runs outside it.
// With the sandbox off every agent runs outside it, so none is marked.
func (m Model) unsandboxed(a service.AgentSession) bool {
	return m.sandbox && !a.Sandboxed
}

// unsandboxedTag is the word that marks an agent outside the sandbox, in the
// color of what needs the person, as the web UI marks it. The list, where
// room is short, uses the icon instead.
func unsandboxedTag() string {
	return colored(theme.Amber, "unsandboxed")
}

// stateDuration is the time that goes with an agent's state: how long it
// has waited when it waits, how long it has worked otherwise.
func (m Model) stateDuration(a service.AgentSession) string {
	if a.WaitingOnReeve() != "" && a.ReeveWaitSince != nil {
		return formatDuration(time.Since(*a.ReeveWaitSince))
	}
	if a.Activity == "waiting" {
		return formatDuration(m.durations[a.TaskID].Waiting)
	}
	return formatDuration(m.durations[a.TaskID].Working)
}

func countOf(count int, one, many string) string {
	if count == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", count, many)
}

// View renders the agent view: the list of agents on the left and the
// selected agent's terminal beside it. When the selected agent is a swarm
// worker, a third panel says what it was asked to do.
func (m Model) View() string {
	if m.width == 0 || m.height == 0 {
		return ""
	}
	if m.layout == LayoutGrid {
		return m.renderEnsemble()
	}

	sidebar := m.renderSidebar()
	rest := m.terminalWidth()

	a := m.SelectedAgent()
	if a != nil && a.ParentTaskID != "" && a.Role != "conductor" && m.showWorkerDetails && rest >= 60 {
		// The terminal has six tenths of what the list leaves.
		termWidth := rest * 6 / 10
		return lipgloss.JoinHorizontal(lipgloss.Top, sidebar, m.renderMain(termWidth), m.renderWorkerDetailsPanel(rest-termWidth))
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, sidebar, m.renderMain(rest))
}

// renderSidebar renders the agent list: the brand and the count, the agents
// under what they are doing, and at the foot the status it was given.
func (m Model) renderSidebar() string {
	width := SidebarWidthFor(m.width)
	inner := width - 1 // the edge
	text := inner - 4  // two columns of margin at each side

	head := []string{"", "  " + theme.Spread(theme.Brand(), colored(theme.TextSecondary, countOf(len(m.agents), "agent", "agents")), text)}
	if m.stageFilter != "" {
		// A filter says so, and never hides what needs the operator.
		head = append(head, "  "+colored(theme.Accent, truncateID(stageGlyphs[m.stageFilter]+" stage: "+m.stageFilter+" · f for the next", text)))
		if n := m.needsYouOutside(); n > 0 {
			head = append(head, "  "+colored(theme.Amber, truncateID(fmt.Sprintf("◆ %s outside this filter", countOf(n, "needs you", "need you")), text)))
		}
	}
	head = append(head, "")
	var foot []string
	for _, r := range m.subscriptionRows() {
		foot = append(foot, "  "+theme.Spread(colored(theme.TextSecondary, r.label), colored(r.color, r.value), text))
	}
	if m.usage != nil {
		// The total, and under it the two parts it is made of.
		row := func(label string, tokens int64, labelColor, valueColor lipgloss.Color) {
			foot = append(foot, "  "+theme.Spread(colored(labelColor, label), colored(valueColor, formatTokens(tokens)), text))
		}
		row("tokens today", m.usage.TokensToday, theme.TextSecondary, theme.TextPrimary)
		if m.usage.hasParts() {
			row("  ↑ in", m.usage.InputToday, theme.TextFaint, theme.TextSecondary)
			row("  ↓ out", m.usage.OutputToday, theme.TextFaint, theme.TextSecondary)
		}
	}
	if m.syncLabel != "" || m.webLabel != "" {
		foot = append(foot, "  "+theme.Spread(m.syncLabel, colored(theme.TextSecondary, m.webLabel), text))
	}
	if len(foot) > 0 {
		foot = append(append([]string{""}, foot...), "")
	}
	listHeight := m.height - len(head) - len(foot)
	if listHeight < 1 {
		listHeight = 1
	}

	var list []string
	if len(m.agents) == 0 && m.stageFilter != "" {
		list = []string{"  " + colored(theme.TextSecondary, "No agents are "+m.stageFilter), "", "  " + colored(theme.TextFaint, "Press f for the next stage")}
	} else if len(m.agents) == 0 {
		list = []string{
			"  " + colored(theme.TextSecondary, "No agents"),
			"",
			"  " + colored(theme.TextFaint, "Press s to spawn"),
			"  " + colored(theme.TextFaint, "an agent session"),
		}
	} else {
		entries, selectedStart, selectedHeight := m.sidebarEntries(inner)
		list = windowAround(entries, selectedStart, selectedHeight, listHeight)
	}
	for len(list) < listHeight {
		list = append(list, "")
	}

	lines := append(append(head, list[:listHeight]...), foot...)
	edge := colored(theme.Border, "│")
	for i, line := range lines {
		lines[i] = theme.Fill(line, inner, theme.Surface) + edge
	}
	return theme.Canvas(strings.Join(lines, "\n"), width, m.height, theme.Surface)
}

// windowAround returns height lines of lines that hold the selected entry,
// which starts at start and is size lines tall, near their middle.
func windowAround(lines []string, start, size, height int) []string {
	if len(lines) <= height {
		return lines
	}
	offset := start - (height-size)/2
	if offset > len(lines)-height {
		offset = len(lines) - height
	}
	if offset < 0 {
		offset = 0
	}
	return lines[offset : offset+height]
}

// sidebarEntries renders the agents under their sections as lines width
// columns wide. It also says where the selected agent's lines are.
func (m Model) sidebarEntries(width int) (lines []string, selectedStart, selectedHeight int) {
	counts := map[section]int{}
	for _, a := range m.agents {
		if !a.Reeve {
			counts[sectionOf(a)]++
		}
	}

	current := section(-1)
	for i, a := range m.agents {
		// The Reeve is pinned on the first row, above the groups.
		if s := sectionOf(a); !a.Reeve && s != current {
			if len(lines) > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, "  "+colored(sectionColors[s], fmt.Sprintf("%s · %d", sectionLabels[s], counts[s])))
			current = s
		}
		entry := m.renderSidebarEntry(a, i == m.selected, width)
		if i == m.selected {
			selectedStart, selectedHeight = len(lines), len(entry)
		}
		lines = append(lines, entry...)
	}
	return lines, selectedStart, selectedHeight
}

// renderSidebarEntry renders one agent of the list: its state and its ID
// (with an icon when it runs outside the sandbox) and the time that goes with
// the state, then the tool it runs and its task with its recent activity. A
// swarm worker and a grouped agent add where they belong.
func (m Model) renderSidebarEntry(a service.AgentSession, selected bool, width int) []string {
	text := width - 4 // two columns of margin at each side
	quiet := sectionOf(a) == sectionYourTurn || sectionOf(a) == sectionEnded

	var note string
	switch state := stateOf(a); {
	case state == "dead" || state == "error":
		note = colored(theme.Red, m.stateWord(state))
	case state == "waiting":
		note = colored(theme.Amber, m.stateDuration(a))
	case quiet:
		note = colored(theme.TextFaint, m.stateDuration(a))
	default:
		note = colored(theme.TextSecondary, m.stateDuration(a))
	}

	// Beside the ID: the mark of an agent outside the sandbox, or of one
	// whose containers may use the host network, then the bell of one that
	// notifies.
	marks := ""
	if m.unsandboxed(a) {
		marks += " " + colored(theme.Amber, m.icons.Unsandboxed)
	}
	if a.DockerHostNetwork {
		marks += " " + colored(theme.Amber, m.icons.HostNetwork)
	}
	if m.ntfyConfigured && m.notifyStates[a.TaskID] {
		marks += " " + colored(theme.Accent, "🔔")
	}
	idWidth := text - 2 - lipgloss.Width(marks) - lipgloss.Width(note) - 1
	name := a.TaskID
	if a.Reeve {
		name = service.ReeveName(a.ReeveName).Label()
	}
	id := lipgloss.NewStyle().Foreground(theme.TextPrimary).Bold(selected).Render(truncateID(name, idWidth))
	first := theme.Spread(colored(theme.StateColor(stateOf(a)), m.stateMark(a))+" "+id+marks, note, text)

	parts := []string{kindLabel(a)}
	if a.Eval {
		parts = append(parts, evalTag)
	}
	if a.ParentTaskID != "" && a.Role != "" {
		parts = append(parts, a.Role)
	}
	if a.Title != "" {
		parts = append(parts, a.Title)
	}
	detailColor := theme.TextSecondary
	if quiet {
		detailColor = theme.TextFaint
	}
	activity := m.timelineBar(a.TaskID)
	detailWidth := text - 2
	if activity != "" {
		detailWidth -= lipgloss.Width(activity) + 1
	}
	detail := colored(detailColor, truncateID(strings.Join(parts, " · "), detailWidth))
	lines := []string{first, "  " + theme.Spread(detail, activity, text-2)}
	if stage := stageLine(a); stage != "" {
		stageColor := theme.TextSecondary
		if a.Stage == "finished" {
			stageColor = theme.Cyan
		}
		lines = append(lines, "  "+colored(stageColor, truncateID(stage, text-2)))
	}

	if work := m.workLine(a, text-2); work != "" {
		lines = append(lines, "  "+work)
	}

	switch {
	case a.ParentTaskID != "" && a.Role != "conductor":
		lines = append(lines, "  "+colored(theme.Accent, "↳")+" "+colored(theme.TextFaint, truncateID("swarm "+a.ParentTaskID, text-4)))
	case a.ParentTaskID == "" && a.Group != "":
		lines = append(lines, "  "+colored(groupColor(a.Group), truncateID("● "+a.Group, text-2)))
	}

	// The selected agent is marked down its left side and lifted off the
	// panel.
	lead, bg := "  ", theme.Surface
	if a.Reeve {
		// The Reeve's violet wash.
		bg = theme.TintViolet
	}
	if selected {
		lead, bg = colored(theme.Accent, "▌")+" ", theme.CardActive
		if a.Reeve {
			bg = theme.TintVioletActive
		}
	}
	for i, line := range lines {
		lines[i] = theme.Fill(lead+line, width, bg)
	}
	return lines
}

// unsandboxedLine is a line that starts with the mark of an agent outside
// the sandbox and goes on with words joined by " · ", cut to width.
func unsandboxedLine(words []string, color lipgloss.Color, width int) string {
	const sep = " · "
	head := unsandboxedTag()
	room := width - lipgloss.Width(head) - lipgloss.Width(sep)
	if room < 0 {
		// Too narrow for the mark to keep its color: the words as they fit.
		return colored(color, truncateID(strings.Join(append([]string{"unsandboxed"}, words...), sep), width))
	}
	if len(words) == 0 || room < 1 {
		return head
	}
	return head + colored(color, sep+truncateID(strings.Join(words, sep), room))
}

// timelineBar draws an agent's recent activity, one cell for each stretch of
// time: filled in the color of what it did, hollow where it did nothing.
func (m Model) timelineBar(taskID string) string {
	var bar strings.Builder
	for _, state := range m.timelines[taskID] {
		switch state {
		case "working", "waiting", "error", "background":
			bar.WriteString(colored(theme.StateColor(state), "▰"))
		default:
			bar.WriteString(colored(theme.TextFaint, "▱"))
		}
	}
	return bar.String()
}

// renderMain renders the selected agent: who it is, what its terminal shows,
// which other agent needs the person, and how to talk to it.
func (m Model) renderMain(width int) string {
	header := m.renderHeader(width)
	if bar := m.renderShownBar(width); bar != "" {
		header += "\n" + bar
	}

	var footer []string
	if m.recording || m.transcribing {
		footer = append(footer, m.renderVoiceBar(width, 2))
	}
	if banner := m.renderBanner(width); banner != "" {
		footer = append(footer, banner)
	}
	footer = append(footer, m.renderPrompt(width))
	foot := strings.Join(footer, "\n")

	termHeight := m.height - lipgloss.Height(header) - lipgloss.Height(foot)
	if termHeight < 1 {
		return theme.Canvas(header+"\n"+foot, width, m.height, theme.Background)
	}
	terminal := theme.Canvas(m.renderTerminal(width, termHeight), width, termHeight, theme.Background)
	return theme.Canvas(header+"\n"+terminal+"\n"+foot, width, m.height, theme.Background)
}

// headerDetail is what the header adds after an agent's state: what a
// background agent waits on, or the gate a working agent's held Stop waits
// on ("checking codeeval"; docs/ai/managed-hooks.md § The stop hold).
func headerDetail(a service.AgentSession) string {
	switch stateOf(a) {
	case "background":
		return backgroundSummary(a.BackgroundJobs)
	case "working":
		return a.HookGate
	}
	return ""
}

// renderHeader renders the line over the terminal and its rule: the agent,
// the tool it runs, whether it runs outside the sandbox, and its task, and at
// the far end what it is doing.
func (m Model) renderHeader(width int) string {
	rule := colored(theme.Border, strings.Repeat("─", width))
	a := m.SelectedAgent()
	inner := width - 4
	if a == nil || inner < 1 {
		return "\n" + rule
	}

	state := stateOf(*a)
	status := colored(theme.StateColor(state), m.stateWord(state))
	if state == "" {
		status = colored(theme.TextSecondary, m.stateWord(state))
	}
	if duration := m.stateDuration(*a); duration != "" && state != "dead" && state != "error" {
		status += " " + colored(theme.TextSecondary, duration)
	}
	if detail := headerDetail(*a); detail != "" {
		status += colored(theme.TextSecondary, " · "+truncateID(detail, 40))
	}

	step := " " + colored(theme.TextFaint, "›") + " "
	trail := lipgloss.NewStyle().Foreground(theme.TextPrimary).Bold(true).Render(a.TaskID) +
		step + colored(theme.TextSecondary, kindLabel(*a))
	if a.Eval {
		trail += step + colored(theme.Accent, evalTag)
	}
	if m.unsandboxed(*a) {
		trail += step + unsandboxedTag()
	}
	if a.DockerHostNetwork {
		trail += step + colored(theme.Amber, "host network")
	}
	if a.Title != "" {
		room := inner - lipgloss.Width(trail) - lipgloss.Width(step) - lipgloss.Width(status) - 2
		if room >= 4 {
			trail += step + colored(theme.TextSecondary, truncateID(a.Title, room))
		}
	}
	return "  " + theme.Spread(trail, status, inner) + "\n" + rule
}

// renderBanner renders the notice that an agent other than the selected one
// needs the person, or "" when none does.
func (m Model) renderBanner(width int) string {
	var waiting []service.AgentSession
	for i, a := range m.agents {
		if i != m.selected && sectionOf(a) == sectionNeedsYou {
			waiting = append(waiting, a)
		}
	}
	inner := width - 4
	if len(waiting) == 0 || inner < 20 {
		return ""
	}

	first := waiting[0]
	state := stateOf(first)
	what := m.stateWord(state)
	if state == "error" {
		what = "stopped on an error"
	}
	hint := colored(theme.Amber, "w") + colored(theme.TextSecondary, " jump")
	if more := len(waiting) - 1; more > 0 {
		hint = colored(theme.TextSecondary, fmt.Sprintf("%d more · ", more)) + hint
	}

	notice := colored(theme.StateColor(state), m.stateMark(first)+" "+first.TaskID) + " " + colored(theme.TextPrimary, what)
	if first.Title != "" {
		room := inner - 4 - lipgloss.Width(notice) - lipgloss.Width(hint) - 3
		if room >= 4 {
			notice += colored(theme.TextSecondary, " · "+truncateID(first.Title, room))
		}
	}
	return "  " + theme.Fill(" "+theme.Spread(notice, hint, inner-2)+" ", inner, theme.StateTint(state))
}

// renderPrompt renders the foot of the main panel: a rule, and how to talk
// to the selected agent.
func (m Model) renderPrompt(width int) string {
	inner := width - 4
	if inner < 1 {
		return ""
	}
	hint := "s spawns an agent"
	if a := m.SelectedAgent(); a != nil {
		switch {
		case a.Status == "dead":
			hint = "this session has ended · X removes it"
		default:
			hint = "↵ attaches to " + a.TaskID + " · m sends a macro"
			if m.voiceEnabled {
				hint += " · v dictates"
			}
		}
	}
	rule := colored(theme.Border, strings.Repeat("─", inner))
	return "  " + rule + "\n  " + colored(theme.Accent, "›") + " " + colored(theme.TextFaint, truncateID(hint, inner-2))
}

// renderWorkerDetailsPanel renders the selected swarm worker's role, scope,
// and instructions, so its purpose can be read beside its terminal.
func (m Model) renderWorkerDetailsPanel(width int) string {
	a := m.SelectedAgent()
	if a == nil || a.ParentTaskID == "" || width < 8 {
		return ""
	}
	inner := width - 5 // the edge, then two columns of margin at each side

	wrap := func(color lipgloss.Color, text string) []string {
		return strings.Split(lipgloss.NewStyle().Foreground(color).Width(inner).Render(text), "\n")
	}
	lines := []string{"", theme.SectionLabel.Render("WORKER"), ""}
	if a.Title != "" {
		lines = append(lines, wrap(theme.TextPrimary, a.Title)...)
		lines = append(lines, "")
	}
	if a.Role != "" && a.Role != "conductor" {
		lines = append(lines, theme.Spread(colored(theme.TextSecondary, "role"), colored(theme.TextPrimary, a.Role), inner))
	}
	if a.SubtaskID != "" {
		lines = append(lines, theme.Spread(colored(theme.TextSecondary, "subtask"), colored(theme.TextPrimary, a.SubtaskID), inner))
	}
	if len(a.Scope) > 0 {
		lines = append(lines, "", theme.SectionLabel.Render("SCOPE"))
		for _, glob := range a.Scope {
			lines = append(lines, wrap(theme.TextSecondary, glob)...)
		}
	}
	if instructions := firstNonEmpty(a.Prompt, a.Description); instructions != "" {
		lines = append(lines, "", theme.SectionLabel.Render("INSTRUCTIONS"))
		lines = append(lines, wrap(theme.TextSecondary, instructions)...)
	}

	edge := colored(theme.Border, "│")
	for i, line := range lines {
		lines[i] = edge + "  " + line
	}
	for len(lines) < m.height {
		lines = append(lines, edge)
	}
	return theme.Canvas(strings.Join(lines, "\n"), width, m.height, theme.Surface)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// backgroundSummary says what an agent in the background waits on: the one
// job by kind and label; else its subagents (at any depth) by what they do,
// working or waiting on work of their own, and how many other jobs run; ""
// for none.
func backgroundSummary(jobs []service.BackgroundJob) string {
	switch len(jobs) {
	case 0:
		return ""
	case 1:
		return jobs[0].Kind + ": " + jobs[0].Label
	}
	working, waiting, other := 0, 0, 0
	for _, job := range jobs {
		switch {
		case job.Kind != "subagent":
			other++
		case job.State == "background":
			waiting++
		default:
			working++
		}
	}
	if working+waiting == 0 {
		return fmt.Sprintf("%d jobs", len(jobs))
	}
	var parts []string
	if working > 0 {
		parts = append(parts, plural(working, "sub-agent")+" working")
	} else {
		parts = append(parts, plural(waiting, "sub-agent")+" waiting")
	}
	if other > 0 {
		parts = append(parts, plural(other, "job"))
	}
	return strings.Join(parts, " · ")
}
