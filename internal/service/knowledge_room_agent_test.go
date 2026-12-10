package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

const prd = `# PRD

## Goals

Ship rooms.

## Scope

### In scope

Live edits.

### Out of scope

Rich text.
`

// edited applies an agent's edit to text the way a room does.
func edited(t *testing.T, text string, edit RoomEdit) (string, error) {
	t.Helper()
	cs, err := roomEditChange(text, edit)
	if err != nil {
		return "", err
	}
	out, err := cs.Apply(text)
	if err != nil {
		t.Fatal(err)
	}
	return out, nil
}

func wantRoomError(t *testing.T, err error, code string) *RoomEditError {
	t.Helper()
	var rerr *RoomEditError
	if !errors.As(err, &rerr) || rerr.Code != code {
		t.Fatalf("err = %v, want %s", err, code)
	}
	return rerr
}

func TestAReplaceChangesTheOneExactTextItNames(t *testing.T) {
	t.Parallel()
	got, err := edited(t, prd, RoomEdit{Op: "replace", Find: "Ship rooms.", Replace: "Ship rooms by Friday."})
	if err != nil || got != strings.Replace(prd, "Ship rooms.", "Ship rooms by Friday.", 1) {
		t.Fatalf("replace: %q %v", got, err)
	}
	rerr := wantRoomError(t, func() error {
		_, err := edited(t, prd, RoomEdit{Op: "replace", Find: "scope", Replace: "x"})
		return err
	}(), "ambiguous")
	if len(rerr.Matches) != 2 || !strings.Contains(rerr.Matches[0], "line 9") {
		t.Fatalf("an ambiguous find names its matches: %+v", rerr.Matches)
	}
	got, err = edited(t, prd, RoomEdit{Op: "replace", Find: "scope", Replace: "SCOPE", Occurrence: 2})
	if err != nil || !strings.Contains(got, "### Out of SCOPE") || !strings.Contains(got, "### In scope") {
		t.Fatalf("the second occurrence: %q %v", got, err)
	}
	wantRoomError(t, func() error {
		_, err := edited(t, prd, RoomEdit{Op: "replace", Find: "Ship boats.", Replace: "x"})
		return err
	}(), "not_found")
	wantRoomError(t, func() error { _, err := edited(t, prd, RoomEdit{Op: "replace", Find: "", Replace: "x"}); return err }(), "invalid_input")
}

func TestASectionIsReplacedUnderItsHeadingByNameOrPath(t *testing.T) {
	t.Parallel()
	got, err := edited(t, prd, RoomEdit{Op: "replace_section", Heading: "Scope > Out of scope", Body: "Rich text.\nTables.\n"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(got, "### Out of scope\n\nRich text.\nTables.\n") {
		t.Fatalf("the last section:\n%s", got)
	}
	got, err = edited(t, prd, RoomEdit{Op: "replace_section", Heading: "goals", Body: "Ship rooms and voice."})
	if err != nil || !strings.Contains(got, "## Goals\n\nShip rooms and voice.\n\n## Scope") {
		t.Fatalf("a middle section keeps the blank line before the next heading:\n%s %v", got, err)
	}
	// A section holds its sub-sections: Scope's body is everything to the end.
	got, err = edited(t, prd, RoomEdit{Op: "replace_section", Heading: "Scope", Body: "Everything."})
	if err != nil || !strings.HasSuffix(got, "## Scope\n\nEverything.\n") {
		t.Fatalf("a section with sub-sections:\n%s %v", got, err)
	}
	wantRoomError(t, func() error {
		_, err := edited(t, prd, RoomEdit{Op: "replace_section", Heading: "Risks", Body: "x"})
		return err
	}(), "not_found")
}

func TestHeadingsInsideCodeBlocksAreNotSections(t *testing.T) {
	t.Parallel()
	text := "# Doc\n\n```\n# not a heading\n```\n\n## Real\n\nBody.\n"
	read := roomOutline(text)
	if len(read) != 2 || read[1].Path != "Doc > Real" || read[1].Line != 7 {
		t.Fatalf("outline: %+v", read)
	}
}

func TestAnInsertGoesAtTheEndOfASectionOrBesideText(t *testing.T) {
	t.Parallel()
	got, err := edited(t, prd, RoomEdit{Op: "insert", AfterHeading: "Goals", Text: "Ship voice."})
	if err != nil || !strings.Contains(got, "## Goals\n\nShip rooms.\n\nShip voice.\n\n## Scope") {
		t.Fatalf("after a heading:\n%s %v", got, err)
	}
	got, err = edited(t, prd, RoomEdit{Op: "insert", AfterText: "Live edits.", Text: " Cursors too."})
	if err != nil || !strings.Contains(got, "Live edits. Cursors too.\n") {
		t.Fatalf("after text: %q %v", got, err)
	}
	got, err = edited(t, prd, RoomEdit{Op: "insert", BeforeText: "Rich text.", Text: "Not "})
	if err != nil || !strings.Contains(got, "Not Rich text.") {
		t.Fatalf("before text: %q %v", got, err)
	}
	got, err = edited(t, prd, RoomEdit{Op: "insert", At: "end", Text: "## Risks\n\nNone yet."})
	if err != nil || !strings.HasSuffix(got, "Rich text.\n\n## Risks\n\nNone yet.\n") {
		t.Fatalf("at the end:\n%s %v", got, err)
	}
	got, err = edited(t, prd, RoomEdit{Op: "insert", At: "start", Text: "Draft."})
	if err != nil || !strings.HasPrefix(got, "Draft.\n\n# PRD") {
		t.Fatalf("at the start:\n%s %v", got, err)
	}
	wantRoomError(t, func() error { _, err := edited(t, prd, RoomEdit{Op: "insert", Text: "x"}); return err }(), "invalid_input")
}

func TestADeleteRemovesTheExactText(t *testing.T) {
	t.Parallel()
	got, err := edited(t, prd, RoomEdit{Op: "delete", Find: "\n### In scope\n\nLive edits.\n"})
	if err != nil || strings.Contains(got, "In scope") {
		t.Fatalf("delete: %q %v", got, err)
	}
}

func TestEditsCountPositionsInUTF16(t *testing.T) {
	t.Parallel()
	text := "😀 Goals: ship.\n"
	got, err := edited(t, text, RoomEdit{Op: "replace", Find: "ship", Replace: "ship 🚀"})
	if err != nil || got != "😀 Goals: ship 🚀.\n" {
		t.Fatalf("an edit after an emoji: %q %v", got, err)
	}
}

// recordingMessages keeps what rooms send agents.
type recordingMessages struct {
	mu   sync.Mutex
	sent map[string][]string
}

func (r *recordingMessages) QueueMessage(_ context.Context, taskID, message string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sent == nil {
		r.sent = map[string][]string{}
	}
	r.sent[taskID] = append(r.sent[taskID], message)
	return nil
}

// to is what taskID was sent, once count messages have reached it (they
// are sent in the background).
func (r *recordingMessages) to(taskID string, count int) []string {
	for range 200 {
		r.mu.Lock()
		got := append([]string(nil), r.sent[taskID]...)
		r.mu.Unlock()
		if len(got) >= count {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.sent[taskID]...)
}

// pairableAgent puts a running main-slot agent on a task, with its
// execution, and gives it as a room's caller.
func pairableAgent(t *testing.T, db *store.Store, taskID string) RoomCaller {
	t.Helper()
	ctx := context.Background()
	if err := db.CreateTask(ctx, store.Task{ID: taskID, Title: "Refine " + taskID, Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	id, err := db.InsertAgentSessionReturningID(ctx, store.AgentSession{TaskID: taskID, TmuxSession: "legato-" + taskID, Command: "claude", AgentKind: "claude-code", Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	execID := "ex-" + taskID
	if err := db.CreateExecution(ctx, store.Execution{ID: execID, Kind: store.ExecutionInteractive, Status: store.ExecutionRunning,
		TaskID: taskID, ExecutionTaskID: taskID, TaskTitle: "Refine " + taskID, AgentSessionID: &id, AgentKind: "claude-code", StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	return RoomCaller{Task: taskID, Execution: execID}
}

var callerA = RoomCaller{Task: "T-A", Execution: "ex-T-A"}

func pairedRoom(t *testing.T) (*roomFixture, *recordingMessages, KnowledgeRoomView) {
	t.Helper()
	messages := &recordingMessages{}
	f := newRoomFixtureTelling(t, messages)
	f.page(t, "PRD.md", prd)
	pairableAgent(t, f.db, "T-A")
	room, err := f.rooms.Open(context.Background(), "PRD.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.rooms.Pair(context.Background(), room.ID, "T-A"); err != nil {
		t.Fatal(err)
	}
	return f, messages, room
}

func TestPairingARoomTellsTheAgentHowToEditIt(t *testing.T) {
	t.Parallel()
	f, messages, room := pairedRoom(t)
	sent := messages.to("T-A", 1)
	if len(sent) != 1 || !strings.HasPrefix(sent[0], "[legato room] ") || !strings.Contains(sent[0], `"PRD.md"`) || !strings.Contains(sent[0], "room_replace") || !strings.Contains(sent[0], "Scope > Out of scope") {
		t.Fatalf("the pairing message: %q", sent)
	}
	got := f.get(t, room.ID)
	if got.PairedTask != "T-A" || !got.PairedRunning || got.PairedKind != "claude-code" || got.PairedTitle != "Refine T-A" {
		t.Fatalf("the paired room: %+v", got.KnowledgeRoomState)
	}
}

func TestMovingARoomToAnotherAgentTellsTheFirstItIsNoLongerPaired(t *testing.T) {
	t.Parallel()
	f, messages, room := pairedRoom(t)
	pairableAgent(t, f.db, "T-B")
	if err := f.rooms.Pair(context.Background(), room.ID, "T-B"); err != nil {
		t.Fatal(err)
	}
	// Each message is sent in the background, so they may land in any order.
	sent := messages.to("T-A", 2)
	told := false
	for _, message := range sent {
		told = told || (strings.HasPrefix(message, "[legato room] ") && strings.Contains(message, "no longer"))
	}
	if len(sent) != 2 || !told {
		t.Fatalf("the first agent heard: %q", sent)
	}
	if _, err := f.rooms.AgentEdit(context.Background(), callerA, "PRD.md", RoomEdit{Op: "replace", Find: "Ship rooms.", Replace: "x"}); err == nil {
		t.Fatal("the agent that is no longer paired could still edit")
	} else {
		wantRoomError(t, err, "not_paired")
	}
}

func TestAPairCanOnlyBeARunningAgent(t *testing.T) {
	t.Parallel()
	f, _, room := pairedRoom(t)
	if err := f.rooms.Pair(context.Background(), room.ID, "T-none"); !errors.Is(err, ErrKnowledgeRoomAgentNotRunning) {
		t.Fatalf("pairing with no running agent: %v", err)
	}
}

func TestThePairedAgentsEditAppliesAtTheHeadAndIsMarkedAsTheAgents(t *testing.T) {
	t.Parallel()
	f, _, room := pairedRoom(t)
	ctx := context.Background()
	// The operator types first; the agent's anchor still finds its text.
	f.push(t, room.ID, 0, prd, 0, 0, "Draft. ")
	done, err := f.rooms.AgentEdit(ctx, callerA, "prd", RoomEdit{Op: "replace", Find: "Ship rooms.", Replace: "Ship rooms by Friday."})
	if err != nil {
		t.Fatal(err)
	}
	if done.Version != 2 || !strings.Contains(done.Excerpt, "Ship rooms by Friday.") || done.Path != "PRD.md" {
		t.Fatalf("the edit's answer: %+v", done)
	}
	if got := f.get(t, room.ID); !strings.HasPrefix(got.Text, "Draft. # PRD") || !strings.Contains(got.Text, "Ship rooms by Friday.") {
		t.Fatalf("the room after both edits:\n%s", got.Text)
	}
	updates, _ := f.rooms.Updates(ctx, room.ID, 1)
	if len(updates) != 1 || updates[0].AuthorKind != RoomAuthorAgent || updates[0].Author != "T-A" {
		t.Fatalf("the agent's update: %+v", updates)
	}
	read, err := f.rooms.AgentRead(ctx, callerA, "PRD.md")
	if err != nil || read.Version != 2 || !strings.Contains(read.Text, "by Friday") || len(read.Outline) != 4 { // "Draft. # PRD" is no heading
		t.Fatalf("room_read: %+v %v", read, err)
	}
}

func TestAnAgentWithNoRoomOpenOnThePageIsToldToUseKnowledgeEdit(t *testing.T) {
	t.Parallel()
	f := newRoomFixture(t)
	f.page(t, "PRD.md", prd)
	_, err := f.rooms.AgentRead(context.Background(), callerA, "PRD.md")
	rerr := wantRoomError(t, err, "not_paired")
	if !strings.Contains(rerr.Message, "knowledge_edit") {
		t.Fatalf("the refusal: %v", rerr)
	}
}

func TestWhatTheOperatorSaysInARoomGoesToItsAgentMarkedAsSpoken(t *testing.T) {
	t.Parallel()
	f, messages, room := pairedRoom(t)
	if err := f.rooms.Say(context.Background(), room.ID, "tighten the goals"); err != nil {
		t.Fatal(err)
	}
	sent := messages.to("T-A", 2)
	if len(sent) != 2 || sent[1] != "[legato room voice] tighten the goals" && sent[0] != "[legato room voice] tighten the goals" {
		t.Fatalf("the agent heard %q", sent)
	}
	if err := f.rooms.Unpair(context.Background(), room.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.rooms.Say(context.Background(), room.ID, "anyone?"); !errors.Is(err, ErrKnowledgeRoomNoAgent) {
		t.Fatalf("speaking in a room with no agent: %v", err)
	}
}

func TestARoomPairsWithNoReeveBlindOrEvalSession(t *testing.T) {
	t.Parallel()
	f, _, room := pairedRoom(t)
	ctx := context.Background()
	blind := pairableAgent(t, f.db, "T-blind")
	if err := f.db.SetExecutionBlind(ctx, blind.Execution); err != nil {
		t.Fatal(err)
	}
	shadow := pairableAgent(t, f.db, "T-shadow")
	if err := f.db.SetExecutionEvalMark(ctx, shadow.Execution, store.ExecutionEvalShadow); err != nil {
		t.Fatal(err)
	}
	reeve, err := f.db.CreateReeveTask(ctx, "The Reeve")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.InsertAgentSessionReturningID(ctx, store.AgentSession{TaskID: reeve, TmuxSession: "legato-" + reeve, Command: "claude", AgentKind: "claude-code", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	for _, task := range []string{blind.Task, shadow.Task, reeve} {
		if err := f.rooms.Pair(ctx, room.ID, task); !errors.Is(err, ErrKnowledgeRoomAgentRefused) {
			t.Fatalf("pairing with %s: %v", task, err)
		}
	}
}

func TestOnlyThePairedTasksRunningMainAgentEditsTheRoom(t *testing.T) {
	t.Parallel()
	f, _, _ := pairedRoom(t)
	ended := RoomCaller{Task: "T-A", Execution: "ex-an-earlier-one"}
	_, err := f.rooms.AgentEdit(context.Background(), ended, "PRD.md", RoomEdit{Op: "replace", Find: "Ship rooms.", Replace: "x"})
	wantRoomError(t, err, "not_paired")
	if _, err := f.rooms.AgentRead(context.Background(), RoomCaller{Task: "T-A"}, "PRD.md"); err == nil {
		t.Fatal("a caller with no execution read the room")
	}
}

func TestRoomReadGivesWhatTheOperatorSelectedWhereItIsNow(t *testing.T) {
	t.Parallel()
	f, _, room := pairedRoom(t)
	ctx := context.Background()
	at := strings.Index(prd, "Live edits.")
	if err := f.rooms.SetSelection(ctx, room.ID, at, at+len("Live edits."), 0); err != nil {
		t.Fatal(err)
	}
	f.push(t, room.ID, 0, prd, 0, 0, "Draft. ")
	read, err := f.rooms.AgentRead(ctx, callerA, "PRD.md")
	if err != nil || read.Selected != "Live edits." {
		t.Fatalf("selected %q, %v", read.Selected, err)
	}
	if err := f.rooms.SetSelection(ctx, room.ID, 0, 0, 1); err != nil {
		t.Fatal(err)
	}
	if read, _ := f.rooms.AgentRead(ctx, callerA, "PRD.md"); read.Selected != "" {
		t.Fatalf("a cleared selection: %q", read.Selected)
	}
}

func TestClosingARoomTellsItsAgent(t *testing.T) {
	t.Parallel()
	f, messages, room := pairedRoom(t)
	if err := f.rooms.Close(context.Background(), room.ID); err != nil {
		t.Fatal(err)
	}
	told := false
	for _, message := range messages.to("T-A", 2) {
		told = told || (strings.HasPrefix(message, "[legato room] ") && strings.Contains(message, "closed the room"))
	}
	if !told {
		t.Fatalf("the agent heard %q", messages.to("T-A", 2))
	}
}

func TestOutlineEdgeCases(t *testing.T) {
	t.Parallel()
	text := "# Lang\n\n## C#\n\n````\n```\n# inside\n```\n````\n\n## Go ##\n"
	var paths []string
	for _, h := range roomOutline(text) {
		paths = append(paths, h.Path)
	}
	if strings.Join(paths, "|") != "Lang|Lang > C#|Lang > Go" {
		t.Fatalf("outline %q", paths)
	}
	_, err := roomEditChange(prd, RoomEdit{Op: "insert", Text: "x", AfterText: "Ship", At: "end"})
	wantRoomError(t, err, "invalid_input")
}
