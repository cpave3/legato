package clipboard

import (
	"os"
	"testing"

	"github.com/cpave3/legato/internal/testenv"
)

// The suite copies to the clipboard and opens links; testenv makes those
// programs no-ops, so it reaches neither the operator's desktop nor leaves a
// wl-copy behind.
func TestMain(m *testing.M) {
	os.Exit(testenv.Run(m.Run))
}
