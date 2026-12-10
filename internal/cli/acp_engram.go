package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/cpave3/legato/internal/engine/engram"
	"github.com/cpave3/legato/internal/service"
)

// EngramBooter runs `engram boot` with env in dir.
type EngramBooter func(ctx context.Context, env []string, dir string) (engram.BootResult, error)

// HostEngramBooter is engram on the PATH the session has: inside Legato's
// sandbox, the engram binary it mounts first on that PATH.
func HostEngramBooter(ctx context.Context, env []string, dir string) (engram.BootResult, error) {
	return engram.Runner{}.Boot(ctx, env, dir)
}

// ACPEngramNewSessionPrompt is what a resumed ACP agent's new session gets
// when the agent no longer has the conversation: an agent started as an
// engram (ENGRAM_IDENTITY in env) boots again, in the engram session the
// resume kept, and its packet heads the new session's system prompt, as a
// fresh start's heads its launch prompt. Without an engram it gives
// nothing. env is the session's environment, which names the engram.
func ACPEngramNewSessionPrompt(env []string, dir string, boot EngramBooter) func(ctx context.Context) (string, error) {
	name := ""
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, "ENGRAM_IDENTITY="); ok {
			name = value
		}
	}
	if name == "" || boot == nil {
		return nil
	}
	return func(ctx context.Context) (string, error) {
		result, err := boot(ctx, env, dir)
		if err != nil {
			return "", fmt.Errorf("%s did not boot again, so the new session runs without it: %s", name, service.EngramFailure(name, err))
		}
		return service.EngramPromptSection(name, result.Packet), nil
	}
}
