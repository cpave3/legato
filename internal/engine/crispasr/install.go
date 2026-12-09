package crispasr

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// ErrNotInstalled is a runtime or model that is not on disk, or no longer
// matches its pin.
var ErrNotInstalled = errors.New("not installed")

// Installer keeps runtimes and models under Root:
//
//	Root/runtime/<release>/<asset dir>/      the unpacked build
//	Root/runtime/<release>/<asset dir>.json  its manifest: each file's SHA-256
//	Root/models/<file>.gguf                  a model
//	Root/models/<file>.gguf.verified         when it was last checked whole
//	Root/downloads/                          downloads in progress
type Installer struct {
	Root    string
	Catalog Catalog
	Fetcher *Fetcher
}

// manifest is what an unpacked runtime held when it was unpacked from its
// checked tarball.
type manifest struct {
	Asset  string            `json:"asset"`
	SHA256 string            `json:"sha256"`
	Files  map[string]string `json:"files"`
}

// stamp is a model file as it was when its whole SHA-256 last matched.
type stamp struct {
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mtime_ns"`
	Inode   uint64 `json:"inode"`
}

func (i *Installer) runtimeDir(a Asset) string {
	return filepath.Join(i.Root, "runtime", i.Catalog.Release, a.Dir)
}

func (i *Installer) modelPath(m ModelFile) string {
	return filepath.Join(i.Root, "models", m.Name)
}

// Binary is the crispasr binary of an unpacked runtime, checked file by
// file against the manifest made when its tarball matched its pin;
// ErrNotInstalled when it is not there or does not match.
func (i *Installer) Binary(a Asset) (string, error) {
	dir := i.runtimeDir(a)
	raw, err := os.ReadFile(dir + ".json")
	if err != nil {
		return "", fmt.Errorf("runtime %s: %w", a.Name, ErrNotInstalled)
	}
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil || m.Asset != a.Name || m.SHA256 != a.SHA256 || m.Files["crispasr"] == "" {
		return "", fmt.Errorf("runtime %s: %w", a.Name, ErrNotInstalled)
	}
	for rel, sum := range m.Files {
		f, err := os.Open(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return "", fmt.Errorf("runtime %s: %s: %w", a.Name, rel, ErrNotInstalled)
		}
		got, err := hashReader(f)
		f.Close()
		if err != nil || got != sum {
			return "", fmt.Errorf("runtime %s: %s changed since it was unpacked: %w", a.Name, rel, ErrNotInstalled)
		}
	}
	return filepath.Join(dir, "crispasr"), nil
}

// HasRuntime is a cheap look at whether a's runtime is unpacked: its
// manifest names a's pin and its binary is there. Binary checks every file
// before the runtime is run.
func (i *Installer) HasRuntime(a Asset) bool {
	dir := i.runtimeDir(a)
	raw, err := os.ReadFile(dir + ".json")
	if err != nil {
		return false
	}
	var m manifest
	if json.Unmarshal(raw, &m) != nil || m.Asset != a.Name || m.SHA256 != a.SHA256 {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, "crispasr"))
	return err == nil
}

// HasModel is a cheap look at whether m is on disk with its size.
// ModelPath checks it before it is used.
func (i *Installer) HasModel(m ModelFile) bool {
	info, err := os.Stat(i.modelPath(m))
	return err == nil && info.Size() == m.Size
}

// ModelPath is a model file on disk that matches its pin: by its stamp when
// the file has not changed since its last whole check, else by hashing it
// again. ErrNotInstalled when it is missing or does not match.
func (i *Installer) ModelPath(m ModelFile) (string, error) {
	path := i.modelPath(m)
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("model %s: %w", m.Name, ErrNotInstalled)
	}
	now := stampOf(info, m.SHA256)
	if raw, err := os.ReadFile(path + ".verified"); err == nil {
		var was stamp
		if json.Unmarshal(raw, &was) == nil && was == now {
			return path, nil
		}
	}
	if err := CheckFile(path, m.Size, m.SHA256); err != nil {
		return "", fmt.Errorf("model %s: %v: %w", m.Name, err, ErrNotInstalled)
	}
	return path, writeJSON(path+".verified", now)
}

func stampOf(info fs.FileInfo, sum string) stamp {
	s := stamp{SHA256: sum, Size: info.Size(), ModTime: info.ModTime().UnixNano()}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		s.Inode = uint64(st.Ino)
	}
	return s
}

// InstallRuntime downloads a's tarball, checks it against its pin, unpacks
// it and records each file's SHA-256. A runtime already installed and
// matching is kept.
func (i *Installer) InstallRuntime(ctx context.Context, a Asset, progress func(Progress)) (string, error) {
	if bin, err := i.Binary(a); err == nil {
		if progress != nil {
			progress(Progress{Name: a.Name, Done: a.Size, Total: a.Size})
		}
		return bin, nil
	}
	downloads := filepath.Join(i.Root, "downloads")
	if err := os.MkdirAll(downloads, 0o700); err != nil {
		return "", err
	}
	tarball := filepath.Join(downloads, a.Name)
	if err := i.fetcher().Fetch(ctx, i.Catalog.RuntimeURL(a), tarball, a.Size, a.SHA256, progress); err != nil {
		return "", err
	}
	defer os.Remove(tarball)
	// Checked again here: the tarball is read below, after Fetch let go of
	// it.
	if err := CheckFile(tarball, a.Size, a.SHA256); err != nil {
		return "", err
	}
	parent := filepath.Dir(i.runtimeDir(a))
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(parent, ".unpack-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	files, err := unpack(tarball, tmp, a.Dir)
	if err != nil {
		return "", fmt.Errorf("unpacking %s: %w", a.Name, err)
	}
	if _, ok := files["crispasr"]; !ok {
		return "", fmt.Errorf("unpacking %s: it has no crispasr binary", a.Name)
	}
	dir := i.runtimeDir(a)
	_ = os.Remove(dir + ".json")
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.Rename(filepath.Join(tmp, a.Dir), dir); err != nil {
		return "", err
	}
	if err := writeJSON(dir+".json", manifest{Asset: a.Name, SHA256: a.SHA256, Files: files}); err != nil {
		return "", err
	}
	return filepath.Join(dir, "crispasr"), nil
}

// InstallModel downloads m and checks it against its pin. A model already
// on disk and matching is kept.
func (i *Installer) InstallModel(ctx context.Context, m ModelFile, progress func(Progress)) (string, error) {
	if path, err := i.ModelPath(m); err == nil {
		if progress != nil {
			progress(Progress{Name: m.Name, Done: m.Size, Total: m.Size})
		}
		return path, nil
	}
	path := i.modelPath(m)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	_ = os.Remove(path)
	_ = os.Remove(path + ".verified")
	if err := i.fetcher().Fetch(ctx, i.Catalog.ModelURL(m), path, m.Size, m.SHA256, progress); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	return path, writeJSON(path+".verified", stampOf(info, m.SHA256))
}

// Remove deletes the runtimes, the models and any download in progress.
// Root itself stays: a caller may keep its own files, such as lock files
// another process holds, in it.
func (i *Installer) Remove() error {
	var errs []error
	for _, dir := range []string{"runtime", "models", "downloads"} {
		errs = append(errs, os.RemoveAll(filepath.Join(i.Root, dir)))
	}
	return errors.Join(errs...)
}

// DiskUsage is how many bytes Root holds, partial downloads included.
func (i *Installer) DiskUsage() int64 {
	var total int64
	_ = filepath.WalkDir(i.Root, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

func (i *Installer) fetcher() *Fetcher {
	if i.Fetcher != nil {
		return i.Fetcher
	}
	return &Fetcher{}
}

// maxUnpacked bounds what a tarball may unpack to.
const maxUnpacked = 4 << 30

// unpack writes the regular files and folders under top/ in the gzipped
// tarball into dest, and returns each file's SHA-256 by its path under
// top. Anything else (a link, a device, a path outside top) is refused.
func unpack(tarball, dest, top string) (map[string]string, error) {
	f, err := os.Open(tarball)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	files := map[string]string{}
	var total int64
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if total += h.Size; total > maxUnpacked {
			return nil, errors.New("it unpacks to more than 4 GiB")
		}
		if err := unpackEntry(tr, h, filepath.Join(dest, top), top, files); err != nil {
			return nil, err
		}
	}
}

// unpackEntry writes one entry under root, recording a file's SHA-256.
func unpackEntry(r io.Reader, h *tar.Header, root, top string, files map[string]string) error {
	rel, err := entryPath(h, top)
	if err != nil || rel == "" {
		return err
	}
	target := filepath.Join(root, filepath.FromSlash(rel))
	switch h.Typeflag {
	case tar.TypeDir:
		return os.MkdirAll(target, 0o700)
	case tar.TypeReg:
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		mode := os.FileMode(0o600)
		if h.FileInfo().Mode()&0o111 != 0 {
			mode = 0o700
		}
		sum, err := writeFile(target, mode, r)
		files[rel] = sum
		return err
	}
	return fmt.Errorf("%q is not a regular file or folder", h.Name)
}

// entryPath is an entry's path under top/ ("" for top/ itself), refusing
// any path outside it.
func entryPath(h *tar.Header, top string) (string, error) {
	name := strings.TrimPrefix(h.Name, "./")
	clean := filepath.ToSlash(filepath.Clean(name))
	if clean == top && h.Typeflag == tar.TypeDir {
		return "", nil
	}
	rel, ok := strings.CutPrefix(clean, top+"/")
	if !ok || rel == "" || strings.HasPrefix(rel, "../") || filepath.IsAbs(name) {
		return "", fmt.Errorf("%q is outside %s/", h.Name, top)
	}
	return rel, nil
}

func writeFile(path string, mode os.FileMode, r io.Reader) (string, error) {
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return "", err
	}
	sum, err := hashReader(io.TeeReader(r, out))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return sum, err
}

func writeJSON(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
