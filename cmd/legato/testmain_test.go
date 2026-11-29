package main

import (
	"os"
	"testing"

	"github.com/cpave3/legato/internal/engine/mcpstdio/mcpstdiotest"
	"github.com/cpave3/legato/internal/storetest"
	"github.com/cpave3/legato/internal/testenv"
)

func TestMain(m *testing.M) {
	// The fake local MCP server is this test binary, started as one.
	mcpstdiotest.Serve()
	// A migrated database is copied for each test (storetest), built
	// before any test runs.
	os.Exit(testenv.Run(func() int { return storetest.Run(m.Run) }))
}
