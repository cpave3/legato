package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
)

// fakeOb is a machine with npm, node and, when installed, ob, each a shell
// script that keeps its state in files: state/listed is the version npm
// lists (absent: npm lists none), state/node is node's version, and
// state/fail makes npm install fail. npm install -g obsidian-headless@<v>
// writes ob into prefix/bin and lists <v>. Every npm call is appended to
// state/calls. The scripts set their own PATH, so the search path they are
// found on holds only these folders and the tests can run in parallel.
type fakeOb struct {
	t      *testing.T
	tools  string // npm and node
	prefix string // npm prefix -g; ob goes in prefix/bin
	state  string
}

const fakeNpmScript = `#!/bin/sh
PATH=/usr/bin:/bin
s="STATE"
echo "npm $*" >> "$s/calls"
case "$1 $2" in
"ls -g")
  if [ -f "$s/garbled" ]; then echo "npm warn not json"; exit 1; fi
  if [ -f "$s/listed" ]; then printf '{"dependencies":{"obsidian-headless":{"version":"%s"}}}\n' "$(cat "$s/listed")"; else echo '{}'; exit 1; fi ;;
"prefix -g") echo "PREFIX" ;;
"install -g")
  if [ -f "$s/fail" ]; then echo "npm error code EACCES" >&2; echo "npm error The operation was rejected by your operating system." >&2; exit 243; fi
  mkdir -p "PREFIX/bin"
  printf '#!/bin/sh\nexit 0\n' > "PREFIX/bin/ob"; chmod +x "PREFIX/bin/ob"
  echo "${3#obsidian-headless@}" > "$s/listed"
  echo "added 1 package" ;;
*) exit 2 ;;
esac
`

const fakeNodeScript = `#!/bin/sh
PATH=/usr/bin:/bin
echo "v$(cat "STATE/node")"
`

func newFakeOb(t *testing.T) *fakeOb {
	t.Helper()
	root := t.TempDir()
	f := &fakeOb{t: t, tools: filepath.Join(root, "tools"), prefix: filepath.Join(root, "prefix"), state: filepath.Join(root, "state")}
	for _, dir := range []string{f.tools, f.prefix, f.state} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	replace := strings.NewReplacer("STATE", f.state, "PREFIX", f.prefix)
	f.write(filepath.Join(f.tools, "npm"), replace.Replace(fakeNpmScript))
	f.write(filepath.Join(f.tools, "node"), replace.Replace(fakeNodeScript))
	f.set("node", "22.11.0")
	return f
}

func (f *fakeOb) write(path, script string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakeOb) set(name, value string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.state, name), []byte(value), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// install puts an ob npm lists as version where npm installs it.
func (f *fakeOb) install(version string) {
	f.write(filepath.Join(f.prefix, "bin", "ob"), "#!/bin/sh\nexit 0\n")
	f.set("listed", version)
}

// path is the search path: npm and node, then npm's bin folder.
func (f *fakeOb) path() string { return f.tools + ":" + filepath.Join(f.prefix, "bin") }

func (f *fakeOb) calls() []string {
	data, _ := os.ReadFile(filepath.Join(f.state, "calls"))
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// installs are the npm calls that install or remove a package.
func (f *fakeOb) installs() []string {
	var out []string
	for _, c := range f.calls() {
		if strings.HasPrefix(c, "npm install") || strings.HasPrefix(c, "npm uninstall") || strings.HasPrefix(c, "npm i ") {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeOb) tool(runSync bool) *ObsidianHeadless {
	return NewObsidianHeadless(ObOptions{Path: f.path(), RunSync: func() bool { return runSync }})
}

func TestObIsReportedAgainstTheTestedVersion(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		setup   func(f *fakeOb)
		state   string
		managed bool
		version string
		detail  string
		label   string
	}{
		{"missing", func(f *fakeOb) {}, ToolMissing, false, "", "", ""},
		{"not installed with npm", func(f *fakeOb) { f.write(filepath.Join(f.prefix, "bin", "ob"), "#!/bin/sh\n") },
			ToolUnmanaged, false, "", "not installed with npm, so Legato leaves it alone", ""},
		{"tested", func(f *fakeOb) { f.install("0.0.14") }, UpdateUpToDate, true, "0.0.14", "", ""},
		{"older", func(f *fakeOb) { f.install("0.0.9") }, UpdateAvailable, true, "0.0.9",
			"installed 0.0.9 is older than the tested 0.0.14", "Move ob to 0.0.14"},
		{"newer", func(f *fakeOb) { f.install("0.1.0") }, UpdateAvailable, true, "0.1.0",
			"installed 0.1.0 is newer than the tested 0.0.14", "Move ob to 0.0.14"},
		{"unreadable version", func(f *fakeOb) { f.install("0.0.15-beta") }, UpdateAvailable, true, "0.0.15-beta",
			"installed 0.0.15-beta differs from the tested 0.0.14", "Move ob to 0.0.14"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFakeOb(t)
			tc.setup(f)
			got := f.tool(true).Check(context.Background())
			if got.Name != "ob" || got.State != tc.state || got.Managed != tc.managed || got.Version != tc.version ||
				got.Latest != ObsidianHeadlessTested || got.Detail != tc.detail || got.ActionLabel != tc.label ||
				got.Available != (tc.state == UpdateAvailable) {
				t.Fatalf("checked = %+v", got)
			}
		})
	}
}

func TestApplyMovesObToTheTestedVersionWithNpm(t *testing.T) {
	t.Parallel()
	for _, installed := range []string{"0.0.9", "0.1.0"} {
		t.Run(installed, func(t *testing.T) {
			t.Parallel()
			f := newFakeOb(t)
			f.install(installed)
			ob := f.tool(true)
			if err := ob.Apply(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got := f.installs(); len(got) != 1 || got[0] != "npm install -g obsidian-headless@0.0.14" {
				t.Fatalf("npm was asked %q", got)
			}
			if got := ob.Status(); got.State != UpdateUpToDate || got.Version != "0.0.14" {
				t.Fatalf("after Apply = %+v", got)
			}
		})
	}
}

func TestObWithoutAUsableNpmIsLeftAloneOrFails(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	noNpm := newFakeOb(t)
	noNpm.install("0.0.9")
	if err := os.Remove(filepath.Join(noNpm.tools, "npm")); err != nil {
		t.Fatal(err)
	}
	if got := noNpm.tool(true).Check(ctx); got.State != ToolUnmanaged || got.Managed || got.Detail != "npm not found" {
		t.Fatalf("without npm = %+v", got)
	}

	garbled := newFakeOb(t)
	garbled.install("0.0.9")
	garbled.set("garbled", "")
	if got := garbled.tool(true).Check(ctx); got.State != UpdateFailed || got.Managed || !strings.Contains(got.Error, "npm ls") {
		t.Fatalf("with npm printing no JSON = %+v", got)
	}
}

func TestAnObOtherThanNpmsIsLeftAlone(t *testing.T) {
	t.Parallel()
	f := newFakeOb(t)
	f.install("0.0.9")
	other := filepath.Join(t.TempDir(), "ob")
	f.write(other, "#!/bin/sh\n")
	ob := NewObsidianHeadless(ObOptions{Path: filepath.Dir(other) + ":" + f.path()})

	got := ob.Check(context.Background())
	if got.State != ToolUnmanaged || got.Managed || !strings.Contains(got.Detail, other) || !strings.Contains(got.Detail, filepath.Join(f.prefix, "bin", "ob")) {
		t.Fatalf("checked = %+v", got)
	}
	if err := ob.Apply(context.Background()); !errors.Is(err, ErrToolNotManaged) {
		t.Fatalf("Apply = %v, want ErrToolNotManaged", err)
	}
	if got := f.installs(); len(got) != 0 {
		t.Fatalf("npm was asked %q", got)
	}
}

func TestApplyRefusesANodeOlderThan22(t *testing.T) {
	t.Parallel()
	f := newFakeOb(t)
	f.install("0.0.9")
	f.set("node", "20.11.1")

	err := f.tool(true).Apply(context.Background())
	if err == nil || err.Error() != "obsidian-headless needs Node 22 or newer (found v20.11.1)" {
		t.Fatalf("Apply = %v", err)
	}
	if got := f.installs(); len(got) != 0 {
		t.Fatalf("npm was asked %q", got)
	}
}

func TestObIsQuietWhileLegatoDoesNotRunObsidianSync(t *testing.T) {
	t.Parallel()
	f := newFakeOb(t)
	f.install("0.0.9")
	runSync := false
	ob := NewObsidianHeadless(ObOptions{Path: f.path(), RunSync: func() bool { return runSync }})

	if got := ob.Check(context.Background()); !got.Quiet {
		t.Fatalf("with run_sync off = %+v", got)
	}
	runSync = true
	if got := ob.Status(); got.Quiet {
		t.Fatalf("Status after run_sync went on = %+v", got)
	}
}

func TestInAutoModeTheUpdaterNeverInstallsOb(t *testing.T) {
	t.Parallel()
	for _, installed := range []string{"", "0.0.9", "0.1.0"} {
		t.Run("installed "+installed, func(t *testing.T) {
			t.Parallel()
			fake := newFakeOb(t)
			if installed != "" {
				fake.install(installed)
			}
			ob := fake.tool(true)
			f := newUpdater(t, "v1.3.0", func(o *UpdateOptions) { o.Tools = []ManagedTool{ob} })
			if err := f.svc.SetMode(context.Background(), UpdateModeAuto); err != nil {
				t.Fatal(err)
			}
			running(t, f)

			// The tools are kept current before Legato's own release is
			// looked for, in the same round.
			eventually(t, "a round of checks", func() bool { return f.releases.checkCount() > 0 })
			if got := fake.installs(); len(got) != 0 {
				t.Fatalf("npm was asked %q", got)
			}
			if installed != "" && ob.Status().Version != installed {
				t.Fatalf("ob = %+v", ob.Status())
			}
		})
	}
}

func TestObOffItsTestedVersionAsksTheOperatorWhileLegatoRunsObsidianSync(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{UpdateModeAsk, UpdateModeAuto} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			fake := newFakeOb(t)
			fake.install("0.1.0")
			runSync := true
			ob := NewObsidianHeadless(ObOptions{Path: fake.path(), RunSync: func() bool { return runSync }})
			f := newUpdater(t, "v1.3.0", func(o *UpdateOptions) { o.Tools = []ManagedTool{ob} })
			ctx := context.Background()
			if err := f.svc.SetMode(ctx, mode); err != nil {
				t.Fatal(err)
			}
			if _, err := f.svc.Check(ctx); err != nil {
				t.Fatal(err)
			}
			if got := f.svc.Status(ctx).Tools[0]; !got.RequiresConsent {
				t.Fatalf("status = %+v", got)
			}

			attention, items := updateItems(t, f)
			var item *AttentionItem
			for i := range items {
				if items[i].SourceKey == "tool-update:ob" {
					item = &items[i]
				}
			}
			if item == nil || item.Title != "Move ob to 0.0.14" || item.Detail != "installed 0.1.0 is newer than the tested 0.0.14" ||
				len(item.Actions) == 0 || item.Actions[0].Label != "Move ob to 0.0.14" {
				t.Fatalf("items = %+v", items)
			}
			if err := attention.Execute(ctx, item.ID, AttentionActionRequest{ActionID: "update", ExpectedRevision: item.SourceRevision}); err != nil {
				t.Fatal(err)
			}
			if got := ob.Status(); got.Version != "0.0.14" {
				t.Fatalf("ob after the action = %+v", got)
			}

			fake.install("0.1.0")
			ob.Check(ctx)
			runSync = false
			if _, items := updateItems(t, f); len(items) != 0 {
				t.Fatalf("items with run_sync off = %+v", items)
			}
		})
	}
}

func TestApplyingAToolTellsTheProcessItChanged(t *testing.T) {
	t.Parallel()
	fake := newFakeOb(t)
	fake.install("0.0.9")
	bus := events.New()
	changed := bus.Subscribe(events.EventToolsChanged)
	f := newUpdater(t, "v1.3.0", func(o *UpdateOptions) { o.Tools = []ManagedTool{fake.tool(true)}; o.Bus = bus })

	if err := f.svc.ApplyTool(context.Background(), "ob"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
	case <-time.After(2 * time.Second):
		t.Fatal("no EventToolsChanged after the tool moved")
	}
}
