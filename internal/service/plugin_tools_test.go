package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/engine/store"
)

// pngHead is enough of a PNG for its media type to be read.
var pngHead = append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)

// mp4Head is enough of an MP4 for its media type to be read.
var mp4Head = []byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp41")

// sized writes a file of size bytes that starts with head.
func sized(t *testing.T, path string, head []byte, size int64) {
	t.Helper()
	if err := os.WriteFile(path, head, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}
}

type toolFixture struct {
	pluginFixture
	files string
	told  []string
}

// newToolFixture is newPluginFixture with testdata/plugins/fixture in the
// plugins folder beside report, and a folder for kept files.
func newToolFixture(t *testing.T, backend sandbox.Backend) *toolFixture {
	t.Helper()
	f := &toolFixture{pluginFixture: newPluginFixture(t, backend, "true")}
	copyTree(t, filepath.Join("testdata", "plugins", "fixture"), filepath.Join(f.plugins, "fixture"))
	f.files = filepath.Join(f.home, "..", "data", "plugin-files")
	f.svc.SetFilesDir(f.files)
	f.svc.OnRecords(func(agent, plugin string) { f.told = append(f.told, agent+" "+plugin) })
	return f
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, path)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		info, _ := d.Info()
		return os.WriteFile(filepath.Join(to, rel), content, info.Mode().Perm())
	})
	if err != nil {
		t.Fatal(err)
	}
}

var caller = PluginCaller{TaskID: "task1", ExecutionID: "ex-task1"}

func (f *toolFixture) call(t *testing.T, tool, input string) (string, error) {
	t.Helper()
	return f.svc.CallTool(context.Background(), caller, "plugin_fixture__"+tool, json.RawMessage(input))
}

func TestAStoreToolKeepsARecordWithItsFileCopied(t *testing.T) {
	t.Parallel()
	f := newToolFixture(t, &fakeBackend{})
	ctx := context.Background()
	shot := filepath.Join(f.checkout, "shots", "login.png")
	if err := os.MkdirAll(filepath.Dir(shot), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shot, pngHead, 0o644); err != nil {
		t.Fatal(err)
	}
	answer, err := f.call(t, "note", `{"text":"`+strings.Repeat("é", 250)+`","shot":"shots/login.png"}`)
	if err != nil || !strings.Contains(answer, "Kept as record rec_") || !strings.Contains(answer, "/text") {
		t.Fatalf("%q, %v", answer, err)
	}
	if !slices.Equal(f.told, []string{"task1 fixture"}) {
		t.Errorf("told %v", f.told)
	}
	records, err := f.svc.Records(ctx, "fixture", "task1", "", 0)
	if err != nil || len(records) != 1 {
		t.Fatalf("%+v, %v", records, err)
	}
	r := records[0]
	var input struct{ Text, Shot string }
	if err := json.Unmarshal(r.Input, &input); err != nil {
		t.Fatal(err)
	}
	head := gitIn(t, f.checkout, "rev-parse", "HEAD")
	if len([]rune(input.Text)) != 200 || !slices.Equal(r.Truncated, []string{"/text"}) || r.Head != head || r.Branch != "main" ||
		r.Agent.ExecutionID != "ex-task1" || r.Tool != "note" || len(r.Files) != 1 || r.Files[0].ID != input.Shot ||
		r.Files[0].Name != "login.png" || r.Files[0].MediaType != "image/png" || r.Files[0].Size != int64(len(pngHead)) {
		t.Errorf("%+v %+v", r, input)
	}
	// The copy outlives the work tree's file.
	if err := os.Remove(shot); err != nil {
		t.Fatal(err)
	}
	open, err := f.svc.File(ctx, "fixture", "task1", input.Shot)
	if err != nil {
		t.Fatal(err)
	}
	defer open.File.Close()
	if got, _ := io.ReadAll(open.File); string(got) != string(pngHead) {
		t.Error("the copy is not the file")
	}
	if one, err := f.svc.Record(ctx, "fixture", "task1", r.ID); err != nil || one.ID != r.ID {
		t.Errorf("%+v, %v", one, err)
	}
	if _, err := f.svc.File(ctx, "report", "task1", input.Shot); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("another plugin's file: %v", err)
	}
	offered, err := f.svc.ForAgents(ctx, "task1")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range offered {
		if p.Name == "fixture" && (len(p.Entries) != 2 || p.Entries[0].Badge != nil || p.Entries[1].Badge != 1 || p.Entries[1].View != "notes") {
			t.Errorf("entries %+v", p.Entries)
		}
	}
}

func TestAStoreToolTakesOnlyFilesInTheWorkTree(t *testing.T) {
	t.Parallel()
	f := newToolFixture(t, &fakeBackend{})
	outside := filepath.Join(filepath.Dir(f.checkout), "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"secret-link": f.secret, "dir-link": outside} {
		if err := os.Symlink(target, filepath.Join(f.checkout, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "x.png"), pngHead, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(f.checkout, "fifo"), 0o644); err != nil {
		t.Fatal(err)
	}
	big, err := os.Create(filepath.Join(f.checkout, "big.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := big.Truncate(PluginMaxFileBytes + 1); err != nil {
		t.Fatal(err)
	}
	big.Close()
	for _, name := range []string{"../outside/x.png", f.secret, "secret-link", "dir-link/x.png", "fifo", "big.png", ".", "gone.png", filepath.Join(outside, "x.png")} {
		input, _ := json.Marshal(map[string]string{"text": "x", "shot": name})
		if _, err := f.call(t, "note", string(input)); !errors.Is(err, ErrPluginFile) || !strings.Contains(err.Error(), "/shot") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if records, _ := f.svc.Records(context.Background(), "fixture", "task1", "", 0); len(records) != 0 {
		t.Errorf("kept %+v", records)
	}
	if entries, _ := os.ReadDir(f.files); len(entries) != 0 {
		t.Errorf("left %v", entries)
	}
	// The work tree named in full is its own.
	if _, err := f.call(t, "note", `{"text":"x","shot":"`+filepath.Join(f.checkout, "README")+`"}`); err != nil {
		t.Errorf("an absolute path in the work tree: %v", err)
	}
}

func TestAToolsInputMustFitItsSchema(t *testing.T) {
	t.Parallel()
	f := newToolFixture(t, &fakeBackend{})
	for input, want := range map[string]string{`{}`: "text is required", `{"text":"x","more":1}`: "has no property more", `{"text":""}`: "at least 1"} {
		if _, err := f.call(t, "note", input); !errors.Is(err, ErrPluginInput) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", input, err)
		}
	}
	if _, err := f.call(t, "gone", `{}`); !errors.Is(err, ErrPluginTool) {
		t.Errorf("no such tool: %v", err)
	}
}

func TestAPluginTurnedOffLosesItsTools(t *testing.T) {
	t.Parallel()
	f := newToolFixture(t, &fakeBackend{})
	ctx := context.Background()
	tools, err := f.svc.Tools(ctx)
	if err != nil || len(tools) != 3 || tools[0].Name != "plugin_fixture__note" || !tools[0].Store || tools[1].Name != "plugin_fixture__clip" || tools[2].Name != "plugin_fixture__count" {
		t.Fatalf("%+v, %v", tools, err)
	}
	if !strings.Contains(string(tools[0].InputSchema), `"x-legato-file":true`) {
		t.Errorf("schema %s", tools[0].InputSchema)
	}
	if err := f.svc.SetEnabled(ctx, "fixture", false); err != nil {
		t.Fatal(err)
	}
	if tools, _ := f.svc.Tools(ctx); len(tools) != 0 {
		t.Errorf("still offered %+v", tools)
	}
	if _, err := f.call(t, "note", `{"text":"x"}`); !errors.Is(err, ErrPluginTool) {
		t.Errorf("a call while off: %v", err)
	}
}

func TestAnActionToolRunsItsActionInTheSandbox(t *testing.T) {
	t.Parallel()
	f := newToolFixture(t, withBwrap(t))
	answer, err := f.call(t, "count", `{"label":"top"}`)
	if err != nil || strings.TrimSpace(answer) != "top: 1" {
		t.Errorf("%q, %v", answer, err)
	}
	if records, _ := f.svc.Records(context.Background(), "fixture", "task1", "", 0); len(records) != 0 {
		t.Errorf("an action tool kept %+v", records)
	}
}

func TestAnActionToolIsRefusedWithoutTheSandbox(t *testing.T) {
	t.Parallel()
	f := newToolFixture(t, &fakeBackend{missing: true})
	if _, err := f.call(t, "count", `{}`); !errors.Is(err, ErrPluginSandbox) {
		t.Errorf("%v", err)
	}
}

func TestBuiltinPluginsStartOffAndOneOfThePluginsFolderWins(t *testing.T) {
	t.Parallel()
	f := newPluginFixture(t, &fakeBackend{}, "true")
	ctx := context.Background()
	data := t.TempDir()
	dir, err := InstallBuiltinPlugins(os.DirFS(filepath.Join("testdata", "plugins")), data)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := InstallBuiltinPlugins(os.DirFS(filepath.Join("testdata", "plugins")), data); err != nil || again != dir {
		t.Errorf("installed again at %s, %v", again, err)
	}
	if info, err := os.Stat(filepath.Join(dir, "fixture", "count.sh")); err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Errorf("the script is not executable: %v %v", info, err)
	}
	f.svc.SetBuiltin(dir)
	list, err := f.svc.List(ctx)
	if err != nil || len(list) != 2 || list[0].Name != "fixture" || !list[0].Builtin || list[0].Enabled || !list[1].Enabled || list[1].Builtin {
		t.Fatalf("%+v, %v", list, err)
	}
	if tools, _ := f.svc.Tools(ctx); len(tools) != 0 {
		t.Errorf("an off built-in's tools: %+v", tools)
	}
	if err := f.svc.SetEnabled(ctx, "fixture", true); err != nil {
		t.Fatal(err)
	}
	if tools, _ := f.svc.Tools(ctx); len(tools) != 3 {
		t.Errorf("tools once on: %+v", tools)
	}
	copyTree(t, filepath.Join("testdata", "plugins", "fixture"), filepath.Join(f.plugins, "fixture"))
	list, err = f.svc.List(ctx)
	if err != nil || len(list) != 2 || list[0].Builtin || !list[0].OverridesBuiltin || list[0].Path != filepath.Join(f.plugins, "fixture") {
		t.Errorf("%+v, %v", list, err)
	}
}

func TestOrphanFilesAreRemovedOnceTheirTaskIsGone(t *testing.T) {
	t.Parallel()
	f := newToolFixture(t, &fakeBackend{})
	ctx := context.Background()
	if _, err := f.call(t, "note", `{"text":"x","shot":"README"}`); err != nil {
		t.Fatal(err)
	}
	if err := f.db.DeleteTask(ctx, "task1"); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(f.files)
	if len(entries) != 1 {
		t.Fatalf("%v", entries)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(f.files, entries[0].Name()), old, old); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RemoveOrphanFiles(ctx); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(f.files); len(entries) != 0 {
		t.Errorf("left %v", entries)
	}
}

func TestAFilePropertyTakesWhatItsRuleSays(t *testing.T) {
	t.Parallel()
	f := newToolFixture(t, &fakeBackend{})
	ctx := context.Background()
	// Over the default 10 MiB, within the property's 20 MiB.
	sized(t, filepath.Join(f.checkout, "walk.mp4"), mp4Head, 11<<20)
	sized(t, filepath.Join(f.checkout, "huge.mp4"), mp4Head, 20<<20+1)
	sized(t, filepath.Join(f.checkout, "shot.png"), pngHead, 64)
	sized(t, filepath.Join(f.checkout, "short.mp4"), mp4Head, 64)
	if _, err := f.call(t, "clip", `{"video":"walk.mp4","poster":"shot.png"}`); err != nil {
		t.Fatalf("a video: %v", err)
	}
	records, err := f.svc.Records(ctx, "fixture", "task1", "", 0)
	if err != nil || len(records) != 1 || len(records[0].Files) != 2 {
		t.Fatalf("%+v, %v", records, err)
	}
	for _, file := range records[0].Files {
		if file.Name == "walk.mp4" && (file.MediaType != "video/mp4" || file.Size != 11<<20) {
			t.Errorf("the video %+v", file)
		}
	}
	for _, tc := range []struct{ input, want string }{
		{`{"video":"shot.png"}`, "/video: it is image/png, and this takes video/mp4, video/webm"},
		{`{"video":"walk.mp4","poster":"short.mp4"}`, "/poster: it is video/mp4, and this takes image/*"},
		{`{"video":"huge.mp4"}`, "/video: it is larger than 20 MiB"},
	} {
		if _, err := f.call(t, "clip", tc.input); !errors.Is(err, ErrPluginFile) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.input, err, tc.want)
		}
	}
	// x-legato-file: true is unchanged: any type, 10 MiB.
	sized(t, filepath.Join(f.checkout, "notes.bin"), []byte("plain words"), 64)
	if _, err := f.call(t, "note", `{"text":"x","shot":"notes.bin"}`); err != nil {
		t.Errorf("any type: %v", err)
	}
	if _, err := f.call(t, "note", `{"text":"x","shot":"walk.mp4"}`); !errors.Is(err, ErrPluginFile) || !strings.Contains(err.Error(), "larger than 10 MiB") {
		t.Errorf("a true property past 10 MiB: %v", err)
	}
	if entries, _ := os.ReadDir(f.files); len(entries) != 3 {
		t.Errorf("kept %d files, want the video, its poster and the note's", len(entries))
	}
}

func TestAPluginThatTakesLargeFilesKeepsMoreForATask(t *testing.T) {
	t.Parallel()
	f := newToolFixture(t, &fakeBackend{})
	list, err := f.svc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		want := PluginMaxFilesBytes
		if p.Name == "fixture" {
			want = PluginMaxFilesBytesLarge
		}
		if got := pluginFilesLimit(p.plugin); got != want {
			t.Errorf("%s keeps %d, want %d", p.Name, got, want)
		}
	}
}
