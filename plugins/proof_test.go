package builtinplugins_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
	builtinplugins "github.com/cpave3/legato/plugins"
)

func TestMain(m *testing.M) { os.Exit(storetest.Run(m.Run)) }

// proofFixture is the built-in plugins installed and proof turned on, with
// a running agent task1 in a git checkout.
type proofFixture struct {
	svc      *service.PluginService
	checkout string
}

func newProof(t *testing.T) proofFixture {
	t.Helper()
	ctx := context.Background()
	db := storetest.New(t)
	data := t.TempDir()
	dir, err := service.InstallBuiltinPlugins(builtinplugins.FS(), data)
	if err != nil {
		t.Fatal(err)
	}
	svc := service.NewPluginService(filepath.Join(t.TempDir(), "plugins"), db, service.PluginSandbox{})
	svc.SetBuiltin(dir)
	svc.SetFilesDir(filepath.Join(data, "plugin-files"))
	checkout := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "first"}} {
		if out, err := exec.Command("git", append([]string{"-C", checkout}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := db.CreateTask(ctx, store.Task{ID: "task1", Title: "Summary page", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	id, err := db.InsertAgentSessionReturningID(ctx, store.AgentSession{TaskID: "task1", AgentKind: "claude-code", TmuxSession: "legato-task1", Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CreateExecution(ctx, store.Execution{ID: "ex-task1", Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "task1", ExecutionTaskID: "task1",
		AgentKind: "claude-code", AgentSessionID: &id, WorkingDir: checkout, StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	return proofFixture{svc: svc, checkout: checkout}
}

func (f proofFixture) submit(t *testing.T, input string) (string, error) {
	t.Helper()
	return f.svc.CallTool(context.Background(), service.PluginCaller{TaskID: "task1", ExecutionID: "ex-task1"}, "plugin_proof__submit_proof", json.RawMessage(input))
}

func TestTheProofPluginLoadsAndStartsOff(t *testing.T) {
	t.Parallel()
	f := newProof(t)
	ctx := context.Background()
	list, err := f.svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var proof *service.PluginListing
	for i := range list {
		if list[i].Name == "proof" {
			proof = &list[i]
		}
	}
	if proof == nil || proof.Err != "" || !proof.Builtin || proof.Enabled || len(proof.Entries) != 1 || proof.Entries[0].Label != "Show proof" ||
		len(proof.Tools) != 1 || proof.Tools[0].Name != "plugin_proof__submit_proof" || proof.Tools[0].Handler != "store" {
		t.Fatalf("proof %+v", proof)
	}
	if tools, _ := f.svc.Tools(ctx); len(tools) != 0 {
		t.Errorf("offered while off: %+v", tools)
	}
	if err := f.svc.SetEnabled(ctx, "proof", true); err != nil {
		t.Fatal(err)
	}
	if tools, _ := f.svc.Tools(ctx); len(tools) != 1 {
		t.Errorf("not offered once on: %+v", tools)
	}
}

// png is enough of a PNG for its media type to be read.
var png = append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)

func TestASubmissionWithEveryKindOfEvidenceIsKeptAndListed(t *testing.T) {
	t.Parallel()
	f := newProof(t)
	ctx := context.Background()
	if err := f.svc.SetEnabled(ctx, "proof", true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.checkout, "summary.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	output := strings.Repeat("ok\n", 8000)
	input, _ := json.Marshal(map[string]any{
		"title": "Hide the package total", "summary": "The total is gone and the rest is unchanged.",
		"cases": []any{
			map[string]any{"claim": "The total is hidden", "verdict": "shown", "evidence": []any{
				map[string]any{"kind": "image", "file": "summary.png", "caption": "The summary page"},
				map[string]any{"kind": "command", "command": "go test ./...", "output": output, "exit_code": 0},
			}},
			map[string]any{"claim": "Nothing else moved", "verdict": "partial", "notes": "Checked by eye", "evidence": []any{
				map[string]any{"kind": "note", "text": "The layout matches the design."},
				map[string]any{"kind": "link", "url": "https://example.com/pr/1", "label": "The pull request"},
			}},
		},
	})
	answer, err := f.submit(t, string(input))
	if err != nil || !strings.Contains(answer, "Kept as record") || !strings.Contains(answer, "/cases/0/evidence/1/output") {
		t.Fatalf("%q, %v", answer, err)
	}
	records, err := f.svc.Records(ctx, "proof", "task1", "", 0)
	if err != nil || len(records) != 1 {
		t.Fatalf("%+v, %v", records, err)
	}
	r := records[0]
	var kept struct {
		Cases []struct {
			Evidence []map[string]any
		}
	}
	if err := json.Unmarshal(r.Input, &kept); err != nil {
		t.Fatal(err)
	}
	image := kept.Cases[0].Evidence[0]
	if len(r.Files) != 1 || image["file"] != r.Files[0].ID || r.Files[0].MediaType != "image/png" || r.Head == "" {
		t.Errorf("record %+v, image %v", r, image)
	}
	if out := kept.Cases[0].Evidence[1]["output"].(string); len(out) != 20000 {
		t.Errorf("the output kept %d characters", len(out))
	}
	offered, err := f.svc.ForAgents(ctx, "task1")
	if err != nil || len(offered) != 1 || offered[0].Entries[0].Badge != 1 {
		t.Errorf("menu %+v, %v", offered, err)
	}
}

func TestACaseWithoutEvidenceIsRefused(t *testing.T) {
	t.Parallel()
	f := newProof(t)
	if err := f.svc.SetEnabled(context.Background(), "proof", true); err != nil {
		t.Fatal(err)
	}
	for input, want := range map[string]string{
		`{"title":"t","summary":"s","cases":[{"claim":"c","verdict":"shown","evidence":[]}]}`:                           "/cases/0/evidence: needs at least 1 item",
		`{"title":"t","summary":"s","cases":[{"claim":"c","verdict":"shown"}]}`:                                         "evidence is required",
		`{"title":"t","summary":"s","cases":[{"claim":"c","verdict":"proven","evidence":[{"kind":"note","text":"x"}]}]}`: "must be one of shown, not_shown, partial",
		`{"title":"t","summary":"s","cases":[{"claim":"c","verdict":"shown","evidence":[{"kind":"image"}]}]}`:           "(kind image): file is required",
	} {
		if _, err := f.submit(t, input); !errors.Is(err, service.ErrPluginInput) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", input, err, want)
		}
	}
}

// mp4 is enough of an MP4 for its media type to be read.
var mp4 = []byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp41")

func write(t *testing.T, path string, head []byte, size int64) {
	t.Helper()
	if err := os.WriteFile(path, head, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, max(size, int64(len(head)))); err != nil {
		t.Fatal(err)
	}
}

func TestAVideoIsKeptWithItsPosterAndManifest(t *testing.T) {
	t.Parallel()
	f := newProof(t)
	ctx := context.Background()
	if err := f.svc.SetEnabled(ctx, "proof", true); err != nil {
		t.Fatal(err)
	}
	// Past the 10 MiB a screenshot may have.
	write(t, filepath.Join(f.checkout, "walk.mp4"), mp4, 12<<20)
	write(t, filepath.Join(f.checkout, "walk.contact.png"), png, 0)
	write(t, filepath.Join(f.checkout, "big.png"), png, 11<<20)
	manifest := `{"version":1,"durationMs":4000,"chapters":[{"title":"Start","startMs":0,"endMs":4000}],"scenes":[{"id":"a","kind":"card","startMs":0,"durationMs":4000}]}`
	if err := os.WriteFile(filepath.Join(f.checkout, "walk.manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	video := func(evidence string) string {
		return `{"title":"t","summary":"s","cases":[{"claim":"c","verdict":"shown","evidence":[` + evidence + `]}]}`
	}
	if _, err := f.submit(t, video(`{"kind":"video","file":"walk.mp4","caption":"The walk-through","poster":"walk.contact.png","manifest":"walk.manifest.json"}`)); err != nil {
		t.Fatalf("a video: %v", err)
	}
	records, err := f.svc.Records(ctx, "proof", "task1", "", 0)
	if err != nil || len(records) != 1 || len(records[0].Files) != 3 {
		t.Fatalf("%+v, %v", records, err)
	}
	types := map[string]string{}
	for _, file := range records[0].Files {
		types[file.Name] = file.MediaType
	}
	if types["walk.mp4"] != "video/mp4" || types["walk.contact.png"] != "image/png" || !strings.HasPrefix(types["walk.manifest.json"], "text/plain") {
		t.Errorf("types %v", types)
	}
	for evidence, want := range map[string]string{
		`{"kind":"video","file":"walk.contact.png"}`:                       "/file: it is image/png, and this takes video/mp4, video/webm",
		`{"kind":"video","file":"walk.mp4","poster":"walk.mp4"}`:           "/poster: it is larger than 10 MiB",
		`{"kind":"video","file":"walk.mp4","manifest":"walk.contact.png"}`: "/manifest: it is image/png, and this takes text/plain",
		`{"kind":"image","file":"walk.manifest.json"}`:                     "/file: it is text/plain; charset=utf-8, and this takes image/*",
		`{"kind":"image","file":"big.png"}`:                                "/file: it is larger than 10 MiB",
	} {
		if _, err := f.submit(t, video(evidence)); !errors.Is(err, service.ErrPluginFile) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", evidence, err, want)
		}
	}
}
