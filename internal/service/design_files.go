package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// DesignFileStore keeps the files of design revisions by the SHA-256 of
// their content, at <root>/<first two hex>/<hash>, so a file the same in
// ten revisions is kept once and a kept file never changes.
type DesignFileStore struct {
	root string
	now  func() time.Time
}

var designSHA = regexp.MustCompile(`^[0-9a-f]{64}$`)

// NewDesignFileStore keeps files under root, <data_dir>/design-files.
func NewDesignFileStore(root string) *DesignFileStore {
	return &DesignFileStore{root: root, now: time.Now}
}

func (f *DesignFileStore) path(sha string) (string, error) {
	if !designSHA.MatchString(sha) {
		return "", fmt.Errorf("not a content hash: %q", sha)
	}
	return filepath.Join(f.root, sha[:2], sha), nil
}

// Put keeps content under its hash, unless a file is there already.
func (f *DesignFileStore) Put(sha string, content []byte) error {
	target, err := f.path(sha)
	if err != nil {
		return err
	}
	if _, err := os.Stat(target); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".put-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), target)
}

// Open opens the kept file of a hash.
func (f *DesignFileStore) Open(sha string) (*os.File, error) {
	target, err := f.path(sha)
	if err != nil {
		return nil, err
	}
	return os.Open(target)
}

// Sweep removes the kept files no revision names, except those written in
// the last hour, which a submission may be about to name.
func (f *DesignFileStore) Sweep(named map[string]bool) error {
	shards, err := os.ReadDir(f.root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	cutoff := f.now().Add(-time.Hour)
	for _, shard := range shards {
		if !shard.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(f.root, shard.Name()))
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if named[entry.Name()] {
				continue
			}
			info, err := entry.Info()
			if err != nil || info.ModTime().After(cutoff) {
				continue
			}
			_ = os.Remove(filepath.Join(f.root, shard.Name(), entry.Name()))
		}
	}
	return nil
}
