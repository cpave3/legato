package server

import (
	"os"
	"testing"

	"github.com/cpave3/legato/internal/storetest"
)

// A migrated database is copied for each test (storetest), built before any
// test runs and removed after.
func TestMain(m *testing.M) {
	os.Exit(storetest.Run(m.Run))
}
