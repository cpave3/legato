package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/engram"
)

func TestALostACPConversationBootsItsEngramAgainInTheKeptSession(t *testing.T) {
	t.Parallel()
	var gotEnv []string
	var gotDir string
	env := []string{"ENGRAM_IDENTITY=mneme", "ENGRAM_SESSION=ex-first", "PATH=/bin"}
	prompt := ACPEngramNewSessionPrompt(env, "/work", func(_ context.Context, env []string, dir string) (engram.BootResult, error) {
		gotEnv, gotDir = env, dir
		return engram.BootResult{Packet: "# mneme\nThis session so far: notes\n"}, nil
	})
	if prompt == nil {
		t.Fatal("an engram agent has no new-session prompt")
	}
	text, err := prompt(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(text, "You are running as the engram mneme.") || !strings.Contains(text, "<engram-boot name=\"mneme\">\n# mneme\nThis session so far: notes\n</engram-boot>") {
		t.Fatalf("prompt:\n%s", text)
	}
	if gotDir != "/work" || strings.Join(gotEnv, " ") != strings.Join(env, " ") {
		t.Fatalf("booted in %q with %v", gotDir, gotEnv)
	}
}

func TestALostACPConversationWithoutAnEngramGetsNoPrompt(t *testing.T) {
	t.Parallel()
	if ACPEngramNewSessionPrompt([]string{"PATH=/bin"}, "/work", HostEngramBooter) != nil {
		t.Fatal("an agent with no engram boots one")
	}
}

func TestAnEngramThatDoesNotBootAgainSaysWhy(t *testing.T) {
	t.Parallel()
	prompt := ACPEngramNewSessionPrompt([]string{"ENGRAM_IDENTITY=mneme"}, "/work", func(context.Context, []string, string) (engram.BootResult, error) {
		return engram.BootResult{}, &engram.Error{Code: 1, Message: "disk is full"}
	})
	_, err := prompt(context.Background())
	if err == nil || !strings.Contains(err.Error(), "mneme did not boot again") || !strings.Contains(err.Error(), "disk is full") {
		t.Fatalf("err = %v", err)
	}
}
