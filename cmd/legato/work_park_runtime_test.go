package main

import (
	"context"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// What parks an item closes each thing it is on, by its own path, and no
// other; one that is closed already is left as it is. No review engine runs
// here.
func TestWhatParksAnItemClosesWhatItIsOn(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	db, ctx := storetest.New(t), context.Background()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.DB().Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	text := func(query string) (out string) {
		t.Helper()
		if err := db.DB().Get(&out, query); err != nil {
			t.Fatal(err)
		}
		return out
	}
	loops := map[string]string{}
	for i, card := range []string{"card", "other"} {
		for _, id := range []string{card, "own-" + card} {
			if err := db.CreateTask(ctx, store.Task{ID: id, Title: id, Status: "Doing", CreatedAt: "2026-11-30T00:00:00Z", UpdatedAt: "2026-11-30T00:00:00Z"}); err != nil {
				t.Fatal(err)
			}
		}
		exec(`INSERT INTO approval_requests (id, source, source_key, task_id, title) VALUES (?, 'credential', ?, ?, 'Push')`, "ap-"+card, card, card)
		exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, execution_id, kind, title) VALUES (?, ?, ?, 'ex', 'question', 'Which?')`, "op-"+card, card, card)
		exec(`INSERT INTO plans (id, task_id, name, title, status, latest_revision) VALUES (?, ?, 'p', 'Do it', 'proposed', 1)`, "pl-"+card, card)
		exec(`INSERT INTO plan_revisions (id, plan_id, revision, markdown, manifest_json) VALUES (?, ?, 1, 'x', '{}')`, "pr-"+card, "pl-"+card)
		exec(`INSERT INTO swarm_pending_plans (parent_task_id, plan_path, reply_socket) VALUES (?, 'p', 's')`, card)
		loop, _, err := db.OpenReviewLoop(ctx, store.ReviewLoopOpen{Loop: store.ReviewLoop{OwnerKind: store.ReviewLoopOwnerRun, Repo: "acme/widget", HostTask: "own-" + card, RunID: "wr-" + card, StepPath: "open", AttemptID: "a-" + card}, PRs: []store.ReviewLoopPR{{Number: i + 1}}})
		if err != nil {
			t.Fatal(err)
		}
		loops[card] = loop.ID
		exec(`INSERT INTO review_briefs (id, loop_id, task_id, revision, state) VALUES (?, ?, ?, 1, 'ready')`, "rb-"+card, loop.ID, card)
	}
	cfg, bus := &config.Config{}, events.New()
	rt := &approvalRuntime{cfg: cfg, approvals: service.NewApprovalService(db, service.ApprovalServiceOptions{})}
	actors := rt.parkActors(db, bus)
	for range 2 { // the second finds them closed
		for act, on := range map[string]service.WorkActOn{
			service.WorkActEndLoop: {LoopID: loops["card"]}, service.WorkActCloseApproval: {ID: "ap-card"},
			service.WorkActCloseItem: {ID: "op-card"}, service.WorkActCloseBrief: {LoopID: loops["card"], ID: "rb-card"},
		} {
			if err := actors[act](ctx, on, "parked: why"); err != nil {
				t.Errorf("%s: %v", act, err)
			}
		}
	}
	for _, id := range []string{"pl-card", "swarm:card"} {
		if err := actors[service.WorkActRejectPlan](ctx, service.WorkActOn{ID: id}, "parked: why"); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
	for query, want := range map[string]string{
		`SELECT group_concat(status) FROM (SELECT status FROM approval_requests ORDER BY id)`:                                                       "withdrawn,pending",
		`SELECT group_concat(close_reason || status) FROM (SELECT * FROM operator_items ORDER BY id)`:                                               "parkedclosed,open",
		`SELECT group_concat(status) FROM (SELECT status FROM plans ORDER BY id)`:                                                                   "rejected,proposed",
		`SELECT group_concat(parent_task_id) FROM swarm_pending_plans`:                                                                              "other",
		`SELECT group_concat(state || outcome) FROM (SELECT * FROM review_loops ORDER BY host_task)`:                                                "closedcancelled,open",
		`SELECT group_concat(done) FROM (SELECT CASE WHEN queue_done_at = '' THEN 'queued' ELSE 'done' END AS done FROM review_briefs ORDER BY id)`: "done,queued",
	} {
		if got := text(query); got != want {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}
}
