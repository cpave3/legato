package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

var (
	reportDay      = time.Date(2026, 11, 30, 12, 0, 0, 0, time.Local)
	reportMidnight = time.Date(2026, 11, 30, 0, 0, 0, 0, time.Local)
)

type usageReports struct {
	t  *testing.T
	db *store.Store
	n  int
}

// use records one request of 100 tokens times weight, at a cost of weight
// dollars, for a span.
func (f *usageReports) use(span store.UsageSpan, weight int64, at time.Time, model string) {
	f.t.Helper()
	ctx := context.Background()
	if span.ExecutionID == "" {
		f.n++
		span.ExecutionID = fmt.Sprintf("ex-%d", f.n)
	}
	if span.StartedAt.IsZero() {
		span.StartedAt = at.Add(-time.Minute)
	}
	if err := f.db.AddUsageSpan(ctx, span); err != nil {
		f.t.Fatal(err)
	}
	f.n++
	cost := weight * 1_000_000
	if err := f.db.RecordUsageEvents(ctx, []store.UsageEvent{{ExecutionID: span.ExecutionID, At: at, Tool: span.Tool, Model: model, RequestID: fmt.Sprintf("r-%d", f.n),
		InputTokens: 10 * weight, OutputTokens: 10 * weight, CacheReadTokens: 80 * weight, CostMicroUSD: &cost}}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *usageReports) report(group string, change ...func(*UsageQuery)) *UsageReport {
	f.t.Helper()
	q := UsageQuery{From: reportMidnight.AddDate(0, 0, -7), To: reportMidnight.AddDate(0, 0, 1), GroupBy: group}
	for _, c := range change {
		c(&q)
	}
	report, err := NewTokenUsageReports(f.db).Report(context.Background(), q)
	if err != nil {
		f.t.Fatal(err)
	}
	return report
}

func filter(group string, values ...string) func(*UsageQuery) {
	return func(q *UsageQuery) {
		if q.Filter == nil {
			q.Filter = map[string][]string{}
		}
		q.Filter[group] = values
	}
}

func nested(how string) func(*UsageQuery) { return func(q *UsageQuery) { q.Nested = how } }

// weights are the rows' usage, in use's weights.
func weights(rows []UsageRow) string {
	var parts []string
	for _, row := range rows {
		parts = append(parts, fmt.Sprintf("%s=%d", row.Key, row.Tokens/100))
	}
	return strings.Join(parts, " ")
}

// newUsageReports is two delivery runs of different definitions, the second
// with a nested review loop, and a plain agent outside workflows.
func newUsageReports(t *testing.T) *usageReports {
	t.Helper()
	f := &usageReports{t: t, db: storetest.New(t)}
	for _, q := range []string{"t1|LEG-1|First", "t2|LEG-2|Second"} {
		parts := strings.Split(q, "|")
		provider := "burnlite"
		if err := f.db.CreateTask(context.Background(), store.Task{ID: parts[0], Title: parts[2], Status: "Doing", Provider: &provider, RemoteID: &parts[1]}); err != nil {
			t.Fatal(err)
		}
	}
	old, now := reportDay.AddDate(0, 0, -1), reportDay
	base := store.UsageSpan{TaskID: "t1", AgentTaskID: "t1", Role: "author", Tool: "claude-code", Repo: "o/r", Account: "work", Profile: "Main",
		RunID: "wr-1", Workflow: "deliver", Digest: "sha256:old", StepPath: "build-macro",
		RootRunID: "wr-1", RootWorkflow: "deliver", RootDigest: "sha256:old", RootStepPath: "build-macro"}
	f.use(base, 4, old, "claude-opus-5-5")
	build := base
	build.TaskID, build.AgentTaskID, build.RunID, build.RootRunID, build.Digest, build.RootDigest = "t2", "t2", "wr-2", "wr-2", "sha256:new", "sha256:new"
	f.use(build, 3, now, "claude-opus-5-5")
	review := build
	review.Role, review.Slot, review.AgentTaskID, review.Tool, review.Account = "reviewer", "reviewer", "host", "chimera", ""
	review.RunID, review.Workflow, review.Digest, review.RootStepPath = "wr-child", "review-loop", "sha256:loop", "review"
	for pass := range 2 {
		review.StepPath, review.LoopID, review.Pass = fmt.Sprintf("review/%d/pass", pass), "rl-1", pass+1
		review.ExecutionID = ""
		f.use(review, 5, now, "manticore/gpt")
	}
	f.use(store.UsageSpan{TaskID: "reeve", AgentTaskID: "reeve", Role: "reeve", Tool: "claude-code"}, 1, now, "claude-haiku-5-5")
	return f
}

func TestUsageReportGroupsByEveryCut(t *testing.T) {
	t.Parallel()
	f := newUsageReports(t)
	for group, want := range map[string]string{
		UsageByAgent:    "host_reviewer=10 t1=4 t2=3 reeve=1",
		UsageByTask:     "t2=13 t1=4 reeve=1",
		UsageByWorkflow: "deliver=17 =1",
		UsageByStep:     "deliver/review=10 deliver/build-macro=7 =1",
		UsageByRole:     "reviewer=10 author=7 reeve=1",
		UsageByModel:    "manticore/gpt=10 claude-opus-5-5=7 claude-haiku-5-5=1",
		UsageByRepo:     "o/r=17 =1",
		UsageByAccount:  "=10 work=7 default=1",
		UsageByProfile:  "Main=17 =1",
		UsageByTool:     "chimera=10 claude-code=8",
		UsageByDay:      "2026-11-29=4 2026-11-30=14",
		UsageByRun:      "wr-2=13 wr-1=4 =1",
		UsageByLoop:     "rl-1=10 =8",
	} {
		report := f.report(group)
		if got := weights(report.Rows); got != want {
			t.Errorf("by %s: %s, want %s", group, got, want)
		}
		if report.Totals.Tokens != 1800 || report.Totals.Requests != 5 {
			t.Errorf("by %s: totals %+v", group, report.Totals)
		}
	}
	if rows := f.report(UsageByExecution).Rows; len(rows) != 5 {
		t.Errorf("by execution: %d rows", len(rows))
	}
	task := f.report(UsageByTask).Rows[0]
	if task.Label != "LEG-2" || task.Detail != "Second" || task.TaskID != "t2" {
		t.Errorf("task row = %+v", task)
	}
}

// A nested run's steps are the calling step's, or shown on their own with
// each pass of a loop folded into one step.
func TestUsageReportFoldsPassesAndRollsNestedRunsUp(t *testing.T) {
	t.Parallel()
	f := newUsageReports(t)
	own := f.report(UsageByStep, nested(UsageNestedOwn))
	if got := weights(own.Rows); got != "review-loop/review/*/pass=10 deliver/build-macro=7 =1" {
		t.Fatalf("own steps: %s", got)
	}
	// The headline's runs are the outermost ones however the rows are read.
	if own.Headline.Runs.Runs != 2 || own.Headline.TopRuns[0].RunID != "wr-2" {
		t.Fatalf("headline = %+v", own.Headline)
	}
	row := own.Rows[0]
	if row.Label != "review/*/pass" || row.Workflow != "review-loop" || row.Requests != 2 {
		t.Fatalf("pass row = %+v", row)
	}
	// On the parent run's page the review is one step; on the child's own,
	// its steps.
	if got := weights(f.report(UsageByStep, filter(UsageByRun, "wr-2")).Rows); got != "deliver/review=10 deliver/build-macro=3" {
		t.Fatalf("parent run: %s", got)
	}
	if got := weights(f.report(UsageByStep, filter(UsageByRun, "wr-child")).Rows); got != "review-loop/review/*/pass=10" {
		t.Fatalf("child run: %s", got)
	}
}

// A step keeps its name across its workflow's versions, broken down by
// definition when they differ.
func TestUsageReportBreaksAStepDownByDefinition(t *testing.T) {
	t.Parallel()
	f := newUsageReports(t)
	row := f.report(UsageByStep, filter(UsageByStep, "deliver/build-macro")).Rows[0]
	if len(row.Versions) != 2 || row.Versions[0].Label != "v2026-11-30" || row.Versions[0].Tokens != 300 || row.Versions[1].Label != "v2026-11-29" || row.Versions[1].Tokens != 400 {
		t.Fatalf("versions = %+v", row.Versions)
	}
	if row.Runs == nil || row.Runs.Runs != 2 {
		t.Fatalf("spread = %+v", row.Runs)
	}
	// A third definition on the same day: both of that day get a letter.
	third := store.UsageSpan{TaskID: "t1", AgentTaskID: "t1", Role: "author", Tool: "claude-code", RunID: "wr-3", Workflow: "deliver", Digest: "sha256:newer", StepPath: "build-macro",
		RootRunID: "wr-3", RootWorkflow: "deliver", RootDigest: "sha256:newer", RootStepPath: "build-macro"}
	f.use(third, 1, reportDay.Add(time.Hour), "claude-opus-5-5")
	row = f.report(UsageByStep, filter(UsageByStep, "deliver/build-macro")).Rows[0]
	var labels []string
	for _, v := range row.Versions {
		labels = append(labels, v.Label)
	}
	if got := strings.Join(labels, " "); got != "v2026-11-30b v2026-11-30a v2026-11-29" {
		t.Fatalf("labels = %s", got)
	}
	// One definition is no breakdown.
	if row := f.report(UsageByStep, filter(UsageByRun, "wr-1")).Rows[0]; row.Versions != nil {
		t.Fatalf("versions = %+v", row.Versions)
	}
}

func TestUsageReportFilters(t *testing.T) {
	t.Parallel()
	f := newUsageReports(t)
	for name, c := range map[string]struct {
		changes []func(*UsageQuery)
		want    int64
	}{
		"a task by its key":            {[]func(*UsageQuery){filter(UsageByTask, "LEG-2")}, 13},
		"a run and what is nested":     {[]func(*UsageQuery){filter(UsageByRun, "wr-2")}, 13},
		"several values":               {[]func(*UsageQuery){filter(UsageByRole, "reviewer", "reeve")}, 11},
		"two groups":                   {[]func(*UsageQuery){filter(UsageByTask, "t2"), filter(UsageByRole, "author")}, 3},
		"usage with no value":          {[]func(*UsageQuery){filter(UsageByWorkflow, "none")}, 1},
		"a step without its workflow":  {[]func(*UsageQuery){filter(UsageByWorkflow, "deliver"), filter(UsageByStep, "review")}, 10},
		"a loop":                       {[]func(*UsageQuery){filter(UsageByLoop, "rl-1")}, 10},
		"a day":                        {[]func(*UsageQuery){filter(UsageByDay, "2026-11-29")}, 4},
		"a value nothing has":          {[]func(*UsageQuery){filter(UsageByModel, "x")}, 0},
		"a range that leaves some out": {[]func(*UsageQuery){func(q *UsageQuery) { q.From = reportDay.Add(-time.Hour) }}, 14},
	} {
		if got := f.report(UsageByRole, c.changes...).Totals.Tokens / 100; got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
	for name, q := range map[string]UsageQuery{
		"group":  {From: reportDay, To: reportDay.Add(1), GroupBy: "moon"},
		"filter": {From: reportDay, To: reportDay.Add(1), GroupBy: "role", Filter: map[string][]string{"moon": {"x"}}},
		"nested": {From: reportDay, To: reportDay.Add(1), GroupBy: "role", Nested: "x"},
		"range":  {From: reportDay, To: reportDay, GroupBy: "role"},
	} {
		if _, err := NewTokenUsageReports(f.db).Report(context.Background(), q); !errors.Is(err, ErrUsageQuery) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestUsageReportHeadline(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newUsageReports(t)
	for number, state := range map[int]string{1: "MERGED", 2: "MERGED", 3: "OPEN"} {
		branch := fmt.Sprintf("b%d", number)
		if _, err := f.db.TrackTaskBranches(ctx, "t2", []store.BranchRef{{Repo: "o/r", Branch: branch}}, "agent"); err != nil {
			t.Fatal(err)
		}
		if err := f.db.SetTaskBranchPR(ctx, "t2", "o/r", branch, &store.PRMeta{PRNumber: number, Repo: "o/r", State: state, MergedAt: reportDay.UTC().Format(time.RFC3339)}); err != nil {
			t.Fatal(err)
		}
	}
	report := f.report(UsageByRole)
	h := report.Headline
	if h.MergedPRs != 2 || h.TokensPerMergedPR == nil || *h.TokensPerMergedPR != 650 {
		t.Errorf("merged: %d, %v; want LEG-2's 1300 tokens over its two", h.MergedPRs, h.TokensPerMergedPR)
	}
	if h.Review.Tokens != 1000 || h.Build.Tokens != 700 || h.Other.Tokens != 100 {
		t.Errorf("review %d, build %d, other %d", h.Review.Tokens, h.Build.Tokens, h.Other.Tokens)
	}
	if h.Runs.Runs != 2 || h.Runs.MedianTokens != 400 || h.Runs.P90Tokens != 1300 {
		t.Errorf("runs = %+v", h.Runs)
	}
	if len(h.TopRuns) != 2 || h.TopRuns[0].RunID != "wr-2" || h.TopRuns[0].Label != "LEG-2" || len(h.TopTasks) != 3 {
		t.Errorf("top runs %+v, tasks %+v", h.TopRuns, h.TopTasks)
	}
	if report.Totals.CacheHitRatio == nil || *report.Totals.CacheHitRatio < 0.88 || *report.Totals.CacheHitRatio > 0.89 {
		t.Errorf("cache hits = %v", report.Totals.CacheHitRatio)
	}
}

// A run's usage is read by its own spans when they are few, as by time when
// they are many: both give the same, model filters and rollups included.
func TestUsageReportReadsFewSpansAsItReadsMany(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newUsageReports(t)
	all := f.report(UsageByModel, filter(UsageByTask, "t2"), filter(UsageByModel, "claude-opus-5-5"))
	if all.Totals.Tokens != 300 {
		t.Fatalf("filtered = %+v", all.Totals)
	}
	if err := f.db.PruneUsage(ctx, reportDay.AddDate(0, 0, 2), reportDay.AddDate(0, 0, -30)); err != nil {
		t.Fatal(err)
	}
	if rolled := f.report(UsageByModel, filter(UsageByTask, "t2"), filter(UsageByModel, "claude-opus-5-5")); rolled.Totals.Tokens != 300 {
		t.Fatalf("after the rollup = %+v", rolled.Totals)
	}
	whole, err := f.db.QueryUsage(ctx, reportDay.AddDate(0, 0, -7), reportDay.AddDate(0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, sum := range whole {
		ids = append(ids, sum.SpanID)
	}
	few, err := f.db.QueryUsageOfSpans(ctx, ids, reportDay.AddDate(0, 0, -7), reportDay.AddDate(0, 0, 1))
	if err != nil || len(few) != len(whole) {
		t.Fatalf("%d rows by span, %d by time, %v", len(few), len(whole), err)
	}
}

// nestedUsage is a run that called a run that called another, as the store
// keeps them, each with usage of its own: $1, $10 and $7.
func nestedUsage(t *testing.T) *usageReports {
	t.Helper()
	ctx := context.Background()
	f := &usageReports{t: t, db: storetest.New(t)}
	for _, run := range []store.WorkflowRun{
		{ID: "wr-a", WorkflowName: "outer", DefinitionDigest: "sha256:a"},
		{ID: "wr-b", WorkflowName: "deliver", DefinitionDigest: "sha256:b", ParentRunID: "wr-a", ParentStepPath: "items/0/deliver"},
		{ID: "wr-c", WorkflowName: "review-loop", DefinitionDigest: "sha256:c", ParentRunID: "wr-b", ParentStepPath: "review"},
	} {
		run.WorkflowTitle, run.DefinitionSource, run.DefinitionJSON, run.InputsJSON, run.Status = run.WorkflowName, "test", "{}", "{}", "running"
		if err := f.db.CreateWorkflowRun(ctx, run, nil); err != nil {
			t.Fatal(err)
		}
	}
	f.use(store.UsageSpan{RunID: "wr-a", StepPath: "plan", Role: "author", Tool: "claude-code"}, 1, reportDay, "m")
	f.use(store.UsageSpan{RunID: "wr-b", StepPath: "build", Role: "author", Tool: "claude-code"}, 10, reportDay, "m")
	f.use(store.UsageSpan{RunID: "wr-c", StepPath: "review/0/pass", Role: "reviewer", Tool: "chimera"}, 7, reportDay, "m")
	return f
}

// A run's usage is its own and that of every run below it, seen from that
// run, whichever depth it is at.
func TestUsageReportOfARunInTheMiddleIncludesTheRunsItCalled(t *testing.T) {
	t.Parallel()
	f := nestedUsage(t)
	for run, want := range map[string]string{
		"wr-a": "outer/items/*/deliver=17 outer/plan=1",
		"wr-b": "deliver/build=10 deliver/review=7",
		"wr-c": "review-loop/review/*/pass=7",
	} {
		if got := weights(f.report(UsageByStep, filter(UsageByRun, run)).Rows); got != want {
			t.Errorf("steps of %s: %s, want %s", run, got, want)
		}
	}
	if got := weights(f.report(UsageByRun, filter(UsageByRun, "wr-b")).Rows); got != "wr-b=17" {
		t.Errorf("run wr-b: %s", got)
	}
	if got := weights(f.report(UsageByStep, filter(UsageByRun, "wr-b"), nested(UsageNestedOwn)).Rows); got != "deliver/build=10 review-loop/review/*/pass=7" {
		t.Errorf("wr-b's runs on their own: %s", got)
	}
	if got := weights(f.report(UsageByExecution, filter(UsageByRun, "wr-b"), filter(UsageByStep, "deliver/review")).Rows); got != "ex-5=7" {
		t.Errorf("the executions of wr-b's review: %s", got)
	}
	if got := weights(f.report(UsageByWorkflow).Rows); got != "outer=18" {
		t.Errorf("workflows: %s", got)
	}
}

// Daily sums cannot answer for part of a day: such a range is refused, never
// answered wrongly. Whole days, and part of a day still kept in full, are
// answered.
func TestUsageReportRefusesPartOfADayItKeepsOnlyASumOf(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newUsageReports(t)
	day := reportMidnight
	noon := day.Add(12*time.Hour + 30*time.Minute)
	between := func(from, to time.Time) func(*UsageQuery) {
		return func(q *UsageQuery) { q.From, q.To = from, to }
	}
	if got := f.report(UsageByRole, between(day, noon)).Totals.Tokens; got != 1400 {
		t.Fatalf("before the prune: $%d", got)
	}
	if err := f.db.PruneUsage(ctx, day.AddDate(0, 0, 1), day.AddDate(0, 0, -365)); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*UsageQuery){"to noon": between(day, noon), "from noon": between(noon, day.AddDate(0, 0, 1))} {
		for _, also := range []func(*UsageQuery){func(*UsageQuery) {}, filter(UsageByTask, "t2")} {
			q := UsageQuery{GroupBy: UsageByRole}
			change(&q)
			also(&q)
			if _, err := NewTokenUsageReports(f.db).Report(ctx, q); !errors.Is(err, ErrUsageQuery) || !strings.Contains(err.Error(), "whole days") {
				t.Errorf("%s: err = %v", name, err)
			}
		}
	}
	if got := f.report(UsageByRole, between(day, day.AddDate(0, 0, 1))).Totals.Tokens; got != 1400 {
		t.Errorf("the whole day: $%d", got)
	}
	if got := f.report(UsageByRole, between(time.Time{}, day.Add(36*time.Hour))).Totals.Tokens; got != 1800 {
		t.Errorf("everything, to part of a day still kept in full: $%d", got)
	}
}
