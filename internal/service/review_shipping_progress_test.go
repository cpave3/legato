package service

import (
	"bytes"
	"context"
	"log"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// A loop shows its passes in order, each with its head, its verdict and
// what it found, so a second approval or a step back to draft reads as the
// loop's progress (LEG-788).
func TestShippingShowsEachPassWithItsHeadAndFindings(t *testing.T) {
	t.Parallel()
	f := newShippingFixture(t)
	f.task("card")
	f.run("wr-1", "card", "")
	f.exec(`UPDATE workflow_runs SET status = 'running' WHERE id = ?`, "wr-1")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", LinkedTask: "card"}, store.ReviewLoopPR{Number: 7})
	f.status(7, "open", "c19e7a0", f.now)
	pass := func(n int, state, verdict, head string) {
		pins := `[{"number":7,"head_sha":"` + head + `-7"},{"number":8,"head_sha":"` + head + `-8"}]`
		f.exec(`INSERT INTO review_loop_passes (loop_id, pass, state, verdict, head_sha, pins, started_at, ended_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			loop, n, state, verdict, head, pins, "2026-11-30T05:0"+string(rune('0'+n))+":00Z", "2026-11-30T05:0"+string(rune('0'+n))+":30Z")
	}
	finding := func(id string, n int, severity string) {
		f.exec(`INSERT INTO review_loop_findings (loop_id, id, pass, pr, severity, title, body) VALUES (?, ?, ?, 7, ?, 't', 'b')`, loop, id, n, severity)
	}
	pass(1, "posted", VerdictChanges, "3f2a1c9")
	finding("f1", 1, SeverityBlocking)
	finding("f2", 1, SeverityBlocking)
	finding("f3", 1, "nit")
	pass(2, "discarded", "", "8b0d4e1")
	pass(3, "posted", VerdictClean, "c19e7a0")

	got := f.shipping()[loop].Passes
	want := []ShippingPass{
		{Pass: 1, State: "posted", Verdict: VerdictChanges, Head: "3f2a1c9", Heads: map[int]string{7: "3f2a1c9-7", 8: "3f2a1c9-8"}, Findings: 3, Blocking: 2, StartedAt: "2026-11-30T05:01:00Z", EndedAt: "2026-11-30T05:01:30Z"},
		{Pass: 3, State: "posted", Verdict: VerdictClean, Head: "c19e7a0", Heads: map[int]string{7: "c19e7a0-7", 8: "c19e7a0-8"}, StartedAt: "2026-11-30T05:03:00Z", EndedAt: "2026-11-30T05:03:30Z"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("passes:\n got %+v\nwant %+v", got, want)
	}
}

// A loop whose newest brief waits for the operator shows how many things
// wait and the first few of them, with the link into the brief; a brief
// worked through shows none.
func TestShippingShowsTheBriefThatWaits(t *testing.T) {
	t.Parallel()
	f := newShippingFixture(t)
	ctx := context.Background()
	f.task("card")
	f.run("wr-1", "card", "")
	f.exec(`UPDATE workflow_runs SET status = 'running' WHERE id = ?`, "wr-1")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", LinkedTask: "card"}, store.ReviewLoopPR{Number: 7})
	f.status(7, "open", "sha", f.now)
	brief, err := f.db.InsertReviewBrief(ctx, store.ReviewBrief{LoopID: loop, RunID: "wr-1", State: store.ReviewBriefBriefing})
	f.ok(err)
	items := []store.ReviewBriefItem{
		{Key: "a", Kind: BriefKindDecision, Severity: BriefSeverityHigh, Title: "Keep the old grouping?"},
		{Key: "b", Kind: BriefKindUnverified, Severity: BriefSeverityMedium, Title: "The idle group is not tested", Outcome: BriefAcknowledged},
		{Key: "c", Kind: BriefKindDeviation, Severity: BriefSeverityMedium, Title: "The sort is in the client"},
		{Key: "d", Kind: BriefKindIrreversible, Severity: BriefSeverityLow, Title: "A migration drops a column"},
		{Key: "e", Kind: BriefKindFollowUp, Severity: BriefSeverityLow, Title: "Rename the heading"},
	}
	f.ok(f.db.ReplaceReviewBriefItems(ctx, brief.ID, items, false, "2026-11-30T05:10:00Z"))

	got := f.shipping()[loop].Brief
	if got == nil {
		t.Fatal("no brief")
	}
	if got.ID != brief.ID || got.Pending != 4 || got.Link != "/review/brief/"+loop || len(got.Items) != 3 {
		t.Fatalf("brief %+v", got)
	}
	want := []ShippingBriefItem{
		{Kind: BriefKindDecision, Severity: BriefSeverityHigh, Title: "Keep the old grouping?"},
		{Kind: BriefKindDeviation, Severity: BriefSeverityMedium, Title: "The sort is in the client"},
		{Kind: BriefKindIrreversible, Severity: BriefSeverityLow, Title: "A migration drops a column"},
	}
	for i := range want {
		if got.Items[i] != want[i] {
			t.Errorf("item %d: got %+v, want %+v", i, got.Items[i], want[i])
		}
	}

	f.exec(`UPDATE review_brief_items SET outcome = ? WHERE brief_id = ?`, BriefAcknowledged, brief.ID)
	if got := f.shipping()[loop].Brief; got != nil {
		t.Errorf("a brief worked through: %+v", got)
	}
}

// An author agent that asked the Reeve and has no answer yet is waiting on
// the Reeve, and says since when; once the Reeve has had it ReeveAnswerWait
// unanswered, it says so, as the agent lists do (LEG-1026).
func TestShippingSaysTheAuthorWaitsOnTheReeve(t *testing.T) {
	t.Parallel()
	f := newShippingFixture(t)
	f.caller.opts.ReeveWakes = true // a Reeve can answer
	f.task("card", "author")
	f.run("wr-1", "card", "")
	f.exec(`UPDATE workflow_runs SET status = 'running' WHERE id = ?`, "wr-1")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", LinkedTask: "card", AuthorTask: "author"}, store.ReviewLoopPR{Number: 7})
	f.status(7, "open", "sha", f.now)
	f.session(store.Execution{ID: "ex-author", TaskID: "author", ExecutionTaskID: "author"}, "")

	if got := f.shipping()[loop].Author; got == nil || got.State != "idle" || got.ReeveSince != "" {
		t.Fatalf("before asking: %+v", got)
	}
	asked := f.now.Add(-5 * time.Minute).Format(time.RFC3339)
	told := f.now.Add(-2 * time.Minute).Format(time.RFC3339)
	f.exec(`INSERT INTO reeve_waits (execution_id, task_id, since, told_at) VALUES ('ex-author', 'author', ?, ?)`, asked, told)
	if got := f.shipping()[loop].Author; got == nil || got.State != ShippingAuthorReeve || got.ReeveSince != asked || got.ReeveWait != ReeveWaitOpen {
		t.Fatalf("asked the Reeve, told 2 minutes ago: %+v", got)
	}
	f.exec(`UPDATE reeve_waits SET told_at = ? WHERE execution_id = 'ex-author'`, f.now.Add(-ReeveAnswerWait-5*time.Minute).Format(time.RFC3339))
	if got := f.shipping()[loop].Author; got == nil || got.State != ShippingAuthorReeve || got.ReeveSince != asked || got.ReeveWait != ReeveWaitUnanswered {
		t.Fatalf("told 20 minutes ago, unanswered: %+v", got)
	}
	// The unanswered question is the operator's: the item needs them, as
	// Mission Control says.
	f.engine.opts.ReeveWakes = true
	f.sweepAll()
	if row := f.shipping()[loop]; !row.NeedsYou || row.Work == nil || row.Work.Decision == nil || row.Work.Decision.Kind != WorkDecideQuestion {
		t.Fatalf("an unanswered question does not need the operator: needs you %v, work %+v", row.NeedsYou, row.Work)
	}
	// At its own prompt, it waits on the operator, not the Reeve.
	f.exec(`UPDATE agent_sessions SET activity = 'waiting' WHERE task_id = 'author'`)
	if got := f.shipping()[loop].Author; got == nil || got.State != "waiting" || got.ReeveSince != "" {
		t.Fatalf("at its own prompt: %+v", got)
	}
}

// The incident of LEG-1026: a finished author whose wait on the Reeve was
// left open hours ago (a final report, before reports opened none) is not
// waiting on the Reeve.
func TestShippingNeverSaysAFinishedAuthorWaitsOnTheReeve(t *testing.T) {
	t.Parallel()
	f := newShippingFixture(t)
	f.task("card", "author")
	f.run("wr-1", "card", "")
	f.exec(`UPDATE workflow_runs SET status = 'running' WHERE id = ?`, "wr-1")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", LinkedTask: "card", AuthorTask: "author"}, store.ReviewLoopPR{Number: 7})
	f.status(7, "open", "sha", f.now)
	f.session(store.Execution{ID: "ex-author", TaskID: "author", ExecutionTaskID: "author"}, "")
	threeHours := f.now.Add(-3 * time.Hour).Format(time.RFC3339)
	f.exec(`INSERT INTO reeve_waits (execution_id, task_id, since, told_at) VALUES ('ex-author', 'author', ?, ?)`, threeHours, threeHours)
	f.exec(`INSERT INTO agent_stages (task_id, slot, stage, reason, source, execution_id) VALUES ('author', 'main', 'finished', 'step build-macro done', 'milestone', 'ex-author')`)

	if got := f.shipping()[loop].Author; got == nil || got.State == ShippingAuthorReeve || got.ReeveSince != "" || got.ReeveWait != "" {
		t.Fatalf("a finished author: %+v", got)
	}
}

// A loop's repeated nits that cannot be read are logged, not dropped
// silently: the run page then lists none. Not parallel: it swaps the
// standard logger.
func TestRepeatedNitsThatCannotBeReadAreLogged(t *testing.T) {
	var out bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(previous) })
	db := storetest.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := repeatedNitsByPass(ctx, db, "rl-gone", nil); got != nil {
		t.Fatalf("repeated = %v, want none", got)
	}
	if !strings.Contains(out.String(), "rl-gone") || !strings.Contains(out.String(), "repeated nits") {
		t.Fatalf("log = %q; want the loop's read failure logged", out.String())
	}
}
