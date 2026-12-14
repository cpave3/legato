package service

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/github"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

type mockGitHub struct {
	statuses   map[string]*github.PRStatus
	prByNumber map[int]*github.PRStatus
	// pulls are where PRs stand, by number, as ReadPulls answers; a PR not
	// among them stands open, or as prByNumber says, with no checks. readErr
	// fails ReadPulls, and onBase are the commits a base has.
	pulls           map[int]github.Pull
	readErr         error
	onBase          map[string]bool
	prsByCommit     map[string]*github.PRStatus // sha → status
	commitErr       error
	fetchErr        error
	branch          string
	branchErr       error
	owner, repo     string
	repoErr         error
	commentCnt      int
	commentErr      error
	queriedBranches []string // tracks branches passed to BatchFetchPRStatusWithRepo
	queriedSHAs     []string // tracks SHAs passed to FetchPRsForCommit
	repositoryPRs   map[string][]github.PRStatus
	repositoryErr   error
	repositoryCalls map[string]int
	// listErrs fail the next listings, one each, before repositoryErr.
	listErrs []error
	// stateErrs fail the next FetchPRState calls, one each, before fetchErr.
	stateErrs []error
	// fetched are the PR numbers asked for by number, in order.
	fetched []int
	// readRepos are the repositories ReadPulls was asked about, in order.
	readRepos []string
}

func (m *mockGitHub) ListRepositoryPRs(owner, repo string) ([]github.PRStatus, error) {
	key := owner + "/" + repo
	if m.repositoryCalls == nil {
		m.repositoryCalls = make(map[string]int)
	}
	m.repositoryCalls[key]++
	if len(m.listErrs) > 0 {
		err := m.listErrs[0]
		m.listErrs = m.listErrs[1:]
		return nil, err
	}
	if m.repositoryErr != nil {
		return nil, m.repositoryErr
	}
	return m.repositoryPRs[key], nil
}

func (m *mockGitHub) ReadPulls(owner, repo string, numbers []int) ([]github.Pull, error) {
	m.readRepos = append(m.readRepos, owner+"/"+repo)
	if m.readErr != nil {
		return nil, m.readErr
	}
	out := make([]github.Pull, 0, len(numbers))
	for _, n := range numbers {
		pull, ok := m.pulls[n]
		if !ok {
			pull = github.Pull{Number: n, State: "OPEN", Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN"}
			if status, ok := m.prByNumber[n]; ok {
				pull.IsDraft, pull.HeadRefOid, pull.HeadRefName = status.IsDraft, status.HeadSHA, status.HeadBranch
				if status.State != "" {
					pull.State = strings.ToUpper(status.State)
				}
			}
		}
		out = append(out, pull)
	}
	return out, nil
}

func (m *mockGitHub) CommitOnBranch(owner, repo, branch, sha string) (bool, error) {
	return m.onBase[sha], nil
}

func (m *mockGitHub) FetchPRsForCommit(owner, repo, sha string) (*github.PRStatus, error) {
	m.queriedSHAs = append(m.queriedSHAs, sha)
	if m.commitErr != nil {
		return nil, m.commitErr
	}
	if s, ok := m.prsByCommit[sha]; ok {
		return s, nil
	}
	return &github.PRStatus{HasPR: false}, nil
}

func (m *mockGitHub) FetchPRStatus(branch string, repo ...string) (*github.PRStatus, error) {
	if m.fetchErr != nil {
		return nil, m.fetchErr
	}
	if s, ok := m.statuses[branch]; ok {
		return s, nil
	}
	return &github.PRStatus{HasPR: false}, nil
}

func (m *mockGitHub) FetchPRState(owner, repo string, prNumber int) (*github.PRStatus, error) {
	if len(m.stateErrs) > 0 {
		m.fetched = append(m.fetched, prNumber)
		err := m.stateErrs[0]
		m.stateErrs = m.stateErrs[1:]
		return nil, err
	}
	return m.FetchPRByNumber(owner, repo, prNumber)
}

func (m *mockGitHub) FetchPRByNumber(owner, repo string, prNumber int) (*github.PRStatus, error) {
	m.fetched = append(m.fetched, prNumber)
	if m.fetchErr != nil {
		return nil, m.fetchErr
	}
	if m.prByNumber != nil {
		if s, ok := m.prByNumber[prNumber]; ok {
			return s, nil
		}
	}
	for _, prs := range m.repositoryPRs {
		for i := range prs {
			if prs[i].Number == prNumber {
				return &prs[i], nil
			}
		}
	}
	return nil, fmt.Errorf("PR #%d not found", prNumber)
}

func (m *mockGitHub) BatchFetchPRStatus(branches []string) (map[string]*github.PRStatus, error) {
	result := make(map[string]*github.PRStatus)
	for _, b := range branches {
		s, err := m.FetchPRStatus(b)
		if err != nil {
			return result, err
		}
		result[b] = s
	}
	return result, nil
}

func (m *mockGitHub) BatchFetchPRStatusWithRepo(queries []github.BranchQuery) (map[string]*github.PRStatus, error) {
	result := make(map[string]*github.PRStatus)
	for _, q := range queries {
		m.queriedBranches = append(m.queriedBranches, q.Branch)
		s, err := m.FetchPRStatus(q.Branch, q.Repo)
		if err != nil {
			return result, err
		}
		result[q.Branch] = s
	}
	return result, nil
}

func (m *mockGitHub) DetectBranch() (string, error) {
	return m.branch, m.branchErr
}

func (m *mockGitHub) DetectRepo() (string, string, error) {
	return m.owner, m.repo, m.repoErr
}

func (m *mockGitHub) FetchCommentCount(owner, repo string, prNumber int) (int, error) {
	return m.commentCnt, m.commentErr
}

func newTestPRStore(t *testing.T) *store.Store {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	s, err := storetest.Open(t, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func newTestPRTrackingService(t *testing.T, s *store.Store, bus *events.Bus, gh GitHubClient, interval, resolvedInterval time.Duration, repositories ...RepositoryMapping) PRTrackingService {
	t.Helper()
	svc := NewPRTrackingService(s, bus, gh, interval, resolvedInterval, repositories...)
	t.Cleanup(svc.(*prTrackingService).waitForDiscovery)
	return svc
}

type stalledBranchGitHub struct {
	mockGitHub
	entered chan struct{}
	release chan struct{}
}

func (g *stalledBranchGitHub) ListRepositoryPRs(owner, repo string) ([]github.PRStatus, error) {
	close(g.entered)
	<-g.release
	return g.mockGitHub.ListRepositoryPRs(owner, repo)
}

func TestLinkBranchFixtureWaitsForRediscovery(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := newTestPRStore(t)
		createPRTask(t, s, "task1")
		bus := events.New()
		updates := bus.Subscribe(events.EventPRStatusUpdated)
		defer bus.Unsubscribe(updates)
		gh := &stalledBranchGitHub{entered: make(chan struct{}), release: make(chan struct{})}
		svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, time.Minute)
		if err := svc.LinkBranch(context.Background(), "task1", "feature/auth", "o/r"); err != nil {
			t.Fatal(err)
		}
		<-gh.entered
		cleaned := make(chan struct{})
		go func() {
			svc.(*prTrackingService).waitForDiscovery()
			close(cleaned)
		}()
		synctest.Wait()
		select {
		case <-cleaned:
			t.Error("fixture cleanup returned while branch rediscovery was still using its store")
		default:
		}
		close(gh.release)
		<-updates
		<-cleaned
		rows, err := s.ListTaskBranches(context.Background(), "task1")
		if err != nil || len(rows) != 1 || rows[0].PR == nil || rows[0].PR.SyncOutcome != "no_match" {
			t.Fatalf("rediscovered branches = %#v, err = %v", rows, err)
		}
	})
}

func createPRTask(t *testing.T, s *store.Store, id string) {
	t.Helper()
	ctx := context.Background()
	err := s.CreateTask(ctx, store.Task{
		ID:        id,
		Title:     "Test task " + id,
		Status:    "Doing",
		CreatedAt: "2024-01-01T00:00:00Z",
		UpdatedAt: "2024-01-01T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLinkPRPinsManualAssociationAndStoresCodeContext(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	ctx := context.Background()
	createPRTask(t, s, "task1")
	gh := &mockGitHub{prByNumber: map[int]*github.PRStatus{42: {
		HasPR: true, Number: 42, State: "OPEN", URL: "https://github.com/acme/widget/pull/42",
		HeadBranch: "feature/TASK-42", HeadSHA: "abc123", HeadRepo: "acme/widget",
	}}}
	svc := newTestPRTrackingService(t, s, events.New(), gh, time.Minute, 10*time.Minute)
	if err := svc.LinkPR(ctx, "task1", "acme", "widget", 42); err != nil {
		t.Fatal(err)
	}
	task, _ := s.GetTask(ctx, "task1")
	codeContext, _ := store.ParseCodeContext(task.CodeContext)
	meta, _ := store.ParsePRMeta(task.PRMeta)
	if codeContext == nil || codeContext.Repo != "acme/widget" || codeContext.Branch != "feature/TASK-42" || codeContext.HeadSHA != "abc123" {
		t.Fatalf("code context = %#v", codeContext)
	}
	if meta == nil || !meta.Pinned || meta.MatchMethod != "manual" || meta.PRNumber != 42 {
		t.Fatalf("PR metadata = %#v", meta)
	}
}

func TestLinkBranch(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()
	gh := &mockGitHub{
		statuses: map[string]*github.PRStatus{
			"feature/auth": {HasPR: true, Number: 42, State: "OPEN", URL: "https://github.com/o/r/pull/42"},
		},
	}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	if err := svc.LinkBranch(ctx, "task1", "feature/auth", ""); err != nil {
		t.Fatal(err)
	}

	task, err := s.GetTask(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	codeContext, err := store.ParseCodeContext(task.CodeContext)
	if err != nil {
		t.Fatal(err)
	}
	if codeContext == nil || codeContext.Branch != "feature/auth" || codeContext.BranchSource != "manual" {
		t.Fatalf("code context = %#v", codeContext)
	}
}

func TestUnlinkBranch(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()
	gh := &mockGitHub{}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	// Link then unlink
	if err := svc.LinkBranch(ctx, "task1", "feature/auth", ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.UnlinkBranch(ctx, "task1"); err != nil {
		t.Fatal(err)
	}

	task, err := s.GetTask(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	if task.PRMeta != nil || task.CodeContext != nil {
		t.Errorf("expected PR metadata and code context to be nil, got pr=%v context=%v", task.PRMeta, task.CodeContext)
	}
}

func TestUnlinkBranchIdempotent(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()
	gh := &mockGitHub{}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	// Unlink when nothing is linked
	if err := svc.UnlinkBranch(ctx, "task1"); err != nil {
		t.Errorf("expected no error, got %v", err)
	}
}

func TestPollOnceUpdatesTrackedTasks(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()
	sub := bus.Subscribe(events.EventPRStatusUpdated)

	gh := &mockGitHub{
		statuses: map[string]*github.PRStatus{
			"feature/auth": {HasPR: true, Number: 42, State: "OPEN", URL: "https://github.com/o/r/pull/42"},
		},
	}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	// Set initial pr_meta with branch and repo
	prMeta := `{"branch":"feature/auth","repo":"o/r"}`
	if err := s.UpdatePRMeta(ctx, "task1", &prMeta); err != nil {
		t.Fatal(err)
	}

	if err := svc.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}

	// Check task was updated
	task, err := s.GetTask(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	meta, err := store.ParsePRMeta(task.PRMeta)
	if err != nil {
		t.Fatal(err)
	}
	if meta.PRNumber != 42 {
		t.Errorf("PRNumber = %d, want 42", meta.PRNumber)
	}

	// Check event was published
	select {
	case <-sub:
		// good
	case <-time.After(time.Second):
		t.Error("expected EventPRStatusUpdated event")
	}
}

func TestPollOnceNoTrackedTasks(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()
	gh := &mockGitHub{}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute)

	ctx := context.Background()
	createPRTask(t, s, "task1") // no pr_meta

	if err := svc.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}
	// No error, no crash — just skip
}

func TestPollOnceNoPRFound(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()
	gh := &mockGitHub{} // no statuses
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	prMeta := `{"branch":"no-pr-branch","repo":"o/r"}`
	if err := s.UpdatePRMeta(ctx, "task1", &prMeta); err != nil {
		t.Fatal(err)
	}

	if err := svc.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}

	// pr_meta should retain branch but have zero PR fields
	task, err := s.GetTask(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	meta, err := store.ParsePRMeta(task.PRMeta)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Branch != "no-pr-branch" {
		t.Errorf("Branch = %q, want no-pr-branch", meta.Branch)
	}
	if meta.PRNumber != 0 {
		t.Errorf("PRNumber = %d, want 0", meta.PRNumber)
	}
}

func TestGetPRStatus(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()
	gh := &mockGitHub{}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	prMeta := `{"branch":"feature/auth","pr_number":42,"check_status":"pass"}`
	if err := s.UpdatePRMeta(ctx, "task1", &prMeta); err != nil {
		t.Fatal(err)
	}

	meta, err := svc.GetPRStatus(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	if meta.PRNumber != 42 {
		t.Errorf("PRNumber = %d, want 42", meta.PRNumber)
	}
}

func TestGetPRStatusNoPRMeta(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()
	gh := &mockGitHub{}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	meta, err := svc.GetPRStatus(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	if meta != nil {
		t.Errorf("expected nil, got %v", meta)
	}
}

func TestAutoLinkBranch(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()
	gh := &mockGitHub{
		branch: "feature/auto",
		owner:  "myorg",
		repo:   "myrepo",
		statuses: map[string]*github.PRStatus{
			"feature/auto": {HasPR: false},
		},
	}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute).(*prTrackingService)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	svc.AutoLinkBranch(ctx, "task1")
	eventually(t, "the branch to be linked", func() bool {
		task, err := s.GetTask(ctx, "task1")
		return err == nil && task.CodeContext != nil
	})

	task, err := s.GetTask(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	codeContext, err := store.ParseCodeContext(task.CodeContext)
	if err != nil {
		t.Fatal(err)
	}
	if codeContext == nil || codeContext.Branch != "feature/auto" || codeContext.Repo != "myorg/myrepo" {
		t.Fatalf("code context = %#v", codeContext)
	}
}

func TestAutoLinkBranchSkipsWhenRepoDetectionFails(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()
	gh := &mockGitHub{
		branch:  "main",
		repoErr: fmt.Errorf("not a git repository"),
	}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute).(*prTrackingService)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	svc.AutoLinkBranch(ctx, "task1")
	time.Sleep(50 * time.Millisecond)

	task, err := s.GetTask(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	if task.PRMeta != nil {
		t.Error("expected pr_meta to remain nil when repo detection fails")
	}
}

func TestAutoLinkBranchSkipsExisting(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()
	gh := &mockGitHub{branch: "feature/new"}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute).(*prTrackingService)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	// Pre-link a different branch
	prMeta := `{"branch":"feature/existing"}`
	if err := s.UpdatePRMeta(ctx, "task1", &prMeta); err != nil {
		t.Fatal(err)
	}

	svc.AutoLinkBranch(ctx, "task1")

	// Should still have the original branch
	task, err := s.GetTask(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	meta, err := store.ParsePRMeta(task.PRMeta)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Branch != "feature/existing" {
		t.Errorf("Branch = %q, want feature/existing (should not overwrite)", meta.Branch)
	}
}

func TestPollOnceSkipsBranchesWithNoRepo(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()

	gh := &mockGitHub{
		statuses: map[string]*github.PRStatus{
			"feature/no-repo":   {HasPR: true, Number: 1, State: "OPEN", URL: "https://github.com/o/r/pull/1"},
			"feature/with-repo": {HasPR: true, Number: 2, State: "OPEN", URL: "https://github.com/o/r/pull/2"},
		},
	}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute)

	ctx := context.Background()

	// Task with branch but no repo — should be skipped
	createPRTask(t, s, "task-no-repo")
	noRepoMeta := `{"branch":"feature/no-repo"}`
	if err := s.UpdatePRMeta(ctx, "task-no-repo", &noRepoMeta); err != nil {
		t.Fatal(err)
	}

	// Task with branch and repo — should be polled
	createPRTask(t, s, "task-with-repo")
	withRepoMeta := `{"branch":"feature/with-repo","repo":"o/r"}`
	if err := s.UpdatePRMeta(ctx, "task-with-repo", &withRepoMeta); err != nil {
		t.Fatal(err)
	}

	if err := svc.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}

	// Only the branch with repo should have been queried
	if len(gh.queriedBranches) != 1 {
		t.Fatalf("expected 1 queried branch, got %d: %v", len(gh.queriedBranches), gh.queriedBranches)
	}
	if gh.queriedBranches[0] != "feature/with-repo" {
		t.Errorf("expected feature/with-repo, got %s", gh.queriedBranches[0])
	}
}

func TestStartPollingAndStop(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()
	gh := &mockGitHub{}
	svc := newTestPRTrackingService(t, s, bus, gh, 10*time.Millisecond, 10*time.Millisecond)

	ctx := context.Background()
	stop := svc.StartPolling(ctx)

	// Let it tick once
	time.Sleep(30 * time.Millisecond)

	// Stop should not panic
	stop()
}

func TestLinkPR(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()
	sub := bus.Subscribe(events.EventPRStatusUpdated)

	gh := &mockGitHub{
		prByNumber: map[int]*github.PRStatus{
			42: {HasPR: true, Number: 42, Title: "Add auth", State: "OPEN", URL: "https://github.com/owner/repo/pull/42", HeadBranch: "feature/auth", CommentCount: 3},
		},
	}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	if err := svc.LinkPR(ctx, "task1", "owner", "repo", 42); err != nil {
		t.Fatal(err)
	}

	// Verify pr_meta was set with full data
	task, err := s.GetTask(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	if task.PRMeta == nil {
		t.Fatal("expected pr_meta to be set")
	}

	meta, err := store.ParsePRMeta(task.PRMeta)
	if err != nil {
		t.Fatal(err)
	}
	if meta.PRNumber != 42 {
		t.Errorf("PRNumber = %d, want 42", meta.PRNumber)
	}
	codeContext, err := store.ParseCodeContext(task.CodeContext)
	if err != nil {
		t.Fatal(err)
	}
	if codeContext == nil || codeContext.Branch != "feature/auth" {
		t.Fatalf("code context = %#v", codeContext)
	}
	if meta.State != "OPEN" {
		t.Errorf("State = %q, want OPEN", meta.State)
	}

	// Check event was published
	select {
	case <-sub:
		// good
	case <-time.After(time.Second):
		t.Error("expected EventPRStatusUpdated event")
	}
}

func TestLinkPRNotFound(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()
	gh := &mockGitHub{}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	err := svc.LinkPR(ctx, "task1", "owner", "repo", 999)
	if err == nil {
		t.Error("expected error for non-existent PR")
	}
}

func TestPRMetaChanged(t *testing.T) {
	t.Parallel()
	base := &store.PRMeta{Branch: "main", PRNumber: 1, State: "OPEN"}

	if !prMetaChanged(nil, base) {
		t.Error("nil old should be changed")
	}
	if prMetaChanged(base, base) {
		t.Error("same values should not be changed")
	}

	modified := *base
	modified.CommentCount = 9
	if !prMetaChanged(base, &modified) {
		t.Error("different check_status should be changed")
	}
}

func TestPollEstablishesRepositoryContextFromUniqueJiraProjectMapping(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	ctx := context.Background()
	provider, remoteID := "jira", "TASK-1"
	if err := s.CreateTask(ctx, store.Task{ID: remoteID, Title: "Mapped", Status: "Doing", Provider: &provider, RemoteID: &remoteID, CreatedAt: "2024-01-01T00:00:00Z", UpdatedAt: "2024-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	gh := &mockGitHub{repositoryPRs: map[string][]github.PRStatus{
		"acme/widget": {{HasPR: true, Number: 1, State: "OPEN", HeadBranch: "feature/TASK-1", HeadRepo: "acme/widget"}},
	}}
	svc := newTestPRTrackingService(t, s, events.New(), gh, time.Minute, 10*time.Minute, RepositoryMapping{Repo: "acme/widget", BaseBranch: "trunk", JiraProjects: []string{"TASK"}})
	if err := svc.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}
	task, _ := s.GetTask(ctx, remoteID)
	codeContext, _ := store.ParseCodeContext(task.CodeContext)
	meta, _ := store.ParsePRMeta(task.PRMeta)
	if codeContext == nil || codeContext.Repo != "acme/widget" || codeContext.BaseBranch != "trunk" || codeContext.RepoSource != "repository_preset" {
		t.Fatalf("code context = %#v", codeContext)
	}
	if meta == nil || meta.PRNumber != 1 || meta.MatchMethod != "ticket_key" {
		t.Fatalf("PR metadata = %#v", meta)
	}
}

func TestPollDiscoversUntrackedTaskFromCodeContextWithOneRepositoryListing(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	ctx := context.Background()
	for _, id := range []string{"TASK-1", "TASK-2"} {
		createPRTask(t, s, id)
		if err := s.SetCodeContext(ctx, id, &store.CodeContext{Repo: "acme/widget", Branch: "feature/" + id}); err != nil {
			t.Fatal(err)
		}
	}
	gh := &mockGitHub{
		repositoryPRs: map[string][]github.PRStatus{
			"acme/widget": {
				{HasPR: true, Number: 1, State: "OPEN", URL: "https://github.com/acme/widget/pull/1", HeadBranch: "feature/TASK-1", HeadRepo: "acme/widget"},
				{HasPR: true, Number: 2, State: "OPEN", URL: "https://github.com/acme/widget/pull/2", HeadBranch: "feature/TASK-2", HeadRepo: "acme/widget"},
			},
		},
		prByNumber: map[int]*github.PRStatus{
			1: {HasPR: true, Number: 1, State: "OPEN", URL: "https://github.com/acme/widget/pull/1", HeadBranch: "feature/TASK-1", HeadRepo: "acme/widget", CommentCount: 3},
			2: {HasPR: true, Number: 2, State: "OPEN", URL: "https://github.com/acme/widget/pull/2", HeadBranch: "feature/TASK-2", HeadRepo: "acme/widget", CommentCount: 1},
		},
	}
	svc := newTestPRTrackingService(t, s, events.New(), gh, time.Minute, 10*time.Minute)
	if err := svc.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if gh.repositoryCalls["acme/widget"] != 1 {
		t.Fatalf("repository list calls = %d, want 1", gh.repositoryCalls["acme/widget"])
	}
	for number, id := range []string{"TASK-1", "TASK-2"} {
		task, err := s.GetTask(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		meta, err := store.ParsePRMeta(task.PRMeta)
		if err != nil {
			t.Fatal(err)
		}
		if meta == nil || meta.PRNumber != number+1 || meta.MatchMethod != "branch" {
			t.Fatalf("%s PR metadata = %#v", id, meta)
		}
		if meta.CommentCount == 0 {
			t.Fatalf("%s was not enriched in the discovery poll: %#v", id, meta)
		}
	}
}

func TestMatchContextPRUsesConservativeConfidenceOrder(t *testing.T) {
	t.Parallel()
	prs := []github.PRStatus{
		{Number: 1, State: "OPEN", HeadSHA: "exact-sha", HeadBranch: "other", HeadRepo: "acme/widget"},
		{Number: 2, State: "OPEN", HeadBranch: "feature/TASK-1", HeadRepo: "acme/widget"},
		{Number: 3, State: "OPEN", HeadBranch: "feature/TASK-1", HeadRepo: "fork/widget"},
	}
	status, method, _ := matchContextPR("TASK-1", "acme/widget", &store.CodeContext{HeadSHA: "exact-sha", Branch: "feature/TASK-1"}, prs)
	if status == nil || status.Number != 1 || method != "commit" {
		t.Fatalf("SHA match = %#v method=%q", status, method)
	}
	status, method, _ = matchContextPR("TASK-1", "acme/widget", &store.CodeContext{Branch: "feature/TASK-1"}, prs)
	if status == nil || status.Number != 2 || method != "branch" {
		t.Fatalf("branch match = %#v method=%q", status, method)
	}
	status, _, outcome := matchContextPR("TASK-1", "acme/widget", &store.CodeContext{Branch: "main", BaseBranch: "main"}, []github.PRStatus{{Number: 4, HeadBranch: "main"}})
	if status != nil || outcome != "no_match" {
		t.Fatalf("default branch status=%#v outcome=%q", status, outcome)
	}
}

func TestPollInfersOnlyUniqueBoundaryAwareTicketKeyBranch(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	ctx := context.Background()
	createPRTask(t, s, "TASK-1")
	if err := s.SetCodeContext(ctx, "TASK-1", &store.CodeContext{Repo: "acme/widget"}); err != nil {
		t.Fatal(err)
	}
	gh := &mockGitHub{repositoryPRs: map[string][]github.PRStatus{
		"acme/widget": {
			{HasPR: true, Number: 1, State: "OPEN", HeadBranch: "feature/TASK-10-wrong", HeadRepo: "acme/widget"},
			{HasPR: true, Number: 2, State: "OPEN", HeadBranch: "feature/TASK-1-right", HeadRepo: "acme/widget"},
		},
	}}
	svc := newTestPRTrackingService(t, s, events.New(), gh, time.Minute, 10*time.Minute)
	if err := svc.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}
	task, _ := s.GetTask(ctx, "TASK-1")
	meta, _ := store.ParsePRMeta(task.PRMeta)
	if meta == nil || meta.PRNumber != 2 || meta.MatchMethod != "ticket_key" {
		t.Fatalf("PR metadata = %#v", meta)
	}
}

func TestPollRefusesAmbiguousTicketKeyMatches(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	ctx := context.Background()
	createPRTask(t, s, "TASK-1")
	if err := s.SetCodeContext(ctx, "TASK-1", &store.CodeContext{Repo: "acme/widget"}); err != nil {
		t.Fatal(err)
	}
	gh := &mockGitHub{repositoryPRs: map[string][]github.PRStatus{
		"acme/widget": {
			{HasPR: true, Number: 1, State: "OPEN", HeadBranch: "TASK-1-first"},
			{HasPR: true, Number: 2, State: "OPEN", HeadBranch: "TASK-1-second"},
		},
	}}
	svc := newTestPRTrackingService(t, s, events.New(), gh, time.Minute, 10*time.Minute)
	if err := svc.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}
	task, _ := s.GetTask(ctx, "TASK-1")
	meta, _ := store.ParsePRMeta(task.PRMeta)
	if meta == nil || meta.PRNumber != 0 || meta.SyncOutcome != "ambiguous" {
		t.Fatalf("PR metadata = %#v", meta)
	}
}

func TestPollAPIErrorPreservesLastGoodPRState(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	ctx := context.Background()
	createPRTask(t, s, "TASK-1")
	if err := s.SetCodeContext(ctx, "TASK-1", &store.CodeContext{Repo: "acme/widget", Branch: "feature/TASK-1"}); err != nil {
		t.Fatal(err)
	}
	old := `{"pr_number":42,"state":"OPEN","sync_outcome":"linked"}`
	if err := s.UpdatePRMeta(ctx, "TASK-1", &old); err != nil {
		t.Fatal(err)
	}
	gh := &mockGitHub{repositoryErr: &github.APIError{Kind: github.ErrorAuthentication, StatusCode: 401, Message: "Bad credentials"}}
	svc := newTestPRTrackingService(t, s, events.New(), gh, time.Minute, 0)
	if err := svc.PollAll(ctx); err == nil {
		t.Fatal("expected the refresh failure to be returned")
	}
	task, _ := s.GetTask(ctx, "TASK-1")
	meta, _ := store.ParsePRMeta(task.PRMeta)
	if meta == nil || meta.PRNumber != 42 || meta.State != "OPEN" || meta.SyncOutcome != "error" || meta.SyncError == "" {
		t.Fatalf("PR metadata = %#v", meta)
	}
}

func TestRefreshPRUpdatesPinnedAssociationWithoutChangingIdentity(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	ctx := context.Background()
	createPRTask(t, s, "TASK-1")
	if err := s.SetCodeContext(ctx, "TASK-1", &store.CodeContext{Repo: "acme/widget", Branch: "feature/TASK-1"}); err != nil {
		t.Fatal(err)
	}
	old := `{"pr_number":42,"state":"OPEN","pinned":true,"match_method":"manual"}`
	if err := s.UpdatePRMeta(ctx, "TASK-1", &old); err != nil {
		t.Fatal(err)
	}
	gh := &mockGitHub{prByNumber: map[int]*github.PRStatus{42: {HasPR: true, Number: 42, State: "MERGED", HeadBranch: "feature/TASK-1"}}}
	actions := newTestPRTrackingService(t, s, events.New(), gh, time.Minute, time.Minute).(PRTaskActions)
	if err := actions.RefreshPR(ctx, "TASK-1"); err != nil {
		t.Fatal(err)
	}
	task, _ := s.GetTask(ctx, "TASK-1")
	meta, _ := store.ParsePRMeta(task.PRMeta)
	if meta == nil || meta.PRNumber != 42 || meta.State != "MERGED" || !meta.Pinned || meta.MatchMethod != "manual" {
		t.Fatalf("PR metadata = %#v", meta)
	}
}

func TestSetTaskCodeContextClearsPROnlyWhenIdentityChanges(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		next       *store.CodeContext
		wantPRMeta bool
	}{
		{name: "unchanged identity", next: &store.CodeContext{Repo: "acme/widget", Branch: "feature/TASK-1"}, wantPRMeta: true},
		{name: "changed repository", next: &store.CodeContext{Repo: "acme/other", Branch: "feature/TASK-1"}},
		{name: "changed branch", next: &store.CodeContext{Repo: "acme/widget", Branch: "feature/TASK-2"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := newTestPRStore(t)
			ctx := context.Background()
			createPRTask(t, s, "TASK-1")
			if err := s.SetCodeContext(ctx, "TASK-1", &store.CodeContext{Repo: "acme/widget", Branch: "feature/TASK-1"}); err != nil {
				t.Fatal(err)
			}
			pr := `{"pr_number":42,"pinned":true}`
			if err := s.UpdatePRMeta(ctx, "TASK-1", &pr); err != nil {
				t.Fatal(err)
			}
			if err := SetTaskCodeContext(ctx, s, "TASK-1", test.next); err != nil {
				t.Fatal(err)
			}
			task, _ := s.GetTask(ctx, "TASK-1")
			if (task.PRMeta != nil) != test.wantPRMeta {
				t.Fatalf("PR metadata present = %v, want %v", task.PRMeta != nil, test.wantPRMeta)
			}
		})
	}
}

func TestSetTaskCodeContextRequiresNoGitHubClient(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	ctx := context.Background()
	createPRTask(t, s, "TASK-1")
	codeContext := &store.CodeContext{Repo: "acme/widget", Branch: "feature/TASK-1", RepoSource: "manual", BranchSource: "manual"}
	if err := SetTaskCodeContext(ctx, s, "TASK-1", codeContext); err != nil {
		t.Fatal(err)
	}
	task, _ := s.GetTask(ctx, "TASK-1")
	got, _ := store.ParseCodeContext(task.CodeContext)
	if got == nil || got.Repo != codeContext.Repo || got.Branch != codeContext.Branch {
		t.Fatalf("code context = %#v", got)
	}
}

func TestRefreshPRRecoversContextFromExistingWorktree(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	ctx := context.Background()
	createPRTask(t, s, "TASK-1")
	if err := s.SetTaskWorktree(ctx, "TASK-1", &store.TaskWorktree{Path: "/worktrees/TASK-1", Branch: "feature/TASK-1", BaseBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	prMeta, err := store.MarshalPRMeta(&store.PRMeta{PRNumber: 42})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdatePRMeta(ctx, "TASK-1", prMeta); err != nil {
		t.Fatal(err)
	}
	inspector := &fakeCheckoutInspector{context: &store.CodeContext{Repo: "acme/widget", Branch: "feature/TASK-1", HeadSHA: "abc123"}}
	gh := &mockGitHub{prByNumber: map[int]*github.PRStatus{42: {HasPR: true, Number: 42, State: "OPEN"}}}
	actions := NewPRTrackingServiceWithInspector(s, events.New(), gh, time.Minute, time.Minute, inspector).(PRTaskActions)
	if err := actions.RefreshPR(ctx, "TASK-1"); err != nil {
		t.Fatal(err)
	}
	task, _ := s.GetTask(ctx, "TASK-1")
	codeContext, _ := store.ParseCodeContext(task.CodeContext)
	if inspector.dir != "/worktrees/TASK-1" || codeContext == nil || codeContext.Repo != "acme/widget" {
		t.Fatalf("inspected=%q context=%#v", inspector.dir, codeContext)
	}
}

func TestRediscoverPRRecoversContextFromExistingWorktree(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	ctx := context.Background()
	createPRTask(t, s, "TASK-1")
	if err := s.SetTaskWorktree(ctx, "TASK-1", &store.TaskWorktree{Path: "/worktrees/TASK-1", Branch: "feature/TASK-1", BaseBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	inspector := &fakeCheckoutInspector{context: &store.CodeContext{Repo: "acme/widget", Branch: "feature/TASK-1", HeadSHA: "abc123"}}
	gh := &mockGitHub{repositoryPRs: map[string][]github.PRStatus{
		"acme/widget": {{HasPR: true, Number: 42, State: "OPEN", HeadSHA: "abc123", HeadBranch: "feature/TASK-1", HeadRepo: "acme/widget"}},
	}}
	actions := NewPRTrackingServiceWithInspector(s, events.New(), gh, time.Minute, time.Minute, inspector).(PRTaskActions)
	if err := actions.RediscoverPR(ctx, "TASK-1"); err != nil {
		t.Fatal(err)
	}
	task, _ := s.GetTask(ctx, "TASK-1")
	codeContext, _ := store.ParseCodeContext(task.CodeContext)
	meta, _ := store.ParsePRMeta(task.PRMeta)
	if inspector.dir != "/worktrees/TASK-1" || codeContext == nil || codeContext.Repo != "acme/widget" || codeContext.RepoSource != "worktree" {
		t.Fatalf("inspected=%q context=%#v", inspector.dir, codeContext)
	}
	if meta == nil || meta.PRNumber != 42 {
		t.Fatalf("PR metadata = %#v", meta)
	}
}

func TestRediscoverPRRetainsContextAndReplacesWrongLink(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	ctx := context.Background()
	createPRTask(t, s, "TASK-1")
	codeContext := &store.CodeContext{Repo: "acme/widget", Branch: "feature/TASK-1", RepoSource: "manual", BranchSource: "manual"}
	if err := s.SetCodeContext(ctx, "TASK-1", codeContext); err != nil {
		t.Fatal(err)
	}
	wrong := `{"pr_number":9,"state":"OPEN","pinned":true,"match_method":"manual"}`
	if err := s.UpdatePRMeta(ctx, "TASK-1", &wrong); err != nil {
		t.Fatal(err)
	}
	gh := &mockGitHub{repositoryPRs: map[string][]github.PRStatus{
		"acme/widget": {{HasPR: true, Number: 42, State: "OPEN", HeadBranch: "feature/TASK-1", HeadRepo: "acme/widget"}},
	}}
	svc := newTestPRTrackingService(t, s, events.New(), gh, time.Minute, 10*time.Minute).(PRTaskActions)
	if err := svc.RediscoverPR(ctx, "TASK-1"); err != nil {
		t.Fatal(err)
	}
	task, _ := s.GetTask(ctx, "TASK-1")
	gotContext, _ := store.ParseCodeContext(task.CodeContext)
	meta, _ := store.ParsePRMeta(task.PRMeta)
	if gotContext == nil || gotContext.Repo != codeContext.Repo || gotContext.Branch != codeContext.Branch {
		t.Fatalf("code context = %#v", gotContext)
	}
	if meta == nil || meta.PRNumber != 42 || meta.Pinned || meta.MatchMethod != "branch" {
		t.Fatalf("PR metadata = %#v", meta)
	}
	if gh.repositoryCalls["acme/widget"] != 1 {
		t.Fatalf("repository listing calls = %d, want exactly 1", gh.repositoryCalls["acme/widget"])
	}
}

func TestRediscoverPRNoMatchUsesOneRepositoryRequest(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	ctx := context.Background()
	createPRTask(t, s, "TASK-1")
	if err := s.SetCodeContext(ctx, "TASK-1", &store.CodeContext{Repo: "acme/widget", Branch: "feature/TASK-1"}); err != nil {
		t.Fatal(err)
	}
	gh := &mockGitHub{repositoryPRs: map[string][]github.PRStatus{"acme/widget": {}}}
	actions := newTestPRTrackingService(t, s, events.New(), gh, time.Minute, time.Minute).(PRTaskActions)
	if err := actions.RediscoverPR(ctx, "TASK-1"); err != nil {
		t.Fatal(err)
	}
	if gh.repositoryCalls["acme/widget"] != 1 {
		t.Fatalf("repository listing calls = %d, want exactly 1", gh.repositoryCalls["acme/widget"])
	}
	task, _ := s.GetTask(ctx, "TASK-1")
	meta, _ := store.ParsePRMeta(task.PRMeta)
	if meta == nil || meta.SyncOutcome != "no_match" {
		t.Fatalf("PR metadata = %#v", meta)
	}
}

func TestPollAllPublishesEventWhenResolvedPRChanges(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	ctx := context.Background()
	createPRTask(t, s, "TASK-1")
	if err := s.SetCodeContext(ctx, "TASK-1", &store.CodeContext{Repo: "acme/widget", Branch: "feature/TASK-1"}); err != nil {
		t.Fatal(err)
	}
	old := `{"pr_number":42,"state":"OPEN","match_method":"branch"}`
	if err := s.UpdatePRMeta(ctx, "TASK-1", &old); err != nil {
		t.Fatal(err)
	}
	bus := events.New()
	sub := bus.Subscribe(events.EventPRStatusUpdated)
	gh := &mockGitHub{prByNumber: map[int]*github.PRStatus{42: {HasPR: true, Number: 42, State: "MERGED", HeadBranch: "feature/TASK-1"}}}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 0)
	if err := svc.PollAll(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sub:
	case <-time.After(time.Second):
		t.Fatal("expected PR status update event")
	}
}

func TestPollAllIncludesResolvedPRs(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()
	sub := bus.Subscribe(events.EventPRStatusUpdated)

	gh := &mockGitHub{
		statuses: map[string]*github.PRStatus{
			"feature/resolved": {HasPR: true, Number: 99, State: "MERGED", URL: "https://github.com/o/r/pull/99"},
		},
	}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	prMeta := `{"branch":"feature/resolved","pr_number":99,"state":"OPEN","repo":"o/r"}`
	if err := s.UpdatePRMeta(ctx, "task1", &prMeta); err != nil {
		t.Fatal(err)
	}

	if err := svc.PollAll(ctx); err != nil {
		t.Fatal(err)
	}

	// Verify the resolved branch was queried (not skipped)
	if len(gh.queriedBranches) == 0 {
		t.Fatal("PollAll should query resolved PRs, but no branches were queried")
	}
	found := false
	for _, b := range gh.queriedBranches {
		if b == "feature/resolved" {
			found = true
		}
	}
	if !found {
		t.Errorf("PollAll should have queried feature/resolved, queried: %v", gh.queriedBranches)
	}

	// Verify event was published (state changed from OPEN to MERGED)
	select {
	case <-sub:
		// good
	case <-time.After(time.Second):
		t.Error("expected EventPRStatusUpdated event")
	}
}

func TestPollOnceSkipsResolvedPRs(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()

	gh := &mockGitHub{
		statuses: map[string]*github.PRStatus{
			"feature/unresolved": {HasPR: false},
			"feature/resolved":   {HasPR: true, Number: 42, State: "OPEN", URL: "https://github.com/o/r/pull/42"},
		},
	}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute).(*prTrackingService)

	ctx := context.Background()

	// Task with unresolved PR (branch only, no PR number)
	createPRTask(t, s, "task-unresolved")
	unresolvedMeta := `{"branch":"feature/unresolved","repo":"o/r"}`
	if err := s.UpdatePRMeta(ctx, "task-unresolved", &unresolvedMeta); err != nil {
		t.Fatal(err)
	}

	// Task with resolved PR (has PR number)
	createPRTask(t, s, "task-resolved")
	resolvedMeta := `{"branch":"feature/resolved","pr_number":42,"repo":"o/r"}`
	if err := s.UpdatePRMeta(ctx, "task-resolved", &resolvedMeta); err != nil {
		t.Fatal(err)
	}

	// Set lastResolvedPoll to now — resolved PRs should be skipped
	svc.mu.Lock()
	svc.lastResolvedPoll = time.Now()
	svc.mu.Unlock()

	if err := svc.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}

	// Only the unresolved branch should have been queried
	if len(gh.queriedBranches) != 1 {
		t.Fatalf("expected 1 queried branch, got %d: %v", len(gh.queriedBranches), gh.queriedBranches)
	}
	if gh.queriedBranches[0] != "feature/unresolved" {
		t.Errorf("expected feature/unresolved, got %s", gh.queriedBranches[0])
	}

	// Now simulate resolvedInterval elapsed — both should be queried
	gh.queriedBranches = nil
	svc.mu.Lock()
	svc.lastResolvedPoll = time.Now().Add(-11 * time.Minute)
	svc.mu.Unlock()

	if err := svc.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}

	if len(gh.queriedBranches) != 2 {
		t.Fatalf("expected 2 queried branches after interval elapsed, got %d: %v", len(gh.queriedBranches), gh.queriedBranches)
	}
}

func TestPollDiscoversPRByCommitSHA(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()

	// The branch query returns the WRONG PR (an old one with a reused branch
	// name); the commit lookup returns the right one. SHA discovery must win.
	gh := &mockGitHub{
		statuses: map[string]*github.PRStatus{
			"fix-tests": {HasPR: true, Number: 17, State: "MERGED", URL: "https://github.com/o/r/pull/17", CreatedAt: "2025-01-10T00:00:00Z"},
		},
		prsByCommit: map[string]*github.PRStatus{
			"abc123": {HasPR: true, Number: 42, State: "OPEN", URL: "https://github.com/o/r/pull/42", CreatedAt: "2026-07-13T00:00:00Z"},
		},
	}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	prMeta := `{"branch":"fix-tests","repo":"o/r","head_sha":"abc123","linked_at":"2026-07-13T00:00:00Z"}`
	if err := s.UpdatePRMeta(ctx, "task1", &prMeta); err != nil {
		t.Fatal(err)
	}

	if err := svc.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}

	task, err := s.GetTask(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	meta, err := store.ParsePRMeta(task.PRMeta)
	if err != nil {
		t.Fatal(err)
	}
	if meta.PRNumber != 42 {
		t.Errorf("PRNumber = %d, want 42 (SHA discovery should win over branch match)", meta.PRNumber)
	}
	if len(gh.queriedSHAs) != 1 || gh.queriedSHAs[0] != "abc123" {
		t.Errorf("queriedSHAs = %v, want [abc123]", gh.queriedSHAs)
	}
	if meta.HeadSHA != "abc123" {
		t.Errorf("HeadSHA = %q, want abc123 (must be preserved)", meta.HeadSHA)
	}
	if meta.LinkedAt != "2026-07-13T00:00:00Z" {
		t.Errorf("LinkedAt = %q, want preserved", meta.LinkedAt)
	}
}

func TestPollSHAFallbackRejectsPRCreatedBeforeLink(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()

	// SHA lookup finds nothing (PR not created yet). Branch fallback returns
	// an old PR created long before the link — it must be rejected.
	gh := &mockGitHub{
		statuses: map[string]*github.PRStatus{
			"fix-tests": {HasPR: true, Number: 17, State: "CLOSED", URL: "https://github.com/o/r/pull/17", CreatedAt: "2025-01-10T00:00:00Z"},
		},
	}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	prMeta := `{"branch":"fix-tests","repo":"o/r","head_sha":"abc123","linked_at":"2026-07-13T00:00:00Z"}`
	if err := s.UpdatePRMeta(ctx, "task1", &prMeta); err != nil {
		t.Fatal(err)
	}

	if err := svc.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}

	task, err := s.GetTask(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	meta, err := store.ParsePRMeta(task.PRMeta)
	if err != nil {
		t.Fatal(err)
	}
	if meta.PRNumber != 0 {
		t.Errorf("PRNumber = %d, want 0 (stale PR predates link, must be rejected)", meta.PRNumber)
	}
	if meta.HeadSHA != "abc123" {
		t.Errorf("HeadSHA = %q, want abc123 (must be preserved)", meta.HeadSHA)
	}
}

func TestPollBranchFilterRejectsStalePRWithoutSHA(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()

	// No SHA recorded, but linked_at is set — the batch branch path must
	// still reject candidates created before the link.
	gh := &mockGitHub{
		statuses: map[string]*github.PRStatus{
			"fix-tests": {HasPR: true, Number: 17, State: "CLOSED", URL: "https://github.com/o/r/pull/17", CreatedAt: "2025-01-10T00:00:00Z"},
		},
	}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	prMeta := `{"branch":"fix-tests","repo":"o/r","linked_at":"2026-07-13T00:00:00Z"}`
	if err := s.UpdatePRMeta(ctx, "task1", &prMeta); err != nil {
		t.Fatal(err)
	}

	if err := svc.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}

	task, err := s.GetTask(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	meta, err := store.ParsePRMeta(task.PRMeta)
	if err != nil {
		t.Fatal(err)
	}
	if meta.PRNumber != 0 {
		t.Errorf("PRNumber = %d, want 0 (stale PR predates link)", meta.PRNumber)
	}
}

func TestPollBranchFilterAcceptsPRCreatedAfterLink(t *testing.T) {
	t.Parallel()
	s := newTestPRStore(t)
	bus := events.New()

	gh := &mockGitHub{
		statuses: map[string]*github.PRStatus{
			"fix-tests": {HasPR: true, Number: 42, State: "OPEN", URL: "https://github.com/o/r/pull/42", CreatedAt: "2026-07-13T01:00:00Z"},
		},
	}
	svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute)

	ctx := context.Background()
	createPRTask(t, s, "task1")

	prMeta := `{"branch":"fix-tests","repo":"o/r","linked_at":"2026-07-13T00:00:00Z"}`
	if err := s.UpdatePRMeta(ctx, "task1", &prMeta); err != nil {
		t.Fatal(err)
	}

	if err := svc.PollOnce(ctx); err != nil {
		t.Fatal(err)
	}

	task, err := s.GetTask(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	meta, err := store.ParsePRMeta(task.PRMeta)
	if err != nil {
		t.Fatal(err)
	}
	if meta.PRNumber != 42 {
		t.Errorf("PRNumber = %d, want 42 (PR created after link must be accepted)", meta.PRNumber)
	}
	if meta.LinkedAt != "2026-07-13T00:00:00Z" {
		t.Errorf("LinkedAt = %q, want preserved", meta.LinkedAt)
	}
}

func TestAutoLinkBranchSkipsDefaultBranch(t *testing.T) {
	t.Parallel()
	for _, branch := range []string{"main", "master"} {
		t.Run(branch, func(t *testing.T) {
			s := newTestPRStore(t)
			bus := events.New()
			gh := &mockGitHub{
				branch: branch,
				owner:  "myorg",
				repo:   "myrepo",
			}
			svc := newTestPRTrackingService(t, s, bus, gh, time.Minute, 10*time.Minute).(*prTrackingService)

			ctx := context.Background()
			createPRTask(t, s, "task1")

			svc.AutoLinkBranch(ctx, "task1")
			time.Sleep(50 * time.Millisecond)

			task, err := s.GetTask(ctx, "task1")
			if err != nil {
				t.Fatal(err)
			}
			if task.PRMeta != nil {
				t.Errorf("expected pr_meta to remain nil for default branch %q", branch)
			}
		})
	}
}
