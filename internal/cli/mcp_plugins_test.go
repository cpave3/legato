package cli_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/mcpserver"
	"github.com/cpave3/legato/internal/service"
)

// pluginsWithFixture is a plugin service whose plugins folder holds
// internal/service's test plugin, fixture.
func pluginsWithFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	from := filepath.Join("..", "service", "testdata", "plugins")
	err := filepath.WalkDir(from, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, path)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dir, rel), 0o755)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, rel), content, 0o755)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestAgentsAreOfferedThePluginsToolsAndTheHostRunsThem(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedColumns(t, s)
	_, token := brokerSession(t, s, "abc123")
	plugins := service.NewPluginService(pluginsWithFixture(t), s, service.PluginSandbox{})
	plugins.SetFilesDir(filepath.Join(t.TempDir(), "files"))
	var told []string
	plugins.OnRecords(func(agent, plugin string) { told = append(told, agent+" "+plugin) })
	ops := cli.MCPBrokerOps(func(caller cli.BrokerCaller) cli.MCPOptions {
		return cli.MCPOptions{Store: s, TaskID: caller.TaskID, ExecutionID: caller.ExecutionID, Plugins: plugins}
	})
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{Ops: ops})
	listed := func() (map[string]mcpserver.Spec, string) {
		got, err := call(h, token, "mcp.list", nil)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(got)
		var list struct {
			Instructions string           `json:"instructions"`
			Tools        []mcpserver.Spec `json:"tools"`
		}
		_ = json.Unmarshal(raw, &list)
		specs := map[string]mcpserver.Spec{}
		for _, tool := range list.Tools {
			specs[tool.Name] = tool
		}
		return specs, list.Instructions
	}
	specs, instructions := listed()
	note, ok := specs["plugin_fixture__note"]
	if !ok || !strings.Contains(string(note.InputSchema), `"required":["text"]`) || note.Description == "" || specs["plugin_fixture__count"].Name == "" {
		t.Fatalf("listed %v", specs)
	}
	if !strings.Contains(instructions, "plugin_<plugin>__<tool>") {
		t.Errorf("no word of plugin tools in %q", instructions)
	}
	got, err := call(h, token, "mcp.call", map[string]any{"name": "plugin_fixture__note", "arguments": map[string]any{"text": "it works"}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got)
	if !strings.Contains(string(raw), "Kept as record") || strings.Contains(string(raw), `"is_error":true`) {
		t.Fatalf("note = %s", raw)
	}
	if records, err := plugins.Records(context.Background(), "fixture", "abc123", "", 0); err != nil || len(records) != 1 || records[0].Agent.ExecutionID != "exec-abc123" {
		t.Errorf("records %+v, %v", records, err)
	}
	if len(told) != 1 {
		t.Errorf("told %v", told)
	}
	// Input that does not fit is the call's result, for the model.
	got, err = call(h, token, "mcp.call", map[string]any{"name": "plugin_fixture__note", "arguments": map[string]any{}})
	raw, _ = json.Marshal(got)
	if err != nil || !strings.Contains(string(raw), `"is_error":true`) || !strings.Contains(string(raw), "text is required") {
		t.Errorf("an empty note = %s, %v", raw, err)
	}
	// Off, its tools are refused at once and gone from the next listing.
	if err := plugins.SetEnabled(context.Background(), "fixture", false); err != nil {
		t.Fatal(err)
	}
	if _, err := call(h, token, "mcp.call", map[string]any{"name": "plugin_fixture__note", "arguments": map[string]any{"text": "x"}}); code(err) != "unknown_tool" {
		t.Errorf("a call while off: %v", err)
	}
	if specs, instructions := listed(); specs["plugin_fixture__note"].Name != "" || strings.Contains(instructions, "plugin_<plugin>") {
		t.Errorf("listed while off: %v", specs)
	}
}
