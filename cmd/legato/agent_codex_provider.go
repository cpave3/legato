package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/codexprovider"
	"github.com/cpave3/legato/internal/engine/ipc"
)

// codexProviderEnvVar is where the host Legato tells a session's launcher
// which Codex model providers need the adapter: a JSON object of provider id
// to upstream base URL, what CodexAdapter.EnvVars writes from
// adapters.codex.flatten_namespace_tools.
const codexProviderEnvVar = "LEGATO_CODEX_PROVIDERS"

// codexProviderReadyTimeout bounds how long a launch waits for the provider
// adapter before starting the session without it.
const codexProviderReadyTimeout = 15 * time.Second

// codexProvidersFromEnv reads the session's provider map out of the
// environment variable. A session with no providers (unset, empty) yields
// nil and no reason; a variable that is not the JSON object it should be
// yields nil and the reason, so the launcher can warn and carry on.
func codexProvidersFromEnv(raw string) (providers map[string]string, reason string) {
	if strings.TrimSpace(raw) == "" {
		return nil, ""
	}
	if err := json.Unmarshal([]byte(raw), &providers); err != nil {
		return nil, fmt.Sprintf("%s is not the JSON object of providers it should be: %v", codexProviderEnvVar, err)
	}
	if len(providers) == 0 {
		return nil, ""
	}
	return providers, ""
}

// runAgentCodexProviderContract hosts the provider adapter of one Codex
// session: the loopback proxy that lets a session on a provider which drops
// the Responses API's namespace tool type (LM Studio, llama.cpp) still call
// MCP tools. The launcher starts it and reads one line from its stdout, the
// address to point Codex's providers at; everything else goes to stderr.
func runAgentCodexProviderContract(args []string) int {
	const command = "agent.codex-provider"
	own, _ := splitCodexLaunch(args)
	parsed, parseErr := parseCommandArgs(own, commandFlagSpecs("agent", "codex-provider"))
	if parseErr != nil {
		return renderCommandError(command, parseErr, false)
	}
	taskID, rest, idErr := resolveTaskID(parsed.Positionals)
	if idErr != nil {
		return renderCommandError(command, idErr, false)
	}
	if len(rest) != 0 {
		return renderCommandError(command, usageError("unexpected_argument", "agent codex-provider accepts one task ID"), false)
	}
	providers, reason := codexProvidersFromEnv(os.Getenv(codexProviderEnvVar))
	if len(providers) == 0 {
		message := "no providers configured"
		if reason != "" {
			message = reason
		}
		return renderCommandError(command, &commandError{Code: "no_providers", Message: message, Exit: exitEnvironment}, false)
	}

	// The launcher becomes Codex without changing its process ID, so the
	// adapter's parent is the session: when it is gone, so is the adapter.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	signal.Ignore(syscall.SIGPIPE)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go cancelWhenOrphaned(ctx, cancel, os.Getppid(), os.Getppid, time.Second)

	err := cli.RunCodexProvider(ctx, cli.CodexProviderOptions{
		TaskID:    taskID,
		Providers: providers,
		Ready: func(baseURL string) {
			line, _ := json.Marshal(map[string]string{"type": "ready", "url": baseURL})
			fmt.Fprintln(os.Stdout, string(line))
		},
	})
	if err != nil {
		return renderCommandError(command, commandDomainError(err), false)
	}
	return exitOK
}

// codexProviderLogPath is where the launcher sends the adapter's
// diagnostics, a sibling of the bridge's log.
func codexProviderLogPath(taskID string) string {
	return codexprovider.StatePath(ipc.SocketDir(), taskID, ".log")
}
