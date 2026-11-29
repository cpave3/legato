package service_test

import (
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/analytics"
	"github.com/cpave3/legato/internal/service"
)

func TestExportReportMarkdown_Full(t *testing.T) {
	t.Parallel()
	report := &service.Report{
		Period: analytics.TimeRange{Label: "This Week"},
		Summary: service.ReportSummary{
			TotalWorking:   6*time.Hour + 30*time.Minute,
			TotalWaiting:   2 * time.Hour,
			TotalError:     45 * time.Minute,
			TasksCompleted: 4,
			TasksCreated:   7,
			AgentSessions:  12,
			PRsMerged:      2,
		},
		ByDay: []service.DayBreakdown{
			{Date: time.Date(2026, 3, 16, 0, 0, 0, 0, time.UTC), Working: 2 * time.Hour, Waiting: 30 * time.Minute, Error: 15 * time.Minute},
			{Date: time.Date(2026, 3, 17, 0, 0, 0, 0, time.UTC), Working: 4*time.Hour + 30*time.Minute, Waiting: 1*time.Hour + 30*time.Minute, Error: 30 * time.Minute},
		},
		ByTask: []service.TaskStats{
			{TaskID: "t1", DisplayID: "t1", Title: "Build analytics", Working: 4 * time.Hour, Waiting: 1 * time.Hour, Error: 30 * time.Minute},
			{TaskID: "t2", DisplayID: "REX-123", Title: "Fix auth", Provider: "jira", Working: 2 * time.Hour, Waiting: 30 * time.Minute, Error: 15 * time.Minute},
		},
		ByWorkspace: []service.WorkspaceStats{
			{WorkspaceName: "frontend", Working: 3 * time.Hour, Waiting: 1 * time.Hour, Error: 45 * time.Minute, TaskCount: 2},
		},
		ByDirectory: []service.DirectoryStats{
			{Directory: "/projects/app", Working: 3 * time.Hour, Waiting: 1 * time.Hour, Error: 45 * time.Minute, TaskCount: 2},
		},
		BySwarm: []service.SwarmStats{
			{ParentTaskID: "swarm-1", Title: "Fix auth flow", Working: 2 * time.Hour, Waiting: 30 * time.Minute, Error: 15 * time.Minute, WallClock: 1 * time.Hour, ParallelRatio: 2.5, WorkerCount: 3, SubtaskCount: 5},
		},
	}

	md := service.ExportReportMarkdown(report)

	if !strings.Contains(md, "# This Week Report") {
		t.Error("missing header")
	}
	if !strings.Contains(md, "6h 30m") {
		t.Error("missing working duration")
	}
	if !strings.Contains(md, "| Tasks Created | 7 |") {
		t.Error("missing tasks created")
	}
	if !strings.Contains(md, "REX-123") {
		t.Error("missing Jira display ID")
	}
	if !strings.Contains(md, "frontend") {
		t.Error("missing workspace")
	}
	if !strings.Contains(md, "70%") {
		t.Error("missing working ratio")
	}
	if !strings.Contains(md, "/projects/app") {
		t.Error("missing directory")
	}
	if !strings.Contains(md, "| Error Time | 45m |") {
		t.Error("missing error time in summary")
	}
	if !strings.Contains(md, "## Directories") {
		t.Error("missing directories section")
	}
	if !strings.Contains(md, "## Swarms") {
		t.Error("missing swarms section")
	}
	if !strings.Contains(md, "Fix auth flow") {
		t.Error("missing swarm title")
	}
	if !strings.Contains(md, "3/5") {
		t.Error("missing swarm workers count")
	}
	if !strings.Contains(md, "Clock") {
		t.Error("missing swarm clock column")
	}
	if !strings.Contains(md, "Ratio") {
		t.Error("missing swarm ratio column")
	}
	if !strings.Contains(md, "2.5x") {
		t.Error("missing swarm parallel ratio")
	}
	if !strings.Contains(md, "2h") {
		t.Error("missing swarm working duration")
	}
	if !strings.Contains(md, "30m") {
		t.Error("missing swarm waiting duration")
	}
}

func TestExportReportMarkdown_NoSwarmSectionWhenEmpty(t *testing.T) {
	t.Parallel()
	report := &service.Report{
		Period: analytics.TimeRange{Label: "Today"},
		Summary: service.ReportSummary{
			TotalWorking: 1 * time.Hour,
		},
		ByTask: []service.TaskStats{
			{TaskID: "t1", Title: "Task 1", Working: 1 * time.Hour},
		},
	}

	md := service.ExportReportMarkdown(report)

	if strings.Contains(md, "## Swarms") {
		t.Error("expected no ## Swarms section when BySwarm is empty")
	}
}

func TestExportReportMarkdown_Empty(t *testing.T) {
	t.Parallel()
	report := &service.Report{
		Period: analytics.TimeRange{Label: "Today"},
	}

	md := service.ExportReportMarkdown(report)

	if !strings.Contains(md, "No activity recorded") {
		t.Error("expected 'No activity recorded' message")
	}
}

func TestExportReportMarkdown_Nil(t *testing.T) {
	t.Parallel()
	md := service.ExportReportMarkdown(nil)
	if md != "" {
		t.Errorf("expected empty string for nil report, got %q", md)
	}
}

func TestExportReportMarkdown_AgentTreeTime(t *testing.T) {
	t.Parallel()
	tree := service.TreeTime{SubagentWorking: 50 * time.Minute, AggregateWorking: time.Hour, Elapsed: 20 * time.Minute, SubagentCount: 5, SubagentCoverage: "complete"}
	partial := tree
	partial.SubagentCoverage = "partial"
	report := &service.Report{
		Period:  analytics.TimeRange{Label: "Today"},
		Summary: service.ReportSummary{TotalWorking: 10 * time.Minute, TreeTime: partial},
		ByTask: []service.TaskStats{
			{TaskID: "t1", DisplayID: "LEG-1", Title: "Tree", Working: 10 * time.Minute, TreeTime: tree},
			{TaskID: "t2", DisplayID: "LEG-2", Title: "Codex", Working: 10 * time.Minute, TreeTime: service.TreeTime{AggregateWorking: 10 * time.Minute, Elapsed: 10 * time.Minute, SubagentCoverage: "none"}},
		},
	}

	md := service.ExportReportMarkdown(report)

	for _, want := range []string{
		"| Sub-agent Working | 50m |",
		"| Aggregate Agent Working | 1h † |",
		"| Elapsed (wall clock) | 20m |",
		"| ID | Title | Own Working | Sub-agent Working | Aggregate Working | Elapsed | Waiting | Error |",
		"| LEG-1 | Tree | 10m | 50m | 1h | 20m | - | - |",
		"| LEG-2 | Codex | 10m | - | 10m † | 10m | - | - |",
		"† Sub-agent time is not recorded for some or all of this",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q in:\n%s", want, md)
		}
	}
}
