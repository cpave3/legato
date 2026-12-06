package service

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

// fakeKnowledge is a knowledge base of a few pages, found by their exact
// path, and searches that list every page in order, up to the limit. It
// records each search it is asked.
type fakeKnowledge struct {
	pages []KnowledgePageView
	// readErr and searchErr, when set, are how every read or search fails.
	readErr, searchErr error

	mu       sync.Mutex
	searches []SearchQuery
}

func (k *fakeKnowledge) Read(_ context.Context, path string) (KnowledgePageView, error) {
	if k.readErr != nil {
		return KnowledgePageView{}, k.readErr
	}
	for _, page := range k.pages {
		if page.Path == path || page.Path == path+".md" {
			return page, nil
		}
	}
	return KnowledgePageView{}, &KnowledgeError{Code: KnowledgePageNotFound, Message: "no page at that path", Path: path}
}

func (k *fakeKnowledge) Search(_ context.Context, q SearchQuery) ([]SearchResult, error) {
	k.mu.Lock()
	k.searches = append(k.searches, q)
	k.mu.Unlock()
	if k.searchErr != nil {
		return nil, k.searchErr
	}
	var results []SearchResult
	for _, page := range k.pages {
		if len(results) == q.Limit {
			break
		}
		results = append(results, SearchResult{Path: page.Path, Title: page.Title, Tags: page.Tags, Snippet: "…", Updated: "2026-12-05T14:03:00Z", Version: page.Version})
	}
	return results, nil
}

func (k *fakeKnowledge) asked() []SearchQuery {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]SearchQuery(nil), k.searches...)
}

var deploysPage = KnowledgePageView{Path: "ops/Deploys.md", Title: "Deploys", Tags: []string{"ops", "runbook"}, Version: "sha256:abc", Body: "# Deploys\n\nRoll forward.\n"}

// knowledgeRun starts a workflow of the given steps on a service with the
// knowledge steps over k, and returns the run as it stands.
func knowledgeRun(t *testing.T, k KnowledgeReader, steps string) *store.WorkflowRunView {
	t.Helper()
	return knowledgeRunWith(t, k, nil, steps)
}

// knowledgeRunWith is knowledgeRun with string inputs, each declared.
func knowledgeRunWith(t *testing.T, k KnowledgeReader, inputs map[string]string, steps string) *store.WorkflowRunView {
	t.Helper()
	db := storetest.New(t)
	workflows := NewWorkflowService(db, []WorkflowExecutor{NewKnowledgeReadExecutor(k), NewKnowledgeSearchExecutor(k)})
	declared := ""
	if len(inputs) > 0 {
		declared = "inputs:\n"
		for name := range inputs {
			declared += "  " + name + ": {type: string}\n"
		}
	}
	def, err := workflowengine.Parse("knowledge.yaml", []byte("schema_version: 2\nname: knowledge\ntitle: Knowledge\n"+declared+"steps:\n"+steps))
	if err != nil {
		t.Fatal(err)
	}
	view, err := workflows.Start(context.Background(), def, inputs)
	if err != nil {
		t.Fatal(err)
	}
	after, err := workflows.Show(context.Background(), view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	return after
}

func wantStepFailed(t *testing.T, view *store.WorkflowRunView, path, code string) {
	t.Helper()
	if step := stepOf(t, view, path); step.Status != "failed" || step.ErrorCode != code {
		t.Fatalf("step %s = %s %q: %s, want failed %s", path, step.Status, step.ErrorCode, step.Error, code)
	}
}

func TestKnowledgeReadGivesThePageToALaterStep(t *testing.T) {
	t.Parallel()
	k := &fakeKnowledge{pages: []KnowledgePageView{deploysPage}}
	view := knowledgeRun(t, k, `  - id: page
    title: Read the runbook
    type: knowledge.read
    with: {path: ops/Deploys}
  - id: related
    title: Find related pages
    type: knowledge.search
    with: {query: "${{ steps.page.outputs.title }}", tags: "${{ steps.page.outputs.tags }}"}
`)
	if step := stepOf(t, view, "page"); step.Status != "succeeded" {
		t.Fatalf("read = %s: %s", step.Status, step.Error)
	}
	outputs := stepOutputs(t, view, "page")
	want := map[string]any{"markdown": "# Deploys\n\nRoll forward.\n", "title": "Deploys", "tags": []any{"ops", "runbook"}, "version": "sha256:abc", "path": "ops/Deploys.md"}
	if !reflect.DeepEqual(outputs, want) {
		t.Fatalf("outputs = %#v, want %#v", outputs, want)
	}
	if step := stepOf(t, view, "related"); step.Status != "succeeded" {
		t.Fatalf("search = %s: %s", step.Status, step.Error)
	}
	if got := k.asked(); len(got) != 1 || got[0].Query != "Deploys" || !reflect.DeepEqual(got[0].Tags, []string{"ops", "runbook"}) {
		t.Fatalf("searches = %+v", got)
	}
	if len(view.Artifacts) != 0 {
		t.Fatalf("a read kept files: %+v", view.Artifacts)
	}
}

func TestKnowledgeReadOfAMissingPage(t *testing.T) {
	t.Parallel()
	k := &fakeKnowledge{}
	view := knowledgeRun(t, k, `  - id: page
    title: Read the runbook
    type: knowledge.read
    with: {path: ops/Deploys}
`)
	wantStepFailed(t, view, "page", "page_not_found")

	view = knowledgeRun(t, k, `  - id: page
    title: Read the runbook
    type: knowledge.read
    with: {path: ops/Deploys, optional: true}
`)
	if step := stepOf(t, view, "page"); step.Status != "succeeded" {
		t.Fatalf("optional read = %s: %s", step.Status, step.Error)
	}
	want := map[string]any{"markdown": "", "title": "", "tags": []any{}, "version": "", "path": ""}
	if outputs := stepOutputs(t, view, "page"); !reflect.DeepEqual(outputs, want) {
		t.Fatalf("outputs = %#v, want %#v", outputs, want)
	}
}

// optional covers a page that is not there, nothing else.
func TestKnowledgeReadOptionalCoversOnlyAMissingPage(t *testing.T) {
	t.Parallel()
	for _, code := range []string{KnowledgeAmbiguousPath, KnowledgeUnavailable, KnowledgeInvalidPath} {
		k := &fakeKnowledge{readErr: &KnowledgeError{Code: code, Message: "no"}}
		view := knowledgeRun(t, k, `  - id: page
    title: Read
    type: knowledge.read
    with: {path: ops/Deploys, optional: true}
`)
		wantStepFailed(t, view, "page", code)
	}
	k := &fakeKnowledge{readErr: errors.New("disk on fire")}
	view := knowledgeRun(t, k, `  - id: page
    title: Read
    type: knowledge.read
    with: {path: ops/Deploys, optional: true}
`)
	wantStepFailed(t, view, "page", "knowledge_error")
	if step := stepOf(t, view, "page"); !strings.Contains(step.Error, "disk on fire") {
		t.Fatalf("error = %q", step.Error)
	}
}

func TestKnowledgeSearchReturnsFiveByDefaultAndItsCountBranches(t *testing.T) {
	t.Parallel()
	k := &fakeKnowledge{}
	for _, title := range []string{"A", "B", "C", "D", "E", "F", "G", "H"} {
		k.pages = append(k.pages, KnowledgePageView{Path: "ops/" + title + ".md", Title: title, Version: "sha256:" + title})
	}
	view := knowledgeRun(t, k, `  - id: find
    title: Find runbooks
    type: knowledge.search
    with: {query: deploy}
  - id: found
    title: Read the best
    type: knowledge.read
    if: {field: steps.find.outputs.count, gt: 0}
    with: {path: "${{ steps.find.outputs.results[0].path }}"}
  - id: none
    title: Read the index
    type: knowledge.read
    if: {field: steps.find.outputs.count, lt: 1}
    with: {path: Index}
`)
	if step := stepOf(t, view, "find"); step.Status != "succeeded" {
		t.Fatalf("search = %s: %s", step.Status, step.Error)
	}
	if got := k.asked(); len(got) != 1 || got[0].Limit != 5 {
		t.Fatalf("searches = %+v, want one with limit 5", got)
	}
	outputs := stepOutputs(t, view, "find")
	results, _ := outputs["results"].([]any)
	if len(results) != 5 || outputs["count"] != float64(5) {
		t.Fatalf("outputs = %#v", outputs)
	}
	first := results[0].(map[string]any)
	want := map[string]any{"path": "ops/A.md", "title": "A", "tags": []any{}, "snippet": "…", "updated": "2026-12-05T14:03:00Z", "version": "sha256:A", "conflicted": false}
	if !reflect.DeepEqual(first, want) {
		t.Fatalf("results[0] = %#v, want %#v", first, want)
	}
	if step := stepOf(t, view, "found"); step.Status != "succeeded" {
		t.Fatalf("found = %s: %s", step.Status, step.Error)
	}
	if step := stepOf(t, view, "none"); step.Status != "skipped" {
		t.Fatalf("none = %s", step.Status)
	}
}

// The step checks what it is given before it asks the knowledge base, and
// always passes an explicit limit.
func TestKnowledgeSearchChecksItsInputs(t *testing.T) {
	t.Parallel()
	type input struct {
		with   string
		inputs map[string]string
	}
	search := func(with string) string {
		return "  - id: find\n    title: Find\n    type: knowledge.search\n    with: " + with + "\n"
	}
	refused := []input{
		{with: `{query: deploy, limit: 0}`},
		{with: `{query: deploy, limit: 51}`},
		{with: `{query: deploy, limit: "${{ workflow.inputs.n }}0"}`, inputs: map[string]string{"n": "ten"}},
		{with: `{query: "   "}`},
		{with: `{query: "", folder: "/", tags: []}`},
		{with: `{folder: ops, tags: "${{ workflow.inputs.tags }}"}`, inputs: map[string]string{"tags": `["ops", 3]`}},
	}
	for _, c := range refused {
		k := &fakeKnowledge{}
		view := knowledgeRunWith(t, k, c.inputs, search(c.with))
		wantStepFailed(t, view, "find", "invalid_input")
		if asked := k.asked(); len(asked) != 0 {
			t.Errorf("%s: searched %+v", c.with, asked)
		}
	}
	accepted := []struct {
		input
		want SearchQuery
	}{
		{input{with: `{query: deploy, limit: "${{ workflow.inputs.n }}0"}`, inputs: map[string]string{"n": "1"}}, SearchQuery{Query: "deploy", Limit: 10}},
		{input{with: `{folder: "/ops/runbooks/"}`}, SearchQuery{Folder: "ops/runbooks", Limit: 5}},
		{input{with: `{tags: "${{ workflow.inputs.tags }}", limit: 50}`, inputs: map[string]string{"tags": `["ops"]`}}, SearchQuery{Tags: []string{"ops"}, Limit: 50}},
		{input{with: `{query: " deploy ", folder: ops, tags: [a]}`}, SearchQuery{Query: "deploy", Folder: "ops", Tags: []string{"a"}, Limit: 5}},
	}
	for _, c := range accepted {
		k := &fakeKnowledge{}
		view := knowledgeRunWith(t, k, c.inputs, search(c.with))
		if step := stepOf(t, view, "find"); step.Status != "succeeded" {
			t.Errorf("%s: %s %s", c.with, step.Status, step.Error)
			continue
		}
		if asked := k.asked(); len(asked) != 1 || !reflect.DeepEqual(asked[0], c.want) {
			t.Errorf("%s: searched %+v, want %+v", c.with, asked, c.want)
		}
	}
	k := &fakeKnowledge{searchErr: &KnowledgeError{Code: KnowledgeInvalidPath, Message: "a folder may not name . or .."}}
	view := knowledgeRun(t, k, "  - id: find\n    title: Find\n    type: knowledge.search\n    with: {folder: ../x}\n")
	wantStepFailed(t, view, "find", "invalid_path")
}

func TestKnowledgeReadRefusesAnEmptyPath(t *testing.T) {
	t.Parallel()
	view := knowledgeRun(t, nil, `  - id: page
    title: Read
    type: knowledge.read
    with: {path: "  ", optional: true}
`)
	wantStepFailed(t, view, "page", "invalid_path")
}

// On an instance with no knowledge base the workflow loads and starts, and
// the steps fail knowledge_off, optional or not; on_failure: continue
// carries on past them.
func TestKnowledgeStepsOnAnInstanceWithNoKnowledgeBase(t *testing.T) {
	t.Parallel()
	off := NewKnowledgeService(storetest.New(t), &knowledgeSettings{cfg: config.KnowledgeConfig{}}, KnowledgeOptions{DataDir: t.TempDir()})
	for name, k := range map[string]KnowledgeReader{"unconfigured": off, "not given": nil} {
		view := knowledgeRun(t, k, `  - id: page
    title: Read
    type: knowledge.read
    on_failure: continue
    with: {path: ops/Deploys, optional: true}
  - id: find
    title: Find
    type: knowledge.search
    on_failure: continue
    with: {query: deploy}
  - id: after
    title: Read again
    type: knowledge.read
    if: {field: steps.find.outputs.error_code, equals: knowledge_off}
    on_failure: continue
    with: {path: Index}
`)
		for _, path := range []string{"page", "find", "after"} {
			if step := stepOf(t, view, path); step.Status != "failed" || step.ErrorCode != "knowledge_off" {
				t.Errorf("%s: %s = %s %q: %s", name, path, step.Status, step.ErrorCode, step.Error)
			}
		}
		if view.Run.Status != "succeeded" {
			t.Errorf("%s: run = %s", name, view.Run.Status)
		}
	}
}
