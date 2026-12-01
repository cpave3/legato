package attention

import (
	"context"
	"errors"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cpave3/legato/internal/service"
)

type fakeService struct {
	items   []service.AttentionItem
	execErr error
	calls   int
	last    service.AttentionActionRequest
}

func (f *fakeService) List(context.Context, service.AttentionFilter) ([]service.AttentionItem, error) {
	return f.items, nil
}
func (f *fakeService) Execute(_ context.Context, _ string, request service.AttentionActionRequest) error {
	f.calls++
	f.last = request
	return f.execErr
}
func (f *fakeService) Dismiss(context.Context, string, string) error {
	f.calls++
	return f.execErr
}

func TestQueueListsItemsAndExecutesPrimaryAction(t *testing.T) {
	svc := &fakeService{items: []service.AttentionItem{
		{ID: "att-1", Title: "Approve plan", Reason: "Plan is ready", Producer: "plans",
			SourceRevision: "1", Urgency: "normal",
			Actions: []service.AttentionAction{
				{ID: "open", Label: "Open", Kind: "navigate"},
				{ID: "approve", Label: "Approve", Kind: "execute", RequiresConfirm: true},
			}},
		{ID: "att-2", Title: "Review tour", Reason: "Tour is ready", Producer: "reviews",
			SourceRevision: "2", Urgency: "high",
			Actions: []service.AttentionAction{
				{ID: "open", Label: "Open", Kind: "navigate"},
				{ID: "complete", Label: "Complete", Kind: "execute"},
			}},
	}}
	m := New(svc)
	m, _ = m.Update(queueMsg{items: svc.items})

	view := m.View()
	if view == "" || !contains(view, "Approve plan") || !contains(view, "Review tour") {
		t.Fatalf("view = %q", view)
	}

	// Move to second item and execute its primary action.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("enter")})
	if cmd == nil {
		t.Fatal("enter on execute action produced no command")
	}
	msg := cmd()
	if am, ok := msg.(actionMsg); ok && am.err != nil {
		t.Fatalf("action err = %v", am.err)
	}
	if svc.calls != 1 {
		t.Fatalf("exec calls = %d", svc.calls)
	}
}

func TestQueueDismissesSelectedItem(t *testing.T) {
	svc := &fakeService{items: []service.AttentionItem{
		{ID: "att-1", Title: "Approve plan", Reason: "ready", Producer: "plans",
			SourceRevision: "1", Actions: []service.AttentionAction{{ID: "open", Label: "Open", Kind: "navigate"}}},
	}}
	m := New(svc)
	m, _ = m.Update(queueMsg{items: svc.items})

	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
	if cmd == nil {
		t.Fatal("dismiss produced no command")
	}
	msg := cmd()
	if am, ok := msg.(actionMsg); ok && am.err != nil {
		t.Fatalf("dismiss err = %v", am.err)
	}
	if svc.calls != 1 {
		t.Fatalf("dismiss calls = %d", svc.calls)
	}
}

func TestQueueReturnsToBoardOnEscape(t *testing.T) {
	m := New(&fakeService{})
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if cmd == nil {
		t.Fatal("q produced no command")
	}
	if _, ok := cmd().(ReturnToBoardMsg); !ok {
		t.Fatal("q did not return ReturnToBoardMsg")
	}
}

func TestQueueShowsError(t *testing.T) {
	m := New(&fakeService{})
	m, _ = m.Update(queueMsg{err: errors.New("connection failed")})
	view := m.View()
	if !contains(view, "connection failed") {
		t.Fatalf("view = %q", view)
	}
}

func TestQueueShowsEmpty(t *testing.T) {
	m := New(&fakeService{})
	m, _ = m.Update(queueMsg{items: nil})
	view := m.View()
	if !contains(view, "No items") {
		t.Fatalf("view = %q", view)
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || (len(s) > 0 && findSubstring(s, substr)))
}

func findSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestEnterOnAnArgusCaseOpensItInTheBrowser(t *testing.T) {
	svc := &fakeService{items: []service.AttentionItem{{
		ID: "att-1", Title: "CI failing", Reason: "flaky", Producer: "argus", SourceRevision: "r1", Urgency: "high",
		Navigation: service.AttentionNavigation{Kind: "external", Target: "https://argus.lan/cases/1"},
	}}}
	var opened string
	m := New(svc)
	m.openURL = func(url string) error { opened = url; return nil }
	m, _ = m.Update(queueMsg{items: svc.items})
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter did nothing")
	}
	m, _ = m.Update(cmd())
	if opened != "https://argus.lan/cases/1" || svc.calls != 0 {
		t.Fatalf("opened %q, service calls %d", opened, svc.calls)
	}
	if !contains(m.View(), "Opened in the browser") {
		t.Fatalf("view = %q", m.View())
	}
}

// A card away on a worker, and a worker, are seen to in the web UI: Enter opens
// the page there and takes nothing back.
func TestTheTUIOpensWhatAWorkerNeedsInTheWebUI(t *testing.T) {
	home := workItem(service.WorkDecideBringHome, service.WorkActOn{}, "/board?highlight_task=T-1")
	worker := service.AttentionItem{ID: "att-1", Title: "vm-1 no longer accepts this main", Producer: service.HandoffAttentionProducer, SignalKind: service.AttentionSignalWorkerNotAccepting,
		Navigation: service.AttentionNavigation{Kind: "settings", Target: "workers"}, Actions: []service.AttentionAction{{ID: "pair", Label: "Pair again", Kind: "navigate", Intent: "primary"}}}
	for page, item := range map[string]service.AttentionItem{"/board?highlight_task=T-1": home, "/settings#workers": worker} {
		svc := &fakeService{}
		var opened string
		m := New(svc)
		m.openURL = func(url string) error { opened = url; return nil }
		m.SetWebURL("https://desk:3080")
		m, _ = m.Update(queueMsg{items: []service.AttentionItem{item}})
		if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil {
			cmd()
		}
		if opened != "https://desk:3080"+page || svc.calls != 0 {
			t.Errorf("opened %q with %d calls, want %s", opened, svc.calls, page)
		}
	}
}

func TestOtherActionRunsAnItemsSecondAction(t *testing.T) {
	svc := &fakeService{items: []service.AttentionItem{
		{ID: "att-1", Title: "Review loop on acme/widget#12", Reason: "Review loop stuck", Producer: "workflows", SourceRevision: "1",
			Actions: []service.AttentionAction{
				{ID: "open", Label: "Open run", Kind: "navigate"},
				{ID: "another_pass", Label: "Run another pass", Kind: "execute"},
				{ID: "end", Label: "End", Kind: "execute", RequiresConfirm: true},
			}},
	}}
	m := New(svc)
	m, _ = m.Update(queueMsg{items: svc.items})
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	if cmd == nil {
		t.Fatal("x produced no command")
	}
	cmd()
	if svc.last.ActionID != "end" || !svc.last.Confirmed {
		t.Fatalf("request = %+v", svc.last)
	}
	m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		cmd()
	}
	if svc.last.ActionID != "another_pass" {
		t.Fatalf("enter ran %q", svc.last.ActionID)
	}
}

func operatorItem() service.AttentionItem {
	return service.AttentionItem{
		ID: "att-op", Title: "Run /to-tickets", Reason: "Blocks the build tickets", Producer: service.OperatorItemsAttentionProducer,
		SignalKind: service.AttentionSignalOperatorAction, SourceRevision: "2", TaskID: "T-1", Urgency: "normal",
		Navigation: service.AttentionNavigation{Kind: "agent", Target: "T-1"},
		Actions: []service.AttentionAction{
			{ID: "open", Label: "Open agent", Kind: "navigate", Intent: "primary"},
			{ID: "copy", Label: "Copy", Kind: "copy", Text: "/to-tickets"},
			{ID: "done", Label: "Done", Kind: "execute"},
		},
	}
}

// Enter on an agent's item opens the agent; it runs nothing.
func TestEnterOnAnOperatorItemOpensItsAgent(t *testing.T) {
	svc := &fakeService{items: []service.AttentionItem{operatorItem()}}
	m := New(svc)
	m, _ = m.Update(queueMsg{items: svc.items})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter did nothing")
	}
	if msg, ok := cmd().(OpenAgentMsg); !ok || msg.TaskID != "T-1" {
		t.Fatalf("enter gave %#v, want the agent of T-1 opened", msg)
	}
	if svc.calls != 0 {
		t.Fatalf("enter ran an action: %+v", svc.last)
	}
}

func TestXOnAnOperatorItemRunsDone(t *testing.T) {
	svc := &fakeService{items: []service.AttentionItem{operatorItem()}}
	m := New(svc)
	m, _ = m.Update(queueMsg{items: svc.items})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	if cmd == nil {
		t.Fatal("x did nothing")
	}
	cmd()
	if svc.last.ActionID != "done" || svc.last.ExpectedRevision != "2" {
		t.Fatalf("request = %+v", svc.last)
	}
}

func TestCOnAnItemCopiesItsCommand(t *testing.T) {
	svc := &fakeService{items: []service.AttentionItem{operatorItem()}}
	var copied string
	m := New(svc)
	m.copy = func(text string) error { copied = text; return nil }
	m, _ = m.Update(queueMsg{items: svc.items})
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	if cmd == nil {
		t.Fatal("c did nothing")
	}
	m, _ = m.Update(cmd())
	if copied != "/to-tickets" || svc.calls != 0 {
		t.Fatalf("copied %q, service calls %d", copied, svc.calls)
	}
	if !contains(m.View(), "Copied /to-tickets") {
		t.Fatalf("view = %q", m.View())
	}
}

// A waiting merge's Resume agent needs a macro picked, which only the web
// UI offers: Enter opens the pull request instead, and x has nothing to
// run (LEG-614).
func TestEnterOnAWaitingMergeOpensThePRAndNeverResumes(t *testing.T) {
	svc := &fakeService{items: []service.AttentionItem{{
		ID: "att-1", Title: "Review and merge PR #12", Producer: "workflows", SourceRevision: "r1", Urgency: "normal",
		SignalKind: service.AttentionSignalWorkflowMergeWaiting,
		Navigation: service.AttentionNavigation{Kind: "workflow_run", Target: "wr-1"},
		Actions: []service.AttentionAction{
			{ID: "open", Label: "Open run", Kind: "navigate"},
			{ID: "open_pr", Label: "Open PR", Kind: "navigate", Href: "https://github.com/acme/widget/pull/12"},
			{ID: "resume_agent", Label: "Resume agent", Kind: "execute", Picks: service.AttentionPicksMacro},
		},
	}}}
	var opened string
	m := New(svc)
	m.openURL = func(url string) error { opened = url; return nil }
	m, _ = m.Update(queueMsg{items: svc.items})
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter did nothing")
	}
	m, _ = m.Update(cmd())
	if opened != "https://github.com/acme/widget/pull/12" || svc.calls != 0 {
		t.Fatalf("opened %q, service calls %d", opened, svc.calls)
	}
	m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	if cmd != nil {
		m, _ = m.Update(cmd())
	}
	if svc.calls != 0 {
		t.Fatalf("x ran an action that needs a macro picked: %+v", svc.last)
	}
}

// workItem is a decision of a work item, as the work producer has it.
func workItem(kind string, on service.WorkActOn, href string) service.AttentionItem {
	return service.AttentionItem{
		ID: "att-work", Title: "Ship it", Reason: "#7 is ready to merge", Producer: service.WorkAttentionProducer, SignalKind: "work_" + kind, SourceRevision: "1", TaskID: "T-1", Urgency: "normal",
		NoDismiss: true, TaskKey: "LEG-1", WorkHref: "/mission/T-1", Decision: &service.WorkDecision{ID: kind + ":x", Kind: kind, Verb: "Merge #7", On: on},
		Navigation: service.AttentionNavigation{Kind: "work_item", Target: "T-1"},
		Actions:    []service.AttentionAction{{ID: "decide", Label: "Merge #7", Kind: "navigate", Intent: "primary", Href: href}, {ID: "open", Label: "Open LEG-1", Kind: "navigate", Href: "/mission/T-1"}},
	}
}

// Enter opens a decision: the pull request in the browser, the agent that asks
// here, any other page in the web UI, or says where.
func TestEnterOpensADecision(t *testing.T) {
	away := workItem(service.WorkDecideQuestion, service.WorkActOn{TaskID: "worker-task"}, "/board?highlight_task=T-1")
	away.Work = &service.CardWork{TaskID: "T-1", Worker: &service.WorkItemWorker{}}
	for _, c := range []struct {
		name, webURL string
		item         service.AttentionItem
		opens, info  string
		agent        string
	}{
		{name: "a merge", item: workItem(service.WorkDecideMerge, service.WorkActOn{}, "https://github.com/a/b/pull/7"), opens: "https://github.com/a/b/pull/7"},
		{name: "a gate", webURL: "https://desk:3080", item: workItem(service.WorkDecideGate, service.WorkActOn{RunID: "wr-1"}, "/workflows/runs/wr-1"), opens: "https://desk:3080/workflows/runs/wr-1"},
		{name: "a gate with no web UI", item: workItem(service.WorkDecideGate, service.WorkActOn{}, "/workflows/runs/wr-1"), info: "Open it in the web UI: /workflows/runs/wr-1"},
		{name: "an agent that asks", item: workItem(service.WorkDecideQuestion, service.WorkActOn{TaskID: "T-1"}, "/agents?task=T-1"), agent: "T-1"},
		{name: "a worker's agent that asks", webURL: "https://desk:3080", item: away, opens: "https://desk:3080/board?highlight_task=T-1"},
	} {
		var opened string
		m := New(&fakeService{})
		m.openURL = func(url string) error { opened = url; return nil }
		m.SetWebURL(c.webURL)
		m, _ = m.Update(queueMsg{items: []service.AttentionItem{c.item}})
		m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		agent := ""
		if cmd != nil {
			if msg, ok := cmd().(OpenAgentMsg); ok {
				agent = msg.TaskID
			}
		}
		if opened != c.opens || agent != c.agent || m.info != c.info {
			t.Errorf("%s: opened %q, agent %q, said %q", c.name, opened, agent, m.info)
		}
	}
}

// A decision says its verb, whether it is last known, and has no Dismiss.
func TestADecisionIsNotDismissedHere(t *testing.T) {
	svc := &fakeService{}
	m := New(svc)
	item := workItem(service.WorkDecideMerge, service.WorkActOn{}, "https://github.com/a/b/pull/7")
	m, _ = m.Update(queueMsg{items: []service.AttentionItem{item}})
	if view := m.View(); !contains(view, "[LEG-1 · Merge #7]") {
		t.Errorf("view %q", view)
	}
	m, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
	if cmd != nil || svc.calls != 0 || !contains(m.View(), "cannot be dismissed") {
		t.Errorf("D: %v, %d calls, %q", cmd != nil, svc.calls, m.View())
	}
	item.Decision.LastKnown = true
	m, _ = m.Update(queueMsg{items: []service.AttentionItem{item}})
	if view := m.View(); !contains(view, "last known") {
		t.Errorf("view %q", view)
	}
}
