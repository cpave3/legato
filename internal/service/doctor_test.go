package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeMachine is a machine for the doctor: the tools on its PATH, what each
// command answers, its environment and its files.
type fakeMachine struct {
	mu      sync.Mutex
	paths   map[string]string
	answers map[string]fakeAnswer
	env     map[string]string
	files   map[string]string
	ran     []string
}

type fakeAnswer struct {
	out string
	err error
}

var errExit1 = errors.New("exit status 1")

// healthyMachine has every tool installed, runnable and signed in.
func healthyMachine() *fakeMachine {
	m := &fakeMachine{
		paths:   map[string]string{},
		answers: map[string]fakeAnswer{},
		env:     map[string]string{"PATH": "/usr/bin:/home/op/.local/bin", "SHELL": "/bin/bash", "HOME": "/home/op", "ANTHROPIC_API_KEY": "k"},
		files:   map[string]string{"/home/op/.chimera/config.json": `{"providers":{"anthropic":{"baseUrl":"https://api.anthropic.com","apiKey":"env:ANTHROPIC_API_KEY"}},"defaultModel":"anthropic/claude"}`},
	}
	for _, tool := range []string{"tmux", "git", "claude", "codex", "chimera", "agy", "pi", "env", "gh", "st", "yg", "bwrap", "ob"} {
		m.paths[tool] = "/usr/bin/" + tool
	}
	m.answer("tmux -V", "tmux 3.4", nil)
	m.answer("git --version", "git version 2.45.0", nil)
	m.answer("claude --version", "2.1.328 (Claude Code)", nil)
	m.answer("claude auth status", `{"loggedIn":true}`, nil)
	m.answer("codex --version", "codex-cli 0.169.0", nil)
	m.answer("codex login status", "Logged in using ChatGPT", nil)
	m.answer("chimera version --json", `{"version":"v1.4.0","release":true,"modApi":[1]}`, nil)
	m.answer("agy --version", "1.5.25", nil)
	m.answer("pi --version", "1.12.0", nil)
	m.answer("env -u DBUS_SESSION_BUS_ADDRESS AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 /usr/bin/agy usage --json", `{"quota_buckets":[]}`, nil)
	m.answer("gh --version", "gh version 2.93.0 (2026-05-27)", nil)
	m.answer("gh auth token", "gho_x", nil)
	m.answer("gh auth status", "Logged in to github.com", nil)
	m.answer("st version --json", `{"version":"v0.1.0","release":true}`, nil)
	m.answer("yg --help", "yg manages worktrees", nil)
	m.answer("bwrap --version", "bubblewrap 0.9.0", nil)
	m.answer("ob --help", "Usage: ob [options] [command]", nil)
	m.answer("/bin/bash -lc printf %s \"$PATH\"", "/usr/bin:/home/op/.local/bin", nil)
	return m
}

func (m *fakeMachine) answer(command, out string, err error) {
	m.answers[command] = fakeAnswer{out: out, err: err}
}

func (m *fakeMachine) remove(tool string) { delete(m.paths, tool) }

func (m *fakeMachine) options() DoctorOptions {
	return DoctorOptions{
		LookPath: func(name string) (string, error) {
			if p, ok := m.paths[name]; ok {
				return p, nil
			}
			return "", errors.New("executable file not found in $PATH")
		},
		Run: func(ctx context.Context, path string, args ...string) ([]byte, error) {
			name := path
			if i := strings.LastIndex(path, "/"); i >= 0 && strings.HasPrefix(path, "/usr/bin/") {
				name = path[i+1:]
			}
			command := strings.Join(append([]string{name}, args...), " ")
			m.mu.Lock()
			m.ran = append(m.ran, command)
			a, ok := m.answers[command]
			m.mu.Unlock()
			if !ok {
				return nil, errors.New("unexpected command " + command)
			}
			if errors.Is(a.err, context.DeadlineExceeded) {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return []byte(a.out), a.err
		},
		Getenv: func(k string) string { return m.env[k] },
		ReadFile: func(path string) ([]byte, error) {
			if s, ok := m.files[path]; ok {
				return []byte(s), nil
			}
			return nil, os.ErrNotExist
		},
		Now:     func() time.Time { return time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC) },
		Timeout: 50 * time.Millisecond,
	}
}

func (m *fakeMachine) ranCommand(command string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.ran {
		if c == command {
			return true
		}
	}
	return false
}

func runDoctor(t *testing.T, m *fakeMachine, cfg DoctorConfig, online bool) DoctorReport {
	t.Helper()
	return NewDoctor(m.options()).Check(context.Background(), cfg, online)
}

func findCheck(t *testing.T, r DoctorReport, id string) DoctorCheck {
	t.Helper()
	for _, c := range r.Checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no check %q in %+v", id, r.Checks)
	return DoctorCheck{}
}

// Antigravity's login must be one a sandboxed agent can read: in a file,
// not only in the keyring the sandbox hides.
func TestDoctorTellsAKeyringOnlyAgyLogin(t *testing.T) {
	m := healthyMachine()
	m.answer("env -u DBUS_SESSION_BUS_ADDRESS AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 /usr/bin/agy usage --json", "", errors.New("exit status 1"))
	m.answer("agy usage --json", "{}", nil)
	c := findCheck(t, runDoctor(t, m, DoctorConfig{DefaultAgent: "antigravity"}, false), "antigravity.auth")
	if c.Result != DoctorNotSignedIn || !strings.Contains(c.Detail, "keyring") || !strings.Contains(c.Fix, AntigravitySignIn) {
		t.Errorf("keyring only: %+v", c)
	}
	m.answer("agy usage --json", "", errors.New("exit status 1"))
	c = findCheck(t, runDoctor(t, m, DoctorConfig{DefaultAgent: "antigravity"}, false), "antigravity.auth")
	if c.Result != DoctorNotSignedIn || !strings.Contains(c.Fix, AntigravitySignIn) {
		t.Errorf("not signed in: %+v", c)
	}
}

func TestDoctorOnAHealthyMachineEveryCheckIsOK(t *testing.T) {
	r := runDoctor(t, healthyMachine(), DoctorConfig{DefaultAgent: "claude-code", ObsidianRunSync: true}, false)
	for _, c := range r.Checks {
		if c.Result != DoctorOK {
			t.Errorf("%s: %s (%s)", c.ID, c.Result, c.Detail)
		}
	}
	if !r.OK() {
		t.Fatal("report not OK")
	}
}

func TestDoctorResultsForEachWayAToolCanFail(t *testing.T) {
	cases := []struct {
		name   string
		break_ func(m *fakeMachine)
		id     string
		result DoctorResult
		detail string
	}{
		{"missing", func(m *fakeMachine) { m.remove("tmux") }, "tmux", DoctorMissing, "not found"},
		{"resolves but fails", func(m *fakeMachine) {
			m.answer("chimera version --json", "", errors.New("exit status 1: Error: Cannot find module bin.js"))
		}, "chimera", DoctorFailed, "Cannot find module"},
		{"timed out", func(m *fakeMachine) { m.answer("git --version", "", context.DeadlineExceeded) }, "git", DoctorFailed, "did not answer"},
		{"signed out", func(m *fakeMachine) { m.answer("claude auth status", `{"loggedIn":false}`, errExit1) }, "claude-code.auth", DoctorNotSignedIn, ""},
		{"codex signed out", func(m *fakeMachine) { m.answer("codex login status", "Not logged in", errExit1) }, "codex.auth", DoctorNotSignedIn, ""},
		{"gh signed out", func(m *fakeMachine) { m.answer("gh auth token", "", errExit1) }, "gh.auth", DoctorNotSignedIn, ""},
		{"chimera too old", func(m *fakeMachine) {
			m.answer("chimera version --json", `{"version":"v0.9.0","release":true}`, nil)
		}, "chimera", DoctorFailed, "mod"},
		{"chimera without a model", func(m *fakeMachine) { m.files["/home/op/.chimera/config.json"] = `{"providers":{"a":{"apiKey":"x"}}}` }, "chimera.auth", DoctorNotSignedIn, "defaultModel"},
		{"chimera key unset", func(m *fakeMachine) { delete(m.env, "ANTHROPIC_API_KEY") }, "chimera.auth", DoctorNotSignedIn, "ANTHROPIC_API_KEY"},
		{"chimera with no config", func(m *fakeMachine) { delete(m.files, "/home/op/.chimera/config.json") }, "chimera.auth", DoctorNotSignedIn, "config.json"},
		{"st without version", func(m *fakeMachine) { m.answer("st version --json", "unknown command", errExit1) }, "st", DoctorFailed, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := healthyMachine()
			tc.break_(m)
			c := findCheck(t, runDoctor(t, m, DoctorConfig{DefaultAgent: "claude-code"}, false), tc.id)
			if c.Result != tc.result {
				t.Fatalf("result = %s, want %s (%s)", c.Result, tc.result, c.Detail)
			}
			if !strings.Contains(c.Detail, tc.detail) {
				t.Errorf("detail %q does not mention %q", c.Detail, tc.detail)
			}
			if c.Fix == "" || strings.Contains(c.Fix, "\n") {
				t.Errorf("fix %q is not one line", c.Fix)
			}
		})
	}
}

func TestDoctorSignInChecksOfAMissingToolAreSkipped(t *testing.T) {
	m := healthyMachine()
	m.remove("codex")
	r := runDoctor(t, m, DoctorConfig{DefaultAgent: "claude-code"}, false)
	if c := findCheck(t, r, "codex.auth"); c.Result != DoctorSkipped {
		t.Fatalf("codex.auth = %s", c.Result)
	}
	if m.ranCommand("codex login status") {
		t.Fatal("ran codex login status without codex")
	}
}

func TestDoctorSignedInSaysCredentialsArePresentNotProven(t *testing.T) {
	r := runDoctor(t, healthyMachine(), DoctorConfig{DefaultAgent: "claude-code"}, false)
	if c := findCheck(t, r, "claude-code.auth"); !strings.Contains(c.Detail, "not proven") {
		t.Fatalf("detail %q", c.Detail)
	}
}

func TestDoctorRequiredChecks(t *testing.T) {
	required := func(r DoctorReport) map[string]bool {
		out := map[string]bool{}
		for _, c := range r.Checks {
			if c.Required {
				out[c.ID] = true
			}
		}
		return out
	}
	t.Run("default", func(t *testing.T) {
		got := required(runDoctor(t, healthyMachine(), DoctorConfig{DefaultAgent: "codex"}, false))
		for _, id := range []string{"tmux", "git", "codex", "codex.auth"} {
			if !got[id] {
				t.Errorf("%s not required", id)
			}
		}
		for _, id := range []string{"claude-code", "claude-code.auth", "chimera", "gh", "gh.auth", "st", "yg", "bwrap", "path"} {
			if got[id] {
				t.Errorf("%s required", id)
			}
		}
	})
	t.Run("no default agent means Claude Code", func(t *testing.T) {
		if got := required(runDoctor(t, healthyMachine(), DoctorConfig{}, false)); !got["claude-code"] {
			t.Error("claude-code not required")
		}
	})
	t.Run("sandbox on", func(t *testing.T) {
		if got := required(runDoctor(t, healthyMachine(), DoctorConfig{SandboxEnabled: true}, false)); !got["bwrap"] {
			t.Error("bwrap not required with the sandbox on")
		}
	})
	t.Run("sandbox on with Seatbelt", func(t *testing.T) {
		m := healthyMachine()
		m.paths["sandbox-exec"] = "/usr/bin/sandbox-exec"
		m.answer("sandbox-exec -n no-network /usr/bin/true", "", nil)
		r := runDoctor(t, m, DoctorConfig{SandboxEnabled: true, SandboxBackend: "seatbelt"}, false)
		got := required(r)
		if !got["seatbelt"] || got["bwrap"] {
			t.Errorf("required = %v: Seatbelt, not bwrap", got)
		}
		for _, c := range r.Checks {
			if c.ID == "bwrap" {
				t.Error("bubblewrap is checked on a Mac")
			}
		}
		token := findCheck(t, r, "sandbox.claude_token")
		if !token.Required || token.Result != DoctorFailed || !strings.Contains(token.Fix, "claude setup-token") {
			t.Errorf("a Claude Code default with no token: %+v", token)
		}
		r = runDoctor(t, m, DoctorConfig{SandboxEnabled: true, SandboxBackend: "seatbelt", ClaudeTokenSet: true}, false)
		if c := findCheck(t, r, "sandbox.claude_token"); c.Result != DoctorOK {
			t.Errorf("with a token: %+v", c)
		}
	})
	t.Run("bwrap's machine is never asked about Seatbelt", func(t *testing.T) {
		for _, c := range runDoctor(t, healthyMachine(), DoctorConfig{SandboxEnabled: true}, false).Checks {
			if c.ID == "seatbelt" || c.ID == "sandbox.claude_token" {
				t.Errorf("%s checked with bwrap", c.ID)
			}
		}
	})
	t.Run("promoted by a setting", func(t *testing.T) {
		r := runDoctor(t, healthyMachine(), DoctorConfig{RequiredBy: map[string]string{"gh": "PR tracking (github.auth: gh)", "gh.auth": "PR tracking (github.auth: gh)"}}, false)
		c := findCheck(t, r, "gh.auth")
		if !c.Required || c.RequiredBy != "PR tracking (github.auth: gh)" {
			t.Errorf("gh.auth = %+v", c)
		}
	})
}

func TestDoctorFailsOnlyOnRequiredChecks(t *testing.T) {
	m := healthyMachine()
	m.remove("yg")
	if r := runDoctor(t, m, DoctorConfig{}, false); !r.OK() {
		t.Fatal("an optional tool missing failed the report")
	}
	m.remove("tmux")
	r := runDoctor(t, m, DoctorConfig{}, false)
	if r.OK() {
		t.Fatal("missing tmux did not fail the report")
	}
	if failed := r.RequiredFailed(); len(failed) != 1 || failed[0].ID != "tmux" {
		t.Fatalf("required failed = %+v", failed)
	}
}

func TestDoctorReportsALoginShellPATHThatDiffers(t *testing.T) {
	m := healthyMachine()
	m.answer("/bin/bash -lc printf %s \"$PATH\"", "/usr/bin:/home/op/.local/bin:/home/op/.cargo/bin", nil)
	c := findCheck(t, runDoctor(t, m, DoctorConfig{}, false), "path")
	if c.Result != DoctorFailed || c.Required {
		t.Fatalf("path = %+v", c)
	}
	if !strings.Contains(c.Detail, "/home/op/.cargo/bin") {
		t.Errorf("detail %q does not name the difference", c.Detail)
	}
}

func TestDoctorOnlineCheckRunsOnlyWhenAsked(t *testing.T) {
	m := healthyMachine()
	r := runDoctor(t, m, DoctorConfig{}, false)
	if m.ranCommand("gh auth status") {
		t.Fatal("gh auth status ran without --online")
	}
	for _, c := range r.Checks {
		if c.ID == "gh.online" {
			t.Fatal("gh.online in an offline report")
		}
	}
	m.answer("gh auth status", "The token in GH_TOKEN is invalid", errExit1)
	c := findCheck(t, runDoctor(t, m, DoctorConfig{}, true), "gh.online")
	if c.Result != DoctorNotSignedIn {
		t.Fatalf("gh.online = %+v", c)
	}
}

func TestDoctorNeverStartsASessionOrABrowser(t *testing.T) {
	m := healthyMachine()
	runDoctor(t, m, DoctorConfig{}, true)
	for _, c := range m.ran {
		for _, bad := range []string{" login\x00", "auth login", "claude -p", "codex exec", "chimera run", "xdg-open", "update"} {
			if strings.Contains(c+"\x00", bad) {
				t.Errorf("ran %q", c)
			}
		}
	}
}

func TestTheSpawnCheckUsesAFreshResultWithoutRunningAnything(t *testing.T) {
	m := healthyMachine()
	d := NewDoctor(m.options())
	d.Check(context.Background(), DoctorConfig{}, false)
	m.mu.Lock()
	m.ran = nil
	m.mu.Unlock()
	if err := d.SpawnCheck(context.Background(), "claude-code"); err != nil {
		t.Fatal(err)
	}
	if len(m.ran) != 0 {
		t.Fatalf("ran %v with a fresh result", m.ran)
	}
}

func TestTheSpawnCheckRefusesAMissingToolWithItsFix(t *testing.T) {
	m := healthyMachine()
	m.remove("codex")
	err := NewDoctor(m.options()).SpawnCheck(context.Background(), "codex")
	var unavailable *AgentToolUnavailableError
	if !errors.As(err, &unavailable) || !strings.Contains(err.Error(), "npm install -g @openai/codex") {
		t.Fatalf("spawn check = %v", err)
	}
}

func TestTheSpawnCheckRechecksAToolThatWasMissing(t *testing.T) {
	m := healthyMachine()
	m.remove("codex")
	d := NewDoctor(m.options())
	d.Check(context.Background(), DoctorConfig{}, false)
	m.paths["codex"] = "/usr/bin/codex"
	if err := d.SpawnCheck(context.Background(), "codex"); err != nil {
		t.Fatalf("a tool installed since the last check was refused: %v", err)
	}
}

func TestASlowToolCannotStallASpawnPastTheBound(t *testing.T) {
	m := healthyMachine()
	m.answer("claude --version", "", context.DeadlineExceeded)
	opts := m.options()
	opts.Timeout = 2 * time.Second
	opts.SpawnBound = 30 * time.Millisecond
	d := NewDoctor(opts)
	start := time.Now()
	err := d.SpawnCheck(context.Background(), "claude-code")
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("spawn check took %s", elapsed)
	}
	if err != nil {
		t.Fatalf("an unanswered check refused the spawn: %v", err)
	}
}

func TestTheSpawnCheckAllowsAToolTheDoctorDoesNotKnow(t *testing.T) {
	if err := NewDoctor(healthyMachine().options()).SpawnCheck(context.Background(), "aider"); err != nil {
		t.Fatal(err)
	}
}

func TestDoctorReportsKeepTheLastReportAndRunAgainOnRequest(t *testing.T) {
	m := healthyMachine()
	m.remove("tmux")
	reports := NewDoctorReports(NewDoctor(m.options()), func() DoctorConfig { return DoctorConfig{} })
	if _, known := reports.Known(); known {
		t.Fatal("a report before any run")
	}
	if r := reports.Latest(context.Background()); r.OK() {
		t.Fatal("missing tmux passed")
	}
	if r, known := reports.Known(); !known || r.OK() {
		t.Fatal("the run was not kept")
	}
	m.paths["tmux"] = "/usr/bin/tmux"
	if r := reports.Latest(context.Background()); r.OK() {
		t.Fatal("Latest ran again within its cache")
	}
	if r := reports.Recheck(context.Background()); !r.OK() {
		t.Fatalf("Check again did not see tmux: %+v", r.RequiredFailed())
	}
}

func TestDoctorReportsSayWhenTheVerdictChanges(t *testing.T) {
	m := healthyMachine()
	m.remove("tmux")
	reports := NewDoctorReports(NewDoctor(m.options()), func() DoctorConfig { return DoctorConfig{} })
	changes := 0
	reports.OnVerdictChange(func() { changes++ })
	reports.Recheck(context.Background())
	reports.Recheck(context.Background())
	if changes != 1 {
		t.Fatalf("%d changes after two failing runs, want 1", changes)
	}
	m.paths["tmux"] = "/usr/bin/tmux"
	reports.Recheck(context.Background())
	if changes != 2 {
		t.Fatalf("%d changes once tmux is back, want 2", changes)
	}
}

func TestDoctorNamesEachGitHubProfileOverrideThatNamesNoApp(t *testing.T) {
	dir := t.TempDir()
	t.Run("none", func(t *testing.T) {
		c := findCheck(t, runDoctor(t, healthyMachine(), DoctorConfig{ProfileDirs: []string{dir}}, false), "profiles.app")
		if c.Result != DoctorOK || c.Required {
			t.Fatalf("check = %+v", c)
		}
	})
	author := overrideProfile(t, dir, "github", withoutActor)
	reviewer := overrideProfile(t, dir, "github-reviewer", withoutActor)
	t.Run("two overrides lack the line", func(t *testing.T) {
		c := findCheck(t, runDoctor(t, healthyMachine(), DoctorConfig{ProfileDirs: []string{dir}}, false), "profiles.app")
		if !c.Failed() || c.Required {
			t.Fatalf("check = %+v", c)
		}
		for _, want := range []string{"github (" + author + ")", "github-reviewer (" + reviewer + ")", "review passes and their answers cannot post", "its App's own posts from a copy"} {
			if !strings.Contains(c.Detail, want) {
				t.Errorf("detail lacks %q: %s", want, c.Detail)
			}
		}
		if !strings.Contains(c.Fix, `actor: "$.app_slug"`) || !strings.Contains(c.Fix, "jwt_exchange.lookup") || !strings.Contains(c.Fix, author) {
			t.Errorf("fix = %s", c.Fix)
		}
	})
	t.Run("required with review passes on", func(t *testing.T) {
		r := runDoctor(t, healthyMachine(), DoctorConfig{ProfileDirs: []string{dir}, RequiredBy: map[string]string{"profiles.app": "review passes (review_passes.enabled)"}}, false)
		if r.OK() {
			t.Fatal("a profile that cannot post passed the report with review passes on")
		}
	})
}

// The version of an agent tool a spawn records (LEG-908) is what its last
// check read: none before a check, and none once the tool stopped running.
func TestTheToolVersionIsWhatTheLastCheckRead(t *testing.T) {
	m := healthyMachine()
	d := NewDoctor(m.options())
	ctx := context.Background()
	if got := d.ToolVersion(ctx, "claude-code"); got != "" {
		t.Fatalf("version before any check = %q", got)
	}
	for tool, want := range map[string]string{"claude-code": "2.1.328", "codex": "0.169.0", "chimera": "v1.4.0", "aider": ""} {
		if err := d.SpawnCheck(ctx, tool); err != nil {
			t.Fatal(err)
		}
		if got := d.ToolVersion(ctx, tool); got != want {
			t.Errorf("%s version = %q, want %q", tool, got, want)
		}
	}
	m.answer("codex --version", "", errExit1)
	d.CheckTool(ctx, "codex")
	if got := d.ToolVersion(ctx, "codex"); got != "" {
		t.Fatalf("version of a tool that fails = %q", got)
	}
}

// The full check of one agent tool (the eval availability preflight,
// LEG-925): installed, then signed in, and nothing for a tool the doctor
// does not know.
func TestTheFullCheckOfOneAgentToolSaysInstalledAndSignedIn(t *testing.T) {
	m := healthyMachine()
	m.answer("codex login status", "Not logged in", errExit1)
	checks, known := NewDoctor(m.options()).CheckAgentTool(context.Background(), "codex")
	if !known || len(checks) != 2 || checks[0].ID != "codex" || checks[0].Result != DoctorOK || checks[1].ID != "codex.auth" || checks[1].Result != DoctorNotSignedIn {
		t.Fatalf("checks = %+v, known %v", checks, known)
	}
	if _, known := NewDoctor(m.options()).CheckAgentTool(context.Background(), "aider"); known {
		t.Fatal("the doctor knows a tool it has no check of")
	}
}

func TestDoctorPiSignInBranches(t *testing.T) {
	const agentDir = "/home/op/.pi/agent"
	cases := []struct {
		name   string
		break_ func(m *fakeMachine)
		result DoctorResult
		detail string
	}{
		{"via auth.json", func(m *fakeMachine) {
			delete(m.env, "ANTHROPIC_API_KEY")
			m.files[agentDir+"/auth.json"] = `{"anthropic":{"type":"api_key"}}`
		}, DoctorOK, "auth.json"},
		{"via models.json providers", func(m *fakeMachine) {
			delete(m.env, "ANTHROPIC_API_KEY")
			m.files[agentDir+"/models.json"] = `{"providers":{"citron":{"baseUrl":"http://127.0.0.1:8080/v1"}}}`
		}, DoctorOK, "models.json"},
		{"via provider env key", func(m *fakeMachine) {
			delete(m.env, "ANTHROPIC_API_KEY")
			m.env["OPENAI_API_KEY"] = "sk-x"
		}, DoctorOK, "OPENAI_API_KEY"},
		{"no credentials", func(m *fakeMachine) {
			delete(m.env, "ANTHROPIC_API_KEY")
		}, DoctorNotSignedIn, "no Pi credentials"},
		{"empty auth.json is not signed in", func(m *fakeMachine) {
			delete(m.env, "ANTHROPIC_API_KEY")
			m.files[agentDir+"/auth.json"] = `{}`
		}, DoctorNotSignedIn, "no Pi credentials"},
		{"models.json without providers is not signed in", func(m *fakeMachine) {
			delete(m.env, "ANTHROPIC_API_KEY")
			m.files[agentDir+"/models.json"] = `{"providers":{}}`
		}, DoctorNotSignedIn, "no Pi credentials"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := healthyMachine()
			tc.break_(m)
			c := findCheck(t, runDoctor(t, m, DoctorConfig{DefaultAgent: "claude-code"}, false), "pi.auth")
			if c.Result != tc.result {
				t.Fatalf("result = %s, want %s (%s)", c.Result, tc.result, c.Detail)
			}
			if !strings.Contains(c.Detail, tc.detail) {
				t.Fatalf("detail %q does not mention %q", c.Detail, tc.detail)
			}
		})
	}
}

func TestQuaverReadinessUsesConfiguredPi(t *testing.T) {
	m := healthyMachine()
	m.remove("pi")
	d := NewDoctor(m.options())
	checks, known := d.CheckAgentTool(context.Background(), "quaver")
	if !known || len(checks) == 0 || checks[0].ID != "quaver" || d.SpawnCheck(context.Background(), "quaver") == nil {
		t.Fatalf("missing runtime ignored: %v", checks)
	}
}
