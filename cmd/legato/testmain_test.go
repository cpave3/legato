package main

import (
	"os"
	"testing"

	"github.com/cpave3/legato/internal/engine/mcpstdio/mcpstdiotest"
	"github.com/cpave3/legato/internal/storetest"
	"github.com/cpave3/legato/internal/testenv"
)

// runCLIChildEnv marks this test binary started as legato itself, so a
// test can run a command as a process (the managed-hooks runner seam).
const runCLIChildEnv = "LEGATO_TEST_RUN_CLI"

func TestMain(m *testing.M) {
	if os.Getenv(runCLIChildEnv) == "1" {
		os.Exit(runCLI(os.Args[1:]))
	}
	// The fake local MCP server is this test binary, started as one.
	mcpstdiotest.Serve()
	// A migrated database is copied for each test (storetest), built
	// before any test runs.
	os.Exit(testenv.Run(func() int { return storetest.Run(m.Run) }))
}
