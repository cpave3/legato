package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/hooks"
)

// runAgentACPContract runs an agent tool that speaks ACP for a Legato agent
// session. It is the agent pane's foreground process in place of the tool:
//
//	legato agent acp --tool antigravity <task-id> -- agy acp
//
// It starts the tool as its child, drives it over ACP, serves the session to
// Legato's native panel, and writes a plain transcript to the pane, where a
// line typed is sent as a message. It ends when the tmux session is killed
// or the tool exits.
func runAgentACPContract(args []string) int {
	const command = "agent.acp"
	own, agentCommand := splitCodexLaunch(args)
	parsed, parseErr := parseCommandArgs(own, commandFlagSpecs("agent", "acp"))
	if parseErr != nil {
		return renderCommandError(command, parseErr, false)
	}
	tool := strings.TrimSpace(parsed.Values["tool"])
	if _, ok := cli.ACPTools[tool]; !ok {
		return renderCommandError(command, usageError("unknown_tool", fmt.Sprintf("--tool must name an ACP agent tool (antigravity), not %q", tool)), false)
	}
	if len(agentCommand) == 0 {
		return renderCommandError(command, usageError("missing_command", "the agent's command goes after --"), false)
	}
	taskID, rest, idErr := resolveTaskID(parsed.Positionals)
	if idErr != nil {
		return renderCommandError(command, idErr, false)
	}
	if len(rest) != 0 {
		return renderCommandError(command, usageError("unexpected_argument", "agent acp accepts one task ID"), false)
	}
	executionID := strings.TrimSpace(parsed.Values["execution-id"])
	if executionID == "" {
		executionID = strings.TrimSpace(os.Getenv("LEGATO_EXECUTION_ID"))
	}
	systemPrompt := ""
	if path := strings.TrimSpace(parsed.Values["system-prompt-file"]); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return renderCommandError(command, &commandError{Code: "prompt_unreadable", Message: err.Error(), Exit: exitEnvironment}, false)
		}
		systemPrompt = string(data)
	}
	var cfg *config.Config
	host, db, _, failed := bridgeHost(command, taskID, executionID, func(loaded *config.Config) []string {
		cfg = loaded
		return nil
	})
	if failed != 0 {
		return failed
	}
	if db != nil {
		defer db.Close()
	}
	if cfg != nil {
		host = cli.WithNotifiers(host, agentPushNotifier(cfg), agentOSNotifier(cfg))
	}
	resume := ""
	if os.Getenv("LEGATO_SESSION_POLICY") == "resume" {
		resume = strings.TrimSpace(os.Getenv("LEGATO_RESUME_SESSION_ID"))
	}
	legatoBin := ""
	if parsed.Present["mcp"] {
		if self, err := os.Executable(); err == nil {
			legatoBin = self
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	signal.Ignore(syscall.SIGPIPE)
	err := cli.RunACPBridge(ctx, db, cli.ACPBridgeOptions{
		Tool: tool, TaskID: taskID, ExecutionID: executionID, Command: agentCommand,
		SystemPrompt: systemPrompt, ResumeSessionID: resume,
		NewSessionPrompt: newSessionPrompt(resume),
		Model:            strings.TrimSpace(parsed.Values["model"]), Mode: strings.TrimSpace(parsed.Values["mode"]),
		LegatoBin: legatoBin, Host: host, Transcript: os.Stdout, In: os.Stdin,
		// The spawn's managed hooks, which the bridge runs (LEG-979).
		HooksBundle: strings.TrimSpace(os.Getenv(hooks.ACPHooksBundleEnv)),
	})
	if err != nil {
		return renderCommandError(command, commandDomainError(err), false)
	}
	return exitOK
}

// newSessionPrompt is what the new session of a resume the agent can no
// longer load gets: the engram the agent runs as, booted again in the
// session it kept (LEG-1046). A fresh start has its launch prompt.
func newSessionPrompt(resume string) func(context.Context) (string, error) {
	if resume == "" {
		return nil
	}
	cwd, _ := os.Getwd()
	return cli.ACPEngramNewSessionPrompt(os.Environ(), cwd, cli.HostEngramBooter)
}
