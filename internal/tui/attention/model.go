package attention

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/clipboard"
	"github.com/cpave3/legato/internal/tui/hotkey"
)

type Service interface {
	List(ctx context.Context, filter service.AttentionFilter) ([]service.AttentionItem, error)
	Execute(ctx context.Context, id string, request service.AttentionActionRequest) error
	Dismiss(ctx context.Context, id, sourceRevision string) error
}

type queueMsg struct {
	items []service.AttentionItem
	err   error
}
type actionMsg struct {
	err error
}

// openedMsg says whether an item's page outside Legato opened.
type openedMsg struct{ err error }

// copiedMsg says whether an item's command reached the clipboard.
type copiedMsg struct {
	text string
	err  error
}

// OpenAgentMsg asks the app to show the agent of TaskID: Enter on an item an
// agent posted for the operator.
type OpenAgentMsg struct{ TaskID string }
type ChangedMsg struct{}
type ReturnToBoardMsg struct{}

type Model struct {
	svc           Service
	items         []service.AttentionItem
	cursor        int
	err           error
	info          string
	width, height int
	// openURL opens an integration's page (a case in Argus) in the browser.
	openURL func(string) error
	// copy puts a copy action's text on the clipboard.
	copy func(string) error
	// webURL is where the web UI is served, "" for nowhere.
	webURL string
}

func New(svc Service) Model {
	return Model{svc: svc, openURL: clipboard.OpenURL, copy: clipboard.New().Copy}
}

// SetWebURL is where the web UI is served: a decision opens there.
func (m *Model) SetWebURL(url string) { m.webURL = url }

func (m *Model) SetSize(w, h int) {
	m.width = w
	m.height = h
}

func (m Model) Init() tea.Cmd { return m.loadQueue() }

func (m Model) loadQueue() tea.Cmd {
	if m.svc == nil {
		return nil
	}
	return func() tea.Msg {
		items, err := m.svc.List(context.Background(), service.AttentionFilter{})
		return queueMsg{items: items, err: err}
	}
}

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch x := msg.(type) {
	case tea.WindowSizeMsg:
		m.SetSize(x.Width, x.Height)
	case queueMsg:
		m.err = x.err
		if x.err == nil {
			m.items = x.items
			if m.cursor >= len(m.items) {
				m.cursor = max(0, len(m.items)-1)
			}
		}
	case actionMsg:
		m.err = x.err
		if x.err == nil {
			m.info = "Done"
			return m, m.loadQueue()
		}
	case openedMsg:
		m.err = x.err
		if x.err == nil {
			m.info = "Opened in the browser"
		}
	case copiedMsg:
		m.err = x.err
		if x.err == nil {
			m.info = "Copied " + x.text
		}
	case ChangedMsg:
		return m, m.loadQueue()
	case tea.KeyMsg:
		return m.key(x)
	}
	return m, nil
}

func (m Model) key(key tea.KeyMsg) (Model, tea.Cmd) {
	binding, ok := hotkey.DefaultRegistry().Resolve(key, hotkey.Context{Page: hotkey.PageAttention})
	if !ok || binding.Target != hotkey.TargetPage {
		return m, nil
	}
	return m.HandleAction(binding.ID)
}

// promptAgent is the agent here that asks an item's question at its prompt, ""
// for none. A worker's agent is not here: its question opens as the item says.
func promptAgent(item service.AttentionItem) string {
	d := item.Decision
	if d == nil || item.Producer != service.WorkAttentionProducer || d.Kind != service.WorkDecideQuestion || (item.Work != nil && item.Work.Worker != nil) {
		return ""
	}
	return d.On.TaskID
}

// HandleAction executes a registry action owned by the attention model.
func (m Model) HandleAction(action hotkey.ActionID) (Model, tea.Cmd) {
	switch action {
	case hotkey.ActionAttentionDown:
		if m.cursor < len(m.items)-1 {
			m.cursor++
		}
	case hotkey.ActionAttentionUp:
		if m.cursor > 0 {
			m.cursor--
		}
	case hotkey.ActionAttentionExecute:
		if len(m.items) > 0 {
			item := m.items[m.cursor]
			// What an agent asks at its prompt is answered there.
			if taskID := promptAgent(item); taskID != "" {
				return m, func() tea.Msg { return OpenAgentMsg{TaskID: taskID} }
			}
			// An agent's item opens the agent: what it asks is answered there.
			if item.Navigation.Kind == "agent" {
				taskID := item.Navigation.Target
				return m, func() tea.Msg { return OpenAgentMsg{TaskID: taskID} }
			}
			for _, action := range item.Actions {
				// An action that needs a choice (a macro) is the web UI's.
				if action.Kind == "execute" && action.Picks == "" {
					return m, m.executeAction(item, action)
				}
			}
			// A page outside Legato an action names (a pull request)
			// opens in the browser.
			for _, action := range item.Actions {
				if action.Kind == "navigate" && strings.HasPrefix(action.Href, "https://") && m.openURL != nil {
					url, open := action.Href, m.openURL
					return m, func() tea.Msg { return openedMsg{err: open(url)} }
				}
			}
			// An integration's item opens its own page.
			if item.Navigation.Kind == "external" && m.openURL != nil {
				url, open := item.Navigation.Target, m.openURL
				return m, func() tea.Msg { return openedMsg{err: open(url)} }
			}
			return m.openPage(item)
		}
	case hotkey.ActionAttentionOther:
		// The second action an item can run here, such as End beside a
		// stuck review loop's Run another pass.
		if len(m.items) > 0 {
			item := m.items[m.cursor]
			// An agent's item: x is Done.
			for _, action := range item.Actions {
				if item.Producer == service.OperatorItemsAttentionProducer && action.ID == "done" {
					return m, m.executeAction(item, action)
				}
			}
			seen := 0
			for _, action := range item.Actions {
				if action.Kind != "execute" || action.Picks != "" {
					continue
				}
				if seen++; seen == 2 {
					return m, m.executeAction(item, action)
				}
			}
			m.err, m.info = nil, "This item has no other action"
		}
	case hotkey.ActionAttentionCopy:
		if len(m.items) > 0 {
			for _, action := range m.items[m.cursor].Actions {
				if action.Kind == "copy" && m.copy != nil {
					text, copy := action.Text, m.copy
					return m, func() tea.Msg { return copiedMsg{text: text, err: copy(text)} }
				}
			}
			m.err, m.info = nil, "This item has nothing to copy"
		}
	case hotkey.ActionAttentionDismiss:
		if len(m.items) > 0 {
			item := m.items[m.cursor]
			if item.NoDismiss {
				m.err, m.info = nil, "A decision cannot be dismissed: it goes once it is made"
				return m, nil
			}
			return m, m.dismiss(item)
		}
	case hotkey.ActionBack:
		return m, func() tea.Msg { return ReturnToBoardMsg{} }
	}
	return m, nil
}

// openPage opens an item's page of the web UI: the one its primary action
// names, else its navigation's.
func (m Model) openPage(item service.AttentionItem) (Model, tea.Cmd) {
	page := ""
	if primary, ok := service.PrimaryAction(item.Actions); ok && strings.HasPrefix(primary.Href, "/") {
		page = primary.Href
	} else if item.Navigation.Kind == "settings" {
		page = "/settings#" + item.Navigation.Target
	}
	switch {
	case page == "":
		return m, nil
	case m.webURL == "" || m.openURL == nil:
		m.err, m.info = nil, "Open it in the web UI: "+page
		return m, nil
	}
	url, open := m.webURL+page, m.openURL
	return m, func() tea.Msg { return openedMsg{err: open(url)} }
}

func (m Model) executeAction(item service.AttentionItem, action service.AttentionAction) tea.Cmd {
	return func() tea.Msg {
		req := service.AttentionActionRequest{
			ActionID: action.ID, ExpectedRevision: item.SourceRevision,
			Confirmed: action.RequiresConfirm, Text: "",
		}
		return actionMsg{err: m.svc.Execute(context.Background(), item.ID, req)}
	}
}

func (m Model) dismiss(item service.AttentionItem) tea.Cmd {
	return func() tea.Msg {
		return actionMsg{err: m.svc.Dismiss(context.Background(), item.ID, item.SourceRevision)}
	}
}

func (m Model) View() string {
	if m.err != nil {
		return fmt.Sprintf("Error: %v\n\nPress q to return.", m.err)
	}
	if len(m.items) == 0 {
		return "No items need attention.\n\nPress q to return."
	}
	var b []byte
	for i, item := range m.items {
		cursor := "  "
		if i == m.cursor {
			cursor = "▸ "
		}
		age := formatRelativeTime(item.UpdatedAt)
		line := fmt.Sprintf("%s%s — %s [%s] %s\n", cursor, item.Title, item.Reason, about(item), age)
		b = append(b, line...)
	}
	if m.info != "" {
		b = append(b, []byte("\n"+m.info)...)
	}
	return string(b)
}

// about is what an item asks, of a decision of the work, else where it is
// from.
func about(item service.AttentionItem) string {
	d := item.Decision
	switch {
	case d == nil || item.Producer != service.WorkAttentionProducer:
		return item.Producer + "/" + item.Urgency
	case d.LastKnown:
		return item.TaskKey + " · " + d.Verb + ", last known"
	}
	return item.TaskKey + " · " + d.Verb
}

func formatRelativeTime(iso string) string {
	t, err := time.Parse("2006-01-02 15:04:05", iso)
	if err != nil {
		t, err = time.Parse(time.RFC3339, iso)
		if err != nil {
			return ""
		}
	}
	d := time.Since(t)
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	case d >= time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d >= time.Minute:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	default:
		return "just now"
	}
}
