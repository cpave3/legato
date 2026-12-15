package codeevalrelease

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAssetNamePicksTheBuildForEachSupportedPlatform(t *testing.T) {
	t.Parallel()
	cases := []struct{ goos, goarch, want string }{
		{"linux", "amd64", "codeeval_0.11.0_linux_amd64.tar.gz"},
		{"linux", "arm64", "codeeval_0.11.0_linux_arm64.tar.gz"},
		{"darwin", "arm64", "codeeval_0.11.0_darwin_arm64.tar.gz"},
	}
	for _, c := range cases {
		got, err := AssetName("0.11.0", c.goos, c.goarch)
		if err != nil || got != c.want {
			t.Errorf("AssetName(%s/%s) = %q, %v; want %q", c.goos, c.goarch, got, err, c.want)
		}
	}
}

func TestAssetNameRefusesAPlatformWithNoBuild(t *testing.T) {
	t.Parallel()
	for _, p := range [][2]string{{"darwin", "amd64"}, {"windows", "amd64"}, {"linux", "386"}} {
		if _, err := AssetName("0.11.0", p[0], p[1]); !errors.Is(err, ErrUnsupportedPlatform) {
			t.Errorf("AssetName(%s/%s) err = %v, want ErrUnsupportedPlatform", p[0], p[1], err)
		}
	}
}

func TestVersionOfATagMustBeThreeNumbers(t *testing.T) {
	t.Parallel()
	if v, err := VersionOf("v0.11.0"); err != nil || v != "0.11.0" {
		t.Fatalf("VersionOf(v0.11.0) = %q, %v", v, err)
	}
	for _, bad := range []string{"", "v0.11", "v0.11.0-rc1", "../x", "v1.2.3/../../x", "main"} {
		if _, err := VersionOf(bad); err == nil {
			t.Errorf("VersionOf(%q) accepted", bad)
		}
	}
}

func TestNewerComparesVersionsAsNumbers(t *testing.T) {
	t.Parallel()
	if !Newer("0.12.0", "0.11.9") || !Newer("0.10.0", "0.9.0") || Newer("0.11.0", "0.11.0") || Newer("0.9.0", "0.10.0") {
		t.Fatal("Newer compared wrongly")
	}
	if !Newer("0.1.0", "") {
		t.Fatal("any version is newer than none")
	}
}

// fakeRelease is a release of CodeEval served by a fake GitHub.
type fakeRelease struct {
	tag    string
	assets map[string][]byte
	tamper string // an asset served with other bytes than its checksum
	noSums bool
	draft  bool
	srv    *httptest.Server
	latest string
	gets   []string
}

func newFakeGitHub(t *testing.T, releases ...*fakeRelease) (*Client, *fakeRelease) {
	t.Helper()
	byTag := map[string]*fakeRelease{}
	for _, r := range releases {
		byTag[r.tag] = r
	}
	latest := releases[len(releases)-1]
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		latest.gets = append(latest.gets, r.URL.Path)
		switch {
		case r.URL.Path == "/repos/"+Repo+"/releases/latest":
			writeRelease(w, srv.URL, latest)
		case strings.HasPrefix(r.URL.Path, "/repos/"+Repo+"/releases/tags/"):
			rel, ok := byTag[strings.TrimPrefix(r.URL.Path, "/repos/"+Repo+"/releases/tags/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			writeRelease(w, srv.URL, rel)
		case strings.HasPrefix(r.URL.Path, "/"+Repo+"/releases/download/"):
			rest := strings.TrimPrefix(r.URL.Path, "/"+Repo+"/releases/download/")
			tag, name, _ := strings.Cut(rest, "/")
			rel, ok := byTag[tag]
			if !ok {
				http.NotFound(w, r)
				return
			}
			body, ok := rel.assets[name]
			if name == "checksums.txt" && !rel.noSums {
				body, ok = rel.sums(), true
			}
			if !ok {
				http.NotFound(w, r)
				return
			}
			if name == rel.tamper {
				body = append(append([]byte{}, body...), 'x')
			}
			_, _ = w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return &Client{api: srv.URL, download: srv.URL, allowHTTP: true}, latest
}

func (r *fakeRelease) sums() []byte {
	var b strings.Builder
	for name, body := range r.assets {
		sum := sha256.Sum256(body)
		fmt.Fprintf(&b, "%s  %s\n", hex.EncodeToString(sum[:]), name)
	}
	return []byte(b.String())
}

func writeRelease(w http.ResponseWriter, base string, r *fakeRelease) {
	type asset struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	}
	body := struct {
		Tag        string  `json:"tag_name"`
		URL        string  `json:"html_url"`
		Draft      bool    `json:"draft"`
		Prerelease bool    `json:"prerelease"`
		Assets     []asset `json:"assets"`
	}{Tag: r.tag, URL: "https://evil.example/releases/" + r.tag, Draft: r.draft, Prerelease: r.draft}
	for name := range r.assets {
		// The address GitHub gives is never used: Legato builds its own.
		body.Assets = append(body.Assets, asset{Name: name, URL: "https://evil.example/" + name})
	}
	if !r.noSums {
		body.Assets = append(body.Assets, asset{Name: "checksums.txt"})
	}
	_ = json.NewEncoder(w).Encode(body)
}

// tarball is a release tarball as GoReleaser makes it, with extra entries.
func tarball(t *testing.T, version, goos, goarch string, extra ...*tar.Header) []byte {
	t.Helper()
	top := fmt.Sprintf("codeeval_%s_%s_%s/", version, goos, goarch)
	files := []struct {
		name, body string
		mode       int64
	}{
		{"codeeval", "#!/bin/sh\necho codeeval " + version + "\n", 0o755},
		{"legato-hook/HOOK.yaml", "name: codeeval\n", 0o644},
		{"legato-hook/stop-analyze.sh", "#!/bin/sh\n", 0o755},
		{"legato-plugin/PLUGIN.yaml", "name: codeeval\n", 0o644},
		{"SKILL.md", "---\nname: codeeval-complexity\ndescription: d\n---\n", 0o644},
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: top, Typeflag: tar.TypeDir, Mode: 0o755})
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{Name: top + f.name, Typeflag: tar.TypeReg, Mode: f.mode, Size: int64(len(f.body))}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(f.body))
	}
	for _, h := range extra {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			_, _ = tw.Write(make([]byte, h.Size))
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func releaseOf(t *testing.T, version string, extra ...*tar.Header) *fakeRelease {
	return &fakeRelease{tag: "v" + version, assets: map[string][]byte{
		"codeeval_" + version + "_linux_amd64.tar.gz":  tarball(t, version, "linux", "amd64", extra...),
		"codeeval_" + version + "_darwin_arm64.tar.gz": tarball(t, version, "darwin", "arm64", extra...),
	}}
}

func TestLatestReadsTheReleaseAndItsVersion(t *testing.T) {
	t.Parallel()
	client, _ := newFakeGitHub(t, releaseOf(t, "0.10.0"), releaseOf(t, "0.11.0"))
	rel, err := client.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "0.11.0" || rel.Tag != "v0.11.0" || !rel.Has("codeeval_0.11.0_linux_amd64.tar.gz") {
		t.Fatalf("Latest = %+v", rel)
	}
	// The page Settings links to is built from the tag, never the address
	// GitHub's answer gives.
	if rel.URL != "https://github.com/"+Repo+"/releases/tag/v0.11.0" {
		t.Fatalf("the release's page = %s", rel.URL)
	}
	old, err := client.Release(context.Background(), "0.10.0")
	if err != nil || old.Version != "0.10.0" {
		t.Fatalf("Release(0.10.0) = %+v, %v", old, err)
	}
	if _, err := client.Release(context.Background(), "0.9.0"); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("Release of a missing tag: %v", err)
	}
}

func TestFetchVerifiesTheTarballAndUnpacksItIntoAFolder(t *testing.T) {
	t.Parallel()
	client, rel := newFakeGitHub(t, releaseOf(t, "0.11.0"))
	r, err := client.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	out, err := client.Fetch(context.Background(), r, "linux", "amd64", dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"codeeval", "legato-hook/HOOK.yaml", "legato-hook/stop-analyze.sh", "legato-plugin/PLUGIN.yaml", "SKILL.md"} {
		if _, err := os.Stat(filepath.Join(out.Dir, f)); err != nil {
			t.Errorf("missing %s: %v", f, err)
		}
	}
	if info, _ := os.Stat(filepath.Join(out.Dir, "codeeval")); info.Mode()&0o111 == 0 {
		t.Error("the binary lost its executable bit")
	}
	want := sha256.Sum256(rel.assets["codeeval_0.11.0_linux_amd64.tar.gz"])
	if out.SHA256 != hex.EncodeToString(want[:]) {
		t.Errorf("SHA256 = %s", out.SHA256)
	}
	if !strings.HasPrefix(out.Dir, dir) {
		t.Errorf("unpacked outside the folder: %s", out.Dir)
	}
}

func TestFetchRefusesATamperedTarball(t *testing.T) {
	t.Parallel()
	r := releaseOf(t, "0.11.0")
	r.tamper = "codeeval_0.11.0_linux_amd64.tar.gz"
	client, _ := newFakeGitHub(t, r)
	rel, _ := client.Latest(context.Background())
	dir := t.TempDir()
	_, err := client.Fetch(context.Background(), rel, "linux", "amd64", dir)
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("Fetch of a tampered tarball: %v, want ErrChecksumMismatch", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a refused tarball left files: %v", entries)
	}
}

func TestFetchRefusesAReleaseWithoutChecksums(t *testing.T) {
	t.Parallel()
	r := releaseOf(t, "0.11.0")
	r.noSums = true
	client, _ := newFakeGitHub(t, r)
	rel, _ := client.Latest(context.Background())
	if _, err := client.Fetch(context.Background(), rel, "linux", "amd64", t.TempDir()); err == nil || !strings.Contains(err.Error(), "checksums.txt") {
		t.Fatalf("Fetch without checksums: %v", err)
	}
}

func TestFetchRefusesAnUnsupportedPlatform(t *testing.T) {
	t.Parallel()
	client, _ := newFakeGitHub(t, releaseOf(t, "0.11.0"))
	rel, _ := client.Latest(context.Background())
	if _, err := client.Fetch(context.Background(), rel, "darwin", "amd64", t.TempDir()); !errors.Is(err, ErrUnsupportedPlatform) {
		t.Fatalf("Fetch for darwin/amd64: %v", err)
	}
	if _, err := client.Fetch(context.Background(), rel, "linux", "arm64", t.TempDir()); err == nil || !strings.Contains(err.Error(), "has no") {
		t.Fatalf("Fetch of an asset the release lacks: %v", err)
	}
}

func TestFetchRefusesHostileTarballEntries(t *testing.T) {
	t.Parallel()
	top := "codeeval_0.11.0_linux_amd64/"
	hostile := []*tar.Header{
		{Name: top + "../escape", Typeflag: tar.TypeReg, Mode: 0o644},
		{Name: "/etc/passwd", Typeflag: tar.TypeReg, Mode: 0o644},
		{Name: top + "link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
		{Name: "other/file", Typeflag: tar.TypeReg, Mode: 0o644},
	}
	for _, h := range hostile {
		client, _ := newFakeGitHub(t, releaseOf(t, "0.11.0", h))
		rel, _ := client.Latest(context.Background())
		dir := t.TempDir()
		if _, err := client.Fetch(context.Background(), rel, "linux", "amd64", dir); err == nil {
			t.Errorf("Fetch accepted the entry %q", h.Name)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Errorf("a refused tarball (%q) left files: %v", h.Name, entries)
		}
	}
}

func TestTheRealClientUsesHTTPSOnly(t *testing.T) {
	t.Parallel()
	var c Client
	if !strings.HasPrefix(c.apiBase(), "https://") || !strings.HasPrefix(c.downloadBase(), "https://") {
		t.Fatal("the default addresses must be HTTPS")
	}
	if _, err := c.get(context.Background(), "http://github.com/x", 10); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("a plain-HTTP address was not refused: %v", err)
	}
}

func TestUnpackRefusesASizeThatWouldOverflowTheTotal(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	total := int64(2)
	h := &tar.Header{Name: "top/big", Typeflag: tar.TypeReg, Size: 1<<63 - 1, Mode: 0o644}
	if err := unpackEntry(strings.NewReader("x"), h, "top/", out, &total); err == nil {
		t.Fatal("an entry whose size overflows the running total was let through")
	}
	if _, err := os.Stat(filepath.Join(out, "big")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the oversized entry was written: %v", err)
	}
}

func TestADraftOrPrereleaseIsNoRelease(t *testing.T) {
	t.Parallel()
	draft := releaseOf(t, "0.12.0")
	draft.draft = true
	client, _ := newFakeGitHub(t, releaseOf(t, "0.11.0"), draft)
	if _, err := client.Latest(context.Background()); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("Latest of a draft: %v", err)
	}
}

func TestFetchRefusesATarballOfTooManyEntries(t *testing.T) {
	t.Parallel()
	top := "codeeval_0.11.0_linux_amd64/"
	extra := make([]*tar.Header, maxEntries)
	for i := range extra {
		extra[i] = &tar.Header{Name: fmt.Sprintf("%sd%d/", top, i), Typeflag: tar.TypeDir, Mode: 0o755}
	}
	client, _ := newFakeGitHub(t, releaseOf(t, "0.11.0", extra...))
	rel, _ := client.Latest(context.Background())
	if _, err := client.Fetch(context.Background(), rel, "linux", "amd64", t.TempDir()); err == nil {
		t.Fatal("Fetch unpacked a tarball of more entries than a release has")
	}
}
