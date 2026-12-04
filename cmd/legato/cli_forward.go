package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/service"
)

// In Legato's sandbox the store and configuration are out of reach, so the
// `legato` commands agents run as part of their work are forwarded to the
// host through the broker. The host runs its own binary as the calling
// session, whose identity comes from the token and never from the agent.

// forwardedCommands are the agent-facing commands: the first word, then the
// second words allowed ("*" for any). Host-only commands (device, secret,
// audit, hooks, auth, serve, …) are not here.
var forwardedCommands = map[string][]string{
	"task":        {"show", "notes", "note", "update", "description", "list", "create", "link"},
	"plan":        {"*"},
	"design":      {"*"},
	"review":      {"*"},
	"review-pass": {"feedback", "answer"},
	"swarm":       {"*"},
	"learn":       {"*"},
	"credential":  {"request", "get", "list"},
	"agent":       {"peers", "message", "broadcast"},
	"work":        {"list", "show", "block", "unblock", "conditions"},
	"workflow":    {"step", "show"},
	"attention":   {"list"},
	"resource":    {"list"},
	"workspace":   {"list"},
	"macro":       {"run"},
	// doctor has no second word: "" forwards it with only flags, so an
	// agent sees the host's tools, which its sandbox hides by design.
	"doctor": {""},
	// usage too: the subscriptions' usage is read on the host only.
	"usage": {"", "report", "pin", "unpin"},
}

// forwardedEnv is what the host takes of the agent's environment: values
// that name the work a command acts on, never its identity.
var forwardedEnv = []string{"LEGATO_PARENT_TASK_ID", "LEGATO_SUBTASK_ID", "LEGATO_AGENT_ROLE", "LEGATO_WORKFLOW_RUN_ID",
	"LEGATO_WORKFLOW_STEP_ID", "LEGATO_WORKFLOW_ATTEMPT_ID", "LEGATO_LEARNING_REQUEST_ID", "LEGATO_PLAN_NAME", "LEGATO_REVIEW_NAME", "LEGATO_REVIEW_TASK_ID"}

// asksHostItself reports whether a command reaches the host by an operation
// of its own instead of being forwarded whole: credential get and exec ask
// for the value (credential.value), review-pass feedback and answer for the
// session's own loop (review_pass.*), work for the session's own card
// (work.*); the first two forward only to a host without their operation.
func asksHostItself(args []string) bool {
	if len(args) < 2 {
		return false
	}
	switch args[0] {
	case "credential":
		return args[1] == "get" || args[1] == "exec"
	case "review-pass":
		return args[1] == "feedback" || args[1] == "answer"
	case "work":
		return true
	}
	return false
}

// forwardsToHost reports whether runCLI sends args to the host: an agent
// command in the sandbox, unless the agent pointed legato at a scratch
// instance of its own, which runCLI refuses instead.
func forwardsToHost(args []string) bool {
	return sandboxed() && forwardable(args) && !asksHostItself(args) && !scratchInstance()
}

// scratchInstance reports whether LEGATO_CONFIG names a configuration. A
// sandbox never inherits it (secretVars), so inside one the agent set it,
// meaning a scratch Legato of its own. Forwarding would run the command on
// the Legato running the session instead (LEG-156: test cards on the real
// board), and the sandbox never opens a store itself, so the command is
// refused with the way to reach the scratch instance.
func scratchInstance() bool { return os.Getenv("LEGATO_CONFIG") != "" }

func errScratchInSandbox() *commandError {
	return &commandError{Code: "scratch_instance_in_sandbox", Exit: exitEnvironment, Message: "LEGATO_CONFIG names " + os.Getenv("LEGATO_CONFIG") +
		", but in Legato's sandbox this command would run on the Legato running this session, so it is refused. " +
		"For a scratch instance, run legato with LEGATO_SANDBOXED, LEGATO_BROKER_SOCKET and LEGATO_BROKER_TOKEN unset " +
		"(env -u LEGATO_SANDBOXED -u LEGATO_BROKER_SOCKET -u LEGATO_BROKER_TOKEN legato …); for this session's own Legato, unset LEGATO_CONFIG."}
}

func forwardable(args []string) bool {
	if len(args) == 0 {
		return false
	}
	for _, a := range args {
		if a == "--help" || a == "-h" || a == "help" {
			return false
		}
	}
	allowed, ok := forwardedCommands[args[0]]
	if !ok {
		return false
	}
	for _, sub := range allowed {
		if sub == "" && (len(args) == 1 || strings.HasPrefix(args[1], "-")) {
			return true
		}
		if len(args) >= 2 && (sub == "*" || sub == args[1]) {
			return true
		}
	}
	return false
}

type cliRunResult struct {
	Stdout []byte `json:"stdout"`
	Stderr []byte `json:"stderr"`
	Exit   int    `json:"exit"`
}

// cliRunTimeout bounds a forwarded command: propose-plan waits for the
// person's verdict.
const cliRunTimeout = time.Hour

// cliRunOp is the host's side: run binary with the forwarded arguments as
// the caller. A path under the sandbox's /tmp is the session's folder on the
// host.
//
// isReeve says whether a caller's task is the Reeve's: its session runs only
// commands that read (classifyLegatoCommand); a change goes to the person
// through the legato tool or propose_changes. nil treats no caller as the
// Reeve.
func cliRunOp(binary string, scratch service.SandboxScratch, isReeve func(ctx context.Context, taskID string) bool) cli.BrokerOp {
	return func(ctx context.Context, caller cli.BrokerCaller, raw json.RawMessage) (any, error) {
		var in struct {
			Args  []string          `json:"args"`
			Cwd   string            `json:"cwd"`
			Stdin []byte            `json:"stdin"`
			Env   map[string]string `json:"env"`
		}
		if err := json.Unmarshal(raw, &in); err != nil || !forwardable(in.Args) {
			return nil, &broker.Error{Code: "forbidden", Message: "this command is not run for agents in the sandbox"}
		}
		if isReeve != nil && isReeve(ctx, caller.TaskID) {
			if class, _ := classifyLegatoCommand(in.Args); class != "read" {
				return nil, &broker.Error{Code: "forbidden", Message: "the Reeve runs only commands that read here; propose a change with the legato tool or propose_changes, for the operator to approve"}
			}
		}
		tmp := scratch.Tmp(caller.ExecutionID)
		args := make([]string, len(in.Args))
		for i, a := range in.Args {
			args[i] = hostPath(a, tmp)
		}
		ctx, cancel := context.WithTimeout(ctx, cliRunTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, args...)
		if cwd := hostPath(in.Cwd, tmp); cwd != "" {
			if info, err := os.Stat(cwd); err == nil && info.IsDir() {
				cmd.Dir = cwd
			}
		}
		env := make([]string, 0, len(os.Environ())+len(forwardedEnv)+2)
		for _, kv := range os.Environ() {
			name, _, _ := strings.Cut(kv, "=")
			switch name {
			case "LEGATO_TASK_ID", "LEGATO_EXECUTION_ID", "LEGATO_BROKER_SOCKET", "LEGATO_BROKER_TOKEN", "LEGATO_SANDBOXED":
				continue
			}
			env = append(env, kv)
		}
		for _, name := range forwardedEnv {
			if v := in.Env[name]; v != "" {
				env = append(env, name+"="+v)
			}
		}
		env = append(env, "LEGATO_TASK_ID="+caller.TaskID, "LEGATO_EXECUTION_ID="+caller.ExecutionID)
		cmd.Env = env
		cmd.Stdin = bytes.NewReader(in.Stdin)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		result := cliRunResult{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
		var exitErr *exec.ExitError
		switch {
		case errors.As(err, &exitErr):
			result.Exit = exitErr.ExitCode()
		case err != nil:
			return nil, err
		}
		return result, nil
	}
}

// hostPath maps a path under the sandbox's /tmp to the session's folder on
// the host. Pasted images are at the same path inside and out.
func hostPath(arg, tmp string) string {
	prefix, value, hasFlag := "", arg, false
	if strings.HasPrefix(arg, "--") {
		if name, v, ok := strings.Cut(arg, "="); ok {
			prefix, value, hasFlag = name+"=", v, true
		}
	}
	if !hasFlag && strings.HasPrefix(arg, "-") {
		return arg
	}
	pasted := filepath.Dir(filepath.Dir(service.PastedImageDir("x")))
	if (value == "/tmp" || strings.HasPrefix(value, "/tmp/")) && !strings.HasPrefix(value, pasted+"/") {
		return prefix + tmp + strings.TrimPrefix(value, "/tmp")
	}
	return arg
}

// forwardToHost is the agent's side: run args on the host and pass its
// output and exit code on. Stdin is sent when the command reads it.
func forwardToHost(args []string) int {
	var stdin []byte
	if readsStdin(args) {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 16<<20))
		if err != nil {
			fmt.Fprintf(os.Stderr, "legato: reading stdin: %v\n", err)
			return exitInternal
		}
		stdin = data
	}
	out, err := runOnHost(args, stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "legato: %v\n", err)
		return exitEnvironment
	}
	_, _ = os.Stdout.Write(out.Stdout)
	_, _ = os.Stderr.Write(out.Stderr)
	return out.Exit
}

// runOnHost runs a forwardable command on the host for this session.
func runOnHost(args []string, stdin []byte) (cliRunResult, error) {
	socket, token, ok := brokerSession()
	if !ok {
		return cliRunResult{}, errors.New("this command needs Legato's broker, which this sandboxed session has not been given")
	}
	cwd, _ := os.Getwd()
	env := map[string]string{}
	for _, name := range forwardedEnv {
		if v := os.Getenv(name); v != "" {
			env[name] = v
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), cliRunTimeout)
	defer cancel()
	var out cliRunResult
	err := broker.Call(ctx, socket, token, "cli.run", map[string]any{"args": args, "cwd": cwd, "stdin": stdin, "env": env}, &out)
	return out, err
}

// sandboxedCredentialExec runs a command in the sandbox with a credential's
// value in one variable, the value fetched from the host by `credential get`
// for this session.
func sandboxedCredentialExec(command string, args []string, variable string, commandLine []string, jsonMode bool) int {
	if variable == "" || len(commandLine) == 0 {
		return renderCommandError(command, usageError("missing_argument", "credential exec needs --env VARIABLE and a command after --"), jsonMode)
	}
	getArgs := []string{"credential", "get"}
	for i := 0; i < len(args); i++ {
		if args[i] == "--env" {
			i++
			continue
		}
		if strings.HasPrefix(args[i], "--env=") {
			continue
		}
		getArgs = append(getArgs, args[i])
	}
	out, err := runOnHost(getArgs, nil)
	if err != nil {
		return renderCommandError(command, &commandError{Code: "broker_unreachable", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	if out.Exit != 0 {
		_, _ = os.Stderr.Write(out.Stderr)
		_, _ = os.Stdout.Write(out.Stdout)
		return out.Exit
	}
	run := exec.Command(commandLine[0], commandLine[1:]...)
	run.Env = append(os.Environ(), variable+"="+string(out.Stdout))
	run.Stdin, run.Stdout, run.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := run.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		return renderCommandError(command, &commandError{Code: "exec_failed", Message: err.Error(), Exit: exitDependency}, jsonMode)
	}
	return exitOK
}

// readsStdin reports whether a command takes its input from stdin: a "-"
// value, or a reflection submitted without --file.
func readsStdin(args []string) bool {
	hasFile := false
	for _, a := range args {
		if a == "-" || strings.HasSuffix(a, "=-") {
			return true
		}
		if a == "--file" || strings.HasPrefix(a, "--file=") {
			hasFile = true
		}
	}
	return len(args) >= 3 && args[0] == "learn" && args[1] == "reflection" && !hasFile
}
