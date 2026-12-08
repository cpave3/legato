package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
