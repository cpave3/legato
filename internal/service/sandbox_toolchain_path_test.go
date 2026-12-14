package service

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/sandbox"
)

// An agent's sandbox names the toolchain folders it shows, mise's shims
// among them, and where mise keeps its folders.
func TestAnAgentSandboxPutsAnExistingMiseShimsFolderOnItsToolchainPath(t *testing.T) {
	t.Parallel()
	in := baseInput()
	fs := in.FS.(fakeFS)
	fs["/var/home/me/.local/share/mise"] = "dir"
	fs["/var/home/me/.local/share/mise/shims"] = "dir"
	fs["/var/home/me/.config/mise"] = "dir"
	fs["/var/home/me/.cargo/bin"] = "dir"
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	want := "/var/home/me/.local/bin:/var/home/me/.cargo/bin:/var/home/me/.local/share/mise/shims"
	if got := plan.Setenv[ToolchainPathVar]; got != want {
		t.Errorf("%s = %q, want %q", ToolchainPathVar, got, want)
	}
	if plan.Setenv["MISE_DATA_DIR"] != "/var/home/me/.local/share/mise" || plan.Setenv["MISE_CONFIG_DIR"] != "/var/home/me/.config/mise" {
		t.Errorf("MISE_DATA_DIR = %q, MISE_CONFIG_DIR = %q", plan.Setenv["MISE_DATA_DIR"], plan.Setenv["MISE_CONFIG_DIR"])
	}
}

func TestAnAgentSandboxLeavesOutAMissingMiseShimsFolder(t *testing.T) {
	t.Parallel()
	plan, err := BuildSandboxPlan(baseInput())
	if err != nil {
		t.Fatal(err)
	}
	if got := plan.Setenv[ToolchainPathVar]; got != "/var/home/me/.local/bin" {
		t.Errorf("%s = %q, want only ~/.local/bin", ToolchainPathVar, got)
	}
	if _, ok := plan.Setenv["MISE_DATA_DIR"]; ok {
		t.Error("MISE_DATA_DIR set without a mise folder")
	}
}

// mise's folders where its variables put them, outside the home folder's
// defaults, are mounted and named.
func TestAnAgentSandboxShowsMiseWhereItsVariablesPutIt(t *testing.T) {
	t.Parallel()
	in := baseInput()
	in.MiseDataDir, in.MiseConfigDir = "/opt/mise", "/var/home/me/dotfiles/mise"
	fs := in.FS.(fakeFS)
	fs["/opt/mise"], fs["/opt/mise/shims"], fs["/var/home/me/dotfiles/mise"] = "dir", "dir", "dir"
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	if got := plan.Setenv[ToolchainPathVar]; !strings.Contains(got, "/opt/mise/shims") {
		t.Errorf("%s = %q", ToolchainPathVar, got)
	}
	m := mounted(plan)
	if m["/var/home/me/dotfiles/mise"].Kind != sandbox.ReadOnly || plan.Setenv["MISE_CONFIG_DIR"] != "/var/home/me/dotfiles/mise" {
		t.Errorf("config mount %+v, MISE_CONFIG_DIR %q", m["/var/home/me/dotfiles/mise"], plan.Setenv["MISE_CONFIG_DIR"])
	}
}

// Without the default mounts no toolchain folder is shown, so none is
// named.
func TestAnAgentSandboxWithoutDefaultMountsNamesNoToolchains(t *testing.T) {
	t.Parallel()
	in := baseInput()
	in.DefaultMounts = false
	in.FS.(fakeFS)["/var/home/me/.local/share/mise/shims"] = "dir"
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := plan.Setenv[ToolchainPathVar]; ok {
		t.Errorf("%s = %q without default mounts", ToolchainPathVar, got)
	}
}

func TestMiseDirsFollowMisesOwnVariables(t *testing.T) {
	t.Parallel()
	env := func(vars map[string]string) func(string) string { return func(k string) string { return vars[k] } }
	for _, tc := range []struct {
		vars         map[string]string
		data, config string
	}{
		{nil, "/h/.local/share/mise", "/h/.config/mise"},
		{map[string]string{"XDG_DATA_HOME": "/x/data", "XDG_CONFIG_HOME": "/x/config"}, "/x/data/mise", "/x/config/mise"},
		{map[string]string{"XDG_DATA_HOME": "/x/data", "MISE_DATA_DIR": "/m/data", "MISE_CONFIG_DIR": "/m/config"}, "/m/data", "/m/config"},
		{map[string]string{"XDG_DATA_HOME": "relative", "MISE_DATA_DIR": "relative"}, "/h/.local/share/mise", "/h/.config/mise"},
	} {
		data, config := MiseDirs("/h", env(tc.vars))
		if data != tc.data || config != tc.config {
			t.Errorf("%v: %s, %s; want %s, %s", tc.vars, data, config, tc.data, tc.config)
		}
	}
}

// A command step's PATH holds the toolchain folders its sandbox shows,
// mise's shims among them, and not those that do not exist.
func TestACommandStepsPathHoldsAnExistingMiseShimsFolder(t *testing.T) {
	t.Parallel()
	for _, withMise := range []bool{true, false} {
		root := t.TempDir()
		home := filepath.Join(root, "home")
		dirs := []string{".local/bin"}
		if withMise {
			dirs = append(dirs, ".local/share/mise/shims", ".config/mise")
		}
		for _, dir := range dirs {
			if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		work := filepath.Join(root, "work")
		_ = os.MkdirAll(work, 0o755)
		box := PluginSandbox{Base: SandboxPlanInput{Home: home, DataDir: filepath.Join(root, "data"), ScratchDir: filepath.Join(root, "scratch")}}
		in, err := box.commandInput(SandboxedCommand{Dir: work})
		if err != nil {
			t.Fatal(err)
		}
		plan, err := BuildSandboxPlan(in)
		if err != nil {
			t.Fatal(err)
		}
		real := HostFS{}.Real(home)
		path := strings.Split(commandPath(plan), ":")
		shims := filepath.Join(real, ".local/share/mise/shims")
		if has := slices.Contains(path, shims); has != withMise {
			t.Errorf("mise %v: PATH %v holds the shims: %v", withMise, path, has)
		}
		if !slices.Contains(path, filepath.Join(real, ".local/bin")) || slices.Contains(path, filepath.Join(real, "go/bin")) {
			t.Errorf("PATH %v", path)
		}
	}
}

// The launch line's PATH word adds what PATH lacks, after Legato's gh
// wrapper, and leaves what it has where it is, in every shell a pane runs.
func TestTheToolchainPathWordAddsWhatPathLacksAfterTheWrapper(t *testing.T) {
	t.Parallel()
	dirs := []string{"/h/.local/bin", "/h/mise shims", "/h/.bun/bin"}
	cases := []struct{ path, first, want string }{
		{"/w:/usr/bin:/h/.local/bin", "/w", "/w:/h/mise shims:/h/.bun/bin:/usr/bin:/h/.local/bin"},
		{"/usr/bin", "/w", "/h/.local/bin:/h/mise shims:/h/.bun/bin:/usr/bin"},
		{"/w", "/w", "/w:/h/.local/bin:/h/mise shims:/h/.bun/bin"},
		{"/usr/bin:/h/.bun/bin", "", "/h/.local/bin:/h/mise shims:/usr/bin:/h/.bun/bin"},
		{"/h/.local/bin:/h/mise shims:/h/.bun/bin", "/w", "/h/.local/bin:/h/mise shims:/h/.bun/bin"},
	}
	for _, shell := range []string{"/bin/sh", "bash", "zsh"} {
		bin, err := exec.LookPath(shell)
		if err != nil {
			continue
		}
		for _, tc := range cases {
			cmd := exec.Command(bin, "-c", `PATH=`+toolchainPathWord(dirs, tc.first)+` /usr/bin/env`)
			cmd.Env = []string{"PATH=" + tc.path}
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("%s: %v", shell, err)
			}
			got := ""
			for _, line := range strings.Split(string(out), "\n") {
				if v, ok := strings.CutPrefix(line, "PATH="); ok {
					got = v
				}
			}
			if got != tc.want {
				t.Errorf("%s, PATH %q, first %q: %q, want %q", shell, tc.path, tc.first, got, tc.want)
			}
		}
	}
}

// Legato's shell startup files put the sandbox's toolchain folders back
// after a profile rebuilt PATH without them, with the gh wrapper first.
func TestShellStartupPutsTheToolchainFoldersBackAfterTheWrapper(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	wrapper := filepath.Join(root, "bin")
	home := filepath.Join(root, "home")
	_ = os.MkdirAll(home, 0o700)
	// The operator's startup files rebuild PATH from scratch.
	reset := "PATH=/usr/bin:/bin:" + home + "/.local/bin\n"
	for _, name := range []string{".zshenv", ".zshrc", ".bashrc"} {
		_ = os.WriteFile(filepath.Join(home, name), []byte(reset), 0o600)
	}
	env, err := ShellStartup(wrapper)
	if err != nil {
		t.Fatal(err)
	}
	toolchains := home + "/.local/bin:" + home + "/.local/share/mise/shims"
	want := wrapper + ":" + home + "/.local/share/mise/shims:/usr/bin:/bin:" + home + "/.local/bin"
	for _, shell := range []string{"bash", "zsh"} {
		bin, err := exec.LookPath(shell)
		if err != nil {
			continue
		}
		script := `printf '%s' "$PATH"`
		args := []string{"-c", script}
		if shell == "bash" {
			// BASH_ENV runs before a non-interactive bash's command; the
			// operator's .bashrc is what the user's BASH_ENV would read.
			args = []string{"-c", `. "$HOME/.bashrc"; . "$BASH_ENV"; ` + script}
		}
		cmd := exec.Command(bin, args...)
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", ToolchainPathVar + "=" + toolchains, "ZDOTDIR=" + env["ZDOTDIR"], "BASH_ENV=" + env["BASH_ENV"]}
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v", shell, err)
		}
		if string(out) != want {
			t.Errorf("%s: PATH %q, want %q", shell, out, want)
		}
	}
}

// In the real sandbox, a mise shim in a fake mise folder runs from an
// agent's launch line after the pane's shell lost it from PATH, and finds
// mise's installs where mise keeps them.
func TestAMiseShimRunsInsideAnAgentSandbox(t *testing.T) {
	in := bwrapFixture(t)
	in.DefaultMounts = true
	fakeMise(t, in.Home)
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	args, err := sandbox.Bwrap{}.Wrap(plan, []string{"sh", "-c", "fakego version"})
	if err != nil {
		t.Fatal(err)
	}
	var toolchains []string
	if bins := plan.Setenv[ToolchainPathVar]; bins != "" {
		toolchains = strings.Split(bins, ":")
	}
	words := make([]string, len(args))
	for i, a := range args {
		words[i] = shellWord(a)
	}
	// What a pane runs once its shell's profile has rebuilt PATH.
	cmd := exec.Command("/bin/sh", "-c", "PATH="+toolchainPathWord(toolchains, "")+" "+strings.Join(words, " "))
	cmd.Env = []string{"HOME=" + in.Home, "PATH=/usr/bin:/bin"}
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "go 1.99 from mise" {
		t.Fatalf("err=%v out=%s", err, out)
	}
}

// In the real sandbox, a command step runs a mise shim from its PATH.
func TestAMiseShimRunsInACommandStep(t *testing.T) {
	backend := withBwrap(t)
	t.Parallel()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	fakeMise(t, home)
	dir := filepath.Join(root, "work")
	_ = os.MkdirAll(dir, 0o755)
	box := PluginSandbox{Backend: backend, Base: SandboxPlanInput{Home: home, DataDir: filepath.Join(root, "data"), ScratchDir: filepath.Join(root, "scratch")}}
	result, err := box.RunCommand(t.Context(), SandboxedCommand{Dir: dir, Script: "fakego version", Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(result.OutDir))
	if result.ExitCode != 0 || strings.TrimSpace(result.Stdout) != "go 1.99 from mise" {
		t.Fatalf("exit %d, stdout %q, stderr %q", result.ExitCode, result.Stdout, result.Stderr)
	}
}

// fakeMise lays out mise as it installs itself: its binary in ~/.local/bin,
// a shim that links to it, a tool's install and the global configuration.
// The fake binary, as mise does, finds the tool from its own name and its
// data folder from MISE_DATA_DIR, else HOME.
func fakeMise(t *testing.T, home string) {
	t.Helper()
	data := filepath.Join(home, ".local/share/mise")
	for _, dir := range []string{".local/bin", ".local/share/mise/shims", ".local/share/mise/installs/fakego", ".config/mise"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	binary := filepath.Join(home, ".local/bin/mise")
	script := "#!/bin/sh\ndata=${MISE_DATA_DIR:-$HOME/.local/share/mise}\ntool=$(basename \"$0\")\n" +
		"test -r \"${MISE_CONFIG_DIR:-$HOME/.config/mise}/config.toml\" || { echo no config >&2; exit 2; }\n" +
		"exec cat \"$data/installs/$tool/version\"\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(binary, filepath.Join(data, "shims/fakego")); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(data, "installs/fakego/version"), []byte("go 1.99 from mise\n"), 0o644)
	_ = os.WriteFile(filepath.Join(home, ".config/mise/config.toml"), []byte("[tools]\nfakego = \"1.99\"\n"), 0o644)
}
