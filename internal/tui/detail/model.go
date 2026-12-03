package detail

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/lipgloss"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/board"
	"github.com/cpave3/legato/internal/tui/clipboard"
	"github.com/cpave3/legato/internal/tui/hotkey"
	"github.com/cpave3/legato/internal/tui/theme"
)

// Messages

// CardLoadedMsg carries the loaded card detail.
type CardLoadedMsg struct {
	Card *service.CardDetail
	Err  error
}

// FeedbackMsg displays a temporary message in the status bar.
type FeedbackMsg struct {
	Text string
}

// ClearFeedbackMsg clears the feedback message.
type ClearFeedbackMsg struct{}

// BackToBoard signals the app to return to the board view.
type BackToBoard struct{}

// OpenMoveOverlay signals the app to open the move overlay for this ticket.
type OpenMoveOverlay struct {
	TaskID string
}

// OpenMoveWorkspaceOverlay signals the app to open workspace assignment for this task.
type OpenMoveWorkspaceOverlay struct {
	TaskID string
}

// OpenDeleteOverlay signals the app to open the delete confirmation for this task.
type OpenDeleteOverlay struct {
	TaskID string
}

// OpenTitleEditOverlay signals the app to open the title edit overlay.
type OpenTitleEditOverlay struct {
	TaskID string
	Title  string
}

// TitleUpdatedMsg signals that the title was updated (sent by app after overlay confirms).
type TitleUpdatedMsg struct {
	Title string
}

// SwarmNextStepMsg signals the app to advance a swarm parent to its next step.
// Emitted by the detail view when the user presses the advance keybinding.
type SwarmNextStepMsg struct {
	TaskID string
}

// OpenURLPickerMsg signals the app to show a URL picker overlay.
type OpenURLPickerMsg struct {
	// Provider is the provider ProviderURL belongs to ("jira", "burnlite").
	Provider    string
	ProviderURL string
	PRURL       string
}

// DescriptionEditedMsg carries the result of editing a description in an external editor.
type DescriptionEditedMsg struct {
	Content string
	Err     error
}

// Model is the detail view Bubbletea model.
type Model struct {
	card       *service.CardDetail
	taskID     string
	svc        service.BoardService
	clip       *clipboard.Clipboard
	editor     string
	viewport   viewport.Model
	width      int
	height     int
	loading    bool
	feedback   string
	headerStr  string
	subtasks   []service.SwarmSubtaskInfo
	subtaskIdx int
	// away is the handoff of a task that is away on a worker: the view
	// says where it is and refuses to change it.
	away *service.AwayTask
	// work is the state of the task's work, nil for none.
	work *service.CardWork
	// designs are the task's designs, each with its web link when the web
	// UI's address is known. The TUI lists them; their canvas is the web
	// UI's (LEG-768).
	designs []designLine
}

type designLine struct {
	text, link string
}

// SetDesigns lists the task's designs, newest first. webURL is where the
// web UI is served, "" for none: then no link is given.
func (m *Model) SetDesigns(designs []service.DesignListItem, webURL string) {
	m.designs = nil
	for _, d := range designs {
		line := designLine{text: fmt.Sprintf("%s · %s · revision %d", d.Name, strings.ReplaceAll(d.Status, "_", " "), d.Revision)}
		if d.OpenComments > 0 {
			line.text += fmt.Sprintf(" · %d open comments", d.OpenComments)
		}
		if webURL != "" {
			line.link = strings.TrimRight(webURL, "/") + "/designs/" + d.DesignID
		}
		m.designs = append(m.designs, line)
	}
	m.renderContent()
}

// SetWork sets the state of the task's work, nil for none.
func (m *Model) SetWork(work *service.CardWork) { m.work = work }

// workText is the state of the task's work, and what the operator can do; ""
// for none.
func (m Model) workText() (state, verb string) {
	if m.work == nil || m.work.Lane == "" {
		return "", ""
	}
	return board.WorkLine(m.work), board.WorkVerb(m.work)
}

// SetAway marks the task as away on a worker, or not when away is nil.
func (m *Model) SetAway(away *service.AwayTask) {
	m.away = away
	m.renderContent()
}

// refuseAway says, in the view's bar, that an away task cannot be changed
// here, and reports whether the task is away.
func (m *Model) refuseAway() bool {
	if m.away == nil || m.card == nil {
		return false
	}
	m.feedback = board.AwayRefusal(m.card.ID, board.AwayWorker(m.away))
	return true
}

// SetSubtasks attaches swarm sub-task info to the detail view (read-only render).
func (m *Model) SetSubtasks(subs []service.SwarmSubtaskInfo) {
	m.subtasks = subs
	if m.subtaskIdx >= len(subs) {
		m.subtaskIdx = 0
	}
	m.renderContent()
}

// Card returns the loaded card, or nil if still loading.
func (m Model) Card() *service.CardDetail {
	return m.card
}

// New creates a detail model with card data already available.
func New(card *service.CardDetail, svc service.BoardService, clip *clipboard.Clipboard, editor string) Model {
	m := Model{
		card:    card,
		svc:     svc,
		clip:    clip,
		editor:  editor,
		loading: card == nil,
	}
	if card != nil {
		m.taskID = card.ID
	}
	return m
}

// NewLoading creates a detail model that will fetch data.
func NewLoading(taskID string, svc service.BoardService, clip *clipboard.Clipboard, editor string) Model {
	return Model{
		taskID:  taskID,
		svc:     svc,
		clip:    clip,
		editor:  editor,
		loading: true,
	}
}

// Init returns the initial command.
func (m Model) Init() tea.Cmd {
	if m.loading && m.svc != nil {
		return m.fetchCard()
	}
	return nil
}

func (m Model) fetchCard() tea.Cmd {
	svc := m.svc
	id := m.taskID
	return func() tea.Msg {
		card, err := svc.GetCard(context.Background(), id)
		return CardLoadedMsg{Card: card, Err: err}
	}
}

// Update handles messages.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case CardLoadedMsg:
		if msg.Err != nil {
			m.feedback = fmt.Sprintf("Error: %v", msg.Err)
			m.loading = false
			return m, nil
		}
		m.card = msg.Card
		m.loading = false
		m.renderContent()
		return m, nil

	case FeedbackMsg:
		m.feedback = msg.Text
		return m, nil

	case ClearFeedbackMsg:
		m.feedback = ""
		return m, nil

	case TitleUpdatedMsg:
		if m.card != nil {
			m.card.Title = msg.Title
			m.renderContent()
		}
		m.feedback = "Title updated"
		return m, nil

	case DescriptionEditedMsg:
		var away *service.TaskAwayError
		if errors.As(msg.Err, &away) {
			m.feedback = board.AwayRefusal(away.TaskID, away.Worker)
			return m, nil
		}
		if msg.Err != nil {
			m.feedback = fmt.Sprintf("Edit failed: %v", msg.Err)
			return m, nil
		}
		if m.card != nil {
			if m.svc != nil {
				if card, err := m.svc.GetCard(context.Background(), m.card.ID); err == nil {
					m.card = card
				} else {
					m.feedback = fmt.Sprintf("Reload failed: %v", err)
					return m, nil
				}
			} else {
				m.card.DescriptionMD = msg.Content
				m.card.LocalDescriptionMD = msg.Content
			}
			m.renderContent()
		}
		m.feedback = "Legato details updated"
		return m, nil

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.renderContent()
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	// Forward to viewport
	var cmd tea.Cmd
	m.viewport, cmd = m.viewport.Update(msg)
	return m, cmd
}

func (m Model) HotkeyPredicates() hotkey.Predicates {
	predicates := hotkey.NewPredicates()
	if m.card != nil && m.card.Provider == "" {
		predicates[hotkey.PredicateLocalTask] = true
	}
	if m.editor != "" {
		predicates[hotkey.PredicateEditor] = true
	}
	if m.swarmCanAdvance() {
		predicates[hotkey.PredicateSwarmNext] = true
	}
	return predicates
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	ctx := hotkey.Context{Page: hotkey.PageDetail, Predicates: m.HotkeyPredicates()}
	binding, ok := hotkey.DefaultRegistry().Resolve(msg, ctx)
	if !ok || binding.Target != hotkey.TargetPage {
		return m, nil
	}
	return m.HandleAction(binding.ID)
}

// HandleAction executes a registry action owned by the detail model.
func (m Model) HandleAction(action hotkey.ActionID) (tea.Model, tea.Cmd) {
	switch action {
	case hotkey.ActionDetailMove, hotkey.ActionDetailMoveWorkspace, hotkey.ActionDetailDelete,
		hotkey.ActionDetailEditDescription, hotkey.ActionDetailEditTitle:
		if m.refuseAway() {
			return m, nil
		}
	}
	switch action {
	case hotkey.ActionBack:
		return m, func() tea.Msg { return BackToBoard{} }
	case hotkey.ActionDetailDown:
		m.viewport.ScrollDown(1)
	case hotkey.ActionDetailUp:
		m.viewport.ScrollUp(1)
	case hotkey.ActionDetailHalfDown:
		m.viewport.HalfPageDown()
	case hotkey.ActionDetailHalfUp:
		m.viewport.HalfPageUp()
	case hotkey.ActionDetailTop:
		m.viewport.GotoTop()
	case hotkey.ActionDetailBottom:
		m.viewport.GotoBottom()
	case hotkey.ActionDetailCopyDescription:
		return m.copyContext(service.ExportFormatDescription, "Copied description!")
	case hotkey.ActionDetailCopyFull:
		return m.copyContext(service.ExportFormatFull, "Copied full context!")
	case hotkey.ActionDetailOpenURL:
		return m.openURL()
	case hotkey.ActionDetailMove:
		if m.card != nil {
			return m, func() tea.Msg { return OpenMoveOverlay{TaskID: m.card.ID} }
		}
	case hotkey.ActionDetailMoveWorkspace:
		if m.card != nil {
			return m, func() tea.Msg { return OpenMoveWorkspaceOverlay{TaskID: m.card.ID} }
		}
	case hotkey.ActionDetailDelete:
		if m.card != nil {
			id := m.card.ID
			return m, func() tea.Msg { return OpenDeleteOverlay{TaskID: id} }
		}
	case hotkey.ActionDetailEditDescription:
		return m.editDescription()
	case hotkey.ActionDetailEditTitle:
		if m.card != nil {
			if m.card.Provider != "" {
				m.feedback = "Cannot edit remote task title"
				return m, nil
			}
			return m, func() tea.Msg {
				return OpenTitleEditOverlay{TaskID: m.card.ID, Title: m.card.Title}
			}
		}
	case hotkey.ActionDetailNextSwarmStep:
		if m.card != nil && len(m.subtasks) > 0 {
			var activeSubs []service.SwarmSubtaskInfo
			for _, st := range m.subtasks {
				if st.StepIndex == m.card.SwarmActiveStep {
					activeSubs = append(activeSubs, st)
				}
			}
			if stepIsTerminal(activeSubs) {
				return m, func() tea.Msg {
					return SwarmNextStepMsg{TaskID: m.card.ID}
				}
			}
		}
	}
	return m, nil
}

func (m Model) editDescription() (tea.Model, tea.Cmd) {
	if m.card == nil {
		return m, nil
	}
	// Write the Legato-owned description to a temp file. The effective rendered
	// description may also include read-only provider text.
	currentDescription := m.card.LocalDescriptionMD
	if m.card.Provider == "" && currentDescription == "" {
		currentDescription = m.card.DescriptionMD
	}

	// Write current description to temp file
	tmpFile, err := os.CreateTemp("", "legato-desc-*.md")
	if err != nil {
		m.feedback = fmt.Sprintf("Error: %v", err)
		return m, nil
	}
	if _, err := tmpFile.WriteString(currentDescription); err != nil {
		tmpFile.Close()
		os.Remove(tmpFile.Name())
		m.feedback = fmt.Sprintf("Error: %v", err)
		return m, nil
	}
	tmpFile.Close()

	tmpPath := tmpFile.Name()
	editorCmd := m.editor
	if editorCmd == "" {
		editorCmd = "vi"
	}

	// Split editor command for args like "code --wait"
	parts := strings.Fields(editorCmd)
	parts = append(parts, tmpPath)
	c := exec.Command(parts[0], parts[1:]...)

	svc := m.svc
	taskID := m.card.ID

	return m, tea.ExecProcess(c, func(err error) tea.Msg {
		defer os.Remove(tmpPath)
		if err != nil {
			return DescriptionEditedMsg{Err: err}
		}
		content, readErr := os.ReadFile(tmpPath)
		if readErr != nil {
			return DescriptionEditedMsg{Err: readErr}
		}
		newDesc := string(content)
		if svc != nil {
			if updateErr := svc.UpdateTaskDescription(context.Background(), taskID, newDesc); updateErr != nil {
				return DescriptionEditedMsg{Err: updateErr}
			}
		}
		return DescriptionEditedMsg{Content: newDesc}
	})
}

func (m Model) copyContext(format service.ExportFormat, successMsg string) (tea.Model, tea.Cmd) {
	if m.clip == nil || !m.clip.Available() {
		m.feedback = "Clipboard unavailable"
		return m, nil
	}
	if m.svc == nil || m.card == nil {
		return m, nil
	}
	text, err := m.svc.ExportCardContext(context.Background(), m.card.ID, format)
	if err != nil {
		m.feedback = fmt.Sprintf("Error: %v", err)
		return m, nil
	}
	if err := m.clip.Copy(text); err != nil {
		m.feedback = fmt.Sprintf("Copy failed: %v", err)
		return m, nil
	}
	m.feedback = successMsg
	return m, nil
}

func (m Model) openURL() (tea.Model, tea.Cmd) {
	var prURL, providerURL string
	if m.card != nil && m.card.PRMeta != nil && m.card.PRMeta.PRURL != "" {
		prURL = m.card.PRMeta.PRURL
	}
	if m.card != nil && m.card.RemoteMeta != nil {
		providerURL = m.card.RemoteMeta["url"]
	}

	// Both URLs exist — let user pick
	if prURL != "" && providerURL != "" {
		pURL, gURL, provider := providerURL, prURL, m.card.Provider
		return m, func() tea.Msg {
			return OpenURLPickerMsg{Provider: provider, ProviderURL: pURL, PRURL: gURL}
		}
	}

	// Single URL — open directly
	url := prURL
	if url == "" {
		url = providerURL
	}
	if url == "" {
		m.feedback = "No URL available"
		return m, nil
	}
	if err := clipboard.OpenURL(url); err != nil {
		m.feedback = fmt.Sprintf("Open failed: %v", err)
		return m, nil
	}
	m.feedback = "Opened in browser"
	return m, nil
}

// renderContent rebuilds the header and viewport content.
func (m *Model) renderContent() {
	if m.card == nil || m.width == 0 || m.height == 0 {
		return
	}

	m.headerStr = m.renderHeader()
	if swarmSection := m.renderSwarmSection(); swarmSection != "" {
		m.headerStr = lipgloss.JoinVertical(lipgloss.Left, m.headerStr, swarmSection)
	}
	headerHeight := lipgloss.Height(m.headerStr)
	statusBarHeight := 1

	vpHeight := m.height - headerHeight - statusBarHeight
	if vpHeight < 1 {
		vpHeight = 1
	}

	contentWidth := m.width - 4
	if contentWidth < 20 {
		contentWidth = 20
	}

	m.viewport = viewport.New(m.width, vpHeight)
	m.viewport.YPosition = headerHeight

	// Render markdown with Glamour (use DarkStyleConfig — AutoStyle blocks
	// because it probes terminal background via stdin/stdout, which conflicts
	// with bubbletea's alt-screen)
	rendered := m.card.DescriptionMD
	r, err := glamour.NewTermRenderer(
		glamour.WithStyles(styles.DarkStyleConfig),
		glamour.WithWordWrap(contentWidth),
	)
	if err == nil {
		if out, err := r.Render(m.card.DescriptionMD); err == nil {
			rendered = out
		}
	}
	m.viewport.SetContent(rendered)
}

func isTerminalStatus(status string) bool {
	return status == "done" || status == "cancelled"
}

func (m Model) swarmCanAdvance() bool {
	if len(m.subtasks) == 0 || m.card == nil {
		return false
	}
	var active []service.SwarmSubtaskInfo
	for _, subtask := range m.subtasks {
		if subtask.StepIndex == m.card.SwarmActiveStep {
			active = append(active, subtask)
		}
	}
	return stepIsTerminal(active)
}

func stepIsTerminal(subs []service.SwarmSubtaskInfo) bool {
	for _, st := range subs {
		if !isTerminalStatus(st.Status) {
			return false
		}
	}
	return len(subs) > 0
}

// renderSwarmSection renders the sub-task graph for a swarm parent, grouping
// sub-tasks by step index and highlighting the active step.
func (m Model) renderSwarmSection() string {
	if len(m.subtasks) == 0 {
		return ""
	}

	contentWidth := m.width - 4
	if contentWidth < 20 {
		contentWidth = 20
	}

	heading := lipgloss.NewStyle().
		Bold(true).
		Foreground(theme.AccentPurple).
		Padding(0, 1).
		Render("Swarm")

	labelStyle := lipgloss.NewStyle().Foreground(theme.TextTertiary)
	dimStyle := lipgloss.NewStyle().Foreground(theme.TextSecondary)
	focusStyle := lipgloss.NewStyle().Foreground(theme.AccentPurple).Bold(true)

	// Group subtasks by step index.
	steps := make(map[int][]service.SwarmSubtaskInfo)
	for _, st := range m.subtasks {
		steps[st.StepIndex] = append(steps[st.StepIndex], st)
	}

	// Sort step indices.
	var stepIndices []int
	for idx := range steps {
		stepIndices = append(stepIndices, idx)
	}
	sort.Ints(stepIndices)

	// Resolve active step and step names from the card.
	var (
		activeStep   int
		stepNamesMap map[int]string
	)
	if m.card != nil {
		activeStep = m.card.SwarmActiveStep
		stepNamesMap = make(map[int]string, len(m.card.SwarmStepNames))
		for i, name := range m.card.SwarmStepNames {
			stepNamesMap[i] = name
		}
	}

	// Build flat index lookup: id -> flat index.
	flatIndexByID := make(map[string]int, len(m.subtasks))
	for i, st := range m.subtasks {
		flatIndexByID[st.ID] = i
	}

	var rows []string
	for _, stepIdx := range stepIndices {
		subs := steps[stepIdx]
		done := stepIsTerminal(subs)

		stepName := stepNamesMap[stepIdx]
		if stepName == "" {
			stepName = fmt.Sprintf("Step %d", stepIdx)
		}
		if done {
			stepName += " (done)"
		}

		var stepHeading string
		if stepIdx == activeStep {
			stepHeading = lipgloss.NewStyle().
				Foreground(theme.AccentPurple).
				Bold(true).
				Padding(0, 1).
				Render("▸ " + stepName)
		} else {
			stepHeading = lipgloss.NewStyle().
				Foreground(theme.TextTertiary).
				Padding(0, 1).
				Render("  " + stepName)
		}
		rows = append(rows, stepHeading)

		for _, st := range subs {
			flatIdx, ok := flatIndexByID[st.ID]
			marker := "  "
			render := dimStyle
			if ok && flatIdx == m.subtaskIdx {
				marker = "▸ "
				render = focusStyle
			}
			statusIcon := swarmStatusIcon(st.Status)
			scope := strings.Join(st.Scope, ", ")
			if scope == "" {
				scope = "(no scope)"
			}
			line := marker + render.Render(statusIcon+" "+st.Status+" · "+st.Role+" · "+st.Title) +
				labelStyle.Render(" — ") + dimStyle.Render(scope)
			rows = append(rows, lipgloss.NewStyle().Padding(0, 1).Render(line))
		}
	}

	separator := lipgloss.NewStyle().
		Foreground(theme.TextTertiary).
		Padding(0, 1).
		Render(strings.Repeat("─", contentWidth-2))

	parts := []string{heading}
	parts = append(parts, rows...)
	parts = append(parts, separator)
	return lipgloss.JoinVertical(lipgloss.Left, parts...)
}

func swarmStatusIcon(status string) string {
	switch status {
	case "queued":
		return "○"
	case "dispatched":
		return "◔"
	case "in_progress":
		return "◐"
	case "reporting":
		return "◇"
	case "done":
		return "●"
	case "cancelled":
		return "✗"
	default:
		return "·"
	}
}

func (m Model) renderHeader() string {
	if m.card == nil {
		return ""
	}

	contentWidth := m.width - 4
	if contentWidth < 20 {
		contentWidth = 20
	}

	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(theme.TextPrimary).
		Width(contentWidth).
		Padding(0, 1)

	title := titleStyle.Render(fmt.Sprintf("%s: %s", m.card.ID, m.card.Title))

	// Metadata grid
	var metaParts []string
	addMeta := func(label, value string) {
		if value != "" {
			labelStyle := lipgloss.NewStyle().Foreground(theme.TextTertiary)
			valueStyle := lipgloss.NewStyle().Foreground(theme.TextSecondary)
			metaParts = append(metaParts, labelStyle.Render(label+":")+valueStyle.Render(" "+value))
		}
	}

	addMeta("Status", m.card.Status)
	state, verb := m.workText()
	addMeta("Work", state)
	addMeta("You can", verb)
	if m.away != nil {
		addMeta("Away on", board.AwayWorker(m.away))
		addMeta("Handoff", board.AwayState(m.away))
		addMeta("Failure", m.away.Failure)
	}
	addMeta("Priority", m.card.Priority)
	for _, row := range remoteMetaRows(m.card.Provider, m.card.RemoteMeta) {
		addMeta(row.Label, row.Value)
	}

	// Repository context and PR status section.
	if m.card.CodeContext != nil {
		addMeta("Repository", m.card.CodeContext.Repo)
		addMeta("Branch", m.card.CodeContext.Branch)
	}
	prs := m.card.PullRequests
	if len(prs) == 0 && m.card.PRMeta != nil && m.card.PRMeta.PRNumber > 0 {
		prs = []service.PRMetaView{*m.card.PRMeta}
	}
	switch {
	case len(prs) == 1:
		pr := prs[0]
		addMeta("PR", fmt.Sprintf("#%d", pr.PRNumber))
		if pr.Status.Label != "" {
			addMeta("Status", prStatusText(pr))
		}
		if pr.CommentCount > 0 {
			addMeta("Comments", fmt.Sprintf("%d", pr.CommentCount))
		}
	case len(prs) > 1:
		// A stack: each PR on one line, bottom first.
		for i, pr := range prs {
			addMeta(fmt.Sprintf("PR %d/%d", i+1, len(prs)), pullRequestSummary(pr))
		}
	case m.card.PRMeta != nil && m.card.PRMeta.SyncOutcome != "":
		pr := m.card.PRMeta
		outcome := strings.ReplaceAll(pr.SyncOutcome, "_", " ")
		if pr.SyncError != "" {
			outcome += ": " + pr.SyncError
		}
		addMeta("PR sync", outcome)
	}

	for _, d := range m.designs {
		addMeta("Design", strings.TrimSpace(d.text+"  "+d.link))
	}

	metaLine := lipgloss.NewStyle().Padding(0, 1).Render(strings.Join(metaParts, "  "))
	separator := lipgloss.NewStyle().
		Foreground(theme.TextTertiary).
		Padding(0, 1).
		Render(strings.Repeat("─", contentWidth-2))

	return lipgloss.JoinVertical(lipgloss.Left, title, metaLine, separator)
}

// pullRequestSummary says one PR's number and where it stands.
func pullRequestSummary(pr service.PRMetaView) string {
	if text := prStatusText(pr); text != "" {
		return fmt.Sprintf("#%d · %s", pr.PRNumber, text)
	}
	return fmt.Sprintf("#%d", pr.PRNumber)
}

// prStatusText is a PR's verdict and when it was read.
func prStatusText(pr service.PRMetaView) string {
	text := pr.Status.Text()
	if at, err := time.Parse(time.RFC3339, pr.Status.ReadAt); err == nil && text != "" {
		text += " (as of " + at.Local().Format("15:04") + ")"
	}
	return text
}

// metaRow is one label and value of the metadata grid.
type metaRow struct {
	Label string
	Value string
}

// remoteMetaRows are the rows a tracked task's provider fields give, in the
// grid's order, leaving out the empty ones. A Burnlite task's epic is its
// milestone, given by key and name, and its assignee holds its claim.
func remoteMetaRows(provider string, meta map[string]string) []metaRow {
	if meta == nil {
		return nil
	}
	var rows []metaRow
	add := func(label, value string) {
		if value != "" {
			rows = append(rows, metaRow{Label: label, Value: value})
		}
	}
	burnlite := provider == "burnlite"

	add("Type", meta["issue_type"])
	if burnlite {
		add("Milestone", joinNonEmpty(" · ", meta["epic_key"], meta["epic_name"]))
		add("Claimed by", meta["assignee"])
	} else if epicName := meta["epic_name"]; epicName != "" {
		add("Epic", epicName)
	} else {
		add("Epic", meta["epic_key"])
	}
	size, uncertainty := meta["size"], meta["uncertainty"]
	switch {
	case size != "" && uncertainty != "":
		add("Size", size+" · "+uncertainty+" uncertainty")
	case size != "":
		add("Size", size)
	default:
		add("Uncertainty", uncertainty)
	}
	add("Blocked by", strings.ReplaceAll(meta["blocked_by"], ",", ", "))
	add("Labels", meta["labels"])
	add("Resolution", meta["resolution"])
	add("URL", meta["url"])
	return rows
}

func joinNonEmpty(sep string, parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, sep)
}

// View renders the detail view.
func (m Model) View() string {
	if m.width == 0 || m.height == 0 {
		return ""
	}

	if m.loading {
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, "Loading...")
	}

	if m.card == nil {
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, "No data")
	}

	header := m.headerStr
	body := m.viewport.View()
	statusBar := m.renderStatusBar()

	return lipgloss.JoinVertical(lipgloss.Left, header, body, statusBar)
}

func (m Model) renderStatusBar() string {
	if m.feedback != "" {
		return theme.Fill("  "+lipgloss.NewStyle().Foreground(theme.TextPrimary).Render(m.feedback), m.width, theme.Bar)
	}

	ctx := hotkey.Context{Page: hotkey.PageDetail, Predicates: m.HotkeyPredicates()}
	bindings := hotkey.DefaultRegistry().Bindings(ctx, hotkey.InlineHint)
	var parts []string
	for _, binding := range bindings {
		parts = append(parts,
			theme.KeyHintKey.Render(hotkey.DisplayKey(binding))+" "+theme.KeyHintLabel.Render(binding.Label))
	}

	return theme.Fill("  "+strings.Join(parts, "   "), m.width, theme.Bar)
}

// TaskID returns the current ticket ID.
func (m Model) TaskID() string {
	return m.taskID
}

// SetCard updates the card data (e.g., after a move).
func (m *Model) SetCard(card *service.CardDetail) {
	m.card = card
	m.renderContent()
}
