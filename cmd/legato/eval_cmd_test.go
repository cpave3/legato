package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// evalInstance is an instance whose XDG folder holds a workflow, health,
// and an evals folder with a valid eval of it and one naming a step it
// lacks.
func evalInstance(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legato.db")
	cfgPath := filepath.Join(dir, "config.yaml")
	files := map[string]string{
		"config.yaml":                    "db:\n  path: " + dbPath + "\ndata_dir: " + filepath.Join(dir, "data") + "\n",
		"workflows/health.workflow.yaml": "schema_version: 2\nname: health\ntitle: Health\nsteps:\n  - {id: check, title: Check, type: agent.run, with: {prompt: check}}\n",
		"evals/health.eval.yaml":         "name: health\nkind: live\nsubject: { workflow: health, step: check }\ntags: [nightly]\nscorers:\n  - { name: operator, kind: human, at: run, type: pass }\n",
		"evals/lost.eval.yaml":           "name: lost\nkind: live\nsubject: { workflow: health, step: gone }\nscorers:\n  - { name: operator, kind: human, at: run, type: pass }\n",
	}
	for name, data := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("LEGATO_CONFIG", cfgPath)
	t.Chdir(dir)
	storetest.CopyTo(t, dbPath)
	return dir
}

func TestEvalValidateReportsEachEvalsProblemsAndFails(t *testing.T) {
	dir := evalInstance(t)
	var code int
	stderr := captureStderr(t, func() { code = runCLI([]string{"eval", "validate"}) })
	if code != exitUsage || !strings.Contains(stderr, `lost.eval.yaml:3:36: error: step "gone" is not in the subject workflow`) || !strings.Contains(stderr, "health: valid") {
		t.Fatalf("code %d, stderr:\n%s", code, stderr)
	}

	out := captureStdout(t, func() int {
		return runCLI([]string{"eval", "validate", filepath.Join(dir, "evals", "health.eval.yaml"), "--json"})
	})
	var got struct {
		OK   bool `json:"ok"`
		Data struct {
			Evals []struct {
				Name  string `json:"name"`
				Valid bool   `json:"valid"`
			} `json:"evals"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || !got.OK || len(got.Data.Evals) != 1 || !got.Data.Evals[0].Valid {
		t.Fatalf("output = %s (%v)", out, err)
	}
}

func TestEvalListAndShow(t *testing.T) {
	evalInstance(t)
	out := captureStdout(t, func() int { return runCLI([]string{"eval", "list", "--tag", "nightly"}) })
	if !strings.HasPrefix(out, "health  ok\n  live of health (step check); tags nightly\n") || strings.Contains(out, "lost") {
		t.Fatalf("list =\n%s", out)
	}
	out = captureStdout(t, func() int { return runCLI([]string{"eval", "show", "lost", "--json"}) })
	var got struct {
		Data struct {
			Eval struct {
				Valid  bool `json:"valid"`
				Errors []struct {
					Path string `json:"path"`
				} `json:"errors"`
			} `json:"eval"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Data.Eval.Valid || got.Data.Eval.Errors[0].Path != "subject.step" {
		t.Fatalf("show = %s (%v)", out, err)
	}
	if code := runCLI([]string{"eval", "show", "nothing"}); code != exitNotFound {
		t.Fatalf("show nothing = %d", code)
	}
}

// The import reads a scratch instance's database and the transcripts under
// the home the test binary isolates: it fills an ended Claude Code
// execution's calls, says what it read, and a second run adds nothing.
func TestEvalImportToolCallsFillsAnEndedExecution(t *testing.T) {
	dir := evalInstance(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	session := filepath.Join(home, ".claude", "projects", "-eval-import", "session.jsonl")
	if err := os.MkdirAll(filepath.Dir(session), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(session, []byte(`{"type":"assistant","timestamp":"2026-11-06T02:00:02Z","isSidechain":false,"message":{"content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls"}}]}}
{"type":"user","timestamp":"2026-11-06T02:00:03Z","isSidechain":false,"message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"a"}]}}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := store.New(filepath.Join(dir, "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	started := time.Date(2026, 11, 6, 2, 0, 0, 0, time.UTC)
	ended := started.Add(time.Hour)
	if err := db.CreateExecution(ctx, store.Execution{ID: "ex-import", Kind: store.ExecutionInteractive, Status: store.ExecutionSucceeded,
		AgentKind: "claude-code", StartedAt: started, EndedAt: &ended}); err != nil {
		t.Fatal(err)
	}
	if err := db.AddUsageTranscript(ctx, session, "ex-import", "", started); err != nil {
		t.Fatal(err)
	}
	db.Close()

	type importOutput struct {
		OK   bool                         `json:"ok"`
		Data service.ToolCallImportReport `json:"data"`
	}
	run := func() importOutput {
		out := captureStdout(t, func() int { return runCLI([]string{"eval", "import-tool-calls", "--json"}) })
		var got importOutput
		if err := json.Unmarshal([]byte(out), &got); err != nil || !got.OK {
			t.Fatalf("output = %s (%v)", out, err)
		}
		return got
	}
	first := run()
	if first.Data.ExecutionsFilled != 1 || first.Data.CallsAdded != 1 || first.Data.TranscriptsRead != 1 {
		t.Fatalf("first import = %+v", first.Data)
	}
	if second := run(); second.Data.CallsAdded != 0 || second.Data.ExecutionsFilled != 1 {
		t.Fatalf("second import = %+v", second.Data)
	}
	text := captureStdout(t, func() int { return runCLI([]string{"eval", "import-tool-calls"}) })
	if !strings.Contains(text, "1 execution filled") {
		t.Fatalf("text = %s", text)
	}
}
