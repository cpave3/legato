package main

import (
	"context"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/hooks"
)

// runAgentPiContract runs the Pi coding agent (`pi --mode rpc`) under Legato's
// native bridge as the agent pane's foreground process:
//
//	legato agent pi [--system-prompt-file <path>] [--mcp] [--extension <path>] [task-id] -- pi --mode rpc ...
func runAgentPiContract(args []string) int {
	const command = "agent.pi"
	own, agentCommand := splitCodexLaunch(args)
	parsed, parseErr := parseCommandArgs(own, commandFlagSpecs("agent", "pi"))
	if parseErr != nil {
		return renderCommandError(command, parseErr, false)
	}
	if len(agentCommand) == 0 {
		return renderCommandError(command, usageError("missing_command", "the agent's command goes after --"), false)
	}
	taskID, rest, idErr := resolveTaskID(parsed.Positionals)
	if idErr != nil {
		return renderCommandError(command, idErr, false)
	}
	if len(rest) != 0 {
		return renderCommandError(command, usageError("unexpected_argument", "agent pi accepts one task ID"), false)
	}
	executionID := strings.TrimSpace(parsed.Values["execution-id"])
	if executionID == "" {
		executionID = strings.TrimSpace(os.Getenv("LEGATO_EXECUTION_ID"))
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
	err := cli.RunPiBridge(ctx, db, cli.PiBridgeOptions{
		TaskID:           taskID,
		ExecutionID:      executionID,
		Command:          agentCommand,
		SystemPromptFile: strings.TrimSpace(parsed.Values["system-prompt-file"]),
		ResumeSessionID:  resume,
		ExtensionPath:    strings.TrimSpace(parsed.Values["extension"]),
		LegatoBin:        legatoBin,
		Host:             host,
		Transcript:       os.Stdout,
		In:               os.Stdin,
		HooksBundle:      strings.TrimSpace(os.Getenv(hooks.ACPHooksBundleEnv)),
	})
	if err != nil {
		return renderCommandError(command, commandDomainError(err), false)
	}
	return exitOK
}
