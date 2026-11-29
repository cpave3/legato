package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cpave3/legato/internal/engine/attachments"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// mockProvider implements TicketProvider for testing.
type mockProvider struct {
	mu            sync.Mutex
	tickets       []RemoteTicket
	transitions   []RemoteTransition
	searchErr     error
	searchFn      func(query string) ([]RemoteTicket, error)
	searchQueries []string
	transErr      error
	doTransErr    error
	doTransFn     func()
	doTransCalls  []doTransCall
	doTransEvents chan doTransCall
	downloads     map[string]string
	downloadCalls []string
}

type doTransCall struct {
	ID           string
	TransitionID string
}

func (m *mockProvider) Search(_ context.Context, query string) ([]RemoteTicket, error) {
	m.searchQueries = append(m.searchQueries, query)
	if m.searchFn != nil {
		return m.searchFn(query)
	}
	if m.searchErr != nil {
		return nil, m.searchErr
	}
	return m.tickets, nil
}

func (m *mockProvider) GetTicket(_ context.Context, id string) (*RemoteTicket, error) {
	for _, t := range m.tickets {
		if t.ID == id {
			return &t, nil
		}
	}
	return nil, nil
}

func (m *mockProvider) ListTransitions(_ context.Context, _ string) ([]RemoteTransition, error) {
	if m.transErr != nil {
		return nil, m.transErr
	}
	return m.transitions, nil
}

func (m *mockProvider) DoTransition(_ context.Context, id string, transitionID string) error {
	if m.doTransFn != nil {
		m.doTransFn()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	call := doTransCall{ID: id, TransitionID: transitionID}
	m.doTransCalls = append(m.doTransCalls, call)
	if m.doTransEvents != nil {
		m.doTransEvents <- call
	}
	return m.doTransErr
}

func (m *mockProvider) DownloadAttachment(_ context.Context, id string) (io.ReadCloser, error) {
	m.downloadCalls = append(m.downloadCalls, id)
	return io.NopCloser(strings.NewReader(m.downloads[id])), nil
}

func newTestSync(t *testing.T) (*syncService, *store.Store, *mockProvider, *events.Bus) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	s, err := storetest.Open(t, dbPath)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { s.Close() })

	bus := events.New()
	provider := &mockProvider{}

	// Seed column mappings
	ctx := context.Background()
	mappings := []store.ColumnMapping{
		{ColumnName: "Backlog", RemoteStatuses: `["To Do","Open","Backlog"]`, SortOrder: 0},
		{ColumnName: "Doing", RemoteStatuses: `["In Progress"]`, SortOrder: 1},
		{ColumnName: "Done", RemoteStatuses: `["Done","Closed"]`, SortOrder: 2},
	}
	for _, m := range mappings {
		if err := s.CreateColumnMapping(ctx, m); err != nil {
			t.Fatalf("mapping: %v", err)
		}
	}

	svc := NewSyncService(s, bus, provider, "project = TEST", []string{"TEST"}, 60*time.Second, true).(*syncService)
	t.Cleanup(svc.waitForPushes)
	return svc, s, provider, bus
}

// helper to create a synced task with remote_meta
func createSyncedTask(t *testing.T, s *store.Store, id, title, status, remoteStatus string, updatedAt time.Time, extras map[string]string) {
	t.Helper()
	ctx := context.Background()
	provider := "jira"
	meta := map[string]string{
		"remote_status":     remoteStatus,
		"remote_updated_at": updatedAt.UTC().Format(time.RFC3339),
	}
	for k, v := range extras {
		meta[k] = v
	}
	metaJSON, _ := json.Marshal(meta)
	metaStr := string(metaJSON)
	now := time.Now().UTC().Format(time.RFC3339)

	err := s.CreateTask(ctx, store.Task{
		ID: id, Title: title, Status: status,
		Provider: &provider, RemoteID: &id, RemoteMeta: &metaStr,
		CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func getRemoteMeta(t *testing.T, s *store.Store, id string) map[string]string {
	t.Helper()
	task, err := s.GetTask(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]string
	if task.RemoteMeta != nil {
		json.Unmarshal([]byte(*task.RemoteMeta), &meta)
	}
	return meta
}

func TestPullSyncQueriesOnlyActiveTrackedJiraIDs(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	now := time.Now().UTC()
	createSyncedTask(t, s, "TEST-1", "Tracked", "Backlog", "To Do", now, nil)
	createSyncedTask(t, s, "TEST-ARCHIVED", "Archived", "Backlog", "To Do", now, nil)
	if err := s.ArchiveTask(context.Background(), "TEST-ARCHIVED"); err != nil {
		t.Fatal(err)
	}
	localNow := now.Format(time.RFC3339)
	if err := s.CreateTask(context.Background(), store.Task{ID: "local", Title: "Local", Status: "Backlog", CreatedAt: localNow, UpdatedAt: localNow}); err != nil {
		t.Fatal(err)
	}
	provider.tickets = []RemoteTicket{{ID: "TEST-1", Summary: "Tracked", Status: "To Do", UpdatedAt: now}}

	if _, err := svc.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(provider.searchQueries) != 1 {
		t.Fatalf("search queries = %v", provider.searchQueries)
	}
	query := provider.searchQueries[0]
	if !strings.Contains(query, `key in ("TEST-1")`) {
		t.Fatalf("query does not target tracked ticket: %s", query)
	}
	if strings.Contains(query, "TEST-ARCHIVED") || strings.Contains(query, "local") {
		t.Fatalf("query includes inactive/untracked ticket: %s", query)
	}
}

func TestPullSyncBatchesTrackedJiraIDs(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	now := time.Now().UTC()
	for i := 0; i < trackedTicketBatchSize+1; i++ {
		id := fmt.Sprintf("TEST-%03d", i)
		createSyncedTask(t, s, id, id, "Backlog", "To Do", now, nil)
		provider.tickets = append(provider.tickets, RemoteTicket{ID: id, Summary: id, Status: "To Do", UpdatedAt: now})
	}

	if _, err := svc.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(provider.searchQueries) != 2 {
		t.Fatalf("search queries = %d, want 2 batches", len(provider.searchQueries))
	}
}

func TestPullSyncSkipsRemoteRequestWhenNoTicketsTracked(t *testing.T) {
	t.Parallel()
	svc, _, provider, _ := newTestSync(t)
	result, err := svc.Sync(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(provider.searchQueries) != 0 {
		t.Fatalf("unexpected searches: %v", provider.searchQueries)
	}
	if result.TasksSynced != 0 {
		t.Fatalf("synced = %d", result.TasksSynced)
	}
}

// Pull sync — skips untracked remote tasks
func TestPullSyncSkipsNewTasks(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()

	provider.tickets = []RemoteTicket{
		{
			ID: "TEST-1", Summary: "First task",
			Status: "To Do", Priority: "High",
			UpdatedAt: time.Now(),
		},
	}

	result, err := svc.Sync(ctx)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if result.TasksSynced != 0 {
		t.Errorf("synced = %d, want 0 (pull should not insert new tasks)", result.TasksSynced)
	}

	// Task should NOT exist locally
	_, err = s.GetTask(ctx, "TEST-1")
	if err == nil {
		t.Error("expected task to not exist — pull sync should skip unknown tasks")
	}
}

// Pull sync — update changed task
func TestPullSyncDownloadsAttachmentsForUnchangedExistingTicket(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	cacheRoot := t.TempDir()
	svc.attachments = attachments.NewCache(cacheRoot, 1024)
	now := time.Now().UTC().Truncate(time.Second)
	createSyncedTask(t, s, "TEST-1", "Existing", "Backlog", "To Do", now, nil)
	provider.downloads = map[string]string{"100": "PNG"}
	provider.tickets = []RemoteTicket{{
		ID: "TEST-1", Summary: "Existing", Status: "To Do", UpdatedAt: now,
		Attachments: []RemoteAttachment{{ID: "100", Filename: "screen.png", MimeType: "image/png", Size: 3}},
	}}

	if _, err := svc.Sync(context.Background()); err != nil {
		t.Fatalf("sync: %v", err)
	}
	items, err := svc.attachments.List("TEST-1")
	if err != nil || len(items) != 1 {
		t.Fatalf("cached attachments = %+v, err = %v", items, err)
	}
	if len(provider.downloadCalls) != 1 {
		t.Fatalf("download calls = %v, want one", provider.downloadCalls)
	}
}

func TestPullSyncUpdateExisting(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()

	oldTime := time.Now().Add(-1 * time.Hour)
	newTime := time.Now()

	createSyncedTask(t, s, "TEST-1", "Old title", "Backlog", "To Do", oldTime, nil)

	// Provider returns updated version
	provider.tickets = []RemoteTicket{
		{
			ID: "TEST-1", Summary: "New title",
			Status: "To Do", Priority: "High",
			UpdatedAt: newTime,
		},
	}

	_, err := svc.Sync(ctx)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}

	task, err := s.GetTask(ctx, "TEST-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if task.Title != "New title" {
		t.Errorf("title = %q, want 'New title'", task.Title)
	}
}

// Status-to-column mapping on update
func TestPullSyncColumnMapping(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()

	// Pre-create tasks so pull sync can update them
	oldTime := time.Now().Add(-1 * time.Hour)
	createSyncedTask(t, s, "TEST-1", "Backlog task", "Backlog", "To Do", oldTime, nil)
	createSyncedTask(t, s, "TEST-2", "Doing task", "Backlog", "To Do", oldTime, nil)
	createSyncedTask(t, s, "TEST-3", "Done task", "Backlog", "To Do", oldTime, nil)

	provider.tickets = []RemoteTicket{
		{ID: "TEST-1", Summary: "Backlog task", Status: "To Do", UpdatedAt: time.Now()},
		{ID: "TEST-2", Summary: "Doing task", Status: "In Progress", UpdatedAt: time.Now()},
		{ID: "TEST-3", Summary: "Done task", Status: "Done", UpdatedAt: time.Now()},
	}

	_, err := svc.Sync(ctx)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}

	tests := []struct {
		id     string
		column string
	}{
		{"TEST-1", "Backlog"},
		{"TEST-2", "Doing"},
		{"TEST-3", "Done"},
	}
	for _, tt := range tests {
		task, err := s.GetTask(ctx, tt.id)
		if err != nil {
			t.Fatalf("get %s: %v", tt.id, err)
		}
		if task.Status != tt.column {
			t.Errorf("%s: status = %q, want %q", tt.id, task.Status, tt.column)
		}
	}
}

// Column update when Jira status changed externally
func TestPullSyncColumnUpdateOnStatusChange(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()

	oldTime := time.Now().Add(-1 * time.Hour)
	newTime := time.Now()

	createSyncedTask(t, s, "TEST-1", "Test", "Backlog", "To Do", oldTime, nil)

	// Provider shows it moved to "In Progress" on Jira side
	provider.tickets = []RemoteTicket{
		{ID: "TEST-1", Summary: "Test", Status: "In Progress", UpdatedAt: newTime},
	}

	_, err := svc.Sync(ctx)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}

	task, err := s.GetTask(ctx, "TEST-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if task.Status != "Doing" {
		t.Errorf("status = %q, want 'Doing'", task.Status)
	}
}

// Stale task detection
func TestPullSyncStaleTasks(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()

	now := time.Now()

	// Insert a task that won't appear in next sync
	createSyncedTask(t, s, "TEST-OLD", "Old task", "Backlog", "To Do", now, nil)

	// Provider returns no tickets
	provider.tickets = []RemoteTicket{}

	_, err := svc.Sync(ctx)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}

	// Task should be marked stale via remote_meta
	meta := getRemoteMeta(t, s, "TEST-OLD")
	if meta["stale_at"] == "" {
		t.Error("task should be marked stale in remote_meta")
	}
}

// Column NOT updated when local move is within conflict window
func TestPullSyncLocalMoveWithinConflictWindow(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()

	now := time.Now()
	moveAt := now.Add(-1 * time.Minute).Format(time.RFC3339)

	createSyncedTask(t, s, "TEST-1", "Test", "Doing", "To Do", now.Add(-1*time.Hour), map[string]string{
		"local_move_at": moveAt,
	})

	// Provider still shows it as "To Do" — conflict with local move
	provider.tickets = []RemoteTicket{
		{ID: "TEST-1", Summary: "Test", Status: "To Do", UpdatedAt: now},
	}

	_, err := svc.Sync(ctx)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}

	task, err := s.GetTask(ctx, "TEST-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	// Local should win — task stays in "Doing"
	if task.Status != "Doing" {
		t.Errorf("status = %q, want 'Doing' (local wins)", task.Status)
	}
}

func TestPullSyncPreservesLocalOnlyColumnOutsideConflictWindow(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()
	if err := s.CreateColumnMapping(ctx, store.ColumnMapping{
		ColumnName: "Triage", RemoteStatuses: `[]`, SortOrder: 1,
	}); err != nil {
		t.Fatal(err)
	}
	oldRemoteUpdate := time.Now().Add(-2 * time.Hour)
	createSyncedTask(t, s, "TEST-1", "Needs triage", "Triage", "To Do", oldRemoteUpdate, map[string]string{
		"local_move_at": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
	})
	provider.tickets = []RemoteTicket{{
		ID: "TEST-1", Summary: "Needs triage", Status: "To Do", UpdatedAt: time.Now(),
	}}

	if _, err := svc.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	task, err := s.GetTask(ctx, "TEST-1")
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != "Triage" {
		t.Fatalf("status = %q, want local-only Triage", task.Status)
	}
}

func TestPullSyncWithStatusSyncDisabledRefreshesTicketWithoutMovingCard(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	svc.jira().statusSync = false
	ctx := context.Background()
	oldRemoteUpdate := time.Now().Add(-time.Hour)
	createSyncedTask(t, s, "TEST-1", "Old title", "Done", "Done", oldRemoteUpdate, nil)
	provider.tickets = []RemoteTicket{{
		ID: "TEST-1", Summary: "Updated title", Status: "To Do", UpdatedAt: time.Now(),
	}}

	if _, err := svc.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	task, err := s.GetTask(ctx, "TEST-1")
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != "Done" {
		t.Fatalf("status = %q, want unchanged Done", task.Status)
	}
	if task.Title != "Updated title" {
		t.Fatalf("title = %q, want refreshed title", task.Title)
	}
	meta := getRemoteMeta(t, s, "TEST-1")
	if meta["remote_status"] != "To Do" {
		t.Fatalf("remote metadata = %#v", meta)
	}
}

// Local-wins outside conflict window
func TestConflictResolutionOutsideWindow(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()
	now := time.Now()

	moveAt := now.Add(-10 * time.Minute).Format(time.RFC3339)

	createSyncedTask(t, s, "TEST-1", "Test", "Doing", "To Do", now.Add(-1*time.Hour), map[string]string{
		"local_move_at": moveAt,
	})

	provider.tickets = []RemoteTicket{
		{ID: "TEST-1", Summary: "Test", Status: "To Do", UpdatedAt: now},
	}

	svc.Sync(ctx)

	task, _ := s.GetTask(ctx, "TEST-1")
	// Remote should win — task goes back to "Backlog"
	if task.Status != "Backlog" {
		t.Errorf("status = %q, want 'Backlog' (remote wins after window)", task.Status)
	}
}

// Conflict logging
func TestConflictLogging(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()
	now := time.Now()

	moveAt := now.Add(-1 * time.Minute).Format(time.RFC3339)

	createSyncedTask(t, s, "TEST-1", "Test", "Doing", "To Do", now.Add(-1*time.Hour), map[string]string{
		"local_move_at": moveAt,
	})

	provider.tickets = []RemoteTicket{
		{ID: "TEST-1", Summary: "Test", Status: "Done", UpdatedAt: now},
	}

	svc.Sync(ctx)

	logs, _ := s.ListSyncLogs(ctx, "TEST-1")
	found := false
	for _, l := range logs {
		if l.Action == "conflict_local_wins" {
			found = true
		}
	}
	if !found {
		t.Error("expected conflict_local_wins entry in sync_log")
	}
}

// Periodic sync events
func TestSyncPublishesEvents(t *testing.T) {
	t.Parallel()
	svc, _, provider, bus := newTestSync(t)
	ctx := context.Background()

	started := bus.Subscribe(events.EventSyncStarted)
	completed := bus.Subscribe(events.EventSyncCompleted)

	provider.tickets = []RemoteTicket{}

	svc.Sync(ctx)

	select {
	case <-started:
		// OK
	default:
		t.Error("expected SyncStarted event")
	}

	select {
	case <-completed:
		// OK
	default:
		t.Error("expected SyncCompleted event")
	}
}

// Offline resilience
func TestSyncOfflineResilience(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()

	createSyncedTask(t, s, "TEST-1", "Cached task", "Backlog", "To Do", time.Now(), nil)

	// Simulate network failure
	provider.searchErr = fmt.Errorf("network error: connection refused")

	_, err := svc.Sync(ctx)
	if err == nil {
		t.Fatal("expected sync error on network failure")
	}

	// Board data should still be accessible from SQLite
	task, getErr := s.GetTask(ctx, "TEST-1")
	if getErr != nil {
		t.Fatalf("task should still be accessible: %v", getErr)
	}
	if task.Title != "Cached task" {
		t.Error("cached data should be preserved")
	}
}

// Error event publishing tests
func TestSyncFailurePublishesSyncErrorEvent(t *testing.T) {
	t.Parallel()
	svc, s, provider, bus := newTestSync(t)
	ctx := context.Background()
	createSyncedTask(t, s, "TEST-1", "Cached task", "Backlog", "To Do", time.Now(), nil)

	errCh := bus.Subscribe(events.EventSyncError)
	provider.searchErr = fmt.Errorf("network error: connection refused")

	_, err := svc.Sync(ctx)
	if err == nil {
		t.Fatal("expected sync error")
	}

	select {
	case got := <-errCh:
		p, ok := got.Payload.(events.ErrorPayload)
		if !ok {
			t.Fatalf("expected ErrorPayload, got %T", got.Payload)
		}
		if p.ErrorType != "offline" {
			t.Errorf("ErrorType = %q, want offline", p.ErrorType)
		}
	default:
		t.Error("expected EventSyncError event")
	}
}

func TestPushFailurePublishesTransitionFailedEvent(t *testing.T) {
	t.Parallel()
	svc, s, provider, bus := newTestSync(t)
	ctx := context.Background()

	createSyncedTask(t, s, "TEST-1", "Test", "Backlog", "To Do", time.Now(), nil)

	mappings, _ := s.ListColumnMappings(ctx)
	for _, m := range mappings {
		if m.ColumnName == "Doing" {
			m.RemoteTransition = "21"
			s.UpdateColumnMapping(ctx, m)
		}
	}

	errCh := bus.Subscribe(events.EventTransitionFailed)
	provider.doTransErr = fmt.Errorf("transition not available")

	svc.PushMove(ctx, "TEST-1", "Doing")

	select {
	case got := <-errCh:
		p, ok := got.Payload.(events.ErrorPayload)
		if !ok {
			t.Fatalf("expected ErrorPayload, got %T", got.Payload)
		}
		if p.TicketKey != "TEST-1" {
			t.Errorf("TicketKey = %q, want TEST-1", p.TicketKey)
		}
		if p.ErrorType != "transition_failed" {
			t.Errorf("ErrorType = %q, want transition_failed", p.ErrorType)
		}
	case <-time.After(2 * time.Second):
		t.Error("expected EventTransitionFailed event")
	}
}

func TestSyncRefreshesProviderDescriptionAndPreservesLegatoDetails(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()
	oldUpdate := time.Now().Add(-time.Hour)
	createSyncedTask(t, s, "TEST-42", "Old title", "Backlog", "To Do", oldUpdate, nil)
	task, err := s.GetTask(ctx, "TEST-42")
	if err != nil {
		t.Fatal(err)
	}
	task.Description = "Local detail"
	task.DescriptionMD = "Local detail"
	task.RemoteDescriptionMD = "Old provider detail"
	if err := s.UpdateTask(ctx, *task); err != nil {
		t.Fatal(err)
	}
	provider.tickets = []RemoteTicket{{ID: "TEST-42", Summary: "New title", DescriptionMD: "New provider detail", Status: "To Do", UpdatedAt: oldUpdate.Add(30 * time.Minute)}}

	if _, err := svc.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	stored, err := s.GetTask(ctx, "TEST-42")
	if err != nil {
		t.Fatal(err)
	}
	if stored.Title != "New title" || stored.DescriptionMD != "Local detail" || stored.RemoteDescriptionMD != "New provider detail" {
		t.Fatalf("synced task = %#v", stored)
	}
	board := NewBoardService(s, events.New())
	detail, err := board.GetCard(ctx, "TEST-42")
	if err != nil {
		t.Fatal(err)
	}
	if detail.DescriptionMD != "New provider detail\n\n## Legato details\n\nLocal detail" {
		t.Fatalf("effective description = %q", detail.DescriptionMD)
	}
}

// SearchRemote tests

func TestSearchRemoteReturnsMatchingTickets(t *testing.T) {
	t.Parallel()
	svc, _, provider, _ := newTestSync(t)
	svc.jira().projectKeys = []string{"TEST"}
	ctx := context.Background()

	provider.tickets = []RemoteTicket{
		{ID: "TEST-10", Summary: "Fix login bug", Status: "To Do", Priority: "High", IssueType: "Bug"},
		{ID: "TEST-11", Summary: "Add search feature", Status: "In Progress", Priority: "Medium", IssueType: "Story"},
	}

	results, err := svc.SearchRemote(ctx, "login")
	if err != nil {
		t.Fatalf("SearchRemote: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results (mock returns all), got %d", len(results))
	}
	if results[0].ID != "TEST-10" {
		t.Errorf("results[0].ID = %q, want TEST-10", results[0].ID)
	}
	if results[0].Summary != "Fix login bug" {
		t.Errorf("results[0].Summary = %q", results[0].Summary)
	}
}

func TestSearchRemoteBuildsJQLWithProjectKeys(t *testing.T) {
	t.Parallel()
	svc, _, provider, _ := newTestSync(t)
	svc.jira().projectKeys = []string{"REX", "INF"}
	ctx := context.Background()

	// Capture the query sent to the provider
	var capturedQuery string
	provider.searchFn = func(query string) ([]RemoteTicket, error) {
		capturedQuery = query
		return nil, nil
	}

	svc.SearchRemote(ctx, "auth bug")

	if !strings.Contains(capturedQuery, "REX") || !strings.Contains(capturedQuery, "INF") {
		t.Errorf("JQL should contain project keys, got: %s", capturedQuery)
	}
	if !strings.Contains(capturedQuery, "auth bug") {
		t.Errorf("JQL should contain search text, got: %s", capturedQuery)
	}
	if !strings.Contains(capturedQuery, "summary ~") {
		t.Errorf("JQL should use summary search, got: %s", capturedQuery)
	}
	if !strings.Contains(capturedQuery, "ORDER BY") {
		t.Errorf("JQL should have ORDER BY, got: %s", capturedQuery)
	}
}

func TestSearchRemoteSkipsShortQuery(t *testing.T) {
	t.Parallel()
	svc, _, provider, _ := newTestSync(t)
	ctx := context.Background()

	called := false
	provider.searchFn = func(query string) ([]RemoteTicket, error) {
		called = true
		return nil, nil
	}

	results, err := svc.SearchRemote(ctx, "a")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 0 {
		t.Error("expected nil results for short query")
	}
	if called {
		t.Error("should not call provider for single-char query")
	}
}

// ImportRemoteTask tests

func TestImportRemoteTaskCreatesLocalTask(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()

	provider.tickets = []RemoteTicket{
		{
			ID: "TEST-42", Summary: "Important feature",
			DescriptionMD: "## Details\nBuild it.",
			Status:        "In Progress", Priority: "High", IssueType: "Story",
			Assignee: "bob", Labels: []string{"frontend"},
			URL:       "https://jira.example.com/browse/TEST-42",
			UpdatedAt: time.Now(),
		},
	}

	card, err := svc.ImportRemoteTask(ctx, "", "TEST-42", ImportRemoteTaskOptions{})
	if err != nil {
		t.Fatalf("ImportRemoteTask: %v", err)
	}
	if card.ID != "TEST-42" {
		t.Errorf("card.ID = %q, want TEST-42", card.ID)
	}
	if card.Title != "Important feature" {
		t.Errorf("card.Title = %q", card.Title)
	}

	// Verify it's in the DB with provider metadata
	task, err := s.GetTask(ctx, "TEST-42")
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if task.Provider == nil || *task.Provider != "jira" {
		t.Error("expected provider = jira")
	}
	if task.Status != "Doing" { // "In Progress" maps to "Doing"
		t.Errorf("status = %q, want Doing", task.Status)
	}
	if task.DescriptionMD != "" || task.RemoteDescriptionMD != "## Details\nBuild it." {
		t.Fatalf("descriptions = %q / %q", task.DescriptionMD, task.RemoteDescriptionMD)
	}
}

func TestImportRemoteTaskSerializesConcurrentImports(t *testing.T) {
	t.Parallel()
	svc, _, provider, _ := newTestSync(t)
	provider.tickets = []RemoteTicket{{ID: "TEST-42", Summary: "Concurrent import", Status: "To Do", UpdatedAt: time.Now()}}

	var wg sync.WaitGroup
	results := make(chan *Card, 2)
	errors := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			card, err := svc.ImportRemoteTask(context.Background(), "", "TEST-42", ImportRemoteTaskOptions{})
			results <- card
			errors <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errors)

	for err := range errors {
		if err != nil {
			t.Fatalf("ImportRemoteTask: %v", err)
		}
	}
	for card := range results {
		if card == nil || card.ID != "TEST-42" {
			t.Fatalf("card = %#v, want TEST-42", card)
		}
	}
}

func TestImportRemoteTaskAlreadyTracked(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()

	// Pre-create the task
	createSyncedTask(t, s, "TEST-42", "Already here", "Backlog", "To Do", time.Now(), nil)

	provider.tickets = []RemoteTicket{
		{ID: "TEST-42", Summary: "Already here", Status: "To Do", UpdatedAt: time.Now()},
	}

	card, err := svc.ImportRemoteTask(ctx, "", "TEST-42", ImportRemoteTaskOptions{})
	if err != nil {
		t.Fatalf("ImportRemoteTask: %v", err)
	}
	// Should return the existing card without error
	if card.ID != "TEST-42" {
		t.Errorf("card.ID = %q", card.ID)
	}
}

func TestImportRemoteTaskWithWorkspace(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()

	// Create workspace so FK constraint is satisfied
	wsID, err := s.CreateWorkspace(ctx, store.Workspace{Name: "Work", SortOrder: 0})
	if err != nil {
		t.Fatal(err)
	}

	provider.tickets = []RemoteTicket{
		{
			ID: "TEST-55", Summary: "Workspace ticket",
			Status: "To Do", Priority: "Medium", IssueType: "Task",
			UpdatedAt: time.Now(),
		},
	}

	card, err := svc.ImportRemoteTask(ctx, "", "TEST-55", ImportRemoteTaskOptions{WorkspaceID: &wsID})
	if err != nil {
		t.Fatalf("ImportRemoteTask: %v", err)
	}
	if card.ID != "TEST-55" {
		t.Errorf("card.ID = %q, want TEST-55", card.ID)
	}

	task, err := s.GetTask(ctx, "TEST-55")
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if task.WorkspaceID == nil || *task.WorkspaceID != wsID {
		t.Errorf("WorkspaceID = %v, want %d", task.WorkspaceID, wsID)
	}
}

func TestImportRemoteTaskNotFound(t *testing.T) {
	t.Parallel()
	svc, _, _, _ := newTestSync(t)
	ctx := context.Background()

	// Provider returns nil for unknown ticket
	_, err := svc.ImportRemoteTask(ctx, "", "NOPE-99", ImportRemoteTaskOptions{})
	if err == nil {
		t.Fatal("expected error for unknown ticket")
	}
}

func statusToColumn(status string, mappings []store.ColumnMapping) string {
	for _, m := range mappings {
		var statuses []string
		json.Unmarshal([]byte(m.RemoteStatuses), &statuses)
		for _, s := range statuses {
			if strings.EqualFold(s, status) {
				return m.ColumnName
			}
		}
	}
	return ""
}

func TestImportRemoteTaskDownloadsAttachments(t *testing.T) {
	t.Parallel()
	svc, _, provider, _ := newTestSync(t)
	svc.attachments = attachments.NewCache(t.TempDir(), 1024)
	provider.downloads = map[string]string{"100": "PNG"}
	provider.tickets = []RemoteTicket{{
		ID: "TEST-100", Summary: "Import me", Status: "To Do", UpdatedAt: time.Now(),
		Attachments: []RemoteAttachment{{ID: "100", Filename: "screen.png", MimeType: "image/png", Size: 3}},
	}}

	if _, err := svc.ImportRemoteTask(context.Background(), "", "TEST-100", ImportRemoteTaskOptions{}); err != nil {
		t.Fatalf("import: %v", err)
	}
	items, err := svc.attachments.List("TEST-100")
	if err != nil || len(items) != 1 {
		t.Fatalf("cached attachments = %+v, err = %v", items, err)
	}
}

// Push sync — async transition
func TestPushSyncCardMove(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()

	createSyncedTask(t, s, "TEST-1", "Test", "Backlog", "To Do", time.Now(), nil)

	// Set up transition mapping: Doing column uses transition ID "21"
	mappings, _ := s.ListColumnMappings(ctx)
	for _, m := range mappings {
		if m.ColumnName == "Doing" {
			m.RemoteTransition = "21"
			s.UpdateColumnMapping(ctx, m)
		}
	}

	provider.transitions = []RemoteTransition{
		{ID: "21", Name: "Start Progress", TargetStatus: "In Progress"},
	}

	// Push the move
	err := svc.PushMove(ctx, "TEST-1", "Doing")
	if err != nil {
		t.Fatalf("push: %v", err)
	}

	// SQLite should be updated immediately
	task, err := s.GetTask(ctx, "TEST-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if task.Status != "Doing" {
		t.Errorf("status = %q, want Doing", task.Status)
	}

	// local_move_at should be set in remote_meta
	meta := getRemoteMeta(t, s, "TEST-1")
	if meta["local_move_at"] == "" {
		t.Error("local_move_at should be set in remote_meta")
	}
}

func TestPushSyncCardMoveFixtureWaitsForPush(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		svc, s, provider, _ := newTestSync(t)
		ctx := context.Background()
		createSyncedTask(t, s, "TEST-1", "Test", "Backlog", "To Do", time.Now(), nil)
		mappings, err := s.ListColumnMappings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range mappings {
			if m.ColumnName == "Doing" {
				m.RemoteTransition = "21"
				if err := s.UpdateColumnMapping(ctx, m); err != nil {
					t.Fatal(err)
				}
			}
		}
		entered, release := make(chan struct{}), make(chan struct{})
		provider.doTransFn = func() { close(entered); <-release }
		if err := svc.PushMove(ctx, "TEST-1", "Doing"); err != nil {
			t.Fatal(err)
		}
		<-entered
		task, err := s.GetTask(ctx, "TEST-1")
		if err != nil || task.Status != "Doing" {
			t.Fatalf("local move = %#v, err = %v", task, err)
		}
		cleaned := make(chan struct{})
		go func() { svc.waitForPushes(); close(cleaned) }()
		synctest.Wait()
		select {
		case <-cleaned:
			t.Error("fixture cleanup returned while the remote push was still using its store")
		default:
		}
		close(release)
		synctest.Wait()
		<-cleaned
		if meta := getRemoteMeta(t, s, "TEST-1"); meta["remote_status"] != "In Progress" {
			t.Errorf("remote status after push = %q", meta["remote_status"])
		}
		logs, err := s.ListSyncLogs(ctx, "TEST-1")
		if err != nil || len(logs) != 1 || logs[0].Action != "push_success" {
			t.Fatalf("push logs = %#v, err = %v", logs, err)
		}
	})
}

func TestPushMoveIntoLocalOnlyColumnDoesNotTransitionJira(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()
	if err := s.CreateColumnMapping(ctx, store.ColumnMapping{
		ColumnName: "Triage", RemoteStatuses: `[]`, SortOrder: 1,
	}); err != nil {
		t.Fatal(err)
	}
	createSyncedTask(t, s, "TEST-1", "Test", "Backlog", "To Do", time.Now(), nil)

	if err := svc.PushMove(ctx, "TEST-1", "Triage"); err != nil {
		t.Fatal(err)
	}
	task, err := s.GetTask(ctx, "TEST-1")
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != "Triage" {
		t.Fatalf("status = %q, want Triage", task.Status)
	}
	if len(provider.doTransCalls) != 0 {
		t.Fatalf("unexpected Jira transitions: %#v", provider.doTransCalls)
	}
	meta := getRemoteMeta(t, s, "TEST-1")
	if meta["remote_status"] != "To Do" || meta["local_move_at"] == "" {
		t.Fatalf("remote metadata = %#v", meta)
	}
}

func TestPushMoveWithStatusSyncDisabledMovesLocallyWithoutTransitioningJira(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	svc.jira().statusSync = false
	ctx := context.Background()
	createSyncedTask(t, s, "TEST-1", "Test", "Backlog", "To Do", time.Now(), nil)

	if err := svc.PushMove(ctx, "TEST-1", "Done"); err != nil {
		t.Fatal(err)
	}
	task, err := s.GetTask(ctx, "TEST-1")
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != "Done" {
		t.Fatalf("status = %q, want local Done", task.Status)
	}
	if len(provider.doTransCalls) != 0 {
		t.Fatalf("unexpected Jira transitions: %#v", provider.doTransCalls)
	}
}

// Push success — update remote_status in remote_meta and sync_log
func TestPushSyncSuccess(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()

	createSyncedTask(t, s, "TEST-1", "Test", "Backlog", "To Do", time.Now(), nil)

	mappings, _ := s.ListColumnMappings(ctx)
	for _, m := range mappings {
		if m.ColumnName == "Doing" {
			m.RemoteTransition = "21"
			s.UpdateColumnMapping(ctx, m)
		}
	}

	provider.transitions = []RemoteTransition{
		{ID: "21", Name: "Start Progress", TargetStatus: "In Progress"},
	}

	svc.PushMove(ctx, "TEST-1", "Doing")
	awaitSyncLogAction(t, s, "TEST-1", "push_success")

	// After successful push, remote_status in remote_meta should update
	meta := getRemoteMeta(t, s, "TEST-1")
	if meta["remote_status"] != "In Progress" {
		t.Errorf("remote_status = %q, want 'In Progress'", meta["remote_status"])
	}

	// Sync log should have a success entry
	logs, _ := s.ListSyncLogs(ctx, "TEST-1")
	found := false
	for _, l := range logs {
		if l.Action == "push_success" {
			found = true
		}
	}
	if !found {
		t.Error("expected push_success in sync_log")
	}
}

// Push failure — preserve column, set warning
func TestPushSyncFailure(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()

	createSyncedTask(t, s, "TEST-1", "Test", "Backlog", "To Do", time.Now(), nil)

	mappings, _ := s.ListColumnMappings(ctx)
	for _, m := range mappings {
		if m.ColumnName == "Doing" {
			m.RemoteTransition = "21"
			s.UpdateColumnMapping(ctx, m)
		}
	}

	provider.doTransErr = fmt.Errorf("transition failed: API error")

	svc.PushMove(ctx, "TEST-1", "Doing")
	awaitSyncLogAction(t, s, "TEST-1", "push_failed")

	task, err := s.GetTask(ctx, "TEST-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}

	// Card should stay in the moved column (user intent preserved)
	if task.Status != "Doing" {
		t.Errorf("status = %q, want Doing (preserved)", task.Status)
	}

	// remote_status should NOT be updated
	meta := getRemoteMeta(t, s, "TEST-1")
	if meta["remote_status"] != "To Do" {
		t.Errorf("remote_status = %q, want 'To Do' (unchanged)", meta["remote_status"])
	}

	// Sync log should have a failure entry
	logs, _ := s.ListSyncLogs(ctx, "TEST-1")
	found := false
	for _, l := range logs {
		if l.Action == "push_failed" {
			found = true
		}
	}
	if !found {
		t.Error("expected push_failed in sync_log")
	}
}

func awaitSyncLogAction(t *testing.T, s *store.Store, taskID, action string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		logs, err := s.ListSyncLogs(context.Background(), taskID)
		if err != nil {
			t.Fatal(err)
		}
		for _, log := range logs {
			if log.TaskID == taskID && log.Action == action {
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s sync log", action)
}

func awaitTransitionCall(t *testing.T, calls <-chan doTransCall) {
	t.Helper()
	select {
	case <-calls:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for transition call")
	}
}

// Retry failed pushes on manual sync
func TestPushRetryOnManualSync(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()

	now := time.Now()
	createSyncedTask(t, s, "TEST-1", "Test", "Doing", "To Do", now, nil)

	mappings, _ := s.ListColumnMappings(ctx)
	for _, m := range mappings {
		if m.ColumnName == "Doing" {
			m.RemoteTransition = "21"
			s.UpdateColumnMapping(ctx, m)
		}
	}

	provider.doTransEvents = make(chan doTransCall, 2)
	// First push fails
	provider.mu.Lock()
	provider.doTransErr = fmt.Errorf("network error")
	provider.mu.Unlock()
	svc.PushMove(ctx, "TEST-1", "Doing")
	awaitTransitionCall(t, provider.doTransEvents)

	// Now fix the error and retry via sync
	provider.mu.Lock()
	provider.doTransErr = nil
	provider.mu.Unlock()
	provider.tickets = []RemoteTicket{
		{ID: "TEST-1", Summary: "Test", Status: "To Do", UpdatedAt: now},
	}
	svc.Sync(ctx)
	awaitTransitionCall(t, provider.doTransEvents)
	awaitSyncLogAction(t, s, "TEST-1", "push_success")

	provider.mu.Lock()
	calls := append([]doTransCall(nil), provider.doTransCalls...)
	provider.mu.Unlock()
	want := []doTransCall{{ID: "TEST-1", TransitionID: "21"}, {ID: "TEST-1", TransitionID: "21"}}
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("transition calls = %#v, want %#v", calls, want)
	}
}

// Local task push — should not trigger remote transition
func TestPushLocalTaskNoRemoteTransition(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339)

	// Create a local task (no provider)
	s.CreateTask(ctx, store.Task{
		ID: "local1", Title: "Local task", Status: "Backlog",
		CreatedAt: now, UpdatedAt: now,
	})

	mappings, _ := s.ListColumnMappings(ctx)
	for _, m := range mappings {
		if m.ColumnName == "Doing" {
			m.RemoteTransition = "21"
			s.UpdateColumnMapping(ctx, m)
		}
	}

	err := svc.PushMove(ctx, "local1", "Doing")
	if err != nil {
		t.Fatalf("push: %v", err)
	}

	time.Sleep(100 * time.Millisecond)

	// No remote transition should have been attempted
	if len(provider.doTransCalls) != 0 {
		t.Errorf("expected 0 transition calls for local task, got %d", len(provider.doTransCalls))
	}

	// Task should still be moved locally
	task, _ := s.GetTask(ctx, "local1")
	if task.Status != "Doing" {
		t.Errorf("status = %q, want Doing", task.Status)
	}
}

func TestImportRemoteTaskInAPickedColumn(t *testing.T) {
	t.Parallel()
	svc, s, provider, bus := newTestSync(t)
	ctx := context.Background()
	wsID, err := s.CreateWorkspace(ctx, store.Workspace{Name: "Legato"})
	if err != nil {
		t.Fatal(err)
	}
	provider.tickets = []RemoteTicket{{ID: "TEST-60", Summary: "Pick a column", Status: "To Do", UpdatedAt: time.Now()}}

	refreshed := bus.Subscribe(events.EventCardsRefreshed)
	card, err := svc.ImportRemoteTask(ctx, "", "TEST-60", ImportRemoteTaskOptions{WorkspaceID: &wsID, Column: "doing"})
	if err != nil {
		t.Fatalf("ImportRemoteTask: %v", err)
	}
	if card.Status != "Doing" || card.WorkspaceID == nil || *card.WorkspaceID != wsID || card.WorkspaceName != "Legato" {
		t.Fatalf("card = %+v, want Doing in Legato", card)
	}
	select {
	case <-refreshed:
	case <-time.After(time.Second):
		t.Fatal("no refresh event")
	}
	task, err := s.GetTask(ctx, "TEST-60")
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != "Doing" {
		t.Fatalf("status = %q, want Doing", task.Status)
	}
	if len(provider.doTransCalls) != 0 {
		t.Fatalf("import pushed transitions %v", provider.doTransCalls)
	}
}

func TestImportRemoteTaskRefusesAnUnknownColumn(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()
	provider.tickets = []RemoteTicket{{ID: "TEST-61", Summary: "Nowhere", Status: "To Do", UpdatedAt: time.Now()}}

	_, err := svc.ImportRemoteTask(ctx, "", "TEST-61", ImportRemoteTaskOptions{Column: "Nowhere"})
	if !errors.Is(err, ErrUnknownColumn) || !strings.Contains(err.Error(), "Backlog") {
		t.Fatalf("err = %v, want ErrUnknownColumn naming the columns", err)
	}
	if _, err := s.GetTask(ctx, "TEST-61"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("task was created: %v", err)
	}
}

func TestImportRemoteTaskAgainLeavesTheTaskWhereItIs(t *testing.T) {
	t.Parallel()
	svc, s, provider, _ := newTestSync(t)
	ctx := context.Background()
	wsID, err := s.CreateWorkspace(ctx, store.Workspace{Name: "Legato"})
	if err != nil {
		t.Fatal(err)
	}
	createSyncedTask(t, s, "TEST-42", "Already here", "Backlog", "To Do", time.Now(), nil)
	provider.tickets = []RemoteTicket{{ID: "TEST-42", Summary: "Already here", Status: "To Do", UpdatedAt: time.Now()}}

	card, err := svc.ImportRemoteTask(ctx, "", "TEST-42", ImportRemoteTaskOptions{WorkspaceID: &wsID, Column: "Done"})
	if err != nil {
		t.Fatalf("ImportRemoteTask: %v", err)
	}
	if card.Status != "Backlog" || card.WorkspaceID != nil {
		t.Fatalf("card = %+v, want Backlog with no workspace", card)
	}
	task, _ := s.GetTask(ctx, "TEST-42")
	if task.Status != "Backlog" || task.WorkspaceID != nil {
		t.Fatalf("task moved: %q %v", task.Status, task.WorkspaceID)
	}
}
