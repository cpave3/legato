package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

// knowledgeWriteFixture is a workflow service with knowledge.write over a
// real knowledge base in a temporary vault, and an agent.run step whose
// file outputs a write's body_path can name. Card AG-1's code context is
// the repository o/r; AG-2 has none.
type knowledgeWriteFixture struct {
	k         *knowledgeFixture
	write     *KnowledgeWriteExecutor
	workflows *WorkflowService
	// workDir is the agent.run step's working directory.
	workDir string
	// told are the tasks each write was told of, in order.
	told []string
	// failAfter is how many of the next attempts fail after the real Start
	// has run, as an attempt whose write landed and which then failed.
	failAfter int
}

// failingAfterWrite is knowledge.write as an attempt that wrote and then
// failed: it calls the real Start, then returns an error.
type failingAfterWrite struct{ f *knowledgeWriteFixture }

func (e failingAfterWrite) Type() string { return e.f.write.Type() }
func (e failingAfterWrite) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	result, err := e.f.write.Start(ctx, step)
	if err == nil && e.f.failAfter > 0 {
		e.f.failAfter--
		return WorkflowExecutionResult{}, errors.New("the process died after the write")
	}
	return result, err
}
func (e failingAfterWrite) Cancel(ctx context.Context, attempt store.WorkflowStepAttempt) error {
	return e.f.write.Cancel(ctx, attempt)
}

func newKnowledgeWriteFixture(t *testing.T) *knowledgeWriteFixture {
	t.Helper()
	k := newKnowledgeFixture(t)
	ctx := context.Background()
	createTask(t, k.db, "AG-1")
	createTask(t, k.db, "AG-2")
	if err := k.db.SetCodeContext(ctx, "AG-1", &store.CodeContext{Repo: "o/r"}); err != nil {
		t.Fatal(err)
	}
	f := &knowledgeWriteFixture{k: k, write: NewKnowledgeWriteExecutor(k.svc, k.db), workDir: t.TempDir()}
	f.write.SetChanged(func(task string) { f.told = append(f.told, task) })
	writer := &fakeWorkflowExecutor{typeName: "agent.run", result: WorkflowExecutionResult{Status: "waiting_agent", WorkingDir: f.workDir}}
	f.workflows = NewWorkflowServiceWithOutputs(k.db, []WorkflowExecutor{writer, failingAfterWrite{f}, NewKnowledgeReadExecutor(k.svc)}, t.TempDir())
	return f
}

// run starts a workflow of the given steps for a card, and returns the run
// as it stands.
func (f *knowledgeWriteFixture) run(t *testing.T, card, steps string) *store.WorkflowRunView {
	t.Helper()
	def, err := workflowengine.Parse("notes.yaml", []byte("schema_version: 2\nname: notes\ntitle: Notes\ninputs:\n  task: {type: task}\nsteps:\n"+steps))
	if err != nil {
		t.Fatal(err)
	}
	view, err := f.workflows.Start(context.Background(), def, map[string]string{"task": card})
	if err != nil {
		t.Fatal(err)
	}
	return f.show(t, view.Run.ID)
}

func (f *knowledgeWriteFixture) show(t *testing.T, runID string) *store.WorkflowRunView {
	t.Helper()
	view, err := f.workflows.Show(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

// writeStep is a knowledge.write step with id write and the with given.
func writeStep(with string) string {
	return "  - id: write\n    title: Write\n    type: knowledge.write\n    with: " + with + "\n"
}

// page reads a page from the vault through the knowledge service.
func (f *knowledgeWriteFixture) page(t *testing.T, path string) KnowledgePageView {
	t.Helper()
	page, err := f.k.svc.Read(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

// writes are the rows knowledge_writes holds for a card.
func (f *knowledgeWriteFixture) writes(t *testing.T, card string) []store.KnowledgeWrite {
	t.Helper()
	rows, err := f.k.db.ListKnowledgeWritesByTask(context.Background(), card)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func wantSucceeded(t *testing.T, view *store.WorkflowRunView, path string) map[string]any {
	t.Helper()
	if step := stepOf(t, view, path); step.Status != "succeeded" {
		t.Fatalf("step %s = %s %q: %s", path, step.Status, step.ErrorCode, step.Error)
	}
	return stepOutputs(t, view, path)
}

// legatoBlock is a page's legato.created_by or legato.updated_by block.
func legatoBlock(t *testing.T, page KnowledgePageView, block string) map[string]any {
	t.Helper()
	legato, _ := page.Frontmatter["legato"].(map[string]any)
	by, ok := legato[block].(map[string]any)
	if !ok {
		t.Fatalf("frontmatter %v has no legato.%s", page.Frontmatter, block)
	}
	return by
}

func TestKnowledgeWriteCreatesAPageUnderTheRunsRepositoryNamingTheRunAndStep(t *testing.T) {
	t.Parallel()
	f := newKnowledgeWriteFixture(t)
	view := f.run(t, "AG-1", writeStep(`{title: Deploys, body: "Roll forward.", tags: [ops]}`))
	outputs := wantSucceeded(t, view, "write")
	page := f.page(t, "o/r/Deploys")
	want := map[string]any{"path": "o/r/Deploys.md", "version": page.Version, "url": "obsidian://open?vault=My%20Vault&file=o%2Fr%2FDeploys"}
	for key, value := range want {
		if outputs[key] != value {
			t.Errorf("outputs[%s] = %v, want %v", key, outputs[key], value)
		}
	}
	if page.Body != "Roll forward.\n" || len(page.Tags) != 1 || page.Tags[0] != "ops" {
		t.Fatalf("page = %+v", page)
	}
	created := legatoBlock(t, page, "created_by")
	for key, value := range map[string]any{"instance": "inst-1", "run": view.Run.ID, "step": "write", "task": "AG-1", "repo": "o/r"} {
		if created[key] != value {
			t.Errorf("created_by.%s = %v, want %v", key, created[key], value)
		}
	}
	rows := f.writes(t, "AG-1")
	if len(rows) != 1 || rows[0].Kind != "create" || rows[0].RunID != view.Run.ID || rows[0].StepID != "write" || rows[0].Repo != "o/r" {
		t.Fatalf("writes = %+v", rows)
	}
	if len(f.told) != 1 || f.told[0] != "AG-1" {
		t.Fatalf("told = %v, want AG-1 once", f.told)
	}
}

// With no folder, a page goes under the run's repository, else general/;
// a path gives the folder, and a bare name in one takes the same default.
func TestKnowledgeWriteCreatesUnderTheDefaultFolderOrThePathsOwn(t *testing.T) {
	t.Parallel()
	f := newKnowledgeWriteFixture(t)
	if err := f.k.db.SetCodeContext(context.Background(), "AG-2", &store.CodeContext{Repo: "https://github.com/acme/web.git"}); err != nil {
		t.Fatal(err)
	}
	createTask(t, f.k.db, "AG-3")
	if err := f.k.db.SetCodeContext(context.Background(), "AG-3", &store.CodeContext{Repo: "github.com/acme/api"}); err != nil {
		t.Fatal(err)
	}
	createTask(t, f.k.db, "AG-4")
	for _, c := range []struct{ card, with, want string }{
		{"AG-1", `{path: ops/runbooks/Deploys.md, body: x}`, "ops/runbooks/Deploys.md"},
		{"AG-1", `{path: notes, body: x}`, "o/r/notes.md"},
		{"AG-1", `{title: Rollback, folder: ops, body: x}`, "ops/Rollback.md"},
		{"AG-2", `{title: Web, body: x}`, "acme/web/Web.md"},
		{"AG-3", `{title: API, body: x}`, "acme/api/API.md"},
		{"AG-4", `{title: Loose, body: x}`, "general/Loose.md"},
	} {
		view := f.run(t, c.card, writeStep(c.with))
		if outputs := wantSucceeded(t, view, "write"); outputs["path"] != c.want {
			t.Errorf("%s %s: path = %v, want %s", c.card, c.with, outputs["path"], c.want)
		}
	}
	if repo := legatoBlock(t, f.page(t, "acme/api/API"), "created_by")["repo"]; repo != "acme/api" {
		t.Errorf("repo = %v, want acme/api", repo)
	}
	if by := legatoBlock(t, f.page(t, "general/Loose"), "created_by"); by["repo"] != nil || by["task"] != "AG-4" {
		t.Errorf("created_by = %v", by)
	}
}

// A retried create whose first attempt wrote the page succeeds with it,
// and writes nothing more; through Retry, and by starting it twice.
func TestARetriedKnowledgeCreateSucceedsWithItsOwnPage(t *testing.T) {
	t.Parallel()
	f := newKnowledgeWriteFixture(t)
	f.failAfter = 1
	view := f.run(t, "AG-1", writeStep(`{title: Deploys, body: "Roll forward.\r\n\n"}`))
	if step := stepOf(t, view, "write"); step.Status != "failed" {
		t.Fatalf("first attempt = %s", step.Status)
	}
	page := f.page(t, "o/r/Deploys")
	view, err := f.workflows.Retry(context.Background(), view.Run.ID, "write", false)
	if err != nil {
		t.Fatal(err)
	}
	outputs := wantSucceeded(t, view, "write")
	if outputs["path"] != "o/r/Deploys.md" || outputs["version"] != page.Version || outputs["url"] != "obsidian://open?vault=My%20Vault&file=o%2Fr%2FDeploys" {
		t.Fatalf("outputs = %v, page %s", outputs, page.Version)
	}
	if rows := f.writes(t, "AG-1"); len(rows) != 1 || len(f.told) != 1 {
		t.Fatalf("writes = %+v, told %v, want the first attempt's alone", rows, f.told)
	}

	step := ResolvedWorkflowStep{RunID: "wr-twice", StepID: "notes", RelatedTaskID: "AG-1", With: map[string]any{"title": "Twice", "body": "Once."}}
	first, err := f.write.Start(context.Background(), step)
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.write.Start(context.Background(), step)
	if err != nil || second.Outputs["version"] != first.Outputs["version"] || second.Outputs["path"] != "o/r/Twice.md" {
		t.Fatalf("second = %+v, %v; first %+v", second, err, first)
	}
}

// Another body, or another step, at a page that exists is page_exists.
func TestAKnowledgeCreateOfAnotherWriteStillFailsPageExists(t *testing.T) {
	t.Parallel()
	f := newKnowledgeWriteFixture(t)
	step := ResolvedWorkflowStep{RunID: "wr-1", StepID: "notes", RelatedTaskID: "AG-1", With: map[string]any{"title": "Deploys", "body": "Roll forward."}}
	if _, err := f.write.Start(context.Background(), step); err != nil {
		t.Fatal(err)
	}
	other := step
	other.With = map[string]any{"title": "Deploys", "body": "Roll back."}
	elsewhere := step
	elsewhere.StepID = "again"
	for _, s := range []ResolvedWorkflowStep{other, elsewhere} {
		_, err := f.write.Start(context.Background(), s)
		var stepErr *WorkflowStepError
		if !errors.As(err, &stepErr) || stepErr.Code != KnowledgePageExists {
			t.Errorf("%s %v: err = %v, want page_exists", s.StepID, s.With["body"], err)
		}
	}
}

// seed is a page an agent created, under general/.
func (f *knowledgeWriteFixture) seed(t *testing.T, title, body string, tags ...string) WrittenPage {
	t.Helper()
	written, err := f.k.svc.Create(context.Background(), agentActor, CreatePage{Title: title, Body: body, Tags: tags})
	if err != nil {
		t.Fatal(err)
	}
	return written
}

// fileOf is a page's whole file in the vault.
func (f *knowledgeWriteFixture) fileOf(t *testing.T, pagePath string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.k.vault, filepath.FromSlash(pagePath)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestKnowledgeWriteAppendsASectionMarkedWithItsRunAndStep(t *testing.T) {
	t.Parallel()
	f := newKnowledgeWriteFixture(t)
	f.seed(t, "Log", "Started.")
	view := f.run(t, "AG-1", writeStep(`{mode: append, path: general/log, body: "Deployed v2."}`))
	outputs := wantSucceeded(t, view, "write")
	page := f.page(t, "general/Log")
	if outputs["path"] != "general/Log.md" || outputs["version"] != page.Version || outputs["url"] != "obsidian://open?vault=My%20Vault&file=general%2FLog" {
		t.Fatalf("outputs = %v", outputs)
	}
	want := "Started.\n\n## 2026-12-05 14:03 · " + view.Run.ID + " <!-- legato:run=" + view.Run.ID + " step=write -->\n\nDeployed v2.\n"
	if page.Body != want {
		t.Fatalf("body:\n%q\nwant:\n%q", page.Body, want)
	}
	if by := legatoBlock(t, page, "updated_by"); by["run"] != view.Run.ID || by["step"] != "write" || by["task"] != "AG-1" {
		t.Fatalf("updated_by = %v", by)
	}
	if rows := f.writes(t, "AG-1"); len(rows) != 1 || rows[0].Kind != "append" || rows[0].RunID != view.Run.ID || rows[0].StepID != "write" {
		t.Fatalf("writes = %+v", rows)
	}
}

// A retried append whose first attempt landed appends nothing more, even
// when its body has headings of its own and another section followed it;
// another step's append does append.
func TestARetriedKnowledgeAppendAppendsOnce(t *testing.T) {
	t.Parallel()
	f := newKnowledgeWriteFixture(t)
	f.seed(t, "Log", "Started.")
	f.failAfter = 1
	view := f.run(t, "AG-1", writeStep(`{mode: append, path: general/Log, body: "Deployed.\n\n## Notes\n\nNone."}`))
	if step := stepOf(t, view, "write"); step.Status != "failed" {
		t.Fatalf("first attempt = %s", step.Status)
	}
	if _, err := f.k.svc.Append(context.Background(), agentActor, AppendPage{Path: "general/Log", Text: "Someone else."}); err != nil {
		t.Fatal(err)
	}
	before := f.fileOf(t, "general/Log.md")
	view, err := f.workflows.Retry(context.Background(), view.Run.ID, "write", false)
	if err != nil {
		t.Fatal(err)
	}
	outputs := wantSucceeded(t, view, "write")
	if after := f.fileOf(t, "general/Log.md"); after != before {
		t.Fatalf("the retry appended again:\n%s", after)
	}
	if outputs["version"] != f.page(t, "general/Log").Version {
		t.Fatalf("outputs = %v", outputs)
	}

	step := ResolvedWorkflowStep{RunID: "wr-twice", StepID: "log", RelatedTaskID: "AG-1", With: map[string]any{"mode": "append", "path": "general/Log", "body": "Twice?"}}
	for range 2 {
		if _, err := f.write.Start(context.Background(), step); err != nil {
			t.Fatal(err)
		}
	}
	step.StepID = "log-again"
	if _, err := f.write.Start(context.Background(), step); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(f.page(t, "general/Log").Body, "Twice?"); n != 2 {
		t.Fatalf("Twice? appears %d times, want once per step", n)
	}
}

func TestKnowledgeAppendToAMissingPageIsPageNotFound(t *testing.T) {
	t.Parallel()
	f := newKnowledgeWriteFixture(t)
	view := f.run(t, "AG-1", writeStep(`{mode: append, path: general/Nothing, body: x}`))
	wantStepFailed(t, view, "write", KnowledgePageNotFound)
}

// A replace rewrites the body at the version read, keeps the tags unless
// given, and is recorded as replace.
func TestKnowledgeWriteReplacesTheBodyAtTheVersionRead(t *testing.T) {
	t.Parallel()
	f := newKnowledgeWriteFixture(t)
	seeded := f.seed(t, "Runbook", "Old.", "ops")
	view := f.run(t, "AG-1", `  - id: read
    title: Read
    type: knowledge.read
    with: {path: general/Runbook}
`+writeStep(`{mode: replace, path: general/Runbook, version: "${{ steps.read.outputs.version }}", body: "New."}`))
	outputs := wantSucceeded(t, view, "write")
	page := f.page(t, "general/Runbook")
	if page.Body != "New.\n" || len(page.Tags) != 1 || page.Tags[0] != "ops" || outputs["version"] != page.Version || page.Version == seeded.Version {
		t.Fatalf("page = %+v, outputs %v", page, outputs)
	}
	if by := legatoBlock(t, page, "updated_by"); by["run"] != view.Run.ID || by["step"] != "write" {
		t.Fatalf("updated_by = %v", by)
	}
	if rows := f.writes(t, "AG-1"); len(rows) != 1 || rows[0].Kind != "replace" || rows[0].HashBefore != seeded.Version {
		t.Fatalf("writes = %+v", rows)
	}
}

// A retried replace whose first attempt wrote succeeds with the page; a
// different body over a page that moved on is still version_conflict.
func TestARetriedKnowledgeReplaceSucceedsWithItsOwnWrite(t *testing.T) {
	t.Parallel()
	f := newKnowledgeWriteFixture(t)
	seeded := f.seed(t, "Runbook", "Old.", "ops")
	f.failAfter = 1
	view := f.run(t, "AG-1", writeStep(`{mode: replace, path: general/Runbook, version: "`+seeded.Version+`", body: "New.", tags: [ops, runbook]}`))
	if step := stepOf(t, view, "write"); step.Status != "failed" {
		t.Fatalf("first attempt = %s", step.Status)
	}
	view, err := f.workflows.Retry(context.Background(), view.Run.ID, "write", false)
	if err != nil {
		t.Fatal(err)
	}
	outputs := wantSucceeded(t, view, "write")
	page := f.page(t, "general/Runbook")
	if outputs["version"] != page.Version || len(page.Tags) != 2 {
		t.Fatalf("outputs = %v, page %+v", outputs, page)
	}
	if rows := f.writes(t, "AG-1"); len(rows) != 1 {
		t.Fatalf("writes = %+v", rows)
	}

	step := ResolvedWorkflowStep{RunID: "wr-2", StepID: "write", RelatedTaskID: "AG-1", With: map[string]any{"mode": "replace", "path": "general/Runbook", "version": seeded.Version, "body": "Newer."}}
	_, err = f.write.Start(context.Background(), step)
	var stepErr *WorkflowStepError
	if !errors.As(err, &stepErr) || stepErr.Code != KnowledgeVersionConflict {
		t.Fatalf("err = %v, want version_conflict", err)
	}
}

// Inputs that do not fit the mode fail invalid_input naming the input,
// before the knowledge base is asked.
func TestKnowledgeWriteRefusesInputsThatDoNotFitItsMode(t *testing.T) {
	t.Parallel()
	f := newKnowledgeWriteFixture(t)
	for with, input := range map[string]string{
		`{title: A}`:                                        "body",
		`{title: A, body: ""}`:                              "body",
		`{body: x}`:                                         "title or path",
		`{path: a/B, folder: c, body: x}`:                   "folder",
		`{title: A, version: "sha256:a", body: x}`:          "version",
		`{mode: append, body: x}`:                           "path",
		`{mode: append, path: a/B, tags: [x], body: x}`:     "tags",
		`{mode: append, path: a/B, title: A, body: x}`:      "title",
		`{mode: replace, path: a/B, folder: c, body: x}`:    "folder",
		`{mode: replace, path: a/B, body: x}`:               "version",
		`{mode: append, path: a/B, version: v, body: x}`:    "version",
		`{mode: "${{ workflow.inputs.task.id }}", body: x}`: "mode",
	} {
		view := f.run(t, "AG-1", writeStep(with))
		wantStepFailed(t, view, "write", KnowledgeInvalidInput)
		if msg := stepOf(t, view, "write").Error; !strings.Contains(msg, "with "+input) {
			t.Errorf("%s: %q does not name %s", with, msg, input)
		}
	}
	if rows := f.writes(t, "AG-1"); len(rows) != 0 {
		t.Fatalf("writes = %+v", rows)
	}
}

// bodyRun is a run whose agent step leaves a file output, then a write
// whose with names it as body_path (or names path itself when given).
func (f *knowledgeWriteFixture) bodyRun(t *testing.T, content []byte, bodyPath string) *store.WorkflowRunView {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.workDir, "notes.md"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	if bodyPath == "" {
		bodyPath = "${{ steps.notes.outputs.notes.path }}"
	}
	view := f.run(t, "AG-1", `  - id: notes
    title: Take notes
    type: agent.run
    with: {prompt: notes}
    outputs:
      notes: {type: file, path: notes.md}
`+writeStep(`{title: Notes, body_path: "`+bodyPath+`"}`))
	// The write starts when the notes complete; how it ends is on the run.
	_, _ = f.workflows.Complete(context.Background(), view.Run.ID, "notes", view.Attempts[0].ID, nil, map[string]string{"notes": "notes.md"})
	return f.show(t, view.Run.ID)
}

func TestKnowledgeWriteTakesItsBodyFromARunsFileOutput(t *testing.T) {
	t.Parallel()
	f := newKnowledgeWriteFixture(t)
	view := f.bodyRun(t, []byte("# Notes\n\nFrom a file.\n"), "")
	wantSucceeded(t, view, "write")
	if page := f.page(t, "o/r/Notes"); page.Body != "# Notes\n\nFrom a file.\n" {
		t.Fatalf("body = %q", page.Body)
	}
}

// A path in an agent's checkout, even a link there to a file only the host
// may read, is refused before anything is read.
func TestKnowledgeWriteRefusesABodyPathThatIsNotAFileOutput(t *testing.T) {
	t.Parallel()
	f := newKnowledgeWriteFixture(t)
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("SENTINEL\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.workDir, "linked.md")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	for _, bodyPath := range []string{link, filepath.Join(f.workDir, "notes.md")} {
		view := f.bodyRun(t, []byte("x\n"), bodyPath)
		wantStepFailed(t, view, "write", KnowledgeInvalidInput)
		if msg := stepOf(t, view, "write").Error; !strings.Contains(msg, "body_path") {
			t.Errorf("error = %q", msg)
		}
	}
	if _, err := f.k.svc.Read(context.Background(), "o/r/Notes"); err == nil {
		t.Fatal("a page was written from the agent's path")
	}
}

func TestKnowledgeWriteRefusesABodyFileOverThePageLimit(t *testing.T) {
	t.Parallel()
	f := newKnowledgeWriteFixture(t)
	view := f.bodyRun(t, []byte(strings.Repeat("a", knowledgeMaxBytes+1)), "")
	wantStepFailed(t, view, "write", KnowledgePageTooLarge)
}

// With no knowledge base the step fails knowledge_off, which if: and
// on_failure act on; other failures keep the knowledge base's code.
func TestKnowledgeWriteFailuresAreTypedForTheWorkflow(t *testing.T) {
	t.Parallel()
	off := NewKnowledgeService(storetest.New(t), &knowledgeSettings{cfg: config.KnowledgeConfig{}}, KnowledgeOptions{DataDir: t.TempDir()})
	steps := `  - id: write
    title: Write
    type: knowledge.write
    on_failure: continue
    with: {title: Deploys, body: x}
  - id: after
    title: Only when off
    type: knowledge.write
    if: {field: steps.write.outputs.error_code, equals: knowledge_off}
    on_failure: continue
    with: {title: Again, body: x}
`
	for name, k := range map[string]KnowledgeWriter{"unconfigured": off, "not given": nil} {
		f := newKnowledgeWriteFixture(t)
		f.write = NewKnowledgeWriteExecutor(k, f.k.db)
		view := f.run(t, "AG-1", steps)
		for _, path := range []string{"write", "after"} {
			if step := stepOf(t, view, path); step.Status != "failed" || step.ErrorCode != KnowledgeOff {
				t.Errorf("%s: %s = %s %q: %s", name, path, step.Status, step.ErrorCode, step.Error)
			}
		}
		if view.Run.Status != "succeeded" {
			t.Errorf("%s: run = %s", name, view.Run.Status)
		}
	}
	f := newKnowledgeWriteFixture(t)
	view := f.run(t, "AG-1", writeStep(`{title: "a:b", body: x}`))
	wantStepFailed(t, view, "write", KnowledgeInvalidPath)
	view = f.run(t, "AG-1", writeStep(`{title: Front, body: "---\ntags: [x]\n---\nbody"}`))
	wantStepFailed(t, view, "write", KnowledgeBodyHasFrontmatter)
}
