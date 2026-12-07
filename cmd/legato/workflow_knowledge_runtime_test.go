package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cpave3/legato/config"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// oneKnowledgePage is a knowledge base of one page.
type oneKnowledgePage struct{ service.KnowledgePageView }

func (k oneKnowledgePage) Read(context.Context, string) (service.KnowledgePageView, error) {
	return k.KnowledgePageView, nil
}

func (k oneKnowledgePage) Search(context.Context, service.SearchQuery) ([]service.SearchResult, error) {
	return []service.SearchResult{{Path: k.Path, Title: k.Title}}, nil
}

// The knowledge steps read the knowledge base the runtime is given (LEG-844).
func TestBuildWorkflowServiceGivesTheKnowledgeStepsItsKnowledgeBase(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	page := oneKnowledgePage{service.KnowledgePageView{Path: "ops/Deploys.md", Title: "Deploys", Body: "Roll forward.\n", Version: "sha256:abc"}}
	workflows, err := buildWorkflowService(db, &config.Config{}, workflowRuntimeOptions{WorkDir: t.TempDir(), Knowledge: page})
	if err != nil {
		t.Fatal(err)
	}
	definition, err := workflowengine.Parse("knowledge.yaml", []byte(`
schema_version: 2
name: knowledge
title: Knowledge
steps:
  - id: page
    title: Read
    type: knowledge.read
    with: {path: ops/Deploys}
  - id: find
    title: Find
    type: knowledge.search
    with: {query: deploys}
`))
	if err != nil {
		t.Fatal(err)
	}
	view, err := workflows.Start(context.Background(), definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Run.Status != "succeeded" {
		t.Fatalf("run = %+v, steps %+v", view.Run, view.Steps)
	}
}

// writableKnowledge is a knowledge base of one page that takes creates.
type writableKnowledge struct {
	oneKnowledgePage
	created *[]service.CreatePage
}

func (k writableKnowledge) Create(_ context.Context, _ service.KnowledgeActor, in service.CreatePage) (service.WrittenPage, error) {
	*k.created = append(*k.created, in)
	return service.WrittenPage{Path: "general/" + in.Title + ".md", Version: "sha256:new", URL: "obsidian://x"}, nil
}

func (k writableKnowledge) Edit(context.Context, service.KnowledgeActor, service.EditPage) (service.WrittenPage, error) {
	return service.WrittenPage{}, nil
}

func (k writableKnowledge) Append(context.Context, service.KnowledgeActor, service.AppendPage) (service.WrittenPage, error) {
	return service.WrittenPage{}, nil
}

func (k writableKnowledge) URLFor(context.Context, string) string { return "obsidian://x" }

// knowledge.write writes to the knowledge base the runtime is given
// (LEG-845), and fails knowledge_off with one it cannot write to.
func TestBuildWorkflowServiceGivesKnowledgeWriteItsKnowledgeBase(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	definition, err := workflowengine.Parse("write.yaml", []byte(`
schema_version: 2
name: write
title: Write
steps:
  - id: page
    title: Write
    type: knowledge.write
    with: {title: Deploys, body: Roll forward.}
`))
	if err != nil {
		t.Fatal(err)
	}
	var created []service.CreatePage
	for name, c := range map[string]struct {
		knowledge service.KnowledgeReader
		want      string
	}{
		"writable":  {writableKnowledge{oneKnowledgePage{}, &created}, "succeeded"},
		"read only": {oneKnowledgePage{}, "failed"},
		"none":      {nil, "failed"},
	} {
		workflows, err := buildWorkflowService(db, &config.Config{}, workflowRuntimeOptions{WorkDir: t.TempDir(), Knowledge: c.knowledge})
		if err != nil {
			t.Fatal(err)
		}
		view, err := workflows.Start(context.Background(), definition, nil)
		if err != nil {
			t.Fatal(err)
		}
		if step := view.Steps[0]; step.Status != c.want || c.want == "failed" && step.ErrorCode != service.KnowledgeOff {
			t.Errorf("%s: step = %s %q: %s", name, step.Status, step.ErrorCode, step.Error)
		}
	}
	if len(created) != 1 || created[0].Title != "Deploys" {
		t.Fatalf("created = %+v", created)
	}
}
