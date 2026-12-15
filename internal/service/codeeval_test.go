package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/codeevalrelease"
)

// fakeCodeEvalReleases is a releases API with a set of versions, the newest
// latest, fetched into a folder as the real one unpacks them.
type fakeCodeEvalReleases struct {
	mu        sync.Mutex
	versions  []string
	latestErr error
	fetches   []string
	latests   int
	skillName string
}

func (f *fakeCodeEvalReleases) publish(v string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.versions = append(f.versions, v)
}

func (f *fakeCodeEvalReleases) Latest(ctx context.Context) (codeevalrelease.Release, error) {
	if err := ctx.Err(); err != nil {
		return codeevalrelease.Release{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.latests++
	if f.latestErr != nil {
		return codeevalrelease.Release{}, f.latestErr
	}
	if len(f.versions) == 0 {
		return codeevalrelease.Release{}, codeevalrelease.ErrNoRelease
	}
	v := f.versions[len(f.versions)-1]
	return codeevalrelease.Release{Tag: "v" + v, Version: v, URL: "https://github.com/x/releases/tag/v" + v}, nil
}

func (f *fakeCodeEvalReleases) Release(_ context.Context, version string) (codeevalrelease.Release, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, err := codeevalrelease.VersionOf(version)
	if err != nil {
		return codeevalrelease.Release{}, err
	}
	for _, have := range f.versions {
		if have == v {
			return codeevalrelease.Release{Tag: "v" + v, Version: v}, nil
		}
	}
	return codeevalrelease.Release{}, codeevalrelease.ErrNoRelease
}

func (f *fakeCodeEvalReleases) Fetch(_ context.Context, rel codeevalrelease.Release, goos, goarch, dir string) (codeevalrelease.Fetched, error) {
	if _, err := codeevalrelease.AssetName(rel.Version, goos, goarch); err != nil {
		return codeevalrelease.Fetched{}, err
	}
	f.mu.Lock()
	f.fetches = append(f.fetches, rel.Version)
	skill := f.skillName
	f.mu.Unlock()
	if skill == "" {
		skill = "codeeval-complexity"
	}
	work, err := os.MkdirTemp(dir, ".fetch-")
	if err != nil {
		return codeevalrelease.Fetched{}, err
	}
	out := filepath.Join(work, "release")
	files := map[string]string{
		"codeeval":                    "#!/bin/sh\necho codeeval " + rel.Version + "\n",
		"legato-hook/HOOK.yaml":       "name: codeeval\n# " + rel.Version + "\n",
		"legato-hook/stop-analyze.sh": "#!/bin/sh\n",
		"legato-plugin/PLUGIN.yaml":   "name: codeeval\n# " + rel.Version + "\n",
		"SKILL.md":                    "---\nname: " + skill + "\ndescription: d\n---\n" + rel.Version + "\n",
		"README.md":                   "readme",
	}
	for name, body := range files {
		p := filepath.Join(out, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			return codeevalrelease.Fetched{}, err
		}
	}
	return codeevalrelease.Fetched{Dir: out, Asset: "a", SHA256: "s"}, nil
}

type codeEvalFixture struct {
	svc      *CodeEvalService
	releases *fakeCodeEvalReleases
	folder   codeevalrelease.Folder
	home     string
	hooks    string
	plugins  string
	skills   string
	mode     string
	badSmoke map[string]bool
	inUse    map[string]bool
}

func newCodeEvalFixture(t *testing.T, versions ...string) *codeEvalFixture {
	t.Helper()
	home := t.TempDir()
	fx := &codeEvalFixture{
		releases: &fakeCodeEvalReleases{versions: versions},
		folder:   codeevalrelease.Folder{Root: filepath.Join(home, ".local", "share", "codeeval")},
		home:     home,
		hooks:    filepath.Join(home, ".legato", "managed-hooks"),
		plugins:  filepath.Join(home, ".legato", "plugins"),
		skills:   filepath.Join(home, ".legato", "skills"),
		mode:     UpdateModeAsk,
		badSmoke: map[string]bool{},
		inUse:    map[string]bool{},
	}
	var mu sync.Mutex
	fx.svc = NewCodeEvalService(CodeEvalOptions{
		Folder: fx.folder, Releases: fx.releases,
		HooksDir: fx.hooks, PluginsDir: fx.plugins, SkillsDir: fx.skills,
		GOOS: "linux", GOARCH: "amd64",
		Mode: func(context.Context) string { mu.Lock(); defer mu.Unlock(); return fx.mode },
		Smoke: func(_ context.Context, dir, version string) error {
			if fx.badSmoke[version] {
				return errors.New("codeeval version: exit status 1")
			}
			body, err := os.ReadFile(filepath.Join(dir, "codeeval"))
			if err != nil || !strings.Contains(string(body), version) {
				return fmt.Errorf("not %s", version)
			}
			return nil
		},
		InUse: func() map[string]bool { return fx.inUse },
	})
	return fx
}

// read reads a file through the link Legato keeps in its folder.
func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(data)
}

func TestCodeEvalInstallLinksTheHookPluginAndSkillThroughCurrent(t *testing.T) {
	t.Parallel()
	fx := newCodeEvalFixture(t, "0.11.0")
	ctx := context.Background()
	if st := fx.svc.Status(ctx); st.State != CodeEvalMissing {
		t.Fatalf("before install: %s", st.State)
	}
	if err := fx.svc.Install(ctx, ""); err != nil {
		t.Fatal(err)
	}
	st := fx.svc.Status(ctx)
	if st.State != CodeEvalManaged || st.Version != "0.11.0" {
		t.Fatalf("after install: %+v", st)
	}
	current := fx.folder.Current()
	for path, want := range map[string]string{
		filepath.Join(fx.hooks, "codeeval"):             filepath.Join(current, "legato-hook"),
		filepath.Join(fx.plugins, "codeeval"):           filepath.Join(current, "legato-plugin"),
		filepath.Join(fx.skills, "codeeval-complexity"): filepath.Join(current, "legato-skill"),
	} {
		if got, err := os.Readlink(path); err != nil || got != want {
			t.Errorf("%s → %q, %v; want %s", path, got, err, want)
		}
	}
	if got := read(t, filepath.Join(fx.skills, "codeeval-complexity", "SKILL.md")); !strings.Contains(got, "name: codeeval-complexity") {
		t.Errorf("the skill folder holds %q", got)
	}
	if entries, _ := os.ReadDir(filepath.Join(fx.skills, "codeeval-complexity")); len(entries) != 1 {
		t.Errorf("the skill's folder holds more than SKILL.md: %v", entries)
	}
	for _, p := range st.Parts {
		if p.State != "linked" {
			t.Errorf("part %s is %s", p.Name, p.State)
		}
	}
}

func TestCodeEvalHookAndPluginFollowTheVersion(t *testing.T) {
	t.Parallel()
	fx := newCodeEvalFixture(t, "0.10.0")
	ctx := context.Background()
	if err := fx.svc.Install(ctx, ""); err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(fx.hooks, "codeeval", "HOOK.yaml")
	plugin := filepath.Join(fx.plugins, "codeeval", "PLUGIN.yaml")
	if !strings.Contains(read(t, hook), "0.10.0") || !strings.Contains(read(t, plugin), "0.10.0") {
		t.Fatal("the hook and plugin are not 0.10.0's")
	}
	fx.releases.publish("0.11.0")
	if err := fx.svc.Update(ctx); err != nil {
		t.Fatal(err)
	}
	// The links are the same files, named codeeval, so the on/off switches
	// kept by name in Settings still apply.
	if !strings.Contains(read(t, hook), "0.11.0") || !strings.Contains(read(t, plugin), "0.11.0") || !strings.Contains(read(t, filepath.Join(fx.folder.Current(), "codeeval")), "0.11.0") {
		t.Fatal("the binary, hook and plugin did not move to 0.11.0 together")
	}
	if st := fx.svc.Status(ctx); st.Previous != "0.10.0" || !st.CanRollback {
		t.Fatalf("after the update: %+v", st)
	}
}

func TestCodeEvalModesAgainstAFakeReleasesAPI(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("off looks for nothing", func(t *testing.T) {
		fx := newCodeEvalFixture(t, "0.10.0")
		fx.mode = UpdateModeOff
		fx.svc.tick(ctx)
		if fx.releases.latests != 0 || len(fx.releases.fetches) != 0 {
			t.Fatalf("off mode asked GitHub %d times", fx.releases.latests)
		}
	})

	t.Run("ask checks and offers it in Attention", func(t *testing.T) {
		fx := newCodeEvalFixture(t, "0.10.0")
		if err := fx.svc.Install(ctx, ""); err != nil {
			t.Fatal(err)
		}
		fx.releases.publish("0.11.0")
		fx.svc.tick(ctx)
		st := fx.svc.Status(ctx)
		if st.Version != "0.10.0" || !st.Available || st.Latest != "0.11.0" || st.CheckedAt.IsZero() {
			t.Fatalf("ask mode: %+v", st)
		}
		items := codeEvalItems(st)
		if len(items) != 1 || items[0].Title != "CodeEval 0.11.0 is available" || items[0].Actions[0].ID != "update" {
			t.Fatalf("Attention: %+v", items)
		}
		if err := NewCodeEvalAttentionAdapter(fx.svc).Execute(ctx, AttentionActionRequest{ActionID: "update"}); err != nil {
			t.Fatal(err)
		}
		if st := waitInstalled(t, fx.svc); st.Version != "0.11.0" || len(codeEvalItems(st)) != 0 {
			t.Fatalf("after Update: %+v", st)
		}
	})

	t.Run("auto installs the newer release", func(t *testing.T) {
		fx := newCodeEvalFixture(t, "0.10.0")
		fx.mode = UpdateModeAuto
		fx.svc.tick(ctx)
		if st := fx.svc.Status(ctx); st.Version != "0.10.0" {
			t.Fatalf("auto mode with nothing installed: %+v", st)
		}
		fx.releases.publish("0.11.0")
		fx.svc.tick(ctx)
		st := fx.svc.Status(ctx)
		if st.Version != "0.11.0" || st.Available {
			t.Fatalf("auto mode after a release: %+v", st)
		}
		if items := codeEvalItems(st); len(items) != 0 {
			t.Fatalf("auto mode raised %+v", items)
		}
	})
}

func TestCodeEvalRefusesToClobberAHandInstall(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newCodeEvalFixture(t, "0.11.0")
	fx.mode = UpdateModeAuto
	checkout := filepath.Join(fx.home, "Projects", "code-evaluator")
	_ = os.MkdirAll(filepath.Join(checkout, "bin"), 0o755)
	_ = os.MkdirAll(filepath.Join(checkout, "legato-hook"), 0o755)
	_ = os.MkdirAll(fx.folder.Root, 0o755)
	_ = os.MkdirAll(fx.hooks, 0o755)
	if err := os.Symlink(filepath.Join(checkout, "bin"), fx.folder.Current()); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(checkout, "legato-hook"), filepath.Join(fx.hooks, "codeeval")); err != nil {
		t.Fatal(err)
	}

	st := fx.svc.Status(ctx)
	if st.State != CodeEvalManual || len(st.Manual) != 2 || !strings.Contains(st.Manual[0], filepath.Join(checkout, "bin")) {
		t.Fatalf("a hand install: %+v", st)
	}
	if err := fx.svc.Install(ctx, ""); !errors.Is(err, ErrCodeEvalManual) {
		t.Fatalf("Install over a hand install: %v", err)
	}
	fx.svc.tick(ctx)
	if target, _ := os.Readlink(fx.folder.Current()); target != filepath.Join(checkout, "bin") {
		t.Fatalf("auto mode moved current to %s", target)
	}
	if len(fx.releases.fetches) != 0 {
		t.Fatal("auto mode fetched a release over a hand install")
	}

	// Let Legato manage it.
	if err := fx.svc.Manage(ctx); err != nil {
		t.Fatal(err)
	}
	st = fx.svc.Status(ctx)
	if st.State != CodeEvalManaged || st.Version != "0.11.0" {
		t.Fatalf("after Manage: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(checkout, "bin")); err != nil {
		t.Fatal("Manage removed the checkout")
	}
}

func TestCodeEvalManageMovesAHandMadeFolderAside(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newCodeEvalFixture(t, "0.11.0")
	plugin := filepath.Join(fx.plugins, "codeeval")
	_ = os.MkdirAll(plugin, 0o755)
	_ = os.WriteFile(filepath.Join(plugin, "PLUGIN.yaml"), []byte("mine"), 0o644)
	if st := fx.svc.Status(ctx); st.State != CodeEvalManual {
		t.Fatalf("a hand-made plugin folder: %s", st.State)
	}
	if err := fx.svc.Manage(ctx); err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(filepath.Join(fx.plugins, ".codeeval.replaced-*", "PLUGIN.yaml"))
	if len(matches) != 1 || read(t, matches[0]) != "mine" {
		t.Fatalf("the hand-made plugin was not moved aside: %v", matches)
	}
	if !strings.Contains(read(t, filepath.Join(plugin, "PLUGIN.yaml")), "0.11.0") {
		t.Fatal("the plugin is not the release's")
	}
}

func TestCodeEvalFailedSmokeCheckStaysOnThePreviousVersion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newCodeEvalFixture(t, "0.10.0")
	if err := fx.svc.Install(ctx, ""); err != nil {
		t.Fatal(err)
	}
	fx.releases.publish("0.11.0")
	fx.badSmoke["0.11.0"] = true
	fx.mode = UpdateModeAuto
	fx.svc.tick(ctx)
	st := fx.svc.Status(ctx)
	if st.Version != "0.10.0" || st.ErrorVersion != "0.11.0" || !strings.Contains(st.Error, "failed its check") {
		t.Fatalf("after a failed smoke check: %+v", st)
	}
	if fx.folder.Owned("0.11.0") {
		t.Fatal("the version that failed was kept")
	}
	items := codeEvalItems(st)
	if len(items) != 1 || items[0].Urgency != "high" || items[0].Title != "Installing CodeEval 0.11.0 failed" {
		t.Fatalf("Attention: %+v", items)
	}
	// Auto does not fetch it again every hour.
	fetches := len(fx.releases.fetches)
	fx.svc.tick(ctx)
	if len(fx.releases.fetches) != fetches {
		t.Fatal("auto mode tried the failed release again at once")
	}
	// Try again, once it is fixed, clears the error.
	fx.badSmoke["0.11.0"] = false
	if err := NewCodeEvalAttentionAdapter(fx.svc).Execute(ctx, AttentionActionRequest{ActionID: "update"}); err != nil {
		t.Fatal(err)
	}
	if st := waitInstalled(t, fx.svc); st.Version != "0.11.0" || st.Error != "" {
		t.Fatalf("after Try again: %+v", st)
	}
}

func TestCodeEvalRollbackHoldsTheVersionItLeaves(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newCodeEvalFixture(t, "0.10.0")
	if err := fx.svc.Rollback(ctx); !errors.Is(err, ErrCodeEvalNotManaged) {
		t.Fatalf("Rollback with nothing installed: %v", err)
	}
	if err := fx.svc.Install(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.Rollback(ctx); !errors.Is(err, ErrNoLastGood) {
		t.Fatalf("Rollback with no previous version: %v", err)
	}
	fx.releases.publish("0.11.0")
	if err := fx.svc.Update(ctx); err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	st := fx.svc.Status(ctx)
	if st.Version != "0.10.0" || st.Held != "0.11.0" || st.CanRollback || st.Available {
		t.Fatalf("after Rollback: %+v", st)
	}
	if !strings.Contains(read(t, filepath.Join(fx.hooks, "codeeval", "HOOK.yaml")), "0.10.0") {
		t.Fatal("the hook did not roll back with the binary")
	}
	fx.mode = UpdateModeAuto
	fx.svc.tick(ctx)
	if st := fx.svc.Status(ctx); st.Version != "0.10.0" {
		t.Fatalf("auto mode installed the held version again: %+v", st)
	}
	fx.releases.publish("0.12.0")
	fx.svc.tick(ctx)
	if st := fx.svc.Status(ctx); st.Version != "0.12.0" || st.Held != "" {
		t.Fatalf("auto mode with a release newer than the held one: %+v", st)
	}
}

func TestCodeEvalPrunesToTwoVersionsAndThoseAgentsRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newCodeEvalFixture(t)
	for _, v := range []string{"0.9.0", "0.10.0", "0.11.0"} {
		fx.releases.publish(v)
		if err := fx.svc.Install(ctx, ""); err != nil {
			t.Fatal(err)
		}
	}
	if got := fx.folder.Versions(); len(got) != 2 || got[0] != "0.11.0" || got[1] != "0.10.0" {
		t.Fatalf("versions kept: %v", got)
	}
	fx.inUse["0.10.0"] = true
	fx.releases.publish("0.12.0")
	if err := fx.svc.Install(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if got := fx.folder.Versions(); len(got) != 3 || got[2] != "0.10.0" {
		t.Fatalf("a version an agent runs was removed: %v", got)
	}
}

func TestCodeEvalInstallOfAnOlderVersion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newCodeEvalFixture(t, "0.10.0", "0.11.0")
	if err := fx.svc.Install(ctx, "0.10.0"); err != nil {
		t.Fatal(err)
	}
	if st := fx.svc.Status(ctx); st.Version != "0.10.0" {
		t.Fatalf("install --version 0.10.0: %+v", st)
	}
	if err := fx.svc.Update(ctx); err != nil {
		t.Fatal(err)
	}
	if st := fx.svc.Status(ctx); st.Version != "0.11.0" || st.Previous != "0.10.0" {
		t.Fatalf("update from 0.10.0: %+v", st)
	}
	if err := fx.svc.Update(ctx); !errors.Is(err, ErrNoUpdate) {
		t.Fatalf("update with nothing newer: %v", err)
	}
}

func TestCodeEvalPinAndUnpin(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newCodeEvalFixture(t, "0.11.0")
	if err := fx.svc.Install(ctx, ""); err != nil {
		t.Fatal(err)
	}
	dev := filepath.Join(fx.home, "Projects", "code-evaluator", "dist")
	_ = os.MkdirAll(filepath.Join(dev, "legato-hook"), 0o755)
	_ = os.WriteFile(filepath.Join(dev, "legato-hook", "HOOK.yaml"), []byte("dev"), 0o644)
	if err := fx.svc.Pin(ctx, dev); err == nil {
		t.Fatal("pinned a folder with no binary")
	}
	_ = os.WriteFile(filepath.Join(dev, "codeeval"), []byte("#!/bin/sh\n"), 0o755)
	if err := fx.svc.Pin(ctx, dev); err != nil {
		t.Fatal(err)
	}
	st := fx.svc.Status(ctx)
	if st.State != CodeEvalPinned || st.Pinned != dev || st.Path != dev {
		t.Fatalf("after Pin: %+v", st)
	}
	if read(t, filepath.Join(fx.hooks, "codeeval", "HOOK.yaml")) != "dev" {
		t.Fatal("the hook does not follow the pinned build")
	}
	fx.releases.publish("0.12.0")
	fx.mode = UpdateModeAuto
	fx.svc.tick(ctx)
	if st := fx.svc.Status(ctx); st.State != CodeEvalPinned || len(fx.releases.fetches) != 1 {
		t.Fatalf("auto mode moved a pin: %+v", st)
	}
	if err := fx.svc.Install(ctx, ""); !errors.Is(err, ErrCodeEvalPinned) {
		t.Fatalf("Install while pinned: %v", err)
	}
	if err := fx.svc.Unpin(ctx); err != nil {
		t.Fatal(err)
	}
	if st := fx.svc.Status(ctx); st.State != CodeEvalManaged || st.Version != "0.11.0" {
		t.Fatalf("after Unpin: %+v", st)
	}
	if err := fx.svc.Unpin(ctx); !errors.Is(err, ErrCodeEvalNotPinned) {
		t.Fatalf("Unpin twice: %v", err)
	}
}

func TestCodeEvalOnAPlatformWithNoBuild(t *testing.T) {
	t.Parallel()
	fx := newCodeEvalFixture(t, "0.11.0")
	fx.svc.opts.GOOS, fx.svc.opts.GOARCH = "darwin", "amd64"
	ctx := context.Background()
	if st := fx.svc.Status(ctx); st.State != CodeEvalUnsupported {
		t.Fatalf("darwin/amd64: %s", st.State)
	}
	if err := fx.svc.Install(ctx, ""); !errors.Is(err, codeevalrelease.ErrUnsupportedPlatform) {
		t.Fatalf("Install on darwin/amd64: %v", err)
	}
	fx.mode = UpdateModeAuto
	fx.svc.tick(ctx)
	if fx.releases.latests != 0 {
		t.Fatal("an unsupported platform looked for releases")
	}
}

func TestCodeEvalSkillLinkFollowsARenamedSkill(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newCodeEvalFixture(t, "0.10.0")
	if err := fx.svc.Install(ctx, ""); err != nil {
		t.Fatal(err)
	}
	fx.releases.skillName = "codeeval"
	fx.releases.publish("0.11.0")
	if err := fx.svc.Update(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(fx.skills, "codeeval-complexity")); err == nil {
		t.Fatal("the old skill's link was left")
	}
	if !strings.Contains(read(t, filepath.Join(fx.skills, "codeeval", "SKILL.md")), "0.11.0") {
		t.Fatal("the new skill is not linked")
	}
}

func TestCodeEvalVersionsInUseReadsTheHooksEnvFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root := filepath.Join(dir, "codeeval")
	_ = os.MkdirAll(root, 0o755)
	caps := filepath.Join(dir, "capabilities")
	env := filepath.Join(caps, "exec-1", "claude-code", "legato-hooks", "env", "codeeval.env")
	_ = os.MkdirAll(filepath.Dir(env), 0o755)
	_ = os.WriteFile(env, []byte("LEGATO_HOOK_NAME=codeeval\nLEGATO_HOOK_PATH_CODEEVAL="+filepath.Join(root, "0.10.0")+"\nLEGATO_HOOK_RESOURCE_X=/a:"+filepath.Join(root, "0.9.0", "bin")+"\n"), 0o444)
	got := CodeEvalVersionsInUse(caps, root)()
	if len(got) != 2 || !got["0.10.0"] || !got["0.9.0"] {
		t.Fatalf("in use: %v", got)
	}
}

// codeEvalReleaseFolder is a release's folder with a fake binary that
// answers version and analyze as CodeEval does, and the release's manifests.
func codeEvalReleaseFolder(t *testing.T, version, versionSays string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"codeeval": "#!/bin/sh\ncase \"$1\" in\nversion) echo 'codeeval " + versionSays + " (scoring/v1)';;\nanalyze) git -C \"$3\" rev-parse HEAD >/dev/null || exit 1;;\n*) exit 2;;\nesac\n",
		"legato-hook/HOOK.yaml": `name: codeeval
description: CodeEval quick analysis
agent_tools: [claude-code, chimera]
requires:
  paths:
    - name: codeeval
      path: ~/.local/share/codeeval/current
events:
  stop:
    command: ./stop-analyze.sh
    timeout: 45
`,
		"legato-hook/stop-analyze.sh": "#!/bin/sh\n",
		"legato-plugin/PLUGIN.yaml": `name: codeeval
description: CodeEval's report
adds:
  agent_button:
    label: CodeEval
    page: index.html
requires:
  paths:
    - name: codeeval
      path: ~/.local/share/codeeval/current
  commands: [git]
actions:
  analyze:
    command: [./run.sh]
    timeout: 600
    args:
      from: {type: commit, required: true}
`,
		"legato-plugin/run.sh":     "#!/bin/sh\n",
		"legato-plugin/index.html": "<p>x</p>",
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCodeEvalSmokeRunsTheBinaryAndChecksTheManifests(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	if err := CodeEvalSmoke(ctx, codeEvalReleaseFolder(t, "0.11.0", "0.11.0"), "0.11.0"); err != nil {
		t.Fatalf("a good release: %v", err)
	}
	if err := CodeEvalSmoke(ctx, codeEvalReleaseFolder(t, "0.11.0", "0.10.0"), "0.11.0"); err == nil || !strings.Contains(err.Error(), "not 0.11.0") {
		t.Fatalf("a binary that says another version: %v", err)
	}
	broken := codeEvalReleaseFolder(t, "0.11.0", "0.11.0")
	_ = os.WriteFile(filepath.Join(broken, "legato-hook", "HOOK.yaml"), []byte("name: codeeval\ntimout: 3\n"), 0o644)
	if err := CodeEvalSmoke(ctx, broken, "0.11.0"); err == nil || !strings.Contains(err.Error(), "legato-hook") {
		t.Fatalf("a broken hook manifest: %v", err)
	}
	failing := codeEvalReleaseFolder(t, "0.11.0", "0.11.0")
	_ = os.WriteFile(filepath.Join(failing, "codeeval"), []byte("#!/bin/sh\n[ \"$1\" = version ] && echo 'codeeval 0.11.0' && exit 0\necho boom >&2; exit 1\n"), 0o755)
	if err := CodeEvalSmoke(ctx, failing, "0.11.0"); err == nil || !strings.Contains(err.Error(), "analyze") {
		t.Fatalf("an analyze that fails: %v", err)
	}
}

func TestCodeEvalPinMovesAFolderShapedCurrentAside(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newCodeEvalFixture(t, "0.11.0")
	current := fx.svc.opts.Folder.Current()
	_ = os.MkdirAll(current, 0o755)
	_ = os.WriteFile(filepath.Join(current, "codeeval"), []byte("mine"), 0o755)
	dev := filepath.Join(fx.home, "Projects", "code-evaluator", "dist")
	_ = os.MkdirAll(dev, 0o755)
	_ = os.WriteFile(filepath.Join(dev, "codeeval"), []byte("#!/bin/sh\n"), 0o755)
	if err := fx.svc.Pin(ctx, dev); err != nil {
		t.Fatalf("Pin over a folder-shaped current: %v", err)
	}
	if st := fx.svc.Status(ctx); st.State != CodeEvalPinned || st.Path != dev {
		t.Fatalf("after Pin: %+v", st)
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(current), ".current.replaced-*", "codeeval"))
	if len(matches) != 1 || read(t, matches[0]) != "mine" {
		t.Fatalf("the hand-made current was not moved aside: %v", matches)
	}
}

// devBuild makes a folder with a codeeval binary, as a pin needs.
func devBuild(t *testing.T, dir string) string {
	t.Helper()
	_ = os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "codeeval"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A pin of a folder inside the install folder (a hand build's hash-named
// folder, or a version Legato placed) stays a pin: auto mode and Manage
// leave it alone.
func TestCodeEvalAPinInsideTheInstallFolderStaysAPin(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newCodeEvalFixture(t, "0.10.0")
	if err := fx.svc.Install(ctx, ""); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{devBuild(t, filepath.Join(fx.folder.Root, "06e7107")) + "/", fx.folder.VersionDir("0.10.0")} {
		if err := fx.svc.Pin(ctx, dir); err != nil {
			t.Fatal(err)
		}
		if st := fx.svc.Status(ctx); st.State != CodeEvalPinned {
			t.Fatalf("pinned to %s: %s %v", dir, st.State, st.Manual)
		}
	}
	fx.releases.publish("0.11.0")
	fx.mode = UpdateModeAuto
	fx.svc.tick(ctx)
	if err := fx.svc.Manage(ctx); !errors.Is(err, ErrCodeEvalPinned) {
		t.Fatalf("Manage over a pin: %v", err)
	}
	if st := fx.svc.Status(ctx); st.State != CodeEvalPinned || st.Path != fx.folder.VersionDir("0.10.0") {
		t.Fatalf("the pin moved: %+v", st)
	}
}

// A hook put there by hand does not hide a pin, and Manage still leaves the
// pin alone.
func TestCodeEvalAPinBesideAHandMadeHookIsStillAPin(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newCodeEvalFixture(t, "0.11.0")
	_ = os.MkdirAll(fx.hooks, 0o755)
	if err := os.Symlink(fx.home, filepath.Join(fx.hooks, "codeeval")); err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.Pin(ctx, devBuild(t, filepath.Join(fx.home, "dev"))); err != nil {
		t.Fatal(err)
	}
	if st := fx.svc.Status(ctx); st.State != CodeEvalPinned {
		t.Fatalf("pinned beside a hand-made hook: %s", st.State)
	}
	if err := fx.svc.Manage(ctx); !errors.Is(err, ErrCodeEvalPinned) {
		t.Fatalf("Manage over a pin: %v", err)
	}
}

// Unpinning a pin made over a hand-made folder brings that folder back.
func TestCodeEvalUnpinBringsBackAFolderThePinMovedAside(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newCodeEvalFixture(t, "0.11.0")
	devBuild(t, fx.folder.Current())
	_ = os.WriteFile(filepath.Join(fx.folder.Current(), "mine"), []byte("mine"), 0o644)
	if err := fx.svc.Pin(ctx, devBuild(t, filepath.Join(fx.home, "dev"))); err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.Unpin(ctx); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(fx.folder.Current(), "mine")) != "mine" {
		t.Fatal("the hand-made folder is not back")
	}
}

// Unpin ends a pin whose current is gone, or that the operator has pointed
// elsewhere by hand; it leaves current as the operator left it.
func TestCodeEvalUnpinLeavesACurrentTheOperatorChanged(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newCodeEvalFixture(t, "0.11.0")
	dev := devBuild(t, filepath.Join(fx.home, "dev"))
	if err := fx.svc.Pin(ctx, dev); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(fx.folder.Current())
	if err := fx.svc.Unpin(ctx); err != nil {
		t.Fatalf("Unpin with current gone: %v", err)
	}
	if st := fx.svc.Status(ctx); st.State != CodeEvalMissing || st.Pinned != "" {
		t.Fatalf("after Unpin: %+v", st)
	}

	if err := fx.svc.Pin(ctx, dev); err != nil {
		t.Fatal(err)
	}
	other := devBuild(t, filepath.Join(fx.home, "other"))
	if err := codeevalrelease.ReplaceLink(fx.folder.Current(), other); err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.Unpin(ctx); err != nil {
		t.Fatal(err)
	}
	if target, _ := os.Readlink(fx.folder.Current()); target != other {
		t.Fatalf("Unpin moved the operator's current to %q", target)
	}
}

// waitInstalled waits for a started install to end.
func waitInstalled(t *testing.T, svc *CodeEvalService) CodeEvalStatus {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if st := svc.Status(context.Background()); !st.Installing {
			return st
		}
	}
	t.Fatal("the install did not end")
	return CodeEvalStatus{}
}

// Start answers at once, already installing, and an install that fails
// before it has a release (GitHub refused the lookup) still says why.
func TestCodeEvalStartAnswersAtOnceAndKeepsEveryFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newCodeEvalFixture(t, "0.11.0")
	fx.releases.latestErr = errors.New("403 rate limit exceeded")
	st, err := fx.svc.Start(ctx, "", false)
	if err != nil || !st.Installing {
		t.Fatalf("Start: %v %+v", err, st)
	}
	if st := waitInstalled(t, fx.svc); !strings.Contains(st.Error, "rate limit") {
		t.Fatalf("the failed lookup is not the status's error: %+v", st)
	}
	if st, err := fx.svc.Start(ctx, "9.9.9", false); err != nil || !st.Installing {
		t.Fatalf("Start of a version there is none of: %v", err)
	}
	if st := waitInstalled(t, fx.svc); st.Error == "" || st.ErrorVersion != "9.9.9" {
		t.Fatalf("a version there is none of is not the status's error: %q %q", st.ErrorVersion, st.Error)
	}
}

// A status polled while an install ends never says it is over before it
// has the install's outcome: each round's failure names its round.
func TestCodeEvalStatusNeverSaysInstallingIsOverWithoutItsOutcome(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newCodeEvalFixture(t, "0.11.0")
	for round := range 200 {
		want := fmt.Sprintf("refused round %d", round)
		fx.releases.mu.Lock()
		fx.releases.latestErr = errors.New(want)
		fx.releases.mu.Unlock()
		if _, err := fx.svc.Start(ctx, "", false); err != nil {
			t.Fatalf("round %d: Start: %v", round, err)
		}
		for st := fx.svc.Status(ctx); ; st = fx.svc.Status(ctx) {
			if !st.Installing {
				if st.Error != want {
					t.Fatalf("round %d: not installing, but the error is %q", round, st.Error)
				}
				break
			}
		}
	}
}

// Start refuses at once what an install would refuse without a download,
// and a second install while one runs.
func TestCodeEvalStartRefusesAtOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newCodeEvalFixture(t, "0.11.0")
	fx.svc.mu.Lock()
	fx.svc.installing = true
	fx.svc.mu.Unlock()
	if _, err := fx.svc.Start(ctx, "", false); !errors.Is(err, ErrCodeEvalInstalling) {
		t.Fatalf("Start while installing: %v", err)
	}
	fx.svc.mu.Lock()
	fx.svc.installing = false
	fx.svc.mu.Unlock()

	devBuild(t, fx.folder.Current())
	if _, err := fx.svc.Start(ctx, "", false); !errors.Is(err, ErrCodeEvalManual) {
		t.Fatalf("Start over a hand install: %v", err)
	}
	fx.svc.opts.GOOS, fx.svc.opts.GOARCH = "darwin", "amd64"
	if _, err := fx.svc.Start(ctx, "", true); !errors.Is(err, codeevalrelease.ErrUnsupportedPlatform) {
		t.Fatalf("Manage on a platform with no build: %v", err)
	}
	if st := fx.svc.Status(ctx); st.Installing {
		t.Fatal("a refused Start left the service installing")
	}
}

// An install its caller gave up on is not a failed release: nothing is
// recorded, so auto mode does not hold the release back for a day.
func TestCodeEvalACancelledInstallIsNotAFailure(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fx := newCodeEvalFixture(t, "0.11.0")
	if err := fx.svc.Install(ctx, ""); err == nil {
		t.Fatal("a cancelled install worked")
	}
	if st := fx.svc.Status(context.Background()); st.Error != "" {
		t.Fatalf("a cancelled install was recorded: %q", st.Error)
	}
}

// The smoke check takes codeeval version's version as a whole word.
func TestCodeEvalSmokeReadsTheVersionAsAWord(t *testing.T) {
	t.Parallel()
	for out, want := range map[string]bool{
		"codeeval 0.11.0\n":                true,
		"codeeval v0.11.0 (abc123)\n":      true,
		"codeeval 0.11.01\n":               false,
		"codeeval 0.11.0-dirty\n":          false,
		"something else 0.11.0\ncodeeval ": false,
	} {
		if got := saysVersion(out, "0.11.0"); got != want {
			t.Errorf("saysVersion(%q) = %v", out, got)
		}
	}
}

// The smoke check runs a binary just downloaded: it gets no secret of
// Legato's and no git variable of the caller's.
func TestCodeEvalSmokeRunsWithoutSecretsOrGitVariables(t *testing.T) {
	t.Parallel()
	env := smokeEnv([]string{"PATH=/bin", "HOME=/h", "LEGATO_SECRETS_PASSPHRASE=x", "OP_SERVICE_ACCOUNT_TOKEN=y", "GIT_DIR=/elsewhere", "XDG_CACHE_HOME=/c"})
	got := strings.Join(env, " ")
	for _, gone := range []string{"PASSPHRASE", "OP_SERVICE", "GIT_DIR"} {
		if strings.Contains(got, gone) {
			t.Errorf("the smoke check's environment has %s: %s", gone, got)
		}
	}
	for _, kept := range []string{"PATH=/bin", "HOME=/h", "XDG_CACHE_HOME=/c", "GIT_CONFIG_NOSYSTEM=1"} {
		if !strings.Contains(got, kept) {
			t.Errorf("the smoke check's environment lacks %s: %s", kept, got)
		}
	}
}
