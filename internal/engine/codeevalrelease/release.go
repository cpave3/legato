// Package codeevalrelease installs CodeEval releases from GitHub into a
// folder of versions with a current link, knowing nothing of Legato: it
// reads a release of cpave3/code-analyzer (never another repository, and
// never an address from configuration), downloads the tarball for a
// platform over HTTPS, checks it against the release's checksums.txt before
// anything is unpacked, unpacks only regular files and folders under the
// tarball's one top folder, and keeps the versions in a Folder whose
// current link is switched by renaming.
//
// The checksum proves the tarball is the one the release lists: integrity,
// not authenticity. Whoever can publish a release of the repository can
// publish a matching checksum.
package codeevalrelease

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Repo is the one repository releases come from.
const Repo = "cpave3/code-analyzer"

// SumsAsset is the release's list of SHA-256 checksums (GoReleaser's).
const SumsAsset = "checksums.txt"

// Limits on what is read.
const (
	maxSums     = 1 << 20   // checksums.txt
	maxTarball  = 512 << 20 // a release tarball
	maxUnpacked = 1 << 30   // the files in one, together
	maxEntries  = 10_000    // the entries in one: a release has a few dozen
	maxAPI      = 4 << 20   // a release's JSON
)

var (
	// ErrUnsupportedPlatform is a platform CodeEval publishes no build for.
	ErrUnsupportedPlatform = errors.New("CodeEval publishes no build for this platform")
	// ErrChecksumMismatch is a tarball whose SHA-256 is not the one the
	// release lists.
	ErrChecksumMismatch = errors.New("the tarball does not match its checksum in checksums.txt")
	// ErrNoRelease is a release that is not there.
	ErrNoRelease = errors.New("no such CodeEval release")
)

// platforms are those CodeEval publishes a build for.
var platforms = map[string]bool{"linux/amd64": true, "linux/arm64": true, "darwin/arm64": true}

// AssetName is the tarball of a version for a platform, or
// ErrUnsupportedPlatform.
func AssetName(version, goos, goarch string) (string, error) {
	if !platforms[goos+"/"+goarch] {
		return "", fmt.Errorf("%w (%s/%s; there are builds for linux/amd64, linux/arm64 and darwin/arm64)", ErrUnsupportedPlatform, goos, goarch)
	}
	return fmt.Sprintf("codeeval_%s_%s_%s.tar.gz", version, goos, goarch), nil
}

// Supported reports whether CodeEval publishes a build for the platform.
func Supported(goos, goarch string) bool { return platforms[goos+"/"+goarch] }

var versionRE = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)$`)

// VersionOf is the version a tag names, without its v: three numbers, or an
// error. A version names a folder, so nothing else is accepted.
func VersionOf(tag string) (string, error) {
	m := versionRE.FindStringSubmatch(tag)
	if m == nil {
		return "", fmt.Errorf("%q is not a CodeEval release version (want 1.2.3)", tag)
	}
	return m[1] + "." + m[2] + "." + m[3], nil
}

// ValidVersion reports whether v is a version without its v.
func ValidVersion(v string) bool {
	return versionRE.MatchString(v) && !strings.HasPrefix(v, "v")
}

// Newer reports whether version a is newer than b; any version is newer than
// "", and one that does not parse is never newer.
func Newer(a, b string) bool {
	pa, ok := parts(a)
	if !ok {
		return false
	}
	pb, ok := parts(b)
	if !ok {
		return b == ""
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parts(v string) ([3]int, bool) {
	m := versionRE.FindStringSubmatch(v)
	if m == nil {
		return [3]int{}, false
	}
	var p [3]int
	for i := range p {
		p[i], _ = strconv.Atoi(m[i+1])
	}
	return p, true
}

// Release is a published release of CodeEval.
type Release struct {
	Tag     string // v0.11.0
	Version string // 0.11.0
	URL     string // the release's page
	assets  map[string]bool
}

// Has reports whether the release lists an asset.
func (r Release) Has(name string) bool { return r.assets[name] }

// Client reads CodeEval's releases. The zero Client talks to GitHub.
type Client struct {
	// HTTP is the client to use; nil for one with a 10-minute timeout.
	HTTP *http.Client

	// Tests only: another API and download address, and plain HTTP.
	api, download string
	allowHTTP     bool
}

func (c Client) apiBase() string {
	if c.api != "" {
		return c.api
	}
	return "https://api.github.com"
}

func (c Client) downloadBase() string {
	if c.download != "" {
		return c.download
	}
	return "https://github.com"
}

func (c Client) client() *http.Client {
	base := c.HTTP
	if base == nil {
		base = &http.Client{Timeout: 10 * time.Minute}
	}
	client := *base
	allowHTTP := c.allowHTTP
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" && !allowHTTP {
			return fmt.Errorf("refused a redirect to %s: HTTPS only", req.URL.Redacted())
		}
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	}
	return &client
}

// Latest is the newest stable release: GitHub's latest, never a draft or a
// prerelease.
func (c Client) Latest(ctx context.Context) (Release, error) {
	return c.release(ctx, "/repos/"+Repo+"/releases/latest")
}

// Release is the release of a version (with or without its v).
func (c Client) Release(ctx context.Context, version string) (Release, error) {
	v, err := VersionOf(version)
	if err != nil {
		return Release{}, err
	}
	return c.release(ctx, "/repos/"+Repo+"/releases/tags/v"+v)
}

func (c Client) release(ctx context.Context, apiPath string) (Release, error) {
	body, err := c.getHeaders(ctx, c.apiBase()+apiPath, maxAPI, map[string]string{
		"Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28",
	})
	if err != nil {
		return Release{}, err
	}
	var rel struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name string `json:"name"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &rel); err != nil {
		return Release{}, fmt.Errorf("reading a release of %s: %w", Repo, err)
	}
	if rel.Draft || rel.Prerelease {
		return Release{}, fmt.Errorf("%w: %s is a draft or a prerelease", ErrNoRelease, rel.Tag)
	}
	v, err := VersionOf(rel.Tag)
	if err != nil {
		return Release{}, err
	}
	out := Release{Tag: rel.Tag, Version: v, URL: "https://github.com/" + Repo + "/releases/tag/" + rel.Tag, assets: map[string]bool{}}
	for _, a := range rel.Assets {
		out.assets[a.Name] = true
	}
	return out, nil
}

// Fetched is a release unpacked into a folder.
type Fetched struct {
	// Dir holds the tarball's top folder's files: codeeval, legato-hook/,
	// legato-plugin/, SKILL.md, README.md.
	Dir string
	// Asset is the tarball's name, SHA256 its checksum.
	Asset, SHA256 string
}

// Fetch downloads the release's tarball for a platform into a new folder
// inside dir, checks it against checksums.txt, and unpacks it there. Nothing
// is unpacked before the checksum matches, and a failure leaves nothing in
// dir. The addresses are built from Repo and the release's tag, never taken
// from GitHub's answer.
func (c Client) Fetch(ctx context.Context, rel Release, goos, goarch, dir string) (Fetched, error) {
	asset, err := AssetName(rel.Version, goos, goarch)
	if err != nil {
		return Fetched{}, err
	}
	base := c.downloadBase() + "/" + Repo + "/releases/download/" + rel.Tag + "/"
	want, err := c.wantedChecksum(ctx, rel, base, asset)
	if err != nil {
		return Fetched{}, err
	}
	work, err := os.MkdirTemp(dir, ".fetch-"+rel.Version+"-")
	if err != nil {
		return Fetched{}, err
	}
	fetched, err := c.fetchInto(ctx, work, base, asset, want)
	if err != nil {
		_ = os.RemoveAll(work)
	}
	return fetched, err
}

// wantedChecksum is the asset's SHA-256 in the release's checksums.txt.
func (c Client) wantedChecksum(ctx context.Context, rel Release, base, asset string) (string, error) {
	for _, name := range []string{asset, SumsAsset} {
		if !rel.Has(name) {
			return "", fmt.Errorf("release %s has no %s", rel.Tag, name)
		}
	}
	sums, err := c.get(ctx, base+SumsAsset, maxSums)
	if err != nil {
		return "", fmt.Errorf("reading %s of %s: %w", SumsAsset, rel.Tag, err)
	}
	want, err := checksumOf(sums, asset)
	if err != nil {
		return "", fmt.Errorf("release %s: %w", rel.Tag, err)
	}
	return want, nil
}

// fetchInto downloads the asset into work, checks it, and only then unpacks
// it into work/release.
func (c Client) fetchInto(ctx context.Context, work, base, asset, want string) (Fetched, error) {
	tarPath := filepath.Join(work, asset)
	got, err := c.downloadTo(ctx, base+asset, tarPath)
	if err != nil {
		return Fetched{}, fmt.Errorf("downloading %s: %w", asset, err)
	}
	if got != want {
		return Fetched{}, fmt.Errorf("%s: %w", asset, ErrChecksumMismatch)
	}
	out := filepath.Join(work, "release")
	if err := unpack(tarPath, strings.TrimSuffix(asset, ".tar.gz")+"/", out); err != nil {
		return Fetched{}, fmt.Errorf("unpacking %s: %w", asset, err)
	}
	if info, err := os.Stat(filepath.Join(out, "codeeval")); err != nil || !info.Mode().IsRegular() {
		return Fetched{}, fmt.Errorf("%s has no codeeval binary", asset)
	}
	return Fetched{Dir: out, Asset: asset, SHA256: got}, os.Remove(tarPath)
}

// checksumOf is asset's SHA-256 in a checksums.txt.
func checksumOf(sums []byte, asset string) (string, error) {
	lines := bufio.NewScanner(strings.NewReader(string(sums)))
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == asset {
			if _, err := hex.DecodeString(fields[0]); err != nil || len(fields[0]) != 64 {
				return "", fmt.Errorf("%s has no valid checksum for %s", SumsAsset, asset)
			}
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", fmt.Errorf("%s has no checksum for %s", SumsAsset, asset)
}

// unpack writes the tarball's entries under top into out: folders and
// regular files only, each inside out, at most maxUnpacked bytes in all.
// Anything else (a link, a device, an entry outside top) is refused.
func unpack(tarPath, top, out string) error {
	f, err := os.Open(tarPath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	if err := os.Mkdir(out, 0o755); err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	var total int64
	for entries := 0; ; entries++ {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if entries >= maxEntries {
			return fmt.Errorf("the tarball has more than %d entries", maxEntries)
		}
		if err := unpackEntry(tr, h, top, out, &total); err != nil {
			return err
		}
	}
}

// unpackEntry writes one entry under out: the top folder is skipped, a
// folder made, a regular file written while the total stays under
// maxUnpacked; anything else is refused.
func unpackEntry(r io.Reader, h *tar.Header, top, out string, total *int64) error {
	rel, err := entryPath(h.Name, top)
	if err != nil {
		return err
	}
	dest := filepath.Join(out, filepath.FromSlash(rel))
	switch {
	case h.Typeflag == tar.TypeDir:
		return os.MkdirAll(dest, 0o755)
	case rel == "":
		return fmt.Errorf("%q is not a folder", h.Name)
	case h.Typeflag != tar.TypeReg:
		return fmt.Errorf("%q is not a regular file or folder", h.Name)
	}
	// Checked before adding, so a huge size cannot wrap the total.
	if h.Size < 0 || h.Size > maxUnpacked-*total {
		return errors.New("the tarball unpacks to more than 1 GiB")
	}
	*total += h.Size
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if h.Mode&0o111 != 0 {
		mode = 0o755
	}
	return writeFile(dest, r, h.Size, mode)
}

// entryPath is a tarball entry's path under top, "" for top itself, or an
// error for one outside it.
func entryPath(name, top string) (string, error) {
	if name == top || name+"/" == top {
		return "", nil
	}
	rest, ok := strings.CutPrefix(name, top)
	if !ok || rest == "" || strings.HasPrefix(rest, "/") {
		return "", fmt.Errorf("%q is outside %s", name, top)
	}
	clean := path.Clean(strings.TrimSuffix(rest, "/"))
	if clean != strings.TrimSuffix(rest, "/") || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "\\") {
		return "", fmt.Errorf("%q is not a plain path", name)
	}
	return clean, nil
}

func writeFile(dest string, r io.Reader, size int64, mode os.FileMode) error {
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, size))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil && n != size {
		err = fmt.Errorf("%s is shorter than the tarball says", filepath.Base(dest))
	}
	return err
}

// downloadTo writes the file at url to dest and returns its SHA-256.
func (c Client) downloadTo(ctx context.Context, url, dest string) (string, error) {
	resp, err := c.open(ctx, url, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(resp.Body, maxTarball+1))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if n > maxTarball {
		return "", errors.New("the tarball is larger than 512 MiB")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (c Client) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	return c.getHeaders(ctx, url, limit, nil)
}

func (c Client) getHeaders(ctx context.Context, url string, limit int64, headers map[string]string) ([]byte, error) {
	resp, err := c.open(ctx, url, headers)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", url, limit)
	}
	return body, nil
}

func (c Client) open(ctx context.Context, url string, headers map[string]string) (*http.Response, error) {
	if !strings.HasPrefix(url, "https://") && !c.allowHTTP {
		return nil, fmt.Errorf("refused %s: HTTPS only", url)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, ErrNoRelease
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GitHub answered %s for %s", resp.Status, url)
	}
	return resp, nil
}
