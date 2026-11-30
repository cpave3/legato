package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

func TestTokenUsageReportRoute(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := storetest.New(t)
	now := time.Now()
	span := store.UsageSpan{ExecutionID: "ex-1", StartedAt: now.Add(-time.Hour), TaskID: "t", AgentTaskID: "t", TaskKey: "LEG-1", Role: "author", Tool: "claude-code", Repo: "o/r",
		RunID: "wr-1", Workflow: "deliver", StepPath: "build", RootRunID: "wr-1", RootWorkflow: "deliver", RootStepPath: "build"}
	if err := db.AddUsageSpan(ctx, span); err != nil {
		t.Fatal(err)
	}
	cost := int64(2_500_000)
	if err := db.RecordUsageEvents(ctx, []store.UsageEvent{
		{ExecutionID: "ex-1", At: now, Tool: "claude-code", Model: "claude-opus-5-5", RequestID: "a", InputTokens: 5, OutputTokens: 5, CostMicroUSD: &cost},
		{ExecutionID: "ex-1", At: now.AddDate(0, 0, -30), Tool: "claude-code", Model: "claude-opus-5-5", RequestID: "b", InputTokens: 90, CostMicroUSD: &cost},
	}); err != nil {
		t.Fatal(err)
	}
	srv := New(nil, nil, nil, "")
	get := func(path string) (int, service.UsageReport) {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		var report service.UsageReport
		_ = json.Unmarshal(rec.Body.Bytes(), &report)
		return rec.Code, report
	}
	if code, _ := get("/api/report/usage"); code != http.StatusServiceUnavailable {
		t.Fatalf("without a service: %d", code)
	}
	srv.SetTokenUsage(service.NewTokenUsageReports(db))
	for _, group := range service.UsageGroups() {
		code, report := get("/api/report/usage?group_by=" + group)
		if code != http.StatusOK || report.GroupBy != group || len(report.Rows) != 1 || report.Rows[0].Tokens != 10 || report.Rows[0].APIEquivalentUSD != nil {
			t.Errorf("group_by=%s: %d %+v", group, code, report)
		}
	}
	if _, report := get("/api/report/usage?api_equivalent=true"); report.Rows[0].APIEquivalentUSD == nil || *report.Rows[0].APIEquivalentUSD != 2.5 {
		t.Errorf("asked for: %+v", report.Rows)
	}
	// Of a run, everything kept; a day range includes its last day.
	if _, report := get("/api/report/usage?group_by=step&run=wr-1"); report.Totals.Tokens != 100 {
		t.Errorf("a run's usage = %+v", report.Totals)
	}
	day := now.AddDate(0, 0, -30).Local().Format(time.DateOnly)
	if _, report := get("/api/report/usage?group_by=day&from=" + day + "&to=" + day); report.Totals.Tokens != 90 {
		t.Errorf("one day = %+v", report.Totals)
	}
	if _, report := get("/api/report/usage?group_by=role&task=LEG-1,LEG-2&role=reviewer"); report.Totals.Requests != 0 || report.Rows == nil {
		t.Errorf("filtered = %+v", report)
	}
	for _, bad := range []string{"group_by=moon", "nested=x", "api_equivalent=maybe", "from=yesterday", "moon=1", "from=2026-02-02&to=2026-02-01"} {
		if code, _ := get("/api/report/usage?" + bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, code)
		}
	}
}
