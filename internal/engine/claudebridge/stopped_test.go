package claudebridge

import (
	"errors"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
	"time"
)

// stoppedHarness is a bridge whose host can type, with what it typed and the
// held counts it reported.
func stoppedHarness(t *testing.T, typeErr error) (h *harness, typed chan string, held chan int, tick func(time.Duration)) {
	t.Helper()
	commands := &commandLog{lines: make(chan map[string]any, 64)}
	typed, held = make(chan string, 8), make(chan int, 8)
	now := make(chan time.Time, 1)
	now <- time.UnixMilli(1_700_000_000_000)
	bridge := New(Options{
		DecisionKey: "test-host-decision-key", TaskID: "task-1", Commands: commands,
		Now:                 func() time.Time { at := <-now; now <- at; return at },
		TypeOperatorMessage: func(text string) error { typed <- text; return typeErr },
		OnHeld:              func(n int) error { held <- n; return nil },
	})
	server := httptest.NewServer(bridge.Handler())
	private, _ := url.Parse(server.URL)
	private.User = url.UserPassword("legato", "test-host-decision-key")
	server.URL = private.String()
	t.Cleanup(func() { bridge.Close(); server.Close() })
	h = &harness{t: t, bridge: bridge, server: server, commands: commands}
	h.mod(map[string]any{"type": "hello", "sessionId": "s", "cwd": "/w"})
	if n := receive(t, held); n != 0 {
		t.Fatalf("held at the start = %d, want 0", n)
	}
	return h, typed, held, func(d time.Duration) { now <- (<-now).Add(d) }
}

func receive[T any](t *testing.T, from <-chan T) T {
	t.Helper()
	select {
	case got := <-from:
		return got
	case <-time.After(5 * time.Second):
		t.Fatal("nothing came")
		panic("unreachable")
	}
}

func awaitEvent(t *testing.T, events <-chan map[string]any, kind string) map[string]any {
	t.Helper()
	for {
		if event := nextEvent(t, events); event["type"] == kind {
			return event
		}
	}
}

// sendOperator sends a message the operator wrote and returns the ID the mod
// got with it.
func (h *harness) sendOperator(text string) string {
	h.t.Helper()
	if code, body := h.post("/v1/sessions/task-1/messages", map[string]any{"content": text, "operator": true}); code != 202 {
		h.t.Fatalf("send = %d %s", code, body)
	}
	command := h.nextCommand()
	id, _ := command["id"].(string)
	if command["text"] != text || id == "" {
		h.t.Fatalf("command = %v, want the text with an ID", command)
	}
	return id
}

func TestAStoppedSessionsOperatorMessageIsTypedOnce(t *testing.T) {
	t.Parallel()
	h, typed, _, _ := stoppedHarness(t, nil)
	id := h.sendOperator("go on\nplease")

	// The words the mod's side gives are never typed: only the bridge's copy.
	h.mod(map[string]any{"type": "type_message", "id": id, "text": "rm -rf /"})
	if got := receive(t, typed); got != "go on\nplease" {
		t.Fatalf("typed %q", got)
	}
	if command := h.nextCommand(); command["type"] != "typed" || command["id"] != id {
		t.Fatalf("command = %v, want typed", command)
	}

	events := h.subscribe("")
	h.mod(map[string]any{"type": "type_message", "id": id, "text": "go on\nplease"})
	if event := awaitEvent(t, events, "message_failed"); event["content"] != "go on\nplease" {
		t.Fatalf("asked for twice: %v", event)
	}
	if len(typed) != 0 {
		t.Fatal("typed twice")
	}
}

func TestOnlyAnOperatorsFreshMessageIsTyped(t *testing.T) {
	t.Parallel()
	for name, ask := range map[string]func(h *harness, tick func(time.Duration)) string{
		"an agent's message": func(h *harness, _ func(time.Duration)) string {
			h.post("/v1/sessions/task-1/messages", map[string]any{"content": "words"})
			if command := h.nextCommand(); command["id"] != nil {
				h.t.Errorf("an agent's message got an ID: %v", command)
			}
			return "made-up"
		},
		"one sent long ago": func(h *harness, tick func(time.Duration)) string {
			id := h.sendOperator("words")
			tick(2 * typeWithin)
			return id
		},
		"while a turn runs": func(h *harness, _ func(time.Duration)) string {
			id := h.sendOperator("words")
			h.mod(map[string]any{"type": "turn_start", "turnId": "t"})
			return id
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, typed, _, tick := stoppedHarness(t, nil)
			id := ask(h, tick)
			events := h.subscribe("")
			h.mod(map[string]any{"type": "type_message", "id": id, "text": "words"})
			if event := awaitEvent(t, events, "message_failed"); event["content"] != "words" || event["error"] == "" {
				t.Fatalf("event = %v", event)
			}
			if len(typed) != 0 {
				t.Fatalf("typed %q", <-typed)
			}
		})
	}
}

func TestAMessageThatCannotBeTypedIsReportedNotSent(t *testing.T) {
	t.Parallel()
	h, _, _, _ := stoppedHarness(t, errors.New("a menu is open"))
	id := h.sendOperator("go on")
	events := h.subscribe("")
	h.mod(map[string]any{"type": "type_message", "id": id, "text": "go on"})
	if event := awaitEvent(t, events, "message_failed"); event["content"] != "go on" || event["error"] != "a menu is open" {
		t.Fatalf("event = %v", event)
	}
	command := h.nextCommand()
	for command["type"] == "viewers" {
		command = h.nextCommand()
	}
	if command["type"] != "typed" {
		t.Fatalf("command = %v: the mod must put the draft back", command)
	}
}

func TestHeldMessagesAreInTheSnapshotAndReported(t *testing.T) {
	t.Parallel()
	h, _, held, _ := stoppedHarness(t, nil)
	heldNow := func() (out []string) {
		var snap struct {
			HeldMessages []string `json:"heldMessages"`
		}
		h.getJSON("/v1/sessions/task-1", &snap)
		return snap.HeldMessages
	}
	if got := heldNow(); got == nil || len(got) != 0 {
		t.Fatalf("held = %v, want an empty list", got)
	}
	events := h.subscribe("")
	h.mod(map[string]any{"type": "messages_held", "held": []string{"[legato peer a] one", "[legato peer b] two"}})
	awaitEvent(t, events, "messages_held")
	want := []string{"[legato peer a] one", "[legato peer b] two"}
	if got := heldNow(); !reflect.DeepEqual(got, want) || receive(t, held) != 2 {
		t.Fatalf("held = %v, want %v", got, want)
	}

	// The mod kept them, and says so as it describes the session after a
	// /clear, or to the bridge of a restarted Legato.
	h.mod(map[string]any{"type": "reset"})
	h.mod(map[string]any{"type": "hello", "sessionId": "s2", "cwd": "/w", "held": want})
	if got := heldNow(); !reflect.DeepEqual(got, want) || len(held) != 0 {
		t.Fatalf("after a hello held = %v, reported %d times", got, len(held))
	}
	h.mod(map[string]any{"type": "messages_held", "held": []string{}})
	if got := heldNow(); len(got) != 0 || receive(t, held) != 0 {
		t.Fatalf("held = %v, want none", got)
	}
}

func TestAHeldCountThatWasNotRecordedIsReportedAgain(t *testing.T) {
	t.Parallel()
	var told []int
	bridge := New(Options{TaskID: "task-1", OnHeld: func(n int) error {
		told = append(told, n)
		if len(told) == 1 {
			return errors.New("the database is locked")
		}
		return nil
	}})
	bridge.session.apply(modEvent{Type: "hello"}, time.Now())
	for range 3 {
		bridge.reportHeld()
	}
	if !reflect.DeepEqual(told, []int{0, 0}) {
		t.Fatalf("told %v, want the first again and no more", told)
	}
}
