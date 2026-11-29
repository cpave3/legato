package handofftest

import (
	"os"
	"testing"

	"github.com/cpave3/legato/internal/storetest"
	"github.com/cpave3/legato/internal/testenv"
)

// Two Legatos run in these tests; neither may reach the person's own
// configuration, data or running Legato.
func TestMain(m *testing.M) {
	// A migrated database is copied for each test (storetest), built
	// before any test runs.
	os.Exit(testenv.Run(func() int { return storetest.Run(m.Run) }))
}
