package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
)

// The host's broker reads the knowledge base from the settings on each
// listing, not from the configuration it started with.
func TestTheHostsBrokerOffersKnowledgeOnceItIsSaved(t *testing.T) {
	db, _, _, _ := brokerFixture(t)
	cfg := &config.Config{}
	list := hostBrokerDeps(cfg, db, nil, nil, nil, nil, nil, nil, newWorkConditions(cfg, db, nil, nil)).Ops["mcp.list"]
	listed := func() string {
		t.Helper()
		got, err := list(context.Background(), cli.BrokerCaller{TaskID: "task1", ExecutionID: "ex-1"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(got)
		return string(raw)
	}
	if strings.Contains(listed(), "knowledge_create") {
		t.Fatal("knowledge_create is offered with no knowledge base")
	}
	ctx := context.Background()
	for key, value := range map[string]string{"knowledge.driver": `"obsidian"`, "knowledge.obsidian.vault": `"` + t.TempDir() + `"`} {
		if err := settingsFor(db).Set(ctx, key, []byte(value), "test"); err != nil {
			t.Fatal(err)
		}
	}
	if got := listed(); !strings.Contains(got, "knowledge_create") || !strings.Contains(got, "knowledge_read") {
		t.Fatalf("listed after the setting was saved: %s", got)
	}
}
