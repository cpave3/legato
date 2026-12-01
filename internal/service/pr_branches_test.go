package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/github"
	"github.com/cpave3/legato/internal/engine/store"
)

// fakePR is a pull request the fake GitHub serves.
type fakePR struct {
	Number int
	Head   string
	Base   string
	SHA    string
	State  string // open or closed
	Merged bool
	// MergedAt is when it merged, RFC 3339; "" for not read.
	MergedAt string
	Draft    bool
	Created  string
	// Author is who opened it; "" for none read.
	Author string
	// Review is the one reviewer's latest review state, if any.
	Review string
	// Check is the one check run's conclusion, if any.
	Check string
	// Reviews, when set, are served in place of Review, a hundred to a page.
	Reviews []fakeReview
	// Unlisted leaves it out of the repository's listing, as GitHub does a
	// PR older than the newest hundred; it is still served by number.
	Unlisted bool
}

// fakeReview is one review of a fake PR.
type fakeReview struct {
	ID        int64
	State     string
	Login     string
	Submitted string
}

// fakeGitHub is a GitHub API on an httptest server, serving the reads PR
// tracking makes: a repository's PR list, one PR, its reviews, and the
// checks and statuses of its head commit.
type fakeGitHub struct {
	t      *testing.T
	server *httptest.Server
	mu     sync.Mutex
	repos  map[string][]fakePR
	calls  map[string]int
	// onBase are the commits a PR's base has.
	onBase map[string]bool
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{t: t, repos: map[string][]fakePR{}, calls: map[string]int{}}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeGitHub) set(repo string, prs ...fakePR) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repos[repo] = prs
}

func (f *fakeGitHub) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[path]
}

func (f *fakeGitHub) client() *github.Client {
	f.t.Helper()
	c, err := github.New(github.Options{Token: "test-token", BaseURL: f.server.URL})
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

func (f *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[r.URL.Path]++
	if r.URL.Path == "/graphql" {
		f.servePulls(w, r)
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 4 || parts[0] != "repos" {
		http.NotFound(w, r)
		return
	}
	repo := parts[1] + "/" + parts[2]
	prs := f.repos[repo]
	write := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	switch {
	case len(parts) == 4 && parts[3] == "pulls":
		list := make([]any, 0, len(prs))
		for i := len(prs) - 1; i >= 0; i-- { // newest first
			if prs[i].Unlisted {
				continue
			}
			list = append(list, apiJSON(repo, prs[i]))
		}
		write(list)
	case len(parts) >= 5 && parts[3] == "pulls":
		n, _ := strconv.Atoi(parts[4])
		for _, pr := range prs {
			if pr.Number != n {
				continue
			}
			if len(parts) == 6 && parts[5] == "reviews" && pr.Reviews != nil {
				page, _ := strconv.Atoi(r.URL.Query().Get("page"))
				if page < 1 {
					page = 1
				}
				reviews := []any{}
				for i := (page - 1) * 100; i < len(pr.Reviews) && i < page*100; i++ {
					rv := pr.Reviews[i]
					reviews = append(reviews, map[string]any{"id": rv.ID, "state": rv.State, "submitted_at": rv.Submitted, "user": map[string]any{"login": rv.Login}})
				}
				write(reviews)
				return
			}
			if len(parts) == 6 && parts[5] == "reviews" {
				reviews := []any{}
				if pr.Review != "" {
					reviews = append(reviews, map[string]any{"state": pr.Review, "submitted_at": "2026-01-02T00:00:00Z", "user": map[string]any{"login": "reviewer"}})
				}
				write(reviews)
				return
			}
			write(apiJSON(repo, pr))
			return
		}
		http.NotFound(w, r)
	case len(parts) == 5 && parts[3] == "compare":
		ahead := 1
		if f.onBase[strings.SplitN(parts[4], "...", 2)[1]] {
			ahead = 0
		}
		write(map[string]any{"ahead_by": ahead})
	default:
		http.NotFound(w, r)
	}
}

// servePulls answers the one read of where PRs stand. Call with f.mu held.
func (f *fakeGitHub) servePulls(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Variables map[string]any `json:"variables"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	repo := fmt.Sprint(body.Variables["owner"], "/", body.Variables["name"])
	found := map[string]any{}
	for i := 0; ; i++ {
		number, ok := body.Variables["n"+strconv.Itoa(i)].(float64)
		if !ok {
			break
		}
		for _, pr := range f.repos[repo] {
			if pr.Number == int(number) {
				found["p"+strconv.Itoa(i)] = pullJSON(repo, pr)
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"repository": found}})
}

func pullJSON(repo string, pr fakePR) map[string]any {
	state, base := "OPEN", pr.Base
	switch {
	case pr.Merged:
		state = "MERGED"
	case pr.State == "closed":
		state = "CLOSED"
	}
	if base == "" {
		base = "main"
	}
	var decision any
	if pr.Review != "" {
		decision = pr.Review
	}
	checks := []any{}
	if pr.Check != "" {
		checks = append(checks, map[string]any{"__typename": "CheckRun", "name": "go", "status": "COMPLETED", "conclusion": strings.ToUpper(pr.Check), "databaseId": 1})
	}
	return map[string]any{
		"number": pr.Number, "url": "https://github.com/" + repo + "/pull/" + strconv.Itoa(pr.Number), "state": state, "isDraft": pr.Draft,
		"headRefOid": headSHA(pr), "headRefName": pr.Head, "baseRefName": base, "mergeable": "MERGEABLE", "mergeStateStatus": "CLEAN", "reviewDecision": decision,
		"commits": map[string]any{"nodes": []any{map[string]any{"commit": map[string]any{"oid": headSHA(pr),
			"statusCheckRollup": map[string]any{"contexts": map[string]any{"nodes": checks}}}}}},
	}
}

func apiJSON(repo string, pr fakePR) map[string]any {
	state := pr.State
	if state == "" {
		state = "open"
	}
	created := pr.Created
	if created == "" {
		created = "2026-01-01T00:00:00Z"
	}
	sha := headSHA(pr)
	base := pr.Base
	if base == "" {
		base = "main"
	}
	return map[string]any{
		"number": pr.Number, "title": pr.Head, "state": state, "draft": pr.Draft, "merged": pr.Merged, "merged_at": nullable(pr.MergedAt),
		"html_url":   "https://github.com/" + repo + "/pull/" + strconv.Itoa(pr.Number),
		"created_at": created,
		"head":       map[string]any{"ref": pr.Head, "sha": sha, "repo": map[string]any{"full_name": repo}},
		"base":       map[string]any{"ref": base},
		"user":       map[string]any{"login": pr.Author},
	}
}

func headSHA(pr fakePR) string {
	if pr.SHA != "" {
		return pr.SHA
	}
	return "sha-" + strconv.Itoa(pr.Number)
}

func newBranchTracking(t *testing.T, gh *fakeGitHub) (*store.Store, *prTrackingService, *events.Bus) {
	t.Helper()
	s := newTestPRStore(t)
	bus := events.New()
	svc := NewPRTrackingService(s, bus, gh.client(), time.Minute, time.Minute).(*prTrackingService)
	return s, svc, bus
}

func setRepoContext(t *testing.T, s *store.Store, taskID, repo, branch string) {
	t.Helper()
	if err := s.SetCodeContext(context.Background(), taskID, &store.CodeContext{Repo: repo, Branch: branch, RepoSource: "manual", BranchSource: "manual"}); err != nil {
		t.Fatal(err)
	}
}

// prList is a task's tracked branches as "branch:#number:flags", in order.
func prList(t *testing.T, svc *prTrackingService, taskID string) []string {
	t.Helper()
	branches, err := svc.TrackedBranches(context.Background(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, b := range TrackedBranchViews(branches) {
		item := b.Branch
		if b.PR != nil && b.PR.PRNumber > 0 {
			item += ":#" + strconv.Itoa(b.PR.PRNumber)
			if b.PR.IsDraft {
				item += ":draft"
			}
			if b.PR.CheckStatus != "" {
				item += ":" + b.PR.CheckStatus
			}
			if b.PR.ReviewDecision != "" {
				item += ":" + b.PR.ReviewDecision
			}
		}
		out = append(out, item)
	}
	return out
}

func TestAddedBranchesFindTheirPRsInStackOrder(t *testing.T) {
	t.Parallel()
	gh := newFakeGitHub(t)
	gh.set("acme/widget",
		fakePR{Number: 11, Head: "legato/task-1-a", Check: "failure", Review: "CHANGES_REQUESTED"},
		fakePR{Number: 12, Head: "legato/task-1-b", Base: "legato/task-1-a", Draft: true},
		fakePR{Number: 13, Head: "someone-else"},
	)
	s, svc, _ := newBranchTracking(t, gh)
	ctx := context.Background()
	createPRTask(t, s, "task-1")
	setRepoContext(t, s, "task-1", "acme/widget", "")

	added, err := svc.AddTaskBranches(ctx, "task-1", "acme/widget", []string{"legato/task-1-a", "legato/task-1-b"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(added, []string{"legato/task-1-a", "legato/task-1-b"}) {
		t.Fatalf("added = %v", added)
	}
	if err := svc.PollAll(ctx); err != nil {
		t.Fatal(err)
	}

	want := []string{"legato/task-1-a:#11:fail:CHANGES_REQUESTED", "legato/task-1-b:#12:draft"}
	if got := prList(t, svc, "task-1"); !reflect.DeepEqual(got, want) {
		t.Fatalf("tracked = %v, want %v", got, want)
	}
	if n := gh.count("/repos/acme/widget/pulls"); n != 1 {
		t.Fatalf("listed the repository's PRs %d times, want once", n)
	}
	// The single PR field still names the first PR, for its old readers.
	meta, err := svc.GetPRStatus(ctx, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	if meta == nil || meta.PRNumber != 11 || meta.SyncOutcome != "linked" || meta.Repo != "acme/widget" || meta.Branch != "legato/task-1-a" {
		t.Fatalf("pr_meta = %#v", meta)
	}

	// The board lists both, in order, without GitHub.
	listed, err := NewBoardService(s, nil).(PullRequestLister).ListPullRequests(ctx, []string{"task-1"})
	if err != nil {
		t.Fatal(err)
	}
	if prs := listed["task-1"]; len(prs) != 2 || prs[0].PRNumber != 11 || prs[1].PRNumber != 12 || prs[1].Branch != "legato/task-1-b" {
		t.Fatalf("listed = %+v", listed)
	}

	// Adding them again adds nothing.
	added, err = svc.AddTaskBranches(ctx, "task-1", "acme/widget", []string{"legato/task-1-a"})
	if err != nil || len(added) != 0 {
		t.Fatalf("added again = %v, %v", added, err)
	}
}

func TestAStackRecordedForTheTasksCloneIsTracked(t *testing.T) {
	t.Parallel()
	gh := newFakeGitHub(t)
	gh.set("acme/widget",
		fakePR{Number: 21, Head: "legato/task-1-api"},
		fakePR{Number: 22, Head: "legato/task-1-ui", Base: "legato/task-1-api"},
	)
	s, svc, _ := newBranchTracking(t, gh)
	ctx := context.Background()
	createPRTask(t, s, "task-1")
	setRepoContext(t, s, "task-1", "acme/widget", "legato/task-1")
	cloneID, err := s.CreateJobClone(ctx, store.JobClone{ExecutionID: "exec-1", TaskID: "task-1", Repo: "acme/widget", Branch: "legato/task-1", Path: t.TempDir(), CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	branches := `[{"name":"legato/task-1-api","parent":"main","base_sha":"b0","state":"pushed"},{"name":"legato/task-1-ui","parent":"legato/task-1-api","base_sha":"b1","state":"pushed"}]`
	if err := s.PutCloneStack(ctx, store.CloneStack{CloneID: cloneID, Root: "main", Branches: branches, ReadAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	if err := svc.PollAll(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{"legato/task-1", "legato/task-1-api:#21", "legato/task-1-ui:#22"}
	if got := prList(t, svc, "task-1"); !reflect.DeepEqual(got, want) {
		t.Fatalf("tracked = %v, want %v", got, want)
	}
}

func TestATicketKeyStackIsNotAmbiguous(t *testing.T) {
	t.Parallel()
	gh := newFakeGitHub(t)
	gh.set("acme/widget",
		fakePR{Number: 31, Head: "legato/task-1-model"},
		fakePR{Number: 32, Head: "legato/task-1-api", Base: "legato/task-1-model"},
		fakePR{Number: 33, Head: "legato/task-1-ui", Base: "legato/task-1-api"},
	)
	s, svc, _ := newBranchTracking(t, gh)
	ctx := context.Background()
	createPRTask(t, s, "task-1")
	setRepoContext(t, s, "task-1", "acme/widget", "")

	if err := svc.PollAll(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{"legato/task-1-model:#31", "legato/task-1-api:#32", "legato/task-1-ui:#33"}
	if got := prList(t, svc, "task-1"); !reflect.DeepEqual(got, want) {
		t.Fatalf("tracked = %v, want %v", got, want)
	}
	meta, _ := svc.GetPRStatus(ctx, "task-1")
	if meta == nil || meta.SyncOutcome != "linked" {
		t.Fatalf("pr_meta = %#v, want linked", meta)
	}
}

func TestRediscoveryLooksAgainAtEveryBranch(t *testing.T) {
	t.Parallel()
	gh := newFakeGitHub(t)
	gh.set("acme/widget",
		fakePR{Number: 41, Head: "legato/task-1-a"},
	)
	s, svc, _ := newBranchTracking(t, gh)
	ctx := context.Background()
	createPRTask(t, s, "task-1")
	setRepoContext(t, s, "task-1", "acme/widget", "")
	if _, err := svc.AddTaskBranches(ctx, "task-1", "acme/widget", []string{"legato/task-1-a", "legato/task-1-b"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RediscoverPR(ctx, "task-1"); err != nil {
		t.Fatal(err)
	}
	if got, want := prList(t, svc, "task-1"), []string{"legato/task-1-a:#41", "legato/task-1-b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tracked = %v, want %v", got, want)
	}

	// The first PR is closed and opened again as a new one; the second
	// branch gets its PR. Rediscovery finds both, in one listing.
	gh.set("acme/widget",
		fakePR{Number: 41, Head: "legato/task-1-a", State: "closed", Created: "2026-01-01T00:00:00Z"},
		fakePR{Number: 42, Head: "legato/task-1-b", Base: "legato/task-1-a", Created: "2026-01-02T00:00:00Z"},
		fakePR{Number: 43, Head: "legato/task-1-a", Created: "2026-01-03T00:00:00Z", Check: "success"},
	)
	before := gh.count("/repos/acme/widget/pulls")
	if err := svc.RediscoverPR(ctx, "task-1"); err != nil {
		t.Fatal(err)
	}
	if got, want := prList(t, svc, "task-1"), []string{"legato/task-1-a:#43:pass", "legato/task-1-b:#42"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tracked = %v, want %v", got, want)
	}
	if n := gh.count("/repos/acme/widget/pulls") - before; n != 1 {
		t.Fatalf("listed the repository's PRs %d times, want once", n)
	}
}

func TestDiscoveringPRsKeepsThoseFoundAndFindsNewOnes(t *testing.T) {
	t.Parallel()
	gh := newFakeGitHub(t)
	gh.set("acme/widget", fakePR{Number: 51, Head: "legato/task-1-a"})
	s, svc, _ := newBranchTracking(t, gh)
	ctx := context.Background()
	createPRTask(t, s, "task-1")
	setRepoContext(t, s, "task-1", "acme/widget", "")
	if _, err := svc.AddTaskBranches(ctx, "task-1", "acme/widget", []string{"legato/task-1-a"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.DiscoverPRs(ctx, "task-1"); err != nil {
		t.Fatal(err)
	}

	// A worker pushes a branch on top; only the new branch is looked up.
	gh.set("acme/widget",
		fakePR{Number: 51, Head: "legato/task-1-a"},
		fakePR{Number: 52, Head: "legato/task-1-b", Base: "legato/task-1-a", Draft: true},
	)
	added, err := svc.AddTaskBranches(ctx, "task-1", "acme/widget", []string{"legato/task-1-a", "legato/task-1-b"})
	if err != nil || !reflect.DeepEqual(added, []string{"legato/task-1-b"}) {
		t.Fatalf("added = %v, %v", added, err)
	}
	refetches := gh.count("/repos/acme/widget/pulls/51")
	if err := svc.DiscoverPRs(ctx, "task-1"); err != nil {
		t.Fatal(err)
	}
	if got, want := prList(t, svc, "task-1"), []string{"legato/task-1-a:#51", "legato/task-1-b:#52:draft"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tracked = %v, want %v", got, want)
	}
	if gh.count("/repos/acme/widget/pulls/51") != refetches {
		t.Fatal("discovery fetched again a PR it had found")
	}
}

func TestASinglePRTaskFromBeforeKeepsItsPR(t *testing.T) {
	t.Parallel()
	gh := newFakeGitHub(t)
	gh.set("acme/widget", fakePR{Number: 7, Head: "feature/task-1", Review: "APPROVED"})
	s, svc, _ := newBranchTracking(t, gh)
	ctx := context.Background()
	createPRTask(t, s, "task-1")
	setRepoContext(t, s, "task-1", "acme/widget", "feature/task-1")
	// A task linked before branches were tracked has only the single field.
	legacy := `{"branch":"","pr_number":7,"pr_url":"https://github.com/acme/widget/pull/7","state":"OPEN","pinned":true,"match_method":"manual","sync_outcome":"linked"}`
	if err := s.UpdatePRMeta(ctx, "task-1", &legacy); err != nil {
		t.Fatal(err)
	}

	board := NewBoardService(s, nil)
	card, err := board.GetCard(ctx, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(card.PullRequests) != 1 || card.PullRequests[0].PRNumber != 7 || card.PullRequests[0].Repo != "acme/widget" {
		t.Fatalf("pull requests before the first poll = %#v", card.PullRequests)
	}

	if err := svc.PollAll(ctx); err != nil {
		t.Fatal(err)
	}
	branches, err := svc.TrackedBranches(ctx, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(branches) != 1 || branches[0].Branch != "feature/task-1" || branches[0].PR == nil ||
		branches[0].PR.PRNumber != 7 || !branches[0].PR.Pinned {
		t.Fatalf("branches after the first poll = %#v", branches)
	}
	card, _ = board.GetCard(ctx, "task-1")
	if len(card.PullRequests) != 1 || card.PullRequests[0].PRNumber != 7 || card.PullRequests[0].Branch != "feature/task-1" {
		t.Fatalf("pull requests after the first poll = %#v", card.PullRequests)
	}
}

func TestEachPROfAStackSaysWhatBlocksIt(t *testing.T) {
	t.Parallel()
	gh := newFakeGitHub(t)
	gh.set("acme/widget",
		fakePR{Number: 61, Head: "legato/task-1-a", Check: "failure"},
		fakePR{Number: 62, Head: "legato/task-1-b", Base: "legato/task-1-a", Review: "CHANGES_REQUESTED"},
		fakePR{Number: 63, Head: "legato/task-1-c", Base: "legato/task-1-b", Draft: true, Check: "failure"},
		fakePR{Number: 64, Head: "legato/task-1-d", Base: "legato/task-1-c", Check: "success", Review: "APPROVED"},
	)
	s, svc, _ := newBranchTracking(t, gh)
	ctx := context.Background()
	createPRTask(t, s, "task-1")
	setRepoContext(t, s, "task-1", "acme/widget", "")
	if _, err := svc.AddTaskBranches(ctx, "task-1", "acme/widget", []string{"legato/task-1-a", "legato/task-1-b", "legato/task-1-c", "legato/task-1-d"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.PollAll(ctx); err != nil {
		t.Fatal(err)
	}

	card, err := NewBoardService(s, nil).GetCard(ctx, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	got := map[int]string{}
	for _, pr := range card.PullRequests {
		if blockers := pr.Status.Blockers(); len(blockers) > 0 && !pr.IsDraft {
			got[pr.PRNumber] = pr.Status.Text()
		}
	}
	want := map[int]string{61: "CI failing: go", 62: "Changes requested"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("blocked = %v, want %v", got, want)
	}
	// None of it is the operator's: the stream has no entry.
	if items := reconciled(t, streamOf(t, s, workOn(t, s))); len(items) != 0 {
		t.Fatalf("the stream has %q", saidOf(items))
	}
}

func TestAPushIsKeptAsTheTrackedPRsHeadOnRefresh(t *testing.T) {
	t.Parallel()
	gh := newFakeGitHub(t)
	gh.set("acme/widget", fakePR{Number: 21, Head: "legato/task-1-a", SHA: "aaa111", Draft: true})
	s, svc, _ := newBranchTracking(t, gh)
	ctx := context.Background()
	createPRTask(t, s, "task-1")
	setRepoContext(t, s, "task-1", "acme/widget", "")
	if _, err := svc.AddTaskBranches(ctx, "task-1", "acme/widget", []string{"legato/task-1-a"}); err != nil {
		t.Fatal(err)
	}
	head := func() string {
		branches, err := s.ListTaskBranches(ctx, "task-1")
		if err != nil || len(branches) != 1 || branches[0].PR == nil {
			t.Fatalf("branches %+v, %v", branches, err)
		}
		return branches[0].PR.Head
	}
	if err := svc.PollAll(ctx); err != nil {
		t.Fatal(err)
	}
	if got := head(); got != "aaa111" {
		t.Fatalf("head %q", got)
	}

	// A push and nothing else: still a draft, no checks, no reviews.
	gh.set("acme/widget", fakePR{Number: 21, Head: "legato/task-1-a", SHA: "bbb222", Draft: true})
	if err := svc.PollAll(ctx); err != nil {
		t.Fatal(err)
	}
	if got := head(); got != "bbb222" {
		t.Fatalf("head after a push %q", got)
	}
}

// countWhere is the number of calls to paths that match.
func (f *fakeGitHub) countWhere(match func(path string) bool) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for path, calls := range f.calls {
		if match(path) {
			n += calls
		}
	}
	return n
}

// Filling a step's prs looks up only the clone's branches (LEG-650): a task
// with forty merged PRs from earlier work and a clone of four branches asks
// GitHub about those four, reads each PR's state alone (no reviews or
// checks), and keeps the review and check state it had.
func TestRefreshingBranchStatesLooksUpOnlyThoseBranches(t *testing.T) {
	t.Parallel()
	gh := newFakeGitHub(t)
	var old []fakePR
	var oldBranches []string
	for i := range 40 {
		branch := "legato/task-1-old-" + strconv.Itoa(i)
		old = append(old, fakePR{Number: 100 + i, Head: branch, State: "closed", Merged: true, Review: "APPROVED"})
		oldBranches = append(oldBranches, branch)
	}
	clone := []string{"legato/task-1-a", "legato/task-1-b", "legato/task-1-c", "legato/task-1-d"}
	gh.set("acme/widget", append(old,
		fakePR{Number: 201, Head: clone[0], Draft: true, Review: "APPROVED", Check: "success"},
		fakePR{Number: 202, Head: clone[1], Base: clone[0], State: "closed", Merged: true},
	)...)
	s, svc, _ := newBranchTracking(t, gh)
	ctx := context.Background()
	createPRTask(t, s, "task-1")
	setRepoContext(t, s, "task-1", "acme/widget", "")
	if _, err := svc.AddTaskBranches(ctx, "task-1", "acme/widget", append(oldBranches, clone[:2]...)); err != nil {
		t.Fatal(err)
	}
	if err := svc.PollAll(ctx); err != nil {
		t.Fatal(err)
	}

	// Since: #201 is marked ready, and c and d get PRs.
	gh.set("acme/widget", append(old,
		fakePR{Number: 201, Head: clone[0], Review: "APPROVED", Check: "success"},
		fakePR{Number: 202, Head: clone[1], Base: clone[0], State: "closed", Merged: true},
		fakePR{Number: 203, Head: clone[2], Base: clone[1]},
		fakePR{Number: 204, Head: clone[3], Base: clone[2], Draft: true},
	)...)
	if _, err := svc.AddTaskBranches(ctx, "task-1", "acme/widget", clone); err != nil {
		t.Fatal(err)
	}
	before := map[string]int{}
	for _, path := range []string{"/repos/acme/widget/pulls", "/repos/acme/widget/pulls/201", "/repos/acme/widget/pulls/202"} {
		before[path] = gh.count(path)
	}
	oldFetches := func() int {
		return gh.countWhere(func(path string) bool {
			n, err := strconv.Atoi(strings.TrimPrefix(path, "/repos/acme/widget/pulls/"))
			return err == nil && n >= 100 && n < 140
		})
	}
	extras := func() int {
		return gh.countWhere(func(path string) bool {
			return strings.HasSuffix(path, "/reviews") || path == "/graphql"
		})
	}
	oldBefore, extrasBefore := oldFetches(), extras()

	if err := svc.RefreshBranchStates(ctx, "task-1", "acme/widget", clone); err != nil {
		t.Fatal(err)
	}

	if n := oldFetches() - oldBefore; n != 0 {
		t.Errorf("fetched the task's old PRs %d times, want none", n)
	}
	if n := extras() - extrasBefore; n != 0 {
		t.Errorf("read reviews, checks or statuses %d times, want none", n)
	}
	if n := gh.count("/repos/acme/widget/pulls") - before["/repos/acme/widget/pulls"]; n > 1 {
		t.Errorf("listed the repository's PRs %d times, want at most once", n)
	}
	if n := gh.count("/repos/acme/widget/pulls/201") - before["/repos/acme/widget/pulls/201"]; n != 1 {
		t.Errorf("fetched #201 %d times, want once", n)
	}
	if n := gh.count("/repos/acme/widget/pulls/202") - before["/repos/acme/widget/pulls/202"]; n != 0 {
		t.Errorf("fetched the merged #202 %d times, want none: a merge is final", n)
	}
	got := prList(t, svc, "task-1")
	want := []string{"legato/task-1-a:#201:pass:APPROVED", "legato/task-1-b:#202", "legato/task-1-c:#203", "legato/task-1-d:#204:draft"}
	if len(got) < 4 || !reflect.DeepEqual(got[len(got)-4:], want) {
		t.Fatalf("clone branches = %v, want %v", got, want)
	}
}

// A refresh of some branches leaves an ephemeral task alone, as polls do.
func TestRefreshingBranchStatesOfAnEphemeralTaskAsksNothing(t *testing.T) {
	t.Parallel()
	gh := newFakeGitHub(t)
	gh.set("acme/widget", fakePR{Number: 1, Head: "legato/x"})
	s, svc, _ := newBranchTracking(t, gh)
	ctx := context.Background()
	id, err := s.CreateEphemeralTask(ctx, "quick look")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddTaskBranches(ctx, id, "acme/widget", []string{"legato/x"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RefreshBranchStates(ctx, id, "acme/widget", []string{"legato/x"}); err != nil {
		t.Fatal(err)
	}
	if n := gh.countWhere(func(string) bool { return true }); n != 0 {
		t.Fatalf("made %d GitHub calls for an ephemeral task", n)
	}
}

// A task linked before branches were tracked holds its PR in the single
// field only. When that PR is on a branch being refreshed and too old for
// the listing, it is adopted onto its branch and its state fetched, rather
// than the single field's stale state read as the branch's.
func TestRefreshingBranchStatesAdoptsALegacyPROfTheRepository(t *testing.T) {
	t.Parallel()
	gh := newFakeGitHub(t)
	gh.set("acme/widget", fakePR{Number: 7, Head: "feature/task-1", Unlisted: true})
	s, svc, _ := newBranchTracking(t, gh)
	ctx := context.Background()
	createPRTask(t, s, "task-1")
	setRepoContext(t, s, "task-1", "acme/widget", "feature/task-1")
	legacy := `{"branch":"","pr_number":7,"pr_url":"https://github.com/acme/widget/pull/7","state":"OPEN","is_draft":true,"review_decision":"APPROVED","pinned":true,"match_method":"manual","sync_outcome":"linked"}`
	if err := s.UpdatePRMeta(ctx, "task-1", &legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddTaskBranches(ctx, "task-1", "acme/widget", []string{"feature/task-1"}); err != nil {
		t.Fatal(err)
	}

	if err := svc.RefreshBranchStates(ctx, "task-1", "acme/widget", []string{"feature/task-1"}); err != nil {
		t.Fatal(err)
	}
	branches, err := svc.TrackedBranches(ctx, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(branches) != 1 || branches[0].PR == nil || branches[0].PR.PRNumber != 7 || branches[0].PR.IsDraft ||
		!branches[0].PR.Pinned {
		t.Fatalf("branches = %+v; want #7 adopted, ready, still pinned", branches)
	}
	if n := gh.countWhere(func(path string) bool { return strings.HasSuffix(path, "/reviews") }); n != 0 {
		t.Fatalf("read reviews %d times, want none", n)
	}
}

// A legacy PR on a branch that is not being refreshed is left alone: it
// cannot reach the reader, and a failure fetching it must not fail the
// branches asked about.
func TestRefreshingBranchStatesLeavesALegacyPROfAnotherBranchAlone(t *testing.T) {
	t.Parallel()
	gh := newFakeGitHub(t)
	gh.set("acme/widget", fakePR{Number: 8, Head: "new-feature"}) // #7 is not served: fetching it fails
	s, svc, _ := newBranchTracking(t, gh)
	ctx := context.Background()
	createPRTask(t, s, "task-1")
	setRepoContext(t, s, "task-1", "acme/widget", "new-feature")
	legacy := `{"branch":"old-feature","pr_number":7,"state":"OPEN","sync_outcome":"linked"}`
	if err := s.UpdatePRMeta(ctx, "task-1", &legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddTaskBranches(ctx, "task-1", "acme/widget", []string{"new-feature"}); err != nil {
		t.Fatal(err)
	}

	if err := svc.RefreshBranchStates(ctx, "task-1", "acme/widget", []string{"new-feature"}); err != nil {
		t.Fatal(err)
	}
	if n := gh.count("/repos/acme/widget/pulls/7"); n != 0 {
		t.Fatalf("fetched the legacy PR of old-feature %d times, want none", n)
	}
	if got, want := prList(t, svc, "task-1"), []string{"new-feature:#8"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tracked = %v, want %v", got, want)
	}
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// A PR keeps when GitHub says it merged, which a later change of its
// metadata does not move.
func TestABranchPRKeepsWhenItMerged(t *testing.T) {
	t.Parallel()
	gh := newFakeGitHub(t)
	gh.set("acme/widget", fakePR{Number: 21, Head: "legato/task-1-a"})
	s, svc, _ := newBranchTracking(t, gh)
	ctx := context.Background()
	createPRTask(t, s, "task-1")
	setRepoContext(t, s, "task-1", "acme/widget", "")
	if _, err := svc.AddTaskBranches(ctx, "task-1", "acme/widget", []string{"legato/task-1-a"}); err != nil {
		t.Fatal(err)
	}
	merged := func() string {
		t.Helper()
		if err := svc.PollAll(ctx); err != nil {
			t.Fatal(err)
		}
		rows, err := s.ListTaskBranches(ctx, "task-1")
		if err != nil || len(rows) != 1 || rows[0].PR == nil {
			t.Fatalf("rows %+v, %v", rows, err)
		}
		return rows[0].PR.MergedAt
	}
	if got := merged(); got != "" {
		t.Fatalf("merged at %q before it merged", got)
	}
	gh.set("acme/widget", fakePR{Number: 21, Head: "legato/task-1-a", State: "closed", Merged: true, MergedAt: "2026-11-01T10:00:00Z"})
	if got := merged(); got != "2026-11-01T10:00:00Z" {
		t.Fatalf("merged at %q", got)
	}
}
