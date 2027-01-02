package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// classify stands in for the route class table.
func classify(method, path string, _ []byte) (string, string) {
	switch {
	case method == "GET":
		return "read", "Read " + path
	case strings.HasPrefix(path, "/api/approvals/"):
		return "never", "Decide an approval"
	case path == "/api/restart" || strings.HasPrefix(path, "/api/config/settings/agents.sandbox"):
		return "risky", "Risky " + path
	}
	return "change", "Change " + path
}

type changeSetFixture struct {
	svc      *ChangeSetService
	devices  devicesFixture
	reeve    string
	mu       sync.Mutex
	ran      []string
	notes    []string
	restarts int
	failOn   string
}

func newChangeSetFixture(t *testing.T) *changeSetFixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	os.WriteFile(path, []byte(""), 0o600)
	t.Setenv("LEGATO_CONFIG", path)
	f := &changeSetFixture{devices: newDevicesFixture(t)}
	db := f.devices.db
	f.reeve, _ = db.CreateReeveTask(context.Background(), "The Reeve")
	f.svc = NewChangeSetService(ChangeSetOptions{
		Store: db, Approvals: f.devices.approvals, Settings: NewSettingsService(db, nil), Classify: classify,
		Run: func(_ context.Context, method, path string, _ []byte) (int, string, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.ran = append(f.ran, method+" "+path)
			if path == f.failOn {
				return 409, `{"error":"no such column"}`, nil
			}
			return 200, `{"ok":true}`, nil
		},
		Restart: func() { f.restarts++ },
		Notify: func(_ context.Context, _ string, text string) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.notes = append(f.notes, text)
		},
		RunningAgents: func(context.Context) []string { return []string{"T-1", "T-2"} },
		ClassifyLegato: func(args []string) (string, string) {
			if len(args) > 0 && args[0] == "serve" {
				return "never", "Run the web server"
			}
			return "risky", "Run legato " + strings.Join(args, " ")
		},
		RunLegato: func(_ context.Context, args []string) (int, string, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.ran = append(f.ran, "legato "+strings.Join(args, " "))
			return 0, "token lgi_xyz created", nil
		},
		Wait: 50 * time.Millisecond,
	})
	f.svc.Register()
	return f
}

func (f *changeSetFixture) decide(t *testing.T, approvalID, decision, note string) {
	t.Helper()
	if _, err := f.devices.approvals.Decide(context.Background(), approvalID, ApprovalDecision{Decision: decision, Option: map[string]string{ApprovalAllow: "allow", ApprovalDeny: "deny"}[decision], Feedback: note, By: "web"}); err != nil {
		t.Fatal(err)
	}
}

func TestAChangeSetIsOneApprovalAtItsStrictestLevelWithEveryCallInIt(t *testing.T) {
	f := newChangeSetFixture(t)
	ctx := context.Background()
	out, err := f.svc.Propose(ctx, f.reeve, "Rename the Doing column", []ChangeCall{
		{Kind: CallAPI, Method: "PATCH", Path: "/api/tasks/T-1", Body: json.RawMessage(`{"title":"x"}`)},
		{Kind: CallAPI, Method: "PUT", Path: "/api/config/settings/agents.reviews", Body: json.RawMessage(`{"value":false}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.State != "pending" || out.Level != LevelApprove {
		t.Fatalf("outcome = %+v", out)
	}
	approval, _ := f.devices.approvals.Get(ctx, out.ApprovalID)
	var details ChangeSetDetails
	json.Unmarshal(approval.Details, &details)
	if approval.Source != ApprovalSourceReeveChangeSet || approval.TaskID != f.reeve || len(details.Calls) != 2 || details.Reason != "Rename the Doing column" {
		t.Fatalf("approval = %+v / %+v", approval.Approval, details)
	}
	reviews := details.Calls[1]
	if reviews.Setting != "agents.reviews" || reviews.Before != true || reviews.After != false || !reviews.AppliesAtRestart {
		t.Fatalf("setting call = %+v", reviews)
	}
}

func TestANeverCallRefusesTheSet(t *testing.T) {
	f := newChangeSetFixture(t)
	_, err := f.svc.Propose(context.Background(), f.reeve, "approve it", []ChangeCall{{Kind: CallAPI, Method: "POST", Path: "/api/approvals/ap-1/decision"}})
	if !errors.Is(err, ErrNeverCall) {
		t.Fatalf("a never call: %v", err)
	}
}

func TestARiskySetNeedsASignatureOnceADeviceIsEnrolled(t *testing.T) {
	f := newChangeSetFixture(t)
	ctx := context.Background()
	out, _ := f.svc.Propose(ctx, f.reeve, "restart", []ChangeCall{{Kind: CallRestart}})
	if out.Level != LevelApprove {
		t.Fatalf("with no device: %s", out.Level)
	}
	f.devices.enroll(t, newPhone(t), "Pixel")
	out, _ = f.svc.Propose(ctx, f.reeve, "restart", []ChangeCall{{Kind: CallRestart}})
	approval, _ := f.devices.approvals.Get(ctx, out.ApprovalID)
	if out.Level != LevelSigned || !approval.Signed {
		t.Fatalf("with a device: %s, signed %v", out.Level, approval.Signed)
	}
}

// Approved, the set runs once, in order, a restart last, stopping at the
// first failure; the Reeve is told each call's result.
func TestAnApprovedSetRunsOnceInOrderAndStopsAtTheFirstFailure(t *testing.T) {
	f := newChangeSetFixture(t)
	ctx := context.Background()
	f.failOn = "/api/tasks/T-2"
	out, _ := f.svc.Propose(ctx, f.reeve, "tidy up", []ChangeCall{
		{Kind: CallRestart},
		{Kind: CallAPI, Method: "PATCH", Path: "/api/tasks/T-1"},
		{Kind: CallAPI, Method: "PATCH", Path: "/api/tasks/T-2"},
		{Kind: CallAPI, Method: "PATCH", Path: "/api/tasks/T-3"},
	})
	f.decide(t, out.ApprovalID, ApprovalAllow, "")
	if n := f.svc.RunQueued(ctx); n != 1 {
		t.Fatalf("ran %d sets", n)
	}
	if n := f.svc.RunQueued(ctx); n != 0 {
		t.Fatal("ran a set twice")
	}
	if strings.Join(f.ran, ",") != "PATCH /api/tasks/T-1,PATCH /api/tasks/T-2" || f.restarts != 0 {
		t.Fatalf("ran %v, restarts %d", f.ran, f.restarts)
	}
	if len(f.notes) != 1 || !strings.Contains(f.notes[0], "1 of 4 ran, 1 failed, 2 skipped") || !strings.Contains(f.notes[0], "no such column") {
		t.Fatalf("notes = %v", f.notes)
	}
	set, _ := f.devices.db.GetReeveChangeSet(ctx, out.ID)
	if set.State != store.ChangeSetFailed {
		t.Fatalf("state = %s", set.State)
	}
}

func TestARestartRunsLast(t *testing.T) {
	f := newChangeSetFixture(t)
	ctx := context.Background()
	out, _ := f.svc.Propose(ctx, f.reeve, "apply", []ChangeCall{{Kind: CallRestart}, {Kind: CallAPI, Method: "PATCH", Path: "/api/tasks/T-1"}})
	f.decide(t, out.ApprovalID, ApprovalAllow, "")
	f.svc.RunQueued(ctx)
	if len(f.ran) != 1 || f.restarts != 1 || !strings.Contains(f.notes[0], "restarts now") {
		t.Fatalf("ran %v, restarts %d, notes %v", f.ran, f.restarts, f.notes)
	}
}

// A denial after propose_changes stopped waiting reaches the Reeve with the
// person's note.
func TestADenialPassesTheNoteToTheReeve(t *testing.T) {
	f := newChangeSetFixture(t)
	ctx := context.Background()
	out, _ := f.svc.Propose(ctx, f.reeve, "turn reviews off", []ChangeCall{{Kind: CallAPI, Method: "PUT", Path: "/api/config/settings/agents.reviews", Body: json.RawMessage(`{"value":false}`)}})
	f.decide(t, out.ApprovalID, ApprovalDeny, "keep reviews on")
	if len(f.notes) != 1 || !strings.Contains(f.notes[0], "keep reviews on") || !strings.Contains(f.notes[0], "Do not propose the same change again") {
		t.Fatalf("notes = %v", f.notes)
	}
	if f.svc.RunQueued(ctx) != 0 || len(f.ran) != 0 {
		t.Fatal("a denied set ran")
	}
}

func TestAConfigEditIsCheckedShownAsADiffAndItsRestartCanBeLeftOut(t *testing.T) {
	f := newChangeSetFixture(t)
	ctx := context.Background()
	path := os.Getenv("LEGATO_CONFIG")
	os.WriteFile(path, []byte("# Mine.\ntheme: default\n"), 0o600)

	if _, err := f.svc.Propose(ctx, f.reeve, "bad edit", []ChangeCall{{Kind: CallConfigEdit, Edits: []ConfigEdit{{Key: "github.auth", Value: "nonsense"}}}}); err == nil || !strings.Contains(err.Error(), "does not load") {
		t.Fatalf("an edit that does not load: %v", err)
	}

	out, err := f.svc.Propose(ctx, f.reeve, "Nerd Font icons", []ChangeCall{
		{Kind: CallConfigEdit, Edits: []ConfigEdit{{Key: "icons", Value: "nerdfonts"}}},
		{Kind: CallRestart, Optional: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	approval, _ := f.devices.approvals.Get(ctx, out.ApprovalID)
	var details ChangeSetDetails
	json.Unmarshal(approval.Details, &details)
	if !strings.Contains(details.Calls[0].Diff, "+ icons: nerdfonts") || details.Calls[0].Check != "loads" {
		t.Fatalf("edit call = %+v", details.Calls[0])
	}
	if len(approval.Options) != 3 || approval.Options[1].ID != OptionNoRestart {
		t.Fatalf("options = %+v", approval.Options)
	}

	if _, err := f.devices.approvals.Decide(ctx, out.ApprovalID, ApprovalDecision{Decision: ApprovalAllow, Option: OptionNoRestart, By: "web"}); err != nil {
		t.Fatal(err)
	}
	f.svc.RunQueued(ctx)
	if file, _ := os.ReadFile(path); !strings.Contains(string(file), "icons: nerdfonts") || !strings.Contains(string(file), "# Mine.") {
		t.Fatalf("config.yaml = %s", file)
	}
	if f.restarts != 0 || !strings.Contains(f.notes[0], "next restart") {
		t.Fatalf("restarts %d, notes %v", f.restarts, f.notes)
	}
}

// After a restart a set asked for, the Reeve is told Legato is back, with
// each step's result and the settings now in effect; once.
func TestLegatoIsBackIsSentAfterARestartOnce(t *testing.T) {
	f := newChangeSetFixture(t)
	ctx := context.Background()
	out, _ := f.svc.Propose(ctx, f.reeve, "turn reviews off", []ChangeCall{
		{Kind: CallAPI, Method: "PUT", Path: "/api/config/settings/agents.reviews", Body: json.RawMessage(`{"value":false}`)},
		{Kind: CallRestart},
	})
	f.decide(t, out.ApprovalID, ApprovalAllow, "")
	f.svc.RunQueued(ctx)
	if f.restarts != 1 {
		t.Fatal("no restart")
	}
	// The process that restarted it reports nothing; the next one does.
	if n := f.svc.ReportRestarts(ctx, time.Now().Add(-time.Hour), "v1.2.3"); n != 0 {
		t.Fatal("reported before the restart")
	}
	back := time.Now().Add(time.Second)
	if n := f.svc.ReportRestarts(ctx, back, "v1.2.3"); n != 1 {
		t.Fatalf("reported %d", n)
	}
	last := f.notes[len(f.notes)-1]
	for _, want := range []string{"Legato is back", "v1.2.3", "turn reviews off", "1. ", "applied", "Now in effect: agents.reviews"} {
		if !strings.Contains(last, want) {
			t.Fatalf("message lacks %q:\n%s", want, last)
		}
	}
	if n := f.svc.ReportRestarts(ctx, back, "v1.2.3"); n != 0 {
		t.Fatal("reported twice")
	}
}

func TestAnImportIsOneChangeSetToApprove(t *testing.T) {
	f := newChangeSetFixture(t)
	ctx := context.Background()
	exported := []byte("agents:\n  reviews: false\nweb:\n  port: \"4000\"\nworkspaces:\n  - name: Home\n    color: '#00ff00'\n")
	out, err := f.svc.ProposeImport(ctx, exported, "legato config import")
	if err != nil {
		t.Fatal(err)
	}
	if out.Calls != 2 || len(out.Skipped) != 1 || out.Skipped[0] != "web.port" {
		t.Fatalf("outcome = %+v", out)
	}
	approval, _ := f.devices.approvals.Get(ctx, out.ApprovalID)
	if approval.Source != ApprovalSourceReeveChangeSet || approval.Status != store.ApprovalPending {
		t.Fatalf("approval = %+v", approval.Approval)
	}
	f.decide(t, out.ApprovalID, ApprovalAllow, "")
	f.svc.RunQueued(ctx)
	if strings.Join(f.ran, ",") != "PUT /api/config/settings/agents.reviews,PUT /api/config/lists/workspaces/Home" {
		t.Fatalf("ran %v", f.ran)
	}
	if _, err := f.svc.ProposeImport(ctx, []byte("github:\n  auth: nonsense\n"), "x"); err == nil {
		t.Fatal("imported a file that does not load")
	}
}

func TestALegatoCommandRunsOnTheHostOnceApproved(t *testing.T) {
	f := newChangeSetFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Propose(ctx, f.reeve, "serve", []ChangeCall{{Kind: CallLegato, Args: []string{"serve"}}}); !errors.Is(err, ErrNeverCall) {
		t.Fatalf("a never command: %v", err)
	}
	out, err := f.svc.Propose(ctx, f.reeve, "a token for Argus", []ChangeCall{{Kind: CallLegato, Args: []string{"integration", "token", "create", "argus"}}})
	if err != nil {
		t.Fatal(err)
	}
	f.decide(t, out.ApprovalID, ApprovalAllow, "")
	f.svc.RunQueued(ctx)
	if len(f.ran) != 1 || f.ran[0] != "legato integration token create argus" || !strings.Contains(f.notes[0], "1 of 1 ran") {
		t.Fatalf("ran %v, notes %v", f.ran, f.notes)
	}
}

// An Attention item's action on a pending approval decides it, as a
// device's acts on approval devices: never the Reeve's, through any route.
func TestAnAttentionActionOnAnApprovalIsNeverTheReeves(t *testing.T) {
	f := newChangeSetFixture(t)
	ctx := context.Background()
	db := f.devices.db
	approvalItem, _, err := db.UpsertAttentionItem(ctx, store.AttentionItem{ID: "att-ap", Producer: "approvals", SourceKey: "ap-1", Title: "Run a command", Category: "approval", Urgency: "high", SignalKind: "approval", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	other, _, _ := db.UpsertAttentionItem(ctx, store.AttentionItem{ID: "att-restart", Producer: "settings", SourceKey: "restart", Title: "Restart", Category: "maintenance", Urgency: "normal", SignalKind: "settings_restart", Status: "open"})
	for _, path := range []string{"/api/attention/" + approvalItem.ID + "/actions/allow:once", "/api/attention/att-missing/actions/allow:once"} {
		if _, err := f.svc.Propose(ctx, f.reeve, "allow it", []ChangeCall{{Kind: CallAPI, Method: "POST", Path: path}}); !errors.Is(err, ErrNeverCall) {
			t.Fatalf("%s: %v", path, err)
		}
	}
	if _, err := f.svc.Propose(ctx, f.reeve, "restart", []ChangeCall{{Kind: CallAPI, Method: "POST", Path: "/api/attention/" + other.ID + "/actions/restart"}}); err != nil {
		t.Fatalf("another item's action: %v", err)
	}
}

// A call whose method or path is not a plain route of Legato's API is
// refused before it is classed or put to the person.
func TestAMalformedOrNoncanonicalAPICallIsRefused(t *testing.T) {
	f := newChangeSetFixture(t)
	for _, call := range []ChangeCall{
		{Kind: CallAPI, Method: "DELETE", Path: "/api/tasks/hello world"},
		{Kind: CallAPI, Method: "DELETE", Path: "/api/tasks/a\x00b"},
		{Kind: CallAPI, Method: "DELETE", Path: "/api//tasks/T-1"},
		{Kind: CallAPI, Method: "DELETE", Path: "/api/tasks/../board"},
		{Kind: CallAPI, Method: "BREW", Path: "/api/tasks/T-1"},
		{Kind: CallAPI, Method: "GET HTTP/1.1", Path: "/api/tasks"},
	} {
		if _, err := f.svc.Propose(context.Background(), f.reeve, "x", []ChangeCall{call}); err == nil {
			t.Errorf("%s %q was accepted", call.Method, call.Path)
		}
	}
	if _, err := f.svc.Propose(context.Background(), f.reeve, "ok", []ChangeCall{{Kind: CallAPI, Method: "PATCH", Path: "/api/tasks/T-1?x=1"}}); err != nil {
		t.Fatalf("a plain call was refused: %v", err)
	}
}

// An answer that redirects is not a success: the call did not happen.
func TestARedirectedCallFails(t *testing.T) {
	f := newChangeSetFixture(t)
	ctx := context.Background()
	f.svc.opts.Run = func(context.Context, string, string, []byte) (int, string, error) { return 301, "", nil }
	out, err := f.svc.Propose(ctx, f.reeve, "move", []ChangeCall{{Kind: CallAPI, Method: "DELETE", Path: "/api/tasks/T-1"}})
	if err != nil {
		t.Fatal(err)
	}
	f.decide(t, out.ApprovalID, ApprovalAllow, "")
	f.svc.RunQueued(ctx)
	if len(f.notes) != 1 || !strings.Contains(f.notes[0], "1 failed") {
		t.Fatalf("notes %v", f.notes)
	}
}

// A config.yaml edit that touches one of the Reeve's own rules (the key
// itself, a parent of it or a part of it) needs a signature: refused with
// no device enrolled, signed once one is.
func TestAConfigEditOfAnOwnRuleNeedsASignature(t *testing.T) {
	f := newChangeSetFixture(t)
	ctx := context.Background()
	os.WriteFile(os.Getenv("LEGATO_CONFIG"), []byte("theme: default\n"), 0o600)
	for _, key := range []string{"reeve.levels.risky", "reeve.levels", "reeve", "reeve.host_operations"} {
		value := any("approve")
		switch key {
		case "reeve.levels":
			value = map[string]any{"risky": "approve"}
		case "reeve":
			value = map[string]any{"levels": map[string]any{"risky": "approve"}}
		case "reeve.host_operations":
			value = false
		}
		_, err := f.svc.Propose(ctx, f.reeve, "x", []ChangeCall{{Kind: CallConfigEdit, Edits: []ConfigEdit{{Key: key, Value: value}}}})
		if !errors.Is(err, ErrNoDeviceEnrolled) {
			t.Errorf("%s with no device: %v", key, err)
		}
	}
	f.devices.enroll(t, newPhone(t), "Pixel")
	out, err := f.svc.Propose(ctx, f.reeve, "x", []ChangeCall{{Kind: CallConfigEdit, Edits: []ConfigEdit{{Key: "reeve.levels.risky", Value: "approve"}}}})
	if err != nil || out.Level != LevelSigned {
		t.Fatalf("with a device: %+v, %v", out, err)
	}
	// Any other key stays at its class's level.
	if _, err := f.svc.Propose(ctx, f.reeve, "x", []ChangeCall{{Kind: CallConfigEdit, Edits: []ConfigEdit{{Key: "reeve.idle_timeout", Value: "1h"}}}}); err != nil {
		t.Fatal(err)
	}
}

// The Reeve's answer, a change set that messages the agent, reaches the
// agent its address names and ends that agent's wait on it, and no other's:
// by execution ID (a reviewer's too), or by agent ID (LEG-613). The change
// set's legato agent message is routed through the agent service, as the
// host runs it.
func TestTheReevesAnswerEndsTheAgentsWait(t *testing.T) {
	f := newChangeSetFixture(t)
	ctx := context.Background()
	db := f.devices.db
	mt := newMockTmux()
	agents := NewAgentService(db, mt, t.TempDir())
	f.svc.opts.RunLegato = func(ctx context.Context, args []string) (int, string, error) {
		if len(args) == 4 && args[0] == "agent" && args[1] == "message" {
			// codeeval-ignore lost-errors/error-to-success: a fake of RunLegato, whose contract is a command's exit code and output: a refused message is exit 1, not a failure to run
			if err := agents.SendPeerMessage(ctx, "", args[2], args[3]); err != nil {
				return 1, err.Error(), nil
			}
			return 0, "sent", nil
		}
		return 1, "not routed", nil
	}
	createTask(t, db, "T-1")
	execution := map[string]string{}
	for _, slot := range []string{store.SlotMain, "reviewer"} {
		opts := AgentSpawnOptions{AgentKind: "shell", WorkingDir: t.TempDir()}
		if slot != store.SlotMain {
			opts.Slot = slot
		}
		if err := agents.SpawnAgent(ctx, "T-1", 0, 0, opts); err != nil {
			t.Fatal(err)
		}
		session, err := db.GetAgentSessionInSlot(ctx, "T-1", slot)
		if err != nil {
			t.Fatal(err)
		}
		execution[slot] = session.ExecutionID
		if _, err := MessageReeve(ctx, db, "T-1", session.ExecutionID, ReeveMessageQuestion, "One PR or two?", time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	waiting := func(slot string) bool {
		t.Helper()
		session, err := db.GetAgentSessionInSlot(ctx, "T-1", slot)
		if err != nil {
			t.Fatal(err)
		}
		return session.ReeveWaitSince != ""
	}
	received := func(tmux string) bool {
		mt.mu.Lock()
		defer mt.mu.Unlock()
		for _, m := range mt.sentMultiline[tmux] {
			if strings.Contains(m, "One PR.") {
				return true
			}
		}
		return false
	}
	answer := func(address string) {
		t.Helper()
		out, err := f.svc.Propose(ctx, f.reeve, "answer", []ChangeCall{{Kind: CallLegato, Args: []string{"agent", "message", address, "One PR."}}})
		if err != nil {
			t.Fatal(err)
		}
		f.decide(t, out.ApprovalID, ApprovalAllow, "")
		f.svc.RunQueued(ctx)
	}

	answer(execution["reviewer"])
	if !received("legato-T-1_reviewer") || received("legato-T-1") {
		t.Fatal("an answer to the reviewer's execution did not reach the reviewer alone")
	}
	if waiting("reviewer") || !waiting(store.SlotMain) {
		t.Fatalf("after answering the reviewer: reviewer waits %v, main waits %v", waiting("reviewer"), waiting(store.SlotMain))
	}
	answer("T-1")
	if !received("legato-T-1") || waiting(store.SlotMain) {
		t.Fatal("the Reeve answered the main agent and it still waits, or was not told")
	}
}

func TestReeveSupervisionChangeReports(t *testing.T) {
	f := newChangeSetFixture(t)
	ctx := t.Context()
	f.svc.opts.Run = func(_ context.Context, method, path string, _ []byte) (int, string, error) {
		if method == "PUT" {
			return 409, `{"error":"stale","yaml":"hidden"}`, nil
		}
		return 201, `{"run":{"id":"wr-demo","definition_json":"hidden`, nil // localAPI caps responses at 64 KiB
	}
	out, err := f.svc.Propose(ctx, f.reeve, "demo", []ChangeCall{
		{Kind: CallAPI, Method: "POST", Path: "/api/workflows/demo/runs"},
		{Kind: CallAPI, Method: "PUT", Path: "/api/workflows/demo/file"},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.decide(t, out.ApprovalID, ApprovalAllow, "")
	f.svc.RunQueued(ctx)
	notes := strings.Join(f.notes, " ")
	if strings.Contains(notes, "hidden") || !strings.Contains(notes, "wr-demo") || !strings.Contains(notes, "stale") {
		t.Fatal(notes)
	}
}
