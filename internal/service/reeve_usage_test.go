package service

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

func TestReeveUsageIncludesChildrenOnceAndSeparatesLocal(t *testing.T) {
	t.Parallel()
	f := newUsageReports(t)
	ctx := t.Context()
	meta := `{"repo":"o/r","pr_number":7,"state":"OPEN"}`
	if err := f.db.UpdatePRMeta(ctx, "t2", &meta); err != nil {
		t.Fatal(err)
	}
	f.use(store.UsageSpan{TaskID: "t2", Repo: "o/r", Tool: "pi", Role: "author", RunID: "wr-2", Workflow: "deliver", StepPath: "fix", Pass: 2}, 2, reportDay, "local/coder")
	q := ReeveUsageQuery{Repo: "o/r", PR: 7, Run: "wr-2", From: reportDay.Add(-time.Hour).Format(time.RFC3339), To: reportDay.Add(time.Hour).Format(time.RFC3339)}
	report, err := NewTokenUsageReports(f.db).Supervision(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if report.Total == nil || report.Total.Requests != 4 || report.Total.CacheReadTokens != 1200 || report.LocalTokens == nil || *report.LocalTokens != 200 || report.ActualUSD != nil || report.Total.APIEquivalentUSD == nil || *report.Total.APIEquivalentUSD != 15 {
		t.Fatalf("%+v", report)
	}
	q.Role = "reviewer"
	report, err = NewTokenUsageReports(f.db).Supervision(ctx, q)
	if err != nil || report.Total == nil || report.Total.Requests != 2 || len(report.Rows) != 2 {
		t.Fatal(report, err)
	}
	q.PR = 42
	report, err = NewTokenUsageReports(f.db).Supervision(ctx, q)
	if err != nil || report.Total != nil || report.Coverage == "" {
		t.Fatal(report, err)
	}
}

func TestReeveUsageUnpricedAndAmbiguous(t *testing.T) {
	t.Parallel()
	f := newUsageReports(t)
	ctx := t.Context()
	const repo = "o/r"
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(f.db.AddUsageSpan(ctx, store.UsageSpan{ExecutionID: "ex-paid", TaskID: "t2", Tool: "pi", Repo: repo, Role: "reviewer", StartedAt: reportDay.Add(-time.Minute)}))
	check(f.db.RecordUsageEvents(ctx, []store.UsageEvent{{ExecutionID: "ex-paid", RequestID: "pay-1", At: reportDay, Tool: "pi", Model: "remote/demo", OutputTokens: 12}}))
	_, err := f.db.TrackTaskBranches(ctx, "t2", []store.BranchRef{{Repo: repo, Branch: "first"}, {Repo: repo, Branch: "second"}}, "stack")
	check(err)
	check(f.db.SetTaskBranchPR(ctx, "t2", repo, "first", &store.PRMeta{Repo: repo, Branch: "first", PRNumber: 12, State: "OPEN"}))
	q := ReeveUsageQuery{Repo: repo, PR: 12, Model: "remote/demo", From: reportDay.Add(-time.Hour).Format(time.RFC3339), To: reportDay.Add(time.Hour).Format(time.RFC3339)}
	r := NewTokenUsageReports(f.db)
	report, err := r.Supervision(ctx, q)
	check(err)
	if report.Total == nil || report.Total.APIEquivalentUSD != nil || report.MissingPrices != 1 || report.Total.Tokens != 12 {
		t.Fatal(report)
	}
	check(f.db.SetTaskBranchPR(ctx, "t2", repo, "second", &store.PRMeta{Repo: repo, Branch: "second", PRNumber: 13, State: "OPEN"}))
	report, err = r.Supervision(ctx, q)
	check(err)
	if report.Ambiguous != 1 || report.Total != nil {
		t.Fatal(report)
	}
	raw, err := json.Marshal(report)
	check(err)
	if !strings.Contains(string(raw), `"known_local_tokens":null`) {
		t.Fatal(string(raw))
	}
}
