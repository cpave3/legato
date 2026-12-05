package obsidianvault

import "os"

// SetAfterRead runs fn after a read has the bytes and before it stats the
// file again, so a test can change the file in that window.
func SetAfterRead(v *Vault, fn func()) { v.afterRead = fn }

// SetLink replaces os.Root.Link, so a test can be a file system without
// hard links.
func SetLink(v *Vault, fn func(root *os.Root, oldname, newname string) error) { v.link = fn }

// FoldEqual is foldEqual, the path-component comparison Overlaps uses.
var FoldEqual = foldEqual

// ParseFlatpakPS is parseFlatpakPS, how HostEnv reads `flatpak ps`.
var ParseFlatpakPS = parseFlatpakPS
