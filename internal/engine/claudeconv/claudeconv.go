// Package claudeconv copies a Claude Code conversation from one Claude
// config folder (an account's CLAUDE_CONFIG_DIR) to another, so that
// `claude --resume <session id>` run as the other account finds it. It
// knows nothing of Legato.
//
// What a conversation is, as Claude Code 2.1.332 keeps it under a config
// folder:
//
//   - projects/<folder>/<session id>.jsonl, the transcript. <folder> is
//     the working directory with every character that is not a letter or a
//     digit replaced by "-"; it is taken from where the transcript was found,
//     never worked out again, since Claude Code names it after the resolved
//     path.
//   - projects/<folder>/<session id>/, everything else of the session:
//     subagents/ (sub-agents' transcripts), tool-results/ (large tool
//     outputs, which the transcript names by absolute path), session-memory/.
//   - file-history/<session id>/, the checkpoints /rewind goes back to;
//     failing to copy them is reported, not an error.
//
// The source is only read. Both folders are opened as an os.Root, so
// nothing outside either is read or written, and links are never followed
// or copied. Each file is written beside its place and renamed in; a file
// that is there already is skipped when it holds the same bytes, and
// otherwise renamed aside (<name>.legato-replaced-<time>) before the copy
// takes its place: nothing is overwritten.
package claudeconv

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Report says what a copy did with each file, by its path under the
// target folder.
type Report struct {
	// Transcript is the copy's transcript.
	Transcript string
	// Copied are the files written.
	Copied []string
	// Skipped are the files the target held already, byte for byte.
	Skipped []string
	// SetAside are the files the target held with other contents, where
	// they were renamed to.
	SetAside []string
	// Failed are the checkpoints that could not be copied, with why.
	Failed []string
}

// Copy copies the conversation sessionID, whose transcript is
// transcriptPath under srcRoot's projects/, to the same places under
// dstRoot. It returns at the first file of the conversation it cannot
// copy; what it copied before stays.
func Copy(srcRoot, dstRoot, transcriptPath, sessionID string) (Report, error) {
	var report Report
	folder, err := projectFolder(srcRoot, transcriptPath, sessionID)
	if err != nil {
		return report, err
	}
	src, err := os.OpenRoot(srcRoot)
	if err != nil {
		return report, err
	}
	defer src.Close()
	if err := os.MkdirAll(dstRoot, 0o700); err != nil {
		return report, err
	}
	dst, err := os.OpenRoot(dstRoot)
	if err != nil {
		return report, err
	}
	defer dst.Close()
	c := copier{src: src, dst: dst, dstRoot: dstRoot, report: &report}
	transcript := path.Join("projects", folder, sessionID+".jsonl")
	if err := c.file(transcript, true); err != nil {
		return report, err
	}
	report.Transcript = filepath.Join(dstRoot, filepath.FromSlash(transcript))
	if err := c.tree(path.Join("projects", folder, sessionID)); err != nil {
		return report, err
	}
	if err := c.tree(path.Join("file-history", sessionID)); err != nil {
		report.Failed = append(report.Failed, "file-history/"+sessionID+": "+err.Error())
	}
	return report, nil
}

// projectFolder is the name of the folder under srcRoot/projects that
// holds transcriptPath, which must be <sessionID>.jsonl there.
func projectFolder(srcRoot, transcriptPath, sessionID string) (string, error) {
	if sessionID == "" || strings.ContainsAny(sessionID, `/\`) || sessionID == "." || sessionID == ".." {
		return "", fmt.Errorf("session id %q is not a Claude Code session id", sessionID)
	}
	rel, err := filepath.Rel(srcRoot, transcriptPath)
	if err != nil {
		return "", err
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) != 3 || parts[0] != "projects" || parts[1] == ".." || parts[1] == "." || parts[2] != sessionID+".jsonl" {
		return "", fmt.Errorf("%s is not session %s's transcript under %s", transcriptPath, sessionID, filepath.Join(srcRoot, "projects"))
	}
	return parts[1], nil
}

type copier struct {
	src, dst *os.Root
	dstRoot  string
	report   *Report
}

// tree copies every regular file under dir, which may be missing.
func (c copier) tree(dir string) error {
	info, err := c.src.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}
	return fs.WalkDir(c.src.FS(), dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !entry.Type().IsRegular() {
			return nil
		}
		return c.file(name, false)
	})
}

// file copies one regular file; anything else at name is passed over,
// or refused when required.
func (c copier) file(name string, required bool) error {
	info, err := c.src.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		if required {
			return fmt.Errorf("%s is not a regular file", name)
		}
		return nil
	}
	in, err := c.src.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	if info, err = in.Stat(); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", name)
	}
	target := filepath.Join(c.dstRoot, filepath.FromSlash(name))
	existing, err := c.existing(name, in, info)
	if errors.Is(err, errSame) {
		c.report.Skipped = append(c.report.Skipped, target)
		return nil
	}
	if err != nil {
		return err
	}
	if err := c.dst.MkdirAll(path.Dir(name), 0o700); err != nil {
		return err
	}
	tmp := name + ".legato-tmp-" + suffix()
	if err := c.write(tmp, in, info.Mode().Perm()); err != nil {
		return err
	}
	if existing != nil {
		aside := name + ".legato-replaced-" + time.Now().UTC().Format("20060102T150405Z") + "-" + suffix()
		if err := c.dst.Rename(name, aside); err != nil {
			_ = c.dst.Remove(tmp)
			return err
		}
		c.report.SetAside = append(c.report.SetAside, filepath.Join(c.dstRoot, filepath.FromSlash(aside)))
	}
	if err := c.dst.Rename(tmp, name); err != nil {
		_ = c.dst.Remove(tmp)
		return err
	}
	c.report.Copied = append(c.report.Copied, target)
	return nil
}

// write writes in to a new file name under the target, removing it again
// when anything fails.
func (c copier) write(name string, in io.Reader, mode os.FileMode) (err error) {
	out, err := c.dst.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = c.dst.Remove(name)
		}
	}()
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// errSame is a target file that holds what the source holds already.
var errSame = errors.New("the same file is there already")

// existing is what the target holds at name: nil for nothing, its info
// for a regular file with other contents (in is then back at its start),
// errSame for the same contents, and an error for anything else there.
func (c copier) existing(name string, in *os.File, info fs.FileInfo) (fs.FileInfo, error) {
	existing, err := c.dst.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !existing.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is there already and is not a regular file", filepath.Join(c.dstRoot, filepath.FromSlash(name)))
	}
	same, err := c.same(in, info, name)
	if err != nil {
		return nil, err
	}
	if same {
		return nil, errSame
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return existing, nil
}

// same says whether the target's name holds what in holds.
func (c copier) same(in *os.File, info fs.FileInfo, name string) (bool, error) {
	theirs, err := c.dst.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false, err
	}
	defer theirs.Close()
	stat, err := theirs.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		return false, fmt.Errorf("%s is not a regular file", name)
	}
	if stat.Size() != info.Size() {
		return false, nil
	}
	return equalStreams(in, theirs)
}

// equalStreams says whether a and b hold the same bytes.
func equalStreams(a, b io.Reader) (bool, error) {
	bufA, bufB := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		n, errA := io.ReadFull(a, bufA)
		m, errB := io.ReadFull(b, bufB)
		if n != m || !bytes.Equal(bufA[:n], bufB[:m]) {
			return false, nil
		}
		doneA, err := ended(errA)
		if err != nil {
			return false, err
		}
		doneB, err := ended(errB)
		if err != nil {
			return false, err
		}
		if doneA || doneB {
			return doneA == doneB, nil
		}
	}
}

// ended says whether a full read's error is the end of the stream, or
// returns it when it is a failure.
func ended(err error) (bool, error) {
	switch {
	case err == nil:
		return false, nil
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return true, nil
	}
	return false, err
}

func suffix() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
