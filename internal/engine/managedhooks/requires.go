package managedhooks

import (
	"fmt"

	"github.com/cpave3/legato/internal/leaf/hostrequires"
)

// Requires is what a hook's scripts need from the host beside its own
// folder. Whether each is there is not this package's question.
type Requires = hostrequires.Requires

// RequiredPath is a file or folder a hook's scripts read.
type RequiredPath = hostrequires.RequiredPath

// requires checks a manifest's requires; dir is the managed-hooks folder,
// in which no required path may be.
func requires(dir string, raw hostrequires.Raw) (Requires, error) {
	return hostrequires.Parse(raw, "LEGATO_HOOK_PATH_", func(p RequiredPath) error {
		if hostrequires.Inside(dir, p.Path) {
			return fmt.Errorf("%s is inside the managed-hooks folder, which no agent may see: keep what a hook needs outside it, or in the hook's own folder, which is copied for each agent", p.Written)
		}
		return nil
	})
}
