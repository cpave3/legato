package service

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
	"time"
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
		got, err := json.MarshalIndent(view, "", "  ")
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
}

func missionView(items []WorkItem, sources []WorkSource) WorkView {
	view := WorkView{AsOf: workNow, Revision: 7, Sources: sources, Lanes: map[string]int{}, Blocked: newWorkWaiting(items).groups(),
		NeedsYou: needsYouOf(items, sources), Items: items, Parked: 40, ParkedStarted: 7,
		Untied: []UntiedThread{{Kind: "pr", ThreadID: "cpave3/legato#505", Title: "Notes"}, {Kind: "run", ThreadID: "wr-9", Title: "Sweep", Since: "2026-11-30 03:21:08"}},
		Load:   &AgentLoad{AgentLoadCount: AgentLoadCount{Working: 5}, Reviewers: AgentLoadCount{Working: 2}, CPUs: 8}}
	for i := range items {
		items[i].decided()
		view.Lanes[items[i].Lane]++
	}
	return view
}
