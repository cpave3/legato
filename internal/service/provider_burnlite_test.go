package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/burnlite"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// fakeBurnliteReader is Burnlite's projects and tasks in memory.
type fakeBurnliteReader struct {
	projects []burnlite.Project
	rows     map[string][]burnlite.TaskRow // by project key
	tasks    map[string]*burnlite.Task     // by key
	// milestones are by key; their tasks are the rows that name them.
	milestones map[string]*burnlite.Milestone
	// milestoneUpdated dates the milestones, by key; a Burnlite too old to
	// date them has none.
	milestoneUpdated map[string]time.Time
	listed           []string // project:state of each list; :since for the changed ones only
	got              []string // keys fetched in full
	listErr          error
}

func (f *fakeBurnliteReader) ListTasksSince(ctx context.Context, project, state string, since time.Time) ([]burnlite.TaskRow, error) {
	rows, err := f.ListTasks(ctx, project, state)
	f.listed[len(f.listed)-1] += ":since"
	var out []burnlite.TaskRow
	for _, r := range rows {
		if r.UpdatedAt.After(since) {
			out = append(out, r)
		}
	}
	return out, err
}

func (f *fakeBurnliteReader) ListMilestones(_ context.Context, project string) ([]burnlite.MilestoneRow, error) {
	f.listed = append(f.listed, project+":milestones")
	if _, ok := f.rows[project]; !ok {
		return nil, &burnlite.Error{Code: "not_found", Message: "Project " + project + " not found"}
	}
	var out []burnlite.MilestoneRow
	for key := range f.milestones {
		if projectOf(key) == project {
			out = append(out, burnlite.MilestoneRow{Key: key, UpdatedAt: f.milestoneUpdated[key]})
		}
	}
	return out, nil
}

func (f *fakeBurnliteReader) FindTasks(ctx context.Context, filter burnlite.TaskFilter) ([]burnlite.TaskRow, error) {
	state := filter.State
	if state == "" {
		state = "open"
	}
	return f.ListTasks(ctx, filter.Project, state)
}

func (f *fakeBurnliteReader) FindMilestones(ctx context.Context, filter burnlite.MilestoneFilter) ([]burnlite.MilestoneRow, error) {
	return f.ListMilestones(ctx, filter.Project)
}

func (f *fakeBurnliteReader) ListProjects(context.Context) ([]burnlite.Project, error) {
	return f.projects, nil
}

func (f *fakeBurnliteReader) ListTasks(_ context.Context, project, state string) ([]burnlite.TaskRow, error) {
	f.listed = append(f.listed, project+":"+state)
	if f.listErr != nil {
		return nil, f.listErr
	}
	rows, ok := f.rows[project]
	if !ok {
		return nil, &burnlite.Error{Code: "not_found", Message: "Project " + project + " not found"}
	}
	var out []burnlite.TaskRow
	for _, r := range rows {
		if state == "any" || r.State == state {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeBurnliteReader) GetTask(_ context.Context, key string) (*burnlite.Task, error) {
	f.got = append(f.got, key)
	if t, ok := f.tasks[key]; ok {
		return t, nil
	}
	return nil, &burnlite.Error{Code: "not_found", Message: "Task " + key + " not found"}
}

func (f *fakeBurnliteReader) GetMilestone(_ context.Context, key string) (*burnlite.Milestone, error) {
	f.got = append(f.got, key)
	m, ok := f.milestones[key]
	if !ok {
		return nil, &burnlite.Error{Code: "not_found", Message: "Milestone " + key + " not found"}
	}
	out := *m
	out.Tasks = nil
	for _, r := range f.rows[projectOf(key)] {
		if r.MilestoneKey == key {
			out.Tasks = append(out.Tasks, r)
		}
	}
	return &out, nil
}

var t0 = time.Date(2026, 11, 5, 9, 0, 0, 123_000_000, time.UTC)

func burnliteFixture() *fakeBurnliteReader {
	return &fakeBurnliteReader{
		projects: []burnlite.Project{{Key: "EST", Name: "Estimator"}, {Key: "OPS", Name: "Ops"}},
		rows: map[string][]burnlite.TaskRow{
			"EST": {
				{Key: "EST-1", URL: "/EST-1", Name: "Ready one", Kind: "work", State: "open", Frontier: true, UpdatedAt: t0},
				{Key: "EST-2", URL: "/EST-2", Name: "Blocked one", Kind: "work", State: "open", Blocked: true, OpenBlockers: []string{"EST-1"}, UpdatedAt: t0},
				{Key: "EST-3", URL: "/EST-3", Name: "Claimed and blocked", Kind: "meta", State: "open", Blocked: true, ClaimHolder: "agent-1",
					MilestoneKey: "EST-9", MilestoneName: "Sync", Labels: []string{"api", "sync"}, UpdatedAt: t0},
				{Key: "EST-4", URL: "/EST-4", Name: "Dropped", Kind: "work", State: "closed", CloseReason: "not_planned", UpdatedAt: t0},
			},
			"OPS": {{Key: "OPS-1", URL: "/OPS-1", Name: "Login alerts", Kind: "work", State: "open", Frontier: true, UpdatedAt: t0}},
		},
		tasks: map[string]*burnlite.Task{
			"EST-3": {Key: "EST-3", URL: "/EST-3", Name: "Claimed and blocked", Kind: "meta", State: "open", Blocked: true, ClaimHolder: "agent-1",
				Description: "What and why.", Plan: "1. Do it.", Labels: []string{"api", "sync"},
				Blockers:  []burnlite.Link{{Key: "EST-1", State: "open"}, {Key: "EST-0", State: "closed"}},
				Checklist: []burnlite.ChecklistItem{{Name: "first", Done: true}, {Name: "second"}}, UpdatedAt: t0},
			"EST-1": {Key: "EST-1", URL: "/EST-1", Name: "Ready one", Kind: "work", Size: "Large", Uncertainty: "High", State: "open", UpdatedAt: t0},
			"EST-4": {Key: "EST-4", URL: "/EST-4", Name: "Dropped", Kind: "work", State: "closed", CloseReason: "not_planned", ResolutionSummary: "Not needed", UpdatedAt: t0},
		},
		milestones: map[string]*burnlite.Milestone{
			"EST-9": {Key: "EST-9", URL: "/EST-9", Name: "Sync", State: "open", Description: "Where we are going.", Labels: []string{"wayfinder:map"}},
		},
	}
}

func newBurnliteTest(t *testing.T, reader *fakeBurnliteReader, projects []string) (SyncService, *store.Store) {
	t.Helper()
	svc, s, _ := newBurnliteSourceTest(t, reader, projects)
	return svc, s
}

// newBurnliteSourceTest also gives the source, whose clock a test can set.
func newBurnliteSourceTest(t *testing.T, reader *fakeBurnliteReader, projects []string) (SyncService, *store.Store, *burnliteSource) {
	t.Helper()
	svc, s := newSourcesTest(t)
	source := newBurnliteSource(BurnliteSourceOptions{
		Projects: func(context.Context) []string { return projects },
		Columns:  BurnliteColumns{Ready: "Ready", Blocked: "Backlog", Claimed: "Doing", Closed: "Done"},
		Interval: time.Minute, MovesCards: true,
	}, func(context.Context) (burnliteReader, string, error) {
		return reader, "https://burnlite.example.com", nil
	})
	svc = NewTicketSync(s, events.New(), nil, source)
	return svc, s, source
}

func TestABurnliteTaskIsImportedWithItsTextAndState(t *testing.T) {
	t.Parallel()
	reader := burnliteFixture()
	svc, s := newBurnliteTest(t, reader, nil)
	ctx := context.Background()

	card, err := svc.ImportRemoteTask(ctx, "burnlite", "EST-3", ImportRemoteTaskOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if card.Status != "Doing" {
		t.Errorf("a claimed task is in %s, want Doing (claimed comes before blocked)", card.Status)
	}
	task, _ := s.GetTask(ctx, "EST-3")
	if task.Title != "Claimed and blocked" || *task.Provider != "burnlite" {
		t.Errorf("task = %+v", task)
	}
	want := "What and why.\n\n## Plan\n\n1. Do it.\n\n## Checklist\n\n- [x] first\n- [ ] second\n"
	if task.RemoteDescriptionMD != want {
		t.Errorf("description = %q\nwant %q", task.RemoteDescriptionMD, want)
	}
	meta := parseRemoteMeta(task.RemoteMeta)
	if meta.RemoteStatus != "Claimed" || meta.Assignee != "agent-1" || meta.IssueType != "Meta" || meta.EpicKey != "EST-9" ||
		meta.EpicName != "Sync" || meta.Labels != "api,sync" || meta.URL != "https://burnlite.example.com/EST-3" || meta.BlockedBy != "EST-1" {
		t.Errorf("meta = %+v", meta)
	}
}

func TestABurnliteMilestoneIsImportedWithItsTasksListed(t *testing.T) {
	t.Parallel()
	reader := burnliteFixture()
	reader.rows["EST"][0].MilestoneKey, reader.rows["EST"][0].MilestoneName = "EST-9", "Sync"
	reader.rows["EST"][3].MilestoneKey, reader.rows["EST"][3].MilestoneName = "EST-9", "Sync"
	svc, s := newBurnliteTest(t, reader, nil)
	ctx := context.Background()

	card, err := svc.ImportRemoteTask(ctx, "burnlite", "EST-9", ImportRemoteTaskOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if card.Status != "Ready" {
		t.Errorf("an open milestone is in %s, want Ready", card.Status)
	}
	task, _ := s.GetTask(ctx, "EST-9")
	if task.Title != "Sync" {
		t.Errorf("title = %q", task.Title)
	}
	want := "Where we are going.\n\n## Tasks\n\n" +
		"- [ ] [EST-1](https://burnlite.example.com/EST-1) Ready one (Ready)\n" +
		"- [ ] [EST-3](https://burnlite.example.com/EST-3) Claimed and blocked (Claimed by agent-1)\n" +
		"- [x] [EST-4](https://burnlite.example.com/EST-4) Dropped (Not planned)\n"
	if task.RemoteDescriptionMD != want {
		t.Errorf("description = %q\nwant %q", task.RemoteDescriptionMD, want)
	}
	meta := parseRemoteMeta(task.RemoteMeta)
	if meta.IssueType != "Milestone" || meta.RemoteStatus != "Ready" || meta.Labels != "wayfinder:map" || meta.URL != "https://burnlite.example.com/EST-9" {
		t.Errorf("meta = %+v", meta)
	}
}

func TestASyncKeepsAMilestonesListOfTasksCurrent(t *testing.T) {
	t.Parallel()
	reader := burnliteFixture()
	svc, s := newBurnliteTest(t, reader, nil)
	ctx := context.Background()
	if _, err := svc.ImportRemoteTask(ctx, "burnlite", "EST-9", ImportRemoteTaskOptions{}); err != nil {
		t.Fatal(err)
	}
	description := func() string {
		task, _ := s.GetTask(ctx, "EST-9")
		return task.RemoteDescriptionMD
	}

	// Nothing changed: nothing is rewritten, and the milestone is not stale.
	result, err := svc.Sync(ctx)
	if err != nil || result.TasksSynced != 0 {
		t.Fatalf("synced %+v, %v", result, err)
	}
	if task, _ := s.GetTask(ctx, "EST-9"); parseRemoteMeta(task.RemoteMeta).StaleAt != "" {
		t.Error("a milestone was marked stale because it is not a task")
	}

	// EST-2 joins the milestone.
	reader.rows["EST"][1].MilestoneKey = "EST-9"
	if result, err := svc.Sync(ctx); err != nil || result.TasksSynced != 1 {
		t.Fatalf("synced %+v, %v", result, err)
	}
	if !strings.Contains(description(), "[EST-2](https://burnlite.example.com/EST-2) Blocked one (Blocked)") {
		t.Errorf("EST-2 is not listed: %q", description())
	}

	// It leaves again, which changes no timestamp the milestone's tasks have.
	reader.rows["EST"][1].MilestoneKey = ""
	if result, err := svc.Sync(ctx); err != nil || result.TasksSynced != 1 {
		t.Fatalf("synced %+v, %v", result, err)
	}
	if strings.Contains(description(), "EST-2") {
		t.Errorf("EST-2 is still listed: %q", description())
	}

	// The milestone is deleted.
	delete(reader.milestones, "EST-9")
	if _, err := svc.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if task, _ := s.GetTask(ctx, "EST-9"); parseRemoteMeta(task.RemoteMeta).StaleAt == "" {
		t.Error("a deleted milestone is not marked stale")
	}
}

func TestEachBurnliteStateHasItsColumn(t *testing.T) {
	t.Parallel()
	reader := burnliteFixture()
	reader.tasks["EST-2"] = &burnlite.Task{Key: "EST-2", Name: "Blocked one", State: "open", Blocked: true, UpdatedAt: t0}
	svc, s := newBurnliteTest(t, reader, nil)
	ctx := context.Background()
	for key, want := range map[string][2]string{"EST-1": {"Ready", "Ready"}, "EST-2": {"Blocked", "Backlog"}, "EST-4": {"Not planned", "Done"}} {
		card, err := svc.ImportRemoteTask(ctx, "burnlite", key, ImportRemoteTaskOptions{})
		if err != nil {
			t.Fatal(err)
		}
		task, _ := s.GetTask(ctx, key)
		if got := parseRemoteMeta(task.RemoteMeta).RemoteStatus; got != want[0] || card.Status != want[1] {
			t.Errorf("%s is %q in %s, want %q in %s", key, got, card.Status, want[0], want[1])
		}
	}
	task, _ := s.GetTask(ctx, "EST-1")
	if meta := parseRemoteMeta(task.RemoteMeta); meta.Size != "Large" || meta.Uncertainty != "High" {
		t.Errorf("estimate = %q, %q", meta.Size, meta.Uncertainty)
	}
	task, _ = s.GetTask(ctx, "EST-4")
	if meta := parseRemoteMeta(task.RemoteMeta); meta.Resolution != "Not needed" {
		t.Errorf("resolution = %q", meta.Resolution)
	}
}

func TestPullFetchesOnlyTheTasksThatChanged(t *testing.T) {
	t.Parallel()
	reader := burnliteFixture()
	svc, s := newBurnliteTest(t, reader, nil)
	ctx := context.Background()
	for _, key := range []string{"EST-1", "EST-3"} {
		if _, err := svc.ImportRemoteTask(ctx, "burnlite", key, ImportRemoteTaskOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	reader.got, reader.listed = nil, nil

	// Nothing changed: one list for the project, nothing fetched.
	result, err := svc.Sync(ctx)
	if err != nil || result.TasksSynced != 0 || len(reader.got) != 0 || strings.Join(reader.listed, ",") != "EST:any" {
		t.Fatalf("synced %+v, %v; fetched %v, listed %v", result, err, reader.got, reader.listed)
	}

	// EST-3 is closed in Burnlite.
	later := t0.Add(time.Minute)
	reader.rows["EST"][2].State, reader.rows["EST"][2].UpdatedAt = "closed", later
	reader.tasks["EST-3"].State, reader.tasks["EST-3"].CloseReason, reader.tasks["EST-3"].UpdatedAt = "closed", "completed", later
	result, err = svc.Sync(ctx)
	if err != nil || result.TasksSynced != 1 || strings.Join(reader.got, ",") != "EST-3" {
		t.Fatalf("synced %+v, %v; fetched %v", result, err, reader.got)
	}
	if task, _ := s.GetTask(ctx, "EST-3"); task.Status != "Done" {
		t.Errorf("EST-3 is in %s", task.Status)
	}
}

func TestATaskBurnliteNoLongerListsIsStale(t *testing.T) {
	t.Parallel()
	reader := burnliteFixture()
	svc, s := newBurnliteTest(t, reader, nil)
	ctx := context.Background()
	if _, err := svc.ImportRemoteTask(ctx, "burnlite", "EST-1", ImportRemoteTaskOptions{}); err != nil {
		t.Fatal(err)
	}
	reader.rows["EST"] = reader.rows["EST"][1:]
	if _, err := svc.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if task, _ := s.GetTask(ctx, "EST-1"); parseRemoteMeta(task.RemoteMeta).StaleAt == "" {
		t.Error("not marked stale")
	}
	// A project that is gone takes its tasks with it.
	delete(reader.rows, "EST")
	if _, err := svc.Sync(ctx); err != nil {
		t.Fatalf("a missing project failed the sync: %v", err)
	}
}

func TestABurnliteWithoutUpdatedAtIsReportedAsTooOld(t *testing.T) {
	t.Parallel()
	reader := burnliteFixture()
	svc, _ := newBurnliteTest(t, reader, nil)
	ctx := context.Background()
	if _, err := svc.ImportRemoteTask(ctx, "burnlite", "EST-1", ImportRemoteTaskOptions{}); err != nil {
		t.Fatal(err)
	}
	reader.rows["EST"][0].UpdatedAt = time.Time{}
	_, err := svc.Sync(ctx)
	if err == nil || !strings.Contains(err.Error(), "updatedAt") {
		t.Fatalf("err = %v", err)
	}
}

func TestSearchLooksInTheProjectsAndMatchesNamesAndKeys(t *testing.T) {
	t.Parallel()
	reader := burnliteFixture()
	svc, _ := newBurnliteTest(t, reader, nil)
	ctx := context.Background()

	results, err := svc.SearchRemote(ctx, "LOGIN")
	if err != nil || len(results) != 1 || results[0].ID != "OPS-1" || results[0].Provider != "burnlite" || results[0].Status != "Ready" {
		t.Fatalf("results = %+v, %v", results, err)
	}
	// Every project when none is configured, open tasks only.
	if strings.Join(reader.listed, ",") != "EST:open,OPS:open" {
		t.Errorf("listed %v", reader.listed)
	}
	// A key finds a closed task too.
	results, err = svc.SearchRemote(ctx, "est-4")
	if err != nil || len(results) != 1 || results[0].ID != "EST-4" {
		t.Fatalf("results = %+v, %v", results, err)
	}

	// Configured projects narrow the search.
	reader2 := burnliteFixture()
	svc2, _ := newBurnliteTest(t, reader2, []string{"EST"})
	if results, _ := svc2.SearchRemote(ctx, "login"); len(results) != 0 || strings.Join(reader2.listed, ",") != "EST:open" {
		t.Errorf("results = %+v, listed %v", results, reader2.listed)
	}
}

func TestBurnliteIsSkippedUntilItIsConnected(t *testing.T) {
	t.Parallel()
	_, s := newSourcesTest(t)
	source := newBurnliteSource(BurnliteSourceOptions{Interval: time.Minute}, func(context.Context) (burnliteReader, string, error) {
		return nil, "", ErrNotConnected
	})
	svc := NewTicketSync(s, events.New(), nil, source)
	if _, err := svc.ImportRemoteTask(context.Background(), "burnlite", "EST-1", ImportRemoteTaskOptions{}); err == nil {
		t.Fatal("an import from Burnlite before it is connected was accepted")
	}
	result, err := svc.Sync(context.Background())
	if err != nil || !result.Sources["burnlite"].Disabled {
		t.Fatalf("result = %+v, %v", result, err)
	}
}

func TestBurnliteProjectsComeFromConfigElseWhatTheWebUISaved(t *testing.T) {
	t.Parallel()
	db := newIntegrationStore(t)
	ctx := context.Background()
	if got := BurnliteProjects(ctx, db, nil); len(got) != 0 {
		t.Errorf("nothing saved = %v", got)
	}
	if err := SaveBurnliteProjects(ctx, db, []string{" est ", "OPS", "", "est"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(BurnliteProjects(ctx, db, nil), ","); got != "EST,OPS" {
		t.Errorf("saved = %s", got)
	}
	if got := strings.Join(BurnliteProjects(ctx, db, []string{"CFG"}), ","); got != "CFG" {
		t.Errorf("configured = %s", got)
	}
	if err := SaveBurnliteProjects(ctx, db, []string{"not a key!"}); err == nil {
		t.Error("a project key Burnlite would never give was saved")
	}
}

func TestBetweenWholeListsAPullAsksOnlyForWhatChanged(t *testing.T) {
	t.Parallel()
	reader := burnliteFixture()
	svc, s, source := newBurnliteSourceTest(t, reader, nil)
	now := time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC)
	source.now = func() time.Time { return now }
	ctx := context.Background()
	for _, key := range []string{"EST-1", "EST-3"} {
		if _, err := svc.ImportRemoteTask(ctx, "burnlite", key, ImportRemoteTaskOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	sync := func() (int, string, string) {
		t.Helper()
		reader.got, reader.listed = nil, nil
		result, err := svc.Sync(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return result.TasksSynced, strings.Join(reader.listed, ","), strings.Join(reader.got, ",")
	}

	// The first pull after a start lists the project whole.
	if synced, listed, got := sync(); synced != 0 || listed != "EST:any" || got != "" {
		t.Fatalf("first pull: synced %d, listed %q, fetched %q", synced, listed, got)
	}
	// The next asks only for what changed, and nothing did.
	now = now.Add(time.Minute)
	if synced, listed, got := sync(); synced != 0 || listed != "EST:any:since" || got != "" {
		t.Fatalf("second pull: synced %d, listed %q, fetched %q", synced, listed, got)
	}

	// EST-3 is closed in Burnlite: it is in the changes, and fetched.
	later := t0.Add(time.Hour)
	reader.rows["EST"][2].State, reader.rows["EST"][2].UpdatedAt = "closed", later
	reader.tasks["EST-3"].State, reader.tasks["EST-3"].CloseReason, reader.tasks["EST-3"].UpdatedAt = "closed", "completed", later
	now = now.Add(time.Minute)
	if synced, listed, got := sync(); synced != 1 || listed != "EST:any:since" || got != "EST-3" {
		t.Fatalf("after a change: synced %d, listed %q, fetched %q", synced, listed, got)
	}
	if task, _ := s.GetTask(ctx, "EST-3"); task.Status != "Done" {
		t.Errorf("EST-3 is in %s", task.Status)
	}

	// EST-1 is deleted. The changes do not say so, and it is not stale yet.
	reader.rows["EST"] = reader.rows["EST"][1:]
	now = now.Add(time.Minute)
	if synced, listed, _ := sync(); synced != 0 || listed != "EST:any:since" {
		t.Fatalf("after a deletion: synced %d, listed %q", synced, listed)
	}
	if task, _ := s.GetTask(ctx, "EST-1"); parseRemoteMeta(task.RemoteMeta).StaleAt != "" {
		t.Error("EST-1 was marked stale by a list of changes")
	}
	// The next whole list shows it is gone.
	now = now.Add(burnliteFullListEvery)
	if _, listed, _ := sync(); listed != "EST:any" {
		t.Fatalf("after %v: listed %q", burnliteFullListEvery, listed)
	}
	if task, _ := s.GetTask(ctx, "EST-1"); parseRemoteMeta(task.RemoteMeta).StaleAt == "" {
		t.Error("EST-1 is not stale after a whole list without it")
	}
}

func TestAWholeListThatFailedIsMadeAgain(t *testing.T) {
	t.Parallel()
	reader := burnliteFixture()
	svc, _, _ := newBurnliteSourceTest(t, reader, nil)
	ctx := context.Background()
	if _, err := svc.ImportRemoteTask(ctx, "burnlite", "EST-1", ImportRemoteTaskOptions{}); err != nil {
		t.Fatal(err)
	}
	reader.listErr = context.DeadlineExceeded
	if _, err := svc.Sync(ctx); err == nil {
		t.Fatal("the sync did not fail")
	}
	reader.listErr, reader.listed = nil, nil
	if _, err := svc.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(reader.listed, ","); got != "EST:any" {
		t.Errorf("listed %q, want the whole project again", got)
	}
}

func TestAMilestoneIsReadAgainOnlyWhenBurnliteSaysItChanged(t *testing.T) {
	t.Parallel()
	reader := burnliteFixture()
	reader.milestoneUpdated = map[string]time.Time{"EST-9": t0}
	reader.milestones["EST-9"].UpdatedAt = t0
	svc, s := newBurnliteTest(t, reader, nil)
	ctx := context.Background()
	if _, err := svc.ImportRemoteTask(ctx, "burnlite", "EST-9", ImportRemoteTaskOptions{}); err != nil {
		t.Fatal(err)
	}
	sync := func() (int, string, string) {
		t.Helper()
		reader.got, reader.listed = nil, nil
		result, err := svc.Sync(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return result.TasksSynced, strings.Join(reader.listed, ","), strings.Join(reader.got, ",")
	}

	// Nothing changed: one list of the project's Milestones, nothing read,
	// and no list of its tasks, since none is tracked.
	if synced, listed, got := sync(); synced != 0 || listed != "EST:milestones" || got != "" {
		t.Fatalf("unchanged: synced %d, listed %q, fetched %q", synced, listed, got)
	}
	if task, _ := s.GetTask(ctx, "EST-9"); parseRemoteMeta(task.RemoteMeta).StaleAt != "" {
		t.Error("an unchanged milestone was marked stale")
	}

	// EST-2 joins it, which moves the Milestone's updatedAt.
	later := t0.Add(time.Minute)
	reader.rows["EST"][1].MilestoneKey = "EST-9"
	reader.milestoneUpdated["EST-9"] = later
	if synced, _, got := sync(); synced != 1 || got != "EST-9" {
		t.Fatalf("changed: synced %d, fetched %q", synced, got)
	}
	task, _ := s.GetTask(ctx, "EST-9")
	if !strings.Contains(task.RemoteDescriptionMD, "[EST-2](https://burnlite.example.com/EST-2)") {
		t.Errorf("EST-2 is not listed: %q", task.RemoteDescriptionMD)
	}
	// Legato holds Burnlite's date, so the next pull reads nothing.
	if held := heldUpdatedAt(*task); !held.Equal(later) {
		t.Errorf("holds %v, want %v", held, later)
	}
	if synced, _, got := sync(); synced != 0 || got != "" {
		t.Fatalf("after the change: synced %d, fetched %q", synced, got)
	}

	// The Milestone is deleted: the list no longer has it.
	delete(reader.milestones, "EST-9")
	if _, _, got := sync(); got != "" {
		t.Fatalf("a deleted milestone was read: %q", got)
	}
	if task, _ := s.GetTask(ctx, "EST-9"); parseRemoteMeta(task.RemoteMeta).StaleAt == "" {
		t.Error("a deleted milestone is not marked stale")
	}
}
