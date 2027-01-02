package store

import (
	"context"
	"sync"
	"testing"
)

func TestCreateWorkspaceIfAbsentConcurrentCaseVariants(t *testing.T) {
	t.Parallel()
	for trial := 0; trial < 5; trial++ {
		s := newTestStore(t)
		ctx := context.Background()
		var wg sync.WaitGroup
		ids := make([]int, 32)
		existed := make([]bool, 32)
		errs := make([]error, 32)
		for i := 0; i < 32; i++ {
			name := "Realmfall"
			if i%2 == 1 {
				name = "realmfall"
			}
			wg.Add(1)
			go func(i int, name string) {
				defer wg.Done()
				id, ex, err := s.CreateWorkspaceIfAbsent(ctx, Workspace{Name: name})
				ids[i], existed[i], errs[i] = id, ex, err
			}(i, name)
		}
		wg.Wait()
		created := 0
		for i := range ids {
			if errs[i] != nil {
				t.Fatalf("trial %d: goroutine %d: %v", trial, i, errs[i])
			}
			if ids[i] == 0 {
				t.Fatalf("trial %d: goroutine %d got no ID", trial, i)
			}
			if !existed[i] {
				created++
			}
			if ids[i] != ids[0] {
				t.Fatalf("trial %d: goroutines disagree on the ID: %v", trial, ids)
			}
		}
		if created != 1 {
			t.Fatalf("trial %d: %d creations inserted, want exactly 1", trial, created)
		}
		ws, err := s.ListWorkspaces(ctx)
		if err != nil || len(ws) != 1 {
			t.Fatalf("trial %d: workspaces = %+v, err %v", trial, ws, err)
		}
	}
}

func TestWorkspaceNameKeyFoldsSigmaVariants(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"Σigma", "σigma", "ςigma", " ΣIGMA ", "ςIgma"} {
		if got := WorkspaceNameKey(name); got != "σigma" {
			t.Errorf("WorkspaceNameKey(%q) = %q, want %q", name, got, "σigma")
		}
	}
}

func TestCreateWorkspaceIfAbsentSigmaVariantsAreOneWorkspace(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	id, existed, err := s.CreateWorkspaceIfAbsent(ctx, Workspace{Name: "Σigma"})
	if err != nil || existed || id == 0 {
		t.Fatalf("first: id=%d existed=%v err=%v", id, existed, err)
	}
	for _, variant := range []string{"σigma", "ςigma", "  ΣIGMA "} {
		got, ex, err := s.CreateWorkspaceIfAbsent(ctx, Workspace{Name: variant})
		if err != nil || !ex || got != id {
			t.Fatalf("%q: id=%d existed=%v err=%v, want existing %d", variant, got, ex, err, id)
		}
	}
	ws, _ := s.ListWorkspaces(ctx)
	if len(ws) != 1 {
		t.Fatalf("sigma variants made %d workspaces", len(ws))
	}
}

func TestEnsureWorkspaceMatchesCaseInsensitiveAndPreservesID(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	// A board-only workspace, then a Settings-style ensure of a
	// case variant: same row, same ID, tasks stay assigned.
	color1 := "#111111"
	id, err := s.CreateWorkspace(ctx, Workspace{Name: "Harbour", Color: &color1})
	if err != nil {
		t.Fatal(err)
	}
	color2 := "#222222"
	got, err := s.EnsureWorkspace(ctx, Workspace{Name: "harbour", Color: &color2, SortOrder: 3})
	if err != nil {
		t.Fatal(err)
	}
	if got != id {
		t.Fatalf("EnsureWorkspace returned %d, want existing %d", got, id)
	}
	ws, _ := s.GetWorkspace(ctx, id)
	if ws.Name != "Harbour" || ws.Color == nil || *ws.Color != "#222222" || ws.SortOrder != 3 {
		t.Fatalf("ensured workspace = %+v, want canonical name kept, colour/sort updated", ws)
	}
	all, _ := s.ListWorkspaces(ctx)
	if len(all) != 1 {
		t.Fatalf("case-variant ensure made %d workspaces", len(all))
	}
}

func TestEnsureWorkspaceConcurrentCaseVariants(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	ids := make([]int, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := "Harbour"
			if i%2 == 1 {
				name = "HARBOUR"
			}
			id, err := s.EnsureWorkspace(ctx, Workspace{Name: name, SortOrder: i})
			if err != nil {
				t.Errorf("ensure %q: %v", name, err)
				return
			}
			ids[i] = id
		}(i)
	}
	wg.Wait()
	for _, id := range ids {
		if id == 0 || id != ids[0] {
			t.Fatalf("concurrent ensures disagreed: %v", ids)
		}
	}
	ws, _ := s.ListWorkspaces(ctx)
	if len(ws) != 1 {
		t.Fatalf("concurrent ensures made %d workspaces", len(ws))
	}
}
