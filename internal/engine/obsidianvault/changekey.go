package obsidianvault

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
	"syscall"
)

// ChangeKey is what a stat says of a file, enough to tell that it may have
// changed without reading it. Any difference in any field counts as a
// change, so a file re-written with an older modification time is still
// changed (its change time and often its inode move).
type ChangeKey struct {
	Size         int64
	ModTimeNs    int64
	ChangeTimeNs int64
	Inode        uint64
}

// String is the stable form "size:mtime:ctime:inode", each in decimal.
// Callers store it, so it never changes; ParseChangeKey reads it back.
func (k ChangeKey) String() string {
	return fmt.Sprintf("%d:%d:%d:%d", k.Size, k.ModTimeNs, k.ChangeTimeNs, k.Inode)
}

// ParseChangeKey reads the form ChangeKey.String writes.
func ParseChangeKey(s string) (ChangeKey, error) {
	parts := strings.Split(s, ":")
	if len(parts) != 4 {
		return ChangeKey{}, fmt.Errorf("change key %q: want size:mtime:ctime:inode", s)
	}
	var key ChangeKey
	var err error
	if key.Size, err = strconv.ParseInt(parts[0], 10, 64); err != nil {
		return ChangeKey{}, fmt.Errorf("change key %q: size: %w", s, err)
	}
	if key.ModTimeNs, err = strconv.ParseInt(parts[1], 10, 64); err != nil {
		return ChangeKey{}, fmt.Errorf("change key %q: mtime: %w", s, err)
	}
	if key.ChangeTimeNs, err = strconv.ParseInt(parts[2], 10, 64); err != nil {
		return ChangeKey{}, fmt.Errorf("change key %q: ctime: %w", s, err)
	}
	if key.Inode, err = strconv.ParseUint(parts[3], 10, 64); err != nil {
		return ChangeKey{}, fmt.Errorf("change key %q: inode: %w", s, err)
	}
	return key, nil
}

// keyOf reads a ChangeKey from an lstat or fstat result.
func keyOf(info fs.FileInfo) ChangeKey {
	key := ChangeKey{Size: info.Size(), ModTimeNs: info.ModTime().UnixNano()}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		key.ChangeTimeNs = changeTime(st).Nano()
		key.Inode = st.Ino
	}
	return key
}

// version is "sha256:" and the lowercase hex SHA-256 of the exact bytes.
func version(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}
