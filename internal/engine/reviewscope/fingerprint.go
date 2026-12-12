package reviewscope

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Git runs git in one repository: args follow "git", stdin (nil for none)
// is its input, and the result is its standard output. The caller chooses
// the repository and how git runs (no hooks, no system configuration); this
// package runs nothing else.
type Git interface {
	Git(ctx context.Context, stdin []byte, args ...string) ([]byte, error)
}

// FileFingerprint is one file's change from a base to a head.
type FileFingerprint struct {
	// Path is the file's path at the head; for a deletion, at the base.
	Path string `json:"path"`
	// OldPath is a rename's or copy's path at the base; "" otherwise.
	OldPath string `json:"old_path,omitempty"`
	// Status is git's letter for the change: A, C, D, M, R or T.
	Status string `json:"status"`
	// Binary is a change git shows no lines of.
	Binary bool `json:"binary,omitempty"`
	// PatchID stands for the change: git patch-id --stable of the file's
	// patch, with its status, modes and paths (and a binary file's blobs).
	// A rebase that leaves the patch as it was keeps it.
	PatchID string `json:"patch_id"`
}

// fingerprintVersion is folded into every PatchID: a change to how IDs are
// made gives every file a new one.
const fingerprintVersion = "legato-fingerprint/1"

// diffArgs are the options both diffs share, so their files come in the
// same order: renames found, nothing the repository's configuration adds.
var diffArgs = []string{"-c", "core.quotePath=false", "diff", "-M", "--no-color", "--no-ext-diff", "--no-textconv",
	"--src-prefix=a/", "--dst-prefix=b/", "--full-index", "--no-abbrev"}

// Fingerprints are the files a head changes from base, each with its
// PatchID, sorted by Path. The same base and head always give the same
// fingerprints.
func Fingerprints(ctx context.Context, git Git, base, head string) ([]FileFingerprint, error) {
	raw, err := git.Git(ctx, nil, append(slices.Clone(diffArgs), "--raw", "-z", base, head, "--")...)
	if err != nil {
		return nil, err
	}
	files, err := parseRawDiff(raw)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	patch, err := git.Git(ctx, nil, append(slices.Clone(diffArgs), "--patch", base, head, "--")...)
	if err != nil {
		return nil, err
	}
	sections := splitPatch(patch)
	if len(sections) != len(files) {
		return nil, fmt.Errorf("git diff gave %d patches for %d files", len(sections), len(files))
	}
	ids, err := patchIDs(ctx, git, sections)
	if err != nil {
		return nil, err
	}
	out := make([]FileFingerprint, len(files))
	for i, f := range files {
		f.Binary = isBinaryPatch(sections[i])
		out[i] = f.fingerprint(ids[i])
	}
	slices.SortFunc(out, func(a, b FileFingerprint) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

// rawFile is one entry of git diff --raw -z.
type rawFile struct {
	FileFingerprint
	oldMode, newMode, oldBlob, newBlob string
}

// fingerprint folds what the ID covers into it.
func (f rawFile) fingerprint(gitID string) FileFingerprint {
	parts := []string{fingerprintVersion, f.Status, f.oldMode, f.newMode, f.OldPath, f.Path, gitID}
	if f.Binary {
		parts = append(parts, f.oldBlob, f.newBlob)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	out := f.FileFingerprint
	out.PatchID = hex.EncodeToString(sum[:])
	return out
}

// parseRawDiff reads git diff --raw -z: ":<old mode> <new mode> <old blob>
// <new blob> <status>", then the path, and a second path for a rename or
// copy, each ended by a NUL.
func parseRawDiff(raw []byte) ([]rawFile, error) {
	fields := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
	var files []rawFile
	for i := 0; i < len(fields) && fields[i] != ""; {
		meta := strings.Fields(strings.TrimPrefix(fields[i], ":"))
		if len(meta) != 5 || i+1 >= len(fields) {
			return nil, fmt.Errorf("git diff --raw: cannot read %q", fields[i])
		}
		f := rawFile{oldMode: meta[0], newMode: meta[1], oldBlob: meta[2], newBlob: meta[3]}
		f.Status, f.Path = meta[4][:1], fields[i+1]
		i += 2
		if f.Status == "R" || f.Status == "C" {
			if i >= len(fields) {
				return nil, fmt.Errorf("git diff --raw: %s has no new path", f.Path)
			}
			f.OldPath, f.Path = f.Path, fields[i]
			i++
		}
		files = append(files, f)
	}
	return files, nil
}

// splitPatch cuts a patch at each "diff --git" line: one section per file.
// No line of a file's patch starts so: its lines start with a space, + or -.
func splitPatch(patch []byte) [][]byte {
	var sections [][]byte
	for _, line := range bytes.SplitAfter(patch, []byte("\n")) {
		if bytes.HasPrefix(line, []byte("diff --git ")) {
			sections = append(sections, nil)
		}
		if n := len(sections); n > 0 {
			sections[n-1] = append(sections[n-1], line...)
		}
	}
	return sections
}

func isBinaryPatch(section []byte) bool {
	for _, line := range bytes.Split(section, []byte("\n")) {
		if bytes.HasPrefix(line, []byte("Binary files ")) || bytes.HasPrefix(line, []byte("GIT binary patch")) {
			return true
		}
	}
	return false
}

// patchIDs runs git patch-id --stable once over every section, each under a
// commit line of its own number, and gives each section's ID ("" for one
// git gave none).
func patchIDs(ctx context.Context, git Git, sections [][]byte) ([]string, error) {
	var in bytes.Buffer
	for i, s := range sections {
		fmt.Fprintf(&in, "commit %040x\n", i+1)
		in.Write(s)
	}
	out, err := git.Git(ctx, in.Bytes(), "patch-id", "--stable")
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(sections))
	for _, line := range strings.Split(string(out), "\n") {
		id, commit, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		n, err := strconv.ParseUint(commit, 16, 64)
		if err != nil || n < 1 || n > uint64(len(sections)) {
			return nil, fmt.Errorf("git patch-id: cannot read %q", line)
		}
		ids[n-1] = id
	}
	return ids, nil
}
