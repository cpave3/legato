package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/codexprovider"
	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/engine/ipc"
)

// codexProviderEnvVar is where the host Legato tells a session's launcher
// which Codex model providers need the adapter: a JSON object of provider id
// to upstream base URL, what CodexAdapter.EnvVars writes from
// adapters.codex.flatten_namespace_tools.
const codexProviderEnvVar = hooks.CodexProvidersEnv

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

// startCodexProviderAdapter starts the session's provider adapter child and
// waits for its ready line. Tests replace it.
var startCodexProviderAdapter = func(self, taskID string) (string, error) {
	said, err := startSessionChild("provider adapter", self, []string{"agent", "codex-provider", taskID}, codexProviderLogPath(taskID), codexProviderReadyTimeout)
	if err != nil {
		return "", err
	}
	return said.URL, nil
}

// launchCodexProvider starts the session's provider adapter when its
// environment names providers for it, and returns the -c overrides that
// point each at the adapter. A session with no providers gets none; an
// adapter that does not come up is said on stderr and the session continues
// without it — exactly the session it would have been before, tools and all.
func launchCodexProvider(getenv func(string) string, self, taskID string) []string {
	providers, reason := codexProvidersFromEnv(getenv(codexProviderEnvVar))
	if len(providers) == 0 {
		if reason != "" {
			fmt.Fprintf(os.Stderr, "legato: starting Codex without the provider adapter: %s\n", reason)
		}
		return nil
	}
	url, err := startCodexProviderAdapter(self, taskID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "legato: starting Codex without the provider adapter: its %v; the session keeps the tools its provider gives it\n", err)
		return nil
	}
	return codexProviderOverrideArgs(url, providers)
}

// codexProviderOverrideArgs writes the -c overrides that point each
// configured provider's base_url at the adapter: <adapter>/<id> followed by
// the upstream's own path, so the rest of a request's path reaches the
// upstream unchanged (<adapter>/lmstudio/v1/responses goes to
// http://host:port/v1/responses). Providers are sorted, for a stable command
// line. The value needs no escaping a TOML basic string would care about: an
// http(s) address holds no quote or backslash.
func codexProviderOverrideArgs(adapterURL string, providers map[string]string) []string {
	ids := make([]string, 0, len(providers))
	for id := range providers {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	base := strings.TrimSuffix(adapterURL, "/")
	out := make([]string, 0, len(ids)*2)
	for _, id := range ids {
		path := ""
		if parsed, err := url.Parse(providers[id]); err == nil {
			path = strings.TrimSuffix(parsed.Path, "/")
		}
		out = append(out, "-c", fmt.Sprintf("model_providers.%s.base_url=%q", id, base+"/"+id+path))
	}
	return out
}
