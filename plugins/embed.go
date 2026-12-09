// Package builtinplugins holds the plugins Legato ships (LEG-1042): each
// folder here is a plugin, embedded in the binary and written out under the
// data folder at start (service.InstallBuiltinPlugins). They follow the
// same rules as the operator's own and start off. See docs/ai/plugins.md.
package builtinplugins

import (
	"embed"
	"io/fs"
)

// The top-level files (this one, the README) are not plugins: only the
// folders are installed.
//
//go:embed *
var files embed.FS

// FS is the built-in plugins, one folder each.
func FS() fs.FS { return files }
