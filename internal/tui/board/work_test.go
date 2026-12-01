package board

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/theme"
)

// surfaceWork is what the state engine serves of the fixture items that every
// surface is drawn from (internal/service/work_shown_test.go).
func surfaceWork(t *testing.T) map[string]*service.CardWork {
	t.Helper()
	raw, err := os.ReadFile("../../../web/src/lib/__tests__/fixtures/work-surfaces.json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Cards map[string]*service.CardWork `json:"cards"`
	}
	if err := json.Unmarshal(raw, &got); err != nil || len(got.Cards) == 0 {
		t.Fatalf("%d cards, %v", len(got.Cards), err)
	}
	return got.Cards
}

// A card says the state and the reason the engine has, whatever its agent
// does, and never past its edge.
func TestACardShowsItsWork(t *testing.T) {
	t.Parallel()
	for id, work := range surfaceWork(t) {
		card := CardData{Key: id, Title: "Title", Work: work, AgentActive: true, AgentState: "working"}
		out := ansi.Strip(RenderCard(card, 140, false, "Doing", testIcons))
		if want := ansi.Truncate(WorkText(work), 100, ""); !strings.Contains(out, want) {
			t.Errorf("%s: no %q in %q", id, want, out)
		}
		if !strings.Contains(out, "running") {
			t.Errorf("%s: its agent's own state is gone", id)
		}
		for _, line := range strings.Split(RenderCard(card, 30, true, "Doing", testIcons), "\n") {
			if w := lipgloss.Width(line); w != 30 {
				t.Errorf("%s: a line is %d wide: %q", id, w, line)
			}
		}
	}
}

// The steward of a loop on its host task, which no field of the card named,
// is stuck: the work says so, and so does the strip.
func TestAStuckStewardNeedsYouByItsWork(t *testing.T) {
	t.Parallel()
	strip, ok := workStrip(CardData{Work: surfaceWork(t)["steward"]}, testIcons)
	if !ok || strip.state != "waiting" || !strings.HasPrefix(strip.text, "Needs you · ") {
		t.Fatalf("strip = %+v, %v", strip, ok)
	}
}

// A waiting agent, a waiting slot or a handoff that failed claims nothing: a
// card needs the operator by its work alone.
func TestOnlyTheWorkNeedsYou(t *testing.T) {
	t.Parallel()
	for name, card := range map[string]CardData{
		"a waiting agent": {AgentActive: true, AgentState: "waiting"},
		"a waiting slot":  {AgentActive: true, SlotAgents: []service.SlotAgentSummary{{Slot: "reviewer", State: "waiting"}}},
		"away, and stuck": {Away: &service.AwayTask{WorkerName: "vm-1", State: "in_progress", View: service.AwayViewNeedsYou, Review: &service.HandoffReviewBlock{Pass: 2, Phase: service.ReviewPhaseStuck}}},
		"away, in review": {Away: &service.AwayTask{WorkerName: "vm-1", State: "failed", View: service.AwayViewInReview}},
	} {
		strip, _ := stripFor(card, testIcons)
		if strip.state == "waiting" || strings.Contains(strip.text, "needs you") {
			t.Errorf("%s: %+v", name, strip)
		}
		if _, ok := workStrip(card, testIcons); ok {
			t.Errorf("%s has work", name)
		}
	}
	if got := AwayState(&service.AwayTask{State: "in_progress", Review: &service.HandoffReviewBlock{Phase: service.ReviewPhaseStuck}}); got != "in progress" {
		t.Errorf("away state %q", got)
	}
}

// Done before today is in no lane, and shows nothing.
func TestACardDoneBeforeTodayShowsNoWork(t *testing.T) {
	t.Parallel()
	if _, ok := workStrip(CardData{Work: &service.CardWork{State: service.WorkDone}}, testIcons); ok {
		t.Error("a strip")
	}
}

// Work that is set is on its card, and gone with it.
func TestTheBoardSetsWork(t *testing.T) {
	t.Parallel()
	m := New(&fakeBoardService{}, theme.NewIcons("unicode"))
	m, _ = m.Update(m.Init()())
	work := surfaceWork(t)["asks"]
	m.SetWork(map[string]*service.CardWork{"REX-1": work})
	if m.Work("REX-1") != work || m.Work("REX-4") != nil {
		t.Fatalf("work %v, %v", m.Work("REX-1"), m.Work("REX-4"))
	}
	m.SetWork(nil)
	if m.Work("REX-1") != nil {
		t.Error("it stayed")
	}
}
