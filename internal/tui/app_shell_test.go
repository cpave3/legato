package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/agents"
	"github.com/cpave3/legato/internal/tui/statusbar"
	"github.com/cpave3/legato/internal/tui/theme"
)

type fakeShells struct {
	opened []string
	err    error
}

func (f *fakeShells) Open(_ context.Context, agentID string, _, _ int) (service.OperatorShell, bool, error) {
	f.opened = append(f.opened, agentID)
	if f.err != nil {
		return service.OperatorShell{}, false, f.err
	}
	return service.OperatorShell{AgentID: "T1_shell", TaskID: "T1", TmuxSession: "legato-T1_shell", WorkingDir: "/w"}, false, nil
}

func TestOpenShellOpensItThenAttachesToIt(t *testing.T) {
	t.Parallel()
	shells := &fakeShells{}
	app := NewApp(AppOptions{Board: &fakeBoardService{}, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode"), Shells: shells})
	_, cmd := updateApp(app, agents.OpenShellMsg{AgentID: "T1_reviewer"})
	if cmd == nil {
		t.Fatal("expected a command")
	}
	msg, ok := cmd().(shellOpenedMsg)
	if !ok || msg.session != "legato-T1_shell" {
		t.Fatalf("message = %#v, want the shell's session to attach to", msg)
	}
	if len(shells.opened) != 1 || shells.opened[0] != "T1_reviewer" {
		t.Fatalf("opened %v", shells.opened)
	}
}

func TestOpenShellSaysWhyItCannot(t *testing.T) {
	t.Parallel()
	shells := &fakeShells{err: service.ErrShellNoFolder}
	app := NewApp(AppOptions{Board: &fakeBoardService{}, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode"), Shells: shells})
	_, cmd := updateApp(app, agents.OpenShellMsg{AgentID: "T1"})
	msg, ok := cmd().(statusbar.ErrorMsg)
	if !ok || !strings.Contains(msg.Text, "Could not open a shell") || !strings.Contains(msg.Text, service.ErrShellNoFolder.Error()) {
		t.Fatalf("message = %#v", msg)
	}

	app = newTestApp()
	_, cmd = updateApp(app, agents.OpenShellMsg{AgentID: "T1"})
	if msg, ok := cmd().(statusbar.ErrorMsg); !ok || msg.Text == "" {
		t.Fatalf("without shells: %#v", msg)
	}
}
