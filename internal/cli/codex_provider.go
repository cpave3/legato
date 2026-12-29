package cli

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/codexprovider"
)

// CodexProviderOptions configures one run of the Codex provider adapter.
type CodexProviderOptions struct {
	// TaskID is the Legato task whose Codex session the adapter serves; it
	// names the run in the log.
	TaskID string
	// Providers maps Codex provider ids to the upstream base URLs their
	// requests are forwarded to, as LEGATO_CODEX_PROVIDERS carries them.
	Providers map[string]string
	// Ready is called with the adapter's base URL once it is listening; the
	// session's launcher reads it from stdout.
	Ready func(baseURL string)
	// Logf receives the adapter's log lines. Nil means the standard logger.
	Logf func(format string, args ...any)
}

// RunCodexProvider serves the namespace-tool adapter of one Codex session
// until ctx ends: a loopback proxy that flattens each provider's namespace
// tools on the way out and restores the model's calls on the way back, for
// providers that drop the namespace tool type (LM Studio, llama.cpp). It is
// hosted by `legato agent codex-provider`, which the session's launcher
// starts beside its bridge.
func RunCodexProvider(ctx context.Context, opts CodexProviderOptions) error {
	if opts.TaskID == "" {
		return fmt.Errorf("task ID is required")
	}
	if len(opts.Providers) == 0 {
		return fmt.Errorf("no providers configured")
	}
	logf := opts.Logf
	if logf == nil {
		logf = log.Printf
	}
	ids := make([]string, 0, len(opts.Providers))
	for id := range opts.Providers {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	logf("codexprovider: serving providers %s for task %s", strings.Join(ids, ","), opts.TaskID)
	return codexprovider.Serve(ctx, codexprovider.Options{
		Providers: opts.Providers,
		Logf:      logf,
		Ready:     opts.Ready,
	})
}
