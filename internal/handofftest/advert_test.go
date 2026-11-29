package handofftest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// advertSources is what a worker in these tests says it has: claude-code
// installed with two tiers, codex registered but not installed, the
// Legato tools on, one MCP connection and two skills.
func advertSources() service.HandoffAdvertSources {
	return service.HandoffAdvertSources{
		Installed: func(kind string) bool { return kind != "codex" },
		Tiers: func(kind string) []string {
			if kind == "claude-code" {
				return []string{"fast", "deep"}
			}
			return nil
		},
		MCPTools:       func() bool { return true },
		MCPConnections: func(context.Context) ([]string, error) { return []string{"burnlite"}, nil },
		Skills:         func(context.Context) ([]string, error) { return []string{"tdd", "pr"}, nil },
		Repositories:   func() []string { return []string{"acme/*", "cpave3/legato"} },
	}
}

func TestAMainKeepsWhatAWorkerAdvertises(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker := StartWorker(t, WorkerOptions{Wire: func(w *Worker) { w.Handoffs.SetAdvertSources(advertSources()) }})
	main := NewMain(t, MainOptions{Clock: worker.Clock})

	paired := Pair(t, main, worker)

	advert := paired.Advert
	if advert == nil {
		t.Fatal("the main kept no advert of the worker it paired with")
	}
	if paired.AdvertAt == nil || *paired.AdvertAt != "2026-11-05T09:00:00Z" {
		t.Fatalf("advert_at = %v", paired.AdvertAt)
	}
	if advert.Version == "" {
		t.Fatal("the advert names no version")
	}
	for _, f := range []string{service.HandoffFeaturePushedBranch, service.HandoffFeatureTicket, service.HandoffFeatureReviewOverride,
		service.HandoffFeatureReturn, service.HandoffFeatureDrop} {
		if !slices.Contains(advert.Features, f) {
			t.Errorf("features %v lack %s", advert.Features, f)
		}
	}
	if !advert.Sandbox {
		t.Error("the advert says the worker has no sandbox")
	}
	if advert.DefaultAgent != "claude-code" {
		t.Errorf("default agent = %q", advert.DefaultAgent)
	}
	agents := map[string]service.HandoffAdvertAgent{}
	for _, a := range advert.Agents {
		agents[a.Name] = a
	}
	if a := agents["claude-code"]; !a.Installed || !a.PromptsOff || !slices.Equal(a.Tiers, []string{"deep", "fast"}) {
		t.Errorf("claude-code = %+v", a)
	}
	if a, ok := agents["codex"]; !ok || a.Installed {
		t.Errorf("codex = %+v (listed %v): registered, not installed", a, ok)
	}
	if !advert.MCPTools || !slices.Equal(advert.MCPConnections, []string{"burnlite"}) {
		t.Errorf("mcp tools %v, connections %v", advert.MCPTools, advert.MCPConnections)
	}
	if !slices.Equal(advert.Skills, []string{"pr", "tdd"}) {
		t.Errorf("skills = %v", advert.Skills)
	}
	if !slices.Equal(advert.Repositories, []string{"acme/*", "cpave3/legato"}) {
		t.Errorf("repositories = %v", advert.Repositories)
	}

	// The main's list (Settings › Workers) carries it too.
	workers, err := main.Workers.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(workers) != 1 || workers[0].Advert == nil || !slices.Equal(workers[0].Advert.Skills, []string{"pr", "tdd"}) {
		t.Fatalf("the main lists %+v", workers)
	}
}

func TestAMainRefreshesTheAdvertWhenItConnects(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	skills := []string{"tdd"}
	sources := advertSources()
	sources.Skills = func(context.Context) ([]string, error) { return skills, nil }
	worker := StartWorker(t, WorkerOptions{Wire: func(w *Worker) { w.Handoffs.SetAdvertSources(sources) }})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	Pair(t, main, worker)

	skills = []string{"tdd", "review"}
	if err := main.Connections.SyncWorkers(ctx); err != nil {
		t.Fatal(err)
	}
	workers, err := main.Workers.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(workers) != 1 || workers[0].Advert == nil || !slices.Equal(workers[0].Advert.Skills, []string{"review", "tdd"}) {
		t.Fatalf("after a sync the main lists %+v", workers[0].Advert)
	}
}

func TestTheAdvertIsOnlyForAPairedMain(t *testing.T) {
	t.Parallel()
	worker := StartWorker(t, WorkerOptions{Wire: func(w *Worker) { w.Handoffs.SetAdvertSources(advertSources()) }})

	// A stranger on the network reads the features and nothing more.
	resp := worker.Do(http.MethodGet, "/api/meta", "", "")
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var meta map[string]any
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	if _, ok := meta["handoff_features"]; !ok {
		t.Errorf("/api/meta has no handoff_features: %s", raw)
	}
	for _, private := range []string{"burnlite", "acme/*", "cpave3/legato", "tdd"} {
		if strings.Contains(string(raw), private) {
			t.Errorf("/api/meta leaks %q: %s", private, raw)
		}
	}

	// The capabilities route takes a paired main's token, not none and not
	// the web token.
	if resp := worker.Do(http.MethodGet, service.HandoffCapabilitiesPath, "", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a token: %d", resp.StatusCode)
	}
	if resp := worker.Do(http.MethodGet, service.HandoffCapabilitiesPath, worker.WebToken(), ""); resp.StatusCode != http.StatusForbidden {
		t.Errorf("with the web token: %d", resp.StatusCode)
	}
}

func TestAWorkerWithoutTheAdvertStillPairs(t *testing.T) {
	t.Parallel()
	// An older worker has no capabilities route: the main pairs and keeps
	// no advert.
	worker := StartWorker(t, WorkerOptions{Handler: func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == service.HandoffCapabilitiesPath {
				http.NotFound(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	if paired := Pair(t, main, worker); paired.Advert != nil {
		t.Fatalf("advert %+v from a worker that has none", paired.Advert)
	}
}

func TestAWorkerThatStopsAdvertisingLosesItsAdvert(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var old atomic.Bool
	worker := StartWorker(t, WorkerOptions{Handler: func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if old.Load() && r.URL.Path == service.HandoffCapabilitiesPath {
				http.NotFound(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	if paired := Pair(t, main, worker); paired.Advert == nil {
		t.Fatal("no advert at pairing")
	}

	// Downgraded to a build without the route: what it said before is no
	// longer true.
	old.Store(true)
	if err := main.Connections.SyncWorkers(ctx); err != nil {
		t.Fatal(err)
	}
	workers, err := main.Workers.List(ctx)
	if err != nil || len(workers) != 1 || workers[0].Advert != nil || workers[0].AdvertAt != nil {
		t.Fatalf("after the downgrade the main lists %+v, %v", workers, err)
	}
}

func TestAWorkerWithoutTheSandboxPairsButCannotTakeHandoffs(t *testing.T) {
	t.Parallel()
	worker := StartWorker(t, WorkerOptions{NoSandbox: true})
	main := NewMain(t, MainOptions{Clock: worker.Clock})

	paired := Pair(t, main, worker)

	if !strings.Contains(paired.CannotTakeHandoffs, "sandbox") || !strings.Contains(paired.CannotTakeHandoffs, "bubblewrap") {
		t.Fatalf("cannot_take_handoffs = %q", paired.CannotTakeHandoffs)
	}
	workers, err := main.Workers.List(context.Background())
	if err != nil || len(workers) != 1 || workers[0].CannotTakeHandoffs != paired.CannotTakeHandoffs {
		t.Fatalf("listed %+v, %v", workers, err)
	}
}

func TestAWorkerWhoseBoardHasNoColumnsCannotTakeHandoffs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker := StartWorker(t, WorkerOptions{})
	columns, err := worker.Store.ListColumnMappings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range columns {
		if err := worker.Store.DeleteColumnMapping(ctx, c.ID); err != nil {
			t.Fatal(err)
		}
	}
	main := NewMain(t, MainOptions{Clock: worker.Clock})

	paired := Pair(t, main, worker)

	if !strings.Contains(paired.CannotTakeHandoffs, "no columns") {
		t.Fatalf("cannot_take_handoffs = %q", paired.CannotTakeHandoffs)
	}
}

func TestAWorkerThatCanTakeHandoffsIsNotMarked(t *testing.T) {
	t.Parallel()
	worker := StartWorker(t, WorkerOptions{})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	if paired := Pair(t, main, worker); paired.CannotTakeHandoffs != "" {
		t.Fatalf("cannot_take_handoffs = %q", paired.CannotTakeHandoffs)
	}
}

func TestAHandoffToARepositoryTheWorkerCannotCloneIsRefusedBeforeSending(t *testing.T) {
	t.Parallel()
	sources := advertSources()
	sources.Repositories = func() []string { return []string{"acme/*"} }
	worker := StartWorker(t, WorkerOptions{Name: "legato-1", Wire: func(w *Worker) { w.Handoffs.SetAdvertSources(sources) }})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	paired := Pair(t, main, worker)
	taskID, _ := localTask(t, main, "Fix it", "", "")

	_, err := handOff(t, main, paired.InstanceID, taskID, func(r *service.TaskHandoffRequest) { r.Repo = "other/thing" })
	if !errors.Is(err, service.ErrWorkerRefused) || !strings.Contains(err.Error(), "legato-1 can't clone other/thing") {
		t.Fatalf("handing off a repository the worker can't clone: %v", err)
	}
	stillHome(t, main, worker, taskID)

	if _, err := handOff(t, main, paired.InstanceID, taskID); err != nil {
		t.Fatalf("acme/widget: %v", err)
	}
}

func TestAWorkerThatCannotListItsRepositoriesIsNotSecondGuessed(t *testing.T) {
	t.Parallel()
	worker := StartWorker(t, WorkerOptions{})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	paired := Pair(t, main, worker)
	if paired.Advert == nil || paired.Advert.Repositories != nil {
		t.Fatalf("advert %+v; want repositories null", paired.Advert)
	}
	taskID, _ := localTask(t, main, "Fix it", "", "")
	if _, err := handOff(t, main, paired.InstanceID, taskID); err != nil {
		t.Fatal(err)
	}
}

func TestTheCredentialBrokerListsWhatItsGitHubCredentialsCanClone(t *testing.T) {
	t.Parallel()
	worker := StartWorker(t, WorkerOptions{GitHubRepositories: []string{"acme/*", "cpave3/legato"}})
	if got := worker.Credentials.GitHubRepositories(); !slices.Equal(got, []string{"acme/*", "cpave3/legato"}) {
		t.Fatalf("repositories %v", got)
	}
	if got := StartWorker(t, WorkerOptions{}).Credentials.GitHubRepositories(); got == nil || len(got) != 0 {
		t.Fatalf("without a credential: %#v, want an empty list", got)
	}
}

// A worker given a repository after pairing takes it at once: the main
// reads the advert again before it decides, with no connection to refresh it.
func TestAHandoffReadsTheWorkersAdvertAfresh(t *testing.T) {
	t.Parallel()
	var repos atomic.Value
	repos.Store([]string{"acme/*"})
	sources := advertSources()
	sources.Repositories = func() []string { return repos.Load().([]string) }
	worker := StartWorker(t, WorkerOptions{Wire: func(w *Worker) { w.Handoffs.SetAdvertSources(sources) }})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	paired := Pair(t, main, worker)
	taskID, _ := localTask(t, main, "Fix it", "", "")

	repos.Store([]string{"acme/*", "other/thing"})
	if _, err := handOff(t, main, paired.InstanceID, taskID, func(r *service.TaskHandoffRequest) { r.Repo = "other/thing" }); err != nil {
		t.Fatalf("a repository the worker lists since pairing: %v", err)
	}
}

// The brief asks the agent to record its decisions with add_task_note, one
// of Legato's MCP tools: a worker that gives its agents none refuses.
func TestAWorkerWithoutTheMCPToolsRefusesAHandoff(t *testing.T) {
	t.Parallel()
	sources := advertSources()
	sources.Repositories = nil
	sources.MCPTools = func() bool { return false }
	worker := StartWorker(t, WorkerOptions{Name: "legato-1", Wire: func(w *Worker) { w.Handoffs.SetAdvertSources(sources) }})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	paired := Pair(t, main, worker)
	if !strings.Contains(paired.CannotTakeHandoffs, "agents.mcp.enabled") {
		t.Errorf("cannot_take_handoffs = %q", paired.CannotTakeHandoffs)
	}
	taskID, _ := localTask(t, main, "Fix it", "", "")

	_, err := handOff(t, main, paired.InstanceID, taskID)
	if !errors.Is(err, service.ErrWorkerRefused) || !strings.Contains(err.Error(), "turn on agents.mcp.enabled on legato-1") {
		t.Fatalf("handing off to a worker without the MCP tools: %v", err)
	}
	stillHome(t, main, worker, taskID)
}

// The worker refuses for itself, whatever the main knows: a main with no
// advert of it (an older one) still gets 422 no_mcp_tools, and nothing is made.
func TestAWorkerWithoutTheMCPToolsRefusesTheCallItself(t *testing.T) {
	t.Parallel()
	sources := advertSources()
	sources.Repositories = nil
	sources.MCPTools = func() bool { return false }
	worker := StartWorker(t, WorkerOptions{Wire: func(w *Worker) { w.Handoffs.SetAdvertSources(sources) }})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	paired := Pair(t, main, worker)
	body, _ := json.Marshal(service.HandoffCall{HandoffID: "ho-1", MainTaskID: "T-1", Title: "Fix it", Notes: []service.HandoffCallNote{},
		Repo: "acme/widget", Purpose: service.HandoffMakeChange, Kind: service.HandoffNewBranch, Branch: "legato/t-1", AgentKind: "claude-code"})
	resp := worker.Do(http.MethodPost, service.HandoffCallPath, mainToken(t, main, paired.InstanceID), string(body))
	var refused struct{ Error, Message string }
	_ = json.NewDecoder(resp.Body).Decode(&refused)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity || refused.Error != "no_mcp_tools" {
		t.Fatalf("%d %+v", resp.StatusCode, refused)
	}
	if cards := workerCards(t, worker); len(cards) != 0 {
		t.Fatalf("the worker made %+v", cards)
	}
}

// A worker's review passes are public in /api/meta, its skill names are
// not: only a paired main reads them, in the advert, for the Hand off form.
func TestAWorkersReviewSkillsAreOnlyForAPairedMain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker := StartWorker(t, WorkerOptions{GitHubRepositories: []string{"acme/*"}, ReviewPasses: &ReviewPassOptions{}})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	paired := Pair(t, main, worker)

	resp := worker.Do(http.MethodGet, "/api/meta", "", "")
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(raw), `"review_passes"`) || strings.Contains(string(raw), `"skills":["`) {
		t.Fatalf("/api/meta: %s; want review passes without skill names", raw)
	}

	got, err := main.Handoffs.WorkerReviewPasses(ctx, paired.InstanceID)
	if err != nil || got == nil || !slices.Contains(got.Skills, "3-tier-review") {
		t.Fatalf("the main reads %+v, %v; want the skills from the advert", got, err)
	}
}
