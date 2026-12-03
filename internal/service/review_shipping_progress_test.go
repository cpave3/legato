package service

import (
	"context"
	"reflect"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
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
// the Reeve, and says since when.
func TestShippingSaysTheAuthorWaitsOnTheReeve(t *testing.T) {
	t.Parallel()
	f := newShippingFixture(t)
	f.task("card", "author")
	f.run("wr-1", "card", "")
	f.exec(`UPDATE workflow_runs SET status = 'running' WHERE id = ?`, "wr-1")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", LinkedTask: "card", AuthorTask: "author"}, store.ReviewLoopPR{Number: 7})
	f.status(7, "open", "sha", f.now)
	f.session(store.Execution{ID: "ex-author", TaskID: "author", ExecutionTaskID: "author"}, "waiting")

	if got := f.shipping()[loop].Author; got == nil || got.State != "waiting" || got.ReeveSince != "" {
		t.Fatalf("before asking: %+v", got)
	}
	f.exec(`INSERT INTO reeve_waits (execution_id, task_id, since) VALUES ('ex-author', 'author', '2026-11-30T05:20:00Z')`)
	if got := f.shipping()[loop].Author; got == nil || got.State != ShippingAuthorReeve || got.ReeveSince != "2026-11-30T05:20:00Z" {
		t.Fatalf("asked the Reeve: %+v", got)
	}
}
