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
