package claudebridge

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// A Legato restart takes the bridge down while a request is open. The hook
// that holds the request must learn that the bridge is going, not that
// nobody watches, so it can ask the next bridge (LEG-875).

func TestAClosingBridgeTellsTheHookItIsGoing(t *testing.T) {
	h := newHarness(t)
	h.mod(hello(nil))
	events := h.subscribe("")
	h.nextCommand() // viewers: 1
	answer := h.askPermission("toolu_1", "AskUserQuestion", colorAndSizes())
	nextEvent(t, events) // question_request

	h.bridge.Close()

	if decided := nextAnswer(t, answer); decided["decision"] != "closed" {
		t.Fatalf("answer = %v, want closed", decided)
	}
}

func TestTheLastViewerLeavingAsTheBridgeClosesIsNotNobodyWatching(t *testing.T) {
	h := newHarness(t)
	h.mod(hello(nil))
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, h.server.URL+"/v1/sessions/task-1/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	h.nextCommand() // viewers: 1
	answer := h.askPermission("toolu_1", "AskUserQuestion", colorAndSizes())
	for len(h.questionSnapshot().PendingQuestions) == 0 {
		time.Sleep(5 * time.Millisecond)
	}

	// At shutdown Legato's own viewer stops a moment before the bridge does.
	leave()
	h.nextCommand() // viewers: 0
	h.bridge.Close()

	if decided := nextAnswer(t, answer); decided["decision"] != "closed" {
		t.Fatalf("answer = %v, want closed", decided)
	}
}

// askResumed posts a request again on a new bridge, as the hook does after
// its bridge went away.
func (h *harness) askResumed(id, tool string, input map[string]any) <-chan map[string]any {
	h.t.Helper()
	answer := make(chan map[string]any, 1)
	go func() {
		defer close(answer)
		body, _ := json.Marshal(map[string]any{"requestId": id, "tool": tool, "input": input, "resumed": true})
		resp, err := http.Post(h.publicURL()+"/mod/permissions", "application/json", bytes.NewReader(body))
		if err != nil {
			return
		}
		defer resp.Body.Close()
		var decoded map[string]any
		if json.NewDecoder(resp.Body).Decode(&decoded) == nil {
			answer <- decoded
		}
	}()
	return answer
}

func TestAResumedQuestionPostedBeforeTheModDescribesTheSessionIsRaisedAfter(t *testing.T) {
	h := newHarness(t)
	h.subscribe("")
	h.nextCommand() // viewers: 1

	answer := h.askResumed("hook-1", "AskUserQuestion", colorAndSizes())
	time.Sleep(50 * time.Millisecond)
	// The mod's hello starts the conversation over; it must not wipe the
	// request that came in first.
	h.mod(hello(nil))

	var snap questionSnapshot
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if snap = h.questionSnapshot(); len(snap.PendingQuestions) > 0 {
			break
		}
	}
	if len(snap.PendingQuestions) != 1 || snap.PendingQuestions[0].RequestID != "hook-1" {
		t.Fatalf("pending questions = %+v", snap.PendingQuestions)
	}
	select {
	case decided := <-answer:
		t.Fatalf("answered %v before anyone decided", decided)
	default:
	}
}

func TestAResumedQuestionWaitsForAViewerAndTakesItsAnswer(t *testing.T) {
	h := newHarness(t)
	h.mod(hello(nil))

	// After a restart Legato's viewer subscribes only some seconds after
	// the hook asks again.
	answer := h.askResumed("hook-1", "AskUserQuestion", colorAndSizes())
	time.Sleep(50 * time.Millisecond)
	h.subscribe("")
	h.nextCommand() // viewers: 1

	snap := h.questionSnapshot()
	if len(snap.PendingQuestions) != 1 {
		t.Fatalf("pending questions = %+v", snap.PendingQuestions)
	}
	color, sizes := snap.PendingQuestions[0].Questions[0], snap.PendingQuestions[0].Questions[1]
	code, body := h.post("/v1/sessions/task-1/questions/hook-1", map[string]any{
		"answers": map[string]any{color.ID: []string{"Red"}, sizes.ID: []string{"Large"}},
	})
	if code != http.StatusNoContent {
		t.Fatalf("answer status = %d %s", code, body)
	}
	if decided := nextAnswer(t, answer); decided["decision"] != "allow" {
		t.Fatalf("answer = %v", decided)
	}
}

func TestAResumedQuestionNobodyComesToWatchGoesToTheTerminal(t *testing.T) {
	h := newHarness(t)
	h.bridge.resumedViewerWait = 50 * time.Millisecond
	h.mod(hello(nil))

	answer := h.askResumed("hook-1", "AskUserQuestion", colorAndSizes())

	if decided := nextAnswer(t, answer); decided["decision"] != "ask" {
		t.Fatalf("answer = %v, want ask", decided)
	}
	if pending := h.questionSnapshot().PendingQuestions; len(pending) != 0 {
		t.Fatalf("pending = %+v", pending)
	}
}
