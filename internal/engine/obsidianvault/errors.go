package obsidianvault

import (
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrRootUnavailable: the vault or the folder inside it cannot be used
	// now. Every *RootError is one; errors.As reads its State.
	ErrRootUnavailable = errors.New("vault root unavailable")
	// ErrNotFound: no regular .md file at the path, or a symbolic link on
	// the way to it.
	ErrNotFound = errors.New("page not found")
	// ErrUnstable: the file changed while it was read. Try on the next pass.
	ErrUnstable = errors.New("page changed while it was read")
)

// RootError says why the root cannot be used: State is one of the Health
// states other than StateOK.
type RootError struct {
	State  string
	Detail string
}

func (e *RootError) Error() string {
	return fmt.Sprintf("vault root unavailable (%s): %s", e.State, e.Detail)
}

// Is makes every RootError match ErrRootUnavailable.
func (e *RootError) Is(target error) bool { return target == ErrRootUnavailable }

// ExistsError: a create found a page of that name already, matched without
// regard to case or normalisation. Path is the real path on disk; Version
// is empty for something that is not a regular file of at most MaxBytes.
type ExistsError struct {
	Path    string
	Version string
}

func (e *ExistsError) Error() string {
	return fmt.Sprintf("%s already exists", e.Path)
}

// ConflictError: the page is no longer the version the write was based
// on. Version and Bytes are what is on disk now.
type ConflictError struct {
	Version string
	Bytes   []byte
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("page changed: it is now %s", e.Version)
}

// Name rules a NameError gives.
const (
	RuleInvalidPath = "invalid_path"
	RuleNameTooLong = "name_too_long"
)

// NameError: the path or name is refused. Rule is RuleInvalidPath or
// RuleNameTooLong; Detail names the segment and what is wrong with it.
type NameError struct {
	Rule   string
	Detail string
}

func (e *NameError) Error() string { return e.Rule + ": " + e.Detail }

// AmbiguousError: two or more entries on disk fold to the same segment and
// none matches it exactly. Paths are their real paths.
type AmbiguousError struct {
	Paths []string
}

func (e *AmbiguousError) Error() string {
	return "ambiguous path: " + strings.Join(e.Paths, ", ")
}

// TooLargeError: content, or a file on disk, is over Options.MaxBytes.
type TooLargeError struct {
	Size  int64
	Limit int64
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("%d bytes is over the limit of %d", e.Size, e.Limit)
}
