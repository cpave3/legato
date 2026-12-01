package service

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// The web UI's tests of Mission Control draw what the API serves: page 1 of
// the design, and the same with GitHub behind. LEGATO_UPDATE_GOLDEN=1 writes
// them again.
func TestTheWebFixturesOfMissionControlAreCurrent(t *testing.T) {
	t.Parallel()
	github := func(ago time.Duration) []WorkSource {
		return []WorkSource{{Name: WorkSourceAgents, ReadAt: workNow}, {Name: WorkSourceRuns, ReadAt: workNow},
			{Name: WorkSourceGitHub, ReadAt: workNow.Add(-ago), Behind: ago > time.Hour/4}}
	}
	behind := func(f *WorkFacts) {
		for i := range f.PRs {
			f.PRs[i].ReadAt = workNow.Add(-24 * time.Minute)
		}
	}
	for name, view := range map[string]WorkView{
		"mission":               missionView(itemsOf30November(t, nil), github(40*time.Second)),
		"mission-github-behind": missionView(itemsOf30November(t, behind), github(24*time.Minute)),
	} {
		webFixture(t, name, view)
	}
	views := map[string]*WorkItemView{}
	for _, item := range itemsOf30November(t, nil) {
		switch item.Key {
		case "PROP-629", "PROP-608", "ST-5", "CE-8", "LEG-731":
			views[item.Key] = itemView(t, item, github(40*time.Second))
		}
	}
	webFixture(t, "mission-items", views)
}

func webFixture(t *testing.T, name string, served any) {
	t.Helper()
	got, err := json.MarshalIndent(served, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := "../../web/src/lib/__tests__/fixtures/" + name + ".json"
	if os.Getenv("LEGATO_UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(path, append(got, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(bytes.TrimSpace(want), got) {
		t.Errorf("%s is not what is served (%v): run with LEGATO_UPDATE_GOLDEN=1", path, err)
	}
}

// itemView is an item as its page gets it, with what its passes said, the
// log of its states and its agents as they were.
func itemView(t *testing.T, item WorkItem, sources []WorkSource) *WorkItemView {
	t.Helper()
	facts := factsFixture(t, item.Key)
	item.Column, item.AsOf = facts.Card.Column, workNow
	item.decided(nil)
	view := &WorkItemView{WorkItem: item, Facts: facts, FactsReadAt: &facts.ReadAt, Sources: sources, History: []store.WorkStateChange{}, WorkItemThreads: WorkItemThreads{PRs: facts.itemPRs(), Agents: []WorkItemAgent{}, Attention: []WorkItemAttention{}, Cards: map[string]WorkItemCard{}}}
	lines := []string{"Seven PRs read. Four blockers on #2203.", "Four fixed. One new: quote ownership.", "Approved #2203 at 2ec787d.", "First read of #2204: blockers in range submission.", "The range fix stands. New blockers in #2204's in-flight figures."}
	for i := range facts.Loops {
		for j := range facts.Loops[i].Passes {
			facts.Loops[i].Passes[j].Line = lines[j]
		}
		for j := range facts.Loops[i].Layers {
			facts.Loops[i].Layers[j].Task = facts.Loops[i].Layers[j].AuthorTask
		}
		view.Cards = map[string]WorkItemCard{"PROP-608": {Key: "PROP-608", Title: "Proposals review fixes"}, "PROP-629": {Key: "PROP-629", Title: "Advanced editor inspector matches the Sophie prototype"}}
	}
	heads := facts.heads()
	for _, loop := range facts.Loops {
		for _, layer := range loop.Layers {
			if id := WorkPRID(loop.Repo, layer.Number); layer.Task != item.Key && layer.Task != "" {
				heads[id] = firstNonEmpty(heads[id], layer.PinnedHead)
			}
		}
	}
	facts.markCurrent(heads)
	for _, agent := range facts.Agents {
		view.Agents = append(view.Agents, WorkItemAgent{ExecutionID: agent.ExecutionID, TaskID: agent.TaskID, AgentID: agent.TaskID, Role: WorkAgentAuthor, Kind: agent.Kind, Status: agent.Status, Activity: agent.Activity, Since: workNow.Add(-66 * time.Minute)})
	}
	if item.Key == "PROP-629" {
		view.Agents = append(view.Agents, WorkItemAgent{ExecutionID: "ex-r5", TaskID: "own-wr-629-loop", Role: WorkAgentReviewer, Kind: "claude-code", Status: "succeeded", EndedAt: time.Date(2026, 11, 30, 0, 34, 0, 0, time.UTC), Earlier: 4})
		view.Attention = append(view.Attention, WorkItemAttention{ID: "att-1", Title: "Review stopped before pass 6", Tier: AttentionTierNeedsYou, Since: time.Date(2026, 11, 30, 0, 35, 0, 0, time.UTC), Navigation: AttentionNavigation{Kind: "workflow_run", Target: "wr-629-loop"}})
		view.History = []store.WorkStateChange{
			{ID: 4, TaskID: "PROP-629", FromState: WorkInReview, ToState: WorkNeedsDecision, Reason: "The review stopped", Cause: "workflow_changed", At: "2026-11-30T00:35:00Z"},
			{ID: 3, TaskID: "PROP-629", FromState: WorkNeedsReview, ToState: WorkInReview, Reason: "#2204 joined the stack", Cause: "workflow_changed", At: "2026-11-30T00:05:00Z"},
			{ID: 2, TaskID: "PROP-629", FromState: WorkInReview, ToState: WorkNeedsReview, Reason: "#2203 waits only for a required review", Cause: "sweep", At: "2026-11-29T23:21:30Z"},
			{ID: 1, TaskID: "PROP-629", ToState: WorkBuilding, Reason: "The agent is working", Cause: "sweep", At: "2026-11-29T22:21:00Z"}}
	}
	view.StateSince = stateSince(view.State, view.History)
	view.explain(facts)
	return view
}

func missionView(items []WorkItem, sources []WorkSource) WorkView {
	view := WorkView{AsOf: workNow, Revision: 7, Sources: sources, Lanes: map[string]int{}, Blocked: newWorkWaiting(items).groups(),
		NeedsYou: needsYouOf(items, sources), Items: items, Parked: 40, ParkedStarted: 7,
		Untied: []UntiedThread{{Kind: "pr", ThreadID: "cpave3/legato#505", Title: "Notes"}, {Kind: "run", ThreadID: "wr-9", Title: "Sweep", Since: "2026-11-30 03:21:08"}},
		Load:   &AgentLoad{AgentLoadCount: AgentLoadCount{Working: 5}, Reviewers: AgentLoadCount{Working: 2}, CPUs: 8}}
	for i := range items {
		items[i].decided(nil)
		view.Lanes[items[i].Lane]++
	}
	return view
}
