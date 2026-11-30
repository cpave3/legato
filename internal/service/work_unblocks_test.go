package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// unblocks are what waits for an item, in short: the keys, each through one
// marked.
func unblocksText(u WorkUnblocks) string {
	var out []string
	for _, item := range u.Items {
		mark := ""
		if !item.Direct {
			mark = "~"
		}
		out = append(out, mark+item.Key)
	}
	return strings.Join(out, " ")
}

// The items of 30 November: what each frees, direct first, and the groups of
// the Blocked lane by what clears them.
func TestWhatTheItemsOf30NovemberUnblock(t *testing.T) {
	t.Parallel()
	var items []WorkItem
	for _, key := range []string{"AG-11041", "CE-7", "CE-8", "LEG-730", "LEG-731", "PROP-608", "PROP-629", "ST-5"} {
		raw, err := os.ReadFile(filepath.Join("testdata", "work_items", key+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var facts WorkFacts
		if err := json.Unmarshal(raw, &facts); err != nil {
			t.Fatal(err)
		}
		items = append(items, WorkItem{TaskID: key, Key: key, WorkState: Derive(facts, workNow)})
	}
	waiting := newWorkWaiting(items)
	for key, want := range map[string]string{
		"LEG-731": "LEG-730 ~CE-8", "LEG-730": "CE-8", "PROP-629": "PROP-608", "PROP-608": "PROP-629", "CE-8": "", "AG-11041": "",
	} {
		got := waiting.unblocked(key)
		if unblocksText(got) != want || got.Count != len(strings.Fields(want)) {
			t.Errorf("%s unblocks %d: %q, want %q", key, got.Count, unblocksText(got), want)
		}
	}
	var groups []string
	for _, g := range waiting.groups() {
		of := ""
		if g.Of != nil {
			of = g.Of.Key + " " + g.Of.Lane
		}
		groups = append(groups, g.Predicate+" "+g.Target+" ("+of+"): "+unblocksText(g.Unblocks))
	}
	want := []string{
		"merged cpave3/legato#511 (LEG-731 needs_you): LEG-730 ~CE-8",
		"decided PROP-629 (PROP-629 needs_you): PROP-608",
		"running LEG-730@srv-home (LEG-730 blocked): CE-8",
	}
	if !slices.Equal(groups, want) {
		t.Errorf("groups %q, want %q", groups, want)
	}
}

// Who counts: an item in flight, once, however many ways it waits, never the
// item itself; a parked one does not, but what waits for it does. A condition
// that is not known frees nothing.
func TestWhatCountsAsUnblocked(t *testing.T) {
	t.Parallel()
	item := func(key, state string, of ...string) WorkItem {
		w := WorkItem{TaskID: key, Key: key, WorkState: *inWorkState(state, "", "")}
		for _, o := range of {
			answer := WorkUnmet
			if rest, unknown := strings.CutPrefix(o, "?"); unknown {
				o, answer = rest, WorkUnknown
			}
			w.Conditions = append(w.Conditions, WorkCondition{Predicate: WorkPredicateMerged, Target: o, Answer: answer, Of: &WorkConditionOf{TaskID: o, Key: o}})
		}
		return w
	}
	waiting := newWorkWaiting([]WorkItem{
		item("a", WorkReadyToMerge), item("d", WorkBlocked, "b", "c"), item("b", WorkBlocked, "a"), item("c", WorkBlocked, "a", "a"),
		item("e", WorkParked, "a"), item("f", WorkBuilding, "e"), item("g", WorkBlocked, "?a"),
		item("x", WorkNeedsDecision, "y"), item("y", WorkNeedsDecision, "x"),
	})
	for key, want := range map[string]string{"a": "b c ~d ~f", "e": "f", "x": "y", "y": "x", "d": ""} {
		if got := unblocksText(waiting.unblocked(key)); got != want {
			t.Errorf("%s unblocks %q, want %q", key, got, want)
		}
	}
	if u := waiting.unblocked("d"); u.Items == nil {
		t.Error("none is no list")
	}
}

// An item is served with what it unblocks, as the rows have it: merging #511
// moves LEG-730 and leaves CE-8 blocked on LEG-730, and a row is not written
// for what another unblocks.
func TestMergingTheFirstOfAChainMovesTheNext(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("LEG-731", "LEG-730", "CE-8")
	f.opened("LEG-731", 511, "leg-731", "main")
	f.opened("LEG-730", 510, "leg-730", "main", func(s *PRStatus) { s.Checks = []PRCheck{{Name: "go", State: CheckFailing}} })
	f.opened("CE-8", 5, "ce-8", "main")
	f.run("wr-1", "LEG-730", "")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "LEG-730"}, store.ReviewLoopPR{Number: 510, AuthorTask: "LEG-730"})
	f.exec(`UPDATE review_loops SET phase = 'clean', pass = 1, clean_pass = 1, confirmed_at = '2026-11-30T05:50:00Z', steward = 1, idle_deadline = '2026-12-30T00:00:00Z' WHERE id = ?`, loop)
	f.exec(`UPDATE review_loop_prs SET clean_head = 'sha-510' WHERE loop_id = ?`, loop)
	here, err := InstanceID(ctx, f.db)
	f.ok(err)
	f.declared("LEG-730", WorkPredicateMerged, "acme/widget#511")
	f.declared("CE-8", WorkPredicateRunning, "LEG-730@"+here)
	f.sweepAll()
	f.wantState("LEG-731", WorkReadyToMerge)
	f.wantState("LEG-730", WorkBlocked)
	f.wantState("CE-8", WorkBlocked)
	if got := unblocksText(f.item("LEG-731").Unblocks); got != "LEG-730 ~CE-8" {
		t.Errorf("LEG-731 unblocks %q", got)
	}
	view, err := f.engine.View(ctx)
	f.ok(err)
	if len(view.Blocked) != 2 || view.Lanes[WorkLaneBlocked] != 2 {
		t.Errorf("blocked %+v", view.Blocked)
	}
	for _, item := range view.Items {
		if item.Key == "LEG-731" && item.Unblocks.Count != 2 {
			t.Errorf("listed with %+v", item.Unblocks)
		}
	}

	f.status(511, "merged", "sha-511", f.now)
	f.linked("LEG-731")
	f.wantState("LEG-731", WorkDone)
	f.wantState("LEG-730", WorkLanding)
	f.wantState("CE-8", WorkBlocked)
	if u := f.item("LEG-731").Unblocks; u.Count != 0 {
		t.Errorf("LEG-731 unblocks %+v still", u)
	}
	if got := unblocksText(f.item("LEG-730").Unblocks); got != "CE-8" {
		t.Errorf("LEG-730 unblocks %q", got)
	}
}
