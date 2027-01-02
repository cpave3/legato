package service

import (
	"github.com/cpave3/legato/internal/engine/store"
	"testing"
	"time"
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
	if report.Total == nil || report.Total.Requests != 4 || report.Total.CacheReadTokens != 1200 || report.LocalTokens != 200 || report.ActualUSD != nil || report.Total.APIEquivalentUSD == nil || *report.Total.APIEquivalentUSD != 15 {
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
