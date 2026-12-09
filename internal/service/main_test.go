package service

import (
	"os"
	"testing"

	"github.com/cpave3/legato/internal/engine/crispasr/crispasrtest"
	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/mcpstdio/mcpstdiotest"
	"github.com/cpave3/legato/internal/engine/obsidiansync/obsidiansynctest"
	"github.com/cpave3/legato/internal/storetest"
	"github.com/cpave3/legato/internal/testenv"
)

// The test binary is also the askpass helper the repository cache's git
// runs, as legato is.
func TestMain(m *testing.M) {
	// The fake local MCP server is this test binary, started as one.
	mcpstdiotest.Serve()
	// So is the fake ob, Obsidian Sync's (LEG-848).
	obsidiansynctest.Serve()
	// And the fake CrispASR server, local transcription's (LEG-1044).
	crispasrtest.Serve()
	if gitrepo.IsAskPass(os.Getenv) {
		os.Exit(gitrepo.AskPass(os.Args[1:], os.Stdout, os.Stderr))
	}
	// Away from the agent session the tests may run in: its GitHub
	// token, its gh wrapper's real gh, its broker.
	// A migrated database is copied for each test (storetest), built
	// before any test runs.
	os.Exit(testenv.Run(func() int { return storetest.Run(m.Run) }))
}
