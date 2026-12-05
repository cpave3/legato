package obsidianvault

// SetAfterRead runs fn after a read has the bytes and before it stats the
// file again, so a test can change the file in that window.
func SetAfterRead(v *Vault, fn func()) { v.afterRead = fn }
