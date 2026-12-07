//go:build !darwin

package sandbox

import "errors"

// cloneTree: APFS clones are macOS's.
func cloneTree(src, dst string) error {
	return errors.New("APFS clones are macOS's")
}
