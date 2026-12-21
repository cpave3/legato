package main

import (
	"reflect"
	"slices"
	"testing"
)

func TestCodexLaunchSplitsItsOwnArgumentsFromCodexs(t *testing.T) {
	t.Parallel()
	own, codex := splitCodexLaunch([]string{"task-1", "--execution-id", "ex-1", "--", "--model", "gpt-6-sol", "-c", "a=b"})
	if !reflect.DeepEqual(own, []string{"task-1", "--execution-id", "ex-1"}) || !reflect.DeepEqual(codex, []string{"--model", "gpt-6-sol", "-c", "a=b"}) {
		t.Fatalf("own = %v, codex = %v", own, codex)
	}

	// Launched with nothing of its own, and with nothing for Codex.
	own, codex = splitCodexLaunch([]string{"--", "--search"})
	if len(own) != 0 || !reflect.DeepEqual(codex, []string{"--search"}) {
		t.Fatalf("own = %v, codex = %v", own, codex)
	}
	own, codex = splitCodexLaunch([]string{"task-1"})
	if !reflect.DeepEqual(own, []string{"task-1"}) || len(codex) != 0 {
		t.Fatalf("own = %v, codex = %v", own, codex)
	}
}

func TestTheAppServerGetsTheSessionsConfigurationOverrides(t *testing.T) {
	t.Parallel()
	// The terminal UI's own -c is not applied to a thread on a remote server,
	// so what configures the session has to be given to the server.
	args := []string{
		"-c", `developer_instructions=You are the conductor.`,
		"--model", "gpt-6-sol",
		"--config", "sandbox_mode=workspace-write",
		"--config=approval_policy=on-request",
		"--enable", "web_search",
		"--disable=legacy_tool",
		"--search",
		"-c",
	}

	want := []string{
		"-c", `developer_instructions=You are the conductor.`,
		"--config", "sandbox_mode=workspace-write",
		"--config=approval_policy=on-request",
		"--enable", "web_search",
		"--disable=legacy_tool",
	}
	if got := codexServerArgs(args); !reflect.DeepEqual(got, want) {
		t.Fatalf("server args = %q\nwant        %q", got, want)
	}
}

func TestTheTerminalAttachesToTheSessionsAppServer(t *testing.T) {
	t.Parallel()
	got := codexAttachArgs("ws://127.0.0.1:41875", []string{"--model", "gpt-6-sol"})

	// The token travels in the environment, never on the command line.
	want := []string{"--remote", "ws://127.0.0.1:41875", "--remote-auth-token-env", "LEGATO_CODEX_REMOTE_TOKEN", "--model", "gpt-6-sol"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("args = %q", got)
	}
}

func TestRemoteTerminalResumesTheExactSavedThread(t *testing.T) {
	t.Parallel()
	_, args := splitCodexLaunch([]string{"--", "resume", "saved-thread", "--model", "selected-model", "-c", "sandbox_mode=workspace-write"})
	args = codexSessionArgs(args)
	terminal, _ := codexTerminalArgs(args)
	got := codexAttachArgs("ws://127.0.0.1:41875", terminal)
	want := []string{"--remote", "ws://127.0.0.1:41875", "--remote-auth-token-env", "LEGATO_CODEX_REMOTE_TOKEN", "-c", "check_for_update_on_startup=false", "resume", "saved-thread", "--model", "selected-model"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("resume terminal args = %q, want %q", got, want)
	}
	serverArgs := codexServerArgs(args)
	if !reflect.DeepEqual(serverArgs, []string{"-c", "check_for_update_on_startup=false", "-c", "sandbox_mode=workspace-write"}) {
		t.Fatalf("resume leaked terminal arguments to app-server: %q", serverArgs)
	}
}

func TestARemoteResumeCarriesNoPermissionOverrides(t *testing.T) {
	t.Parallel()
	// Codex 0.179 ends a terminal that resumes on a remote app server with a
	// permission choice on its command line: "Permission overrides are not
	// supported when resuming a remote task." The thread keeps the
	// permissions it was saved with.
	args := codexSessionArgs([]string{
		"resume", "saved-thread",
		"-c", `mcp_servers.legato.command="/usr/bin/legato"`,
		"-c", `approval_policy="never"`,
		"-c", `sandbox_mode="danger-full-access"`,
		"--config", "sandbox_workspace_write.network_access=true",
		"--config=approvals_reviewer=user",
		"-c", "default_permissions=:workspace",
		"-c", "permissions.mine.filesystem.read=[]",
		"-c", `model_reasoning_summary="detailed"`,
		"--dangerously-bypass-approvals-and-sandbox",
		"--approve-for-me",
		"-s", "read-only",
		"--sandbox=workspace-write",
		"-a", "never",
		"--ask-for-approval", "on-request",
		"--model", "gpt-6-sol",
		"--search",
	})

	terminal, left := codexTerminalArgs(args)

	want := []string{
		"-c", "check_for_update_on_startup=false",
		"resume", "saved-thread",
		"-c", `mcp_servers.legato.command="/usr/bin/legato"`,
		"-c", `model_reasoning_summary="detailed"`,
		"--model", "gpt-6-sol",
		"--search",
	}
	if !reflect.DeepEqual(terminal, want) {
		t.Fatalf("terminal args = %q\nwant          %q", terminal, want)
	}
	wantLeft := []string{
		"approval_policy", "sandbox_mode", "sandbox_workspace_write.network_access", "approvals_reviewer",
		"default_permissions", "permissions.mine.filesystem.read",
		"--dangerously-bypass-approvals-and-sandbox", "--approve-for-me", "-s", "--sandbox", "-a", "--ask-for-approval",
	}
	if !reflect.DeepEqual(left, wantLeft) {
		t.Fatalf("left out = %q\nwant       %q", left, wantLeft)
	}
	// The app server still has the configuration: a thread opened later in
	// the terminal (/new) starts with it.
	server := codexServerArgs(args)
	for _, override := range []string{`approval_policy="never"`, `sandbox_mode="danger-full-access"`} {
		if !slices.Contains(server, override) {
			t.Fatalf("the app server lost %s: %q", override, server)
		}
	}
}

func TestANewRemoteSessionKeepsItsPermissionOverrides(t *testing.T) {
	t.Parallel()
	// Codex takes them when the terminal opens a new thread, and an
	// unattended agent's first launch depends on them.
	args := codexSessionArgs([]string{"-c", `approval_policy="never"`, "-c", `sandbox_mode="danger-full-access"`, "--dangerously-bypass-approvals-and-sandbox"})
	terminal, left := codexTerminalArgs(args)
	if !reflect.DeepEqual(terminal, args) || len(left) != 0 {
		t.Fatalf("terminal args = %q, left out %q", terminal, left)
	}
	// A key that only starts like a permission key is not one.
	args = []string{"resume", "saved-thread", "-c", "sandbox_mode_note=1", "-c", "permissionsx.a=1"}
	if terminal, left = codexTerminalArgs(args); !reflect.DeepEqual(terminal, args) || len(left) != 0 {
		t.Fatalf("terminal args = %q, left out %q", terminal, left)
	}
}

func TestAnAgentSessionIsNotHeldUpByCodexsUpdateNotice(t *testing.T) {
	t.Parallel()
	// The notice is a menu in the terminal that nothing gets past until a
	// person answers it, which an agent started by Legato may never have.
	got := codexSessionArgs([]string{"--model", "gpt-6-sol"})
	if want := []string{"-c", "check_for_update_on_startup=false", "--model", "gpt-6-sol"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("args = %q", got)
	}

	// Someone who asks for the check in their launch arguments gets it: a
	// later override wins.
	asked := codexSessionArgs([]string{"-c", "check_for_update_on_startup=true"})
	if want := []string{"-c", "check_for_update_on_startup=false", "-c", "check_for_update_on_startup=true"}; !reflect.DeepEqual(asked, want) {
		t.Fatalf("args = %q", asked)
	}
}

func TestOnlyACodexThatCanShareAnAppServerIsBridged(t *testing.T) {
	t.Parallel()
	current := "Commands:\n  app-server        [experimental] Run the app server or related tooling\nOptions:\n      --remote <ADDR>\n          Connect the TUI to a remote app server endpoint.\n      --remote-auth-token-env <ENV_VAR>\n"
	if !codexCanBeBridged(current) {
		t.Fatal("a Codex with an app server and --remote was not bridged")
	}
	for name, help := range map[string]string{
		"no app server":         "Options:\n      --remote <ADDR>\n      --remote-auth-token-env <ENV_VAR>\n",
		"no remote terminal":    "Commands:\n  app-server   Run the app server\n",
		"no token for a remote": "Commands:\n  app-server   Run the app server\nOptions:\n      --remote <ADDR>\n",
	} {
		if codexCanBeBridged(help) {
			t.Fatalf("%s: bridged a Codex that cannot share an app server", name)
		}
	}
}
