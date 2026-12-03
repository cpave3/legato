package service

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// The Designs page lists every design (LEG-792): those waiting for the
// operator first (proposed, or named by a gate that waits), then those
// changed in the last 7 days, then the rest, approved designs on archived
// tasks included. Each carries its task's key and title.
func TestDesignListGroupsWaitingRecentAndOlder(t *testing.T) {
	t.Parallel()
	workflows, s := controlService(t)
	ctx := context.Background()
	createTask(t, s, "task-1")
	createTask(t, s, "task-2")
	if _, err := s.DB().ExecContext(ctx, `UPDATE tasks SET title = 'The sidebar', remote_id = 'LEG-778' WHERE id = 'task-1'`); err != nil {
		t.Fatal(err)
	}
	designs := NewDesignService(s, NewDesignFileStore(filepath.Join(t.TempDir(), "design-files")), nil)
	designs.SetMessenger(&designMessages{})
	workflows.SetGateSubjects(nil, designs)
	submit := func(taskID, name string) string {
		t.Helper()
		view, err := designs.Submit(ctx, DesignSubmitInput{TaskID: taskID, Name: name, BundleDir: sidebarBundle(t), AuthorTaskID: taskID})
		if err != nil {
			t.Fatal(err)
		}
		return view.Design.ID
	}

	proposed := submit("task-1", "proposed")
	gated := submit("task-1", "gated")
	if err := designs.RequestChanges(ctx, gated); err != nil {
		t.Fatal(err)
	}
	approved := submit("task-1", "approved")
	if err := designs.Approve(ctx, approved); err != nil {
		t.Fatal(err)
	}
	old := submit("task-2", "old")
	if err := designs.Approve(ctx, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE designs SET updated_at = datetime('now', '-10 days') WHERE id = ?`, old); err != nil {
		t.Fatal(err)
	}
	if err := s.ArchiveTask(ctx, "task-2"); err != nil {
		t.Fatal(err)
	}
	run, err := workflows.Start(ctx, parseControlWorkflow(t, fmt.Sprintf(`schema_version: 2
name: design-gate
title: Design gate
steps:
  - {id: ask, type: gate, with: {title: "Approve the design?", design: %q, options: [Approve, Revise, Stop]}}
`, gated)), nil)
	if err != nil {
		t.Fatal(err)
	}

	items, err := designs.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	groups := map[string]string{}
	var order []string
	byID := map[string]DesignPageItem{}
	for _, item := range items {
		groups[item.DesignID] = item.Group
		order = append(order, item.Group)
		byID[item.DesignID] = item
	}
	want := map[string]string{proposed: DesignGroupWaiting, gated: DesignGroupWaiting, approved: DesignGroupRecent, old: DesignGroupOlder}
	for id, group := range want {
		if groups[id] != group {
			t.Errorf("%s in %q, want %q", id, groups[id], group)
		}
	}
	if got := strings.Join(order, ","); got != "waiting,waiting,recent,older" {
		t.Errorf("order = %s", got)
	}

	gate := byID[gated].Gate
	if gate == nil || gate.RunID != run.Run.ID || gate.Step != "ask" || gate.Title != "Approve the design?" || gate.RunTitle != "Design gate" {
		t.Fatalf("gate = %+v", gate)
	}
	if byID[proposed].Gate != nil {
		t.Errorf("proposed design has a gate: %+v", byID[proposed].Gate)
	}
	if item := byID[approved]; item.TaskKey != "LEG-778" || item.TaskTitle != "The sidebar" || item.Status != DesignApproved || item.Revision != 1 || item.ThumbnailURL == "" {
		t.Errorf("approved = %+v", item)
	}
	if item := byID[old]; item.TaskKey != "task-2" || !item.TaskArchived {
		t.Errorf("old = %+v", item)
	}

	count, err := designs.WaitingCount(ctx)
	if err != nil || count != 2 {
		t.Fatalf("waiting count = %d %v, want 2", count, err)
	}
}
