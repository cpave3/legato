//go:build !linux && !darwin

package obsidianvault

// writable and readable cannot be asked of this OS's kernel, so no root
// is usable here: Health reports not_readable.
func writable(string) error { return ErrUnsupported }

func readable(string) error { return ErrUnsupported }
