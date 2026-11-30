package clonesetup_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/cpave3/legato/internal/engine/clonesetup"
)

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// gitClone is a clone whose committed .gitignore ignores the patterns.
func gitClone(t *testing.T, ignored ...string) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	write(t, dir, ".gitignore", strings.Join(ignored, "\n")+"\n")
	git(t, dir, "add", "-f", ".gitignore")
	git(t, dir, "commit", "-q", "-m", "c")
	return dir
}

func provision(t *testing.T, s clonesetup.Setup, primary, clone string) clonesetup.Report {
	t.Helper()
	report, err := clonesetup.Provision(context.Background(), s, primary, clone)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

// why is the reason a file was skipped, "" when it was not.
func why(r clonesetup.Report, name string) string {
	for _, s := range r.Skipped {
		if s.Name == name {
			return s.Why
		}
	}
	return ""
}

func absent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err == nil {
		t.Errorf("%s reached the clone", path)
	}
}

func TestProvisionCopiesAndLinksFromTheMainCheckout(t *testing.T) {
	primary, clone := t.TempDir(), gitClone(t, ".env.local", "local.settings.json")
	write(t, primary, ".env.local", "SECRET=1")
	write(t, primary, "apps/web/.env.local", "WEB=1")
	write(t, primary, "local.settings.json", "{}")

	report := provision(t, clonesetup.Setup{Copy: []string{".env.local", "apps/web/.env.local"}, Link: []string{"local.settings.json"}}, primary, clone)

	if read(t, filepath.Join(clone, ".env.local")) != "SECRET=1" || read(t, filepath.Join(clone, "apps/web/.env.local")) != "WEB=1" {
		t.Error("files not copied")
	}
	target, err := os.Readlink(filepath.Join(clone, "local.settings.json"))
	if err != nil || target != filepath.Join(primary, "local.settings.json") {
		t.Errorf("link = %q (%v), want one to the main checkout's file", target, err)
	}
	// A copy is its own: changing it leaves the main checkout alone.
	write(t, clone, ".env.local", "CHANGED")
	if read(t, filepath.Join(primary, ".env.local")) != "SECRET=1" {
		t.Error("the copy is the main checkout's file")
	}
	want := clonesetup.Report{Copied: []string{".env.local", "apps/web/.env.local"}, Linked: []string{"local.settings.json"}}
	if !reflect.DeepEqual(report, want) {
		t.Errorf("report = %+v, want %+v", report, want)
	}
	git(t, clone, "add", "-A")
	git(t, clone, "diff", "--cached", "--exit-code")
}

func TestACopyIsReadableByItsOwnerOnly(t *testing.T) {
	primary, clone := t.TempDir(), gitClone(t, ".env.local")
	write(t, primary, ".env.local", "S")
	if err := os.Chmod(filepath.Join(primary, ".env.local"), 0o755); err != nil {
		t.Fatal(err)
	}

	provision(t, clonesetup.Setup{Copy: []string{".env.local"}}, primary, clone)

	info, err := os.Stat(filepath.Join(clone, ".env.local"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v (%v), want 0600", info.Mode(), err)
	}
}

func TestProvisionPatterns(t *testing.T) {
	primary := t.TempDir()
	files := []string{".env.local", "apps/a/.env.local", "apps/a/deep/.env.local", "apps/b/.env.local", "certs/dev.pem", "certs/ca/root.pem",
		"node_modules/x/.env.local", ".git/hooks/.env.local"}
	for _, f := range files {
		write(t, primary, f, f)
	}
	for _, tc := range []struct {
		pattern string
		want    []string
	}{
		{".env.local", []string{".env.local"}},
		{"apps/*/.env.local", []string{"apps/a/.env.local", "apps/b/.env.local"}},
		{"apps/[b-z]/.env.local", []string{"apps/b/.env.local"}},
		{"certs", []string{"certs/ca/root.pem", "certs/dev.pem"}},
		{"certs/", []string{"certs/ca/root.pem", "certs/dev.pem"}},
		{"./certs/*.pem", []string{"certs/dev.pem"}},
		// Never Git's own folder or installed packages.
		{"**/.env.local", []string{".env.local", "apps/a/.env.local", "apps/a/deep/.env.local", "apps/b/.env.local"}},
		{"apps/**", []string{"apps/a/.env.local", "apps/a/deep/.env.local", "apps/b/.env.local"}},
		{"nothing/*", nil},
	} {
		t.Run(tc.pattern, func(t *testing.T) {
			clone := gitClone(t, ".env.local", "*.pem")
			report := provision(t, clonesetup.Setup{Copy: []string{tc.pattern}}, primary, clone)
			if !reflect.DeepEqual(report.Copied, tc.want) {
				t.Errorf("copied %v, want %v (skipped %v)", report.Copied, tc.want, report.Skipped)
			}
			if tc.want == nil && why(report, tc.pattern) == "" {
				t.Error("a pattern that matches nothing is not reported")
			}
		})
	}
}

func TestProvisionLeavesWhatTheCloneHas(t *testing.T) {
	primary, clone := t.TempDir(), gitClone(t, "*.json")
	write(t, primary, "config.json", "main checkout's")
	write(t, clone, "config.json", "the clone's")

	report := provision(t, clonesetup.Setup{Copy: []string{"config.json"}, Link: []string{"config.json"}}, primary, clone)

	if read(t, filepath.Join(clone, "config.json")) != "the clone's" {
		t.Error("a file of the clone was replaced")
	}
	if !reflect.DeepEqual(report, clonesetup.Report{Kept: []string{"config.json", "config.json"}}) {
		t.Errorf("report = %+v", report)
	}
}

func TestAFileGitWouldTrackIsRefused(t *testing.T) {
	primary, clone := t.TempDir(), gitClone(t, ".env.local", "*.secret", "!public.secret", "certs/", "committed.txt")
	for _, f := range []string{"plain.txt", "public.secret", "certs", "committed.txt", "excluded.txt", "global.txt"} {
		write(t, primary, f, "S")
	}
	// Committed although ignored, then deleted: git still tracks it.
	write(t, clone, "committed.txt", "x")
	git(t, clone, "add", "-f", "committed.txt")
	git(t, clone, "commit", "-q", "-m", "committed")
	if err := os.Remove(filepath.Join(clone, "committed.txt")); err != nil {
		t.Fatal(err)
	}
	// Ignored on this machine only: not what the agent's git would do.
	home := t.TempDir()
	write(t, home, "git/ignore", "global.txt\n")
	t.Setenv("XDG_CONFIG_HOME", home)
	write(t, clone, ".git/info/exclude", "excluded.txt\n")

	setup := clonesetup.Setup{
		Copy: []string{"plain.txt", "public.secret", "committed.txt", "excluded.txt", "global.txt"},
		// A pattern for folders ignores no link, so git would track one.
		Link: []string{"certs", "plain.txt"},
	}
	report := provision(t, setup, primary, clone)

	for _, name := range append(setup.Copy, setup.Link...) {
		absent(t, filepath.Join(clone, name))
		if !strings.Contains(why(report, name), "git") {
			t.Errorf("%s: %q, want git given as why", name, why(report, name))
		}
	}
}

func TestTheClonesGitRunsNothing(t *testing.T) {
	primary, clone := t.TempDir(), gitClone(t, ".env.local")
	write(t, primary, ".env.local", "S")
	ran := filepath.Join(t.TempDir(), "ran")
	script := filepath.Join(t.TempDir(), "run.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch "+ran+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// What an agent could have put in its clone before it is provisioned again.
	git(t, clone, "config", "core.fsmonitor", script)
	git(t, clone, "config", "core.sshCommand", script)
	if err := os.Symlink(script, filepath.Join(clone, ".git/hooks/post-index-change")); err != nil {
		t.Fatal(err)
	}

	report := provision(t, clonesetup.Setup{Copy: []string{".env.local"}}, primary, clone)

	if len(report.Copied) != 1 {
		t.Errorf("report = %+v", report)
	}
	absent(t, ran)
}

func TestACloneWhoseIndexCannotBeReadGetsNothing(t *testing.T) {
	primary, clone := t.TempDir(), gitClone(t, ".env.local")
	write(t, primary, ".env.local", "S")
	index := filepath.Join(clone, ".git", "index")
	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(index, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := clonesetup.Provision(context.Background(), clonesetup.Setup{Copy: []string{".env.local"}}, primary, clone)

	absent(t, filepath.Join(clone, ".env.local"))
	if err == nil {
		t.Error("the clone was provisioned")
	}
}

func TestProvisionStaysInsideTheMainCheckout(t *testing.T) {
	primary, clone, elsewhere := t.TempDir(), gitClone(t, "*"), t.TempDir()
	write(t, elsewhere, "id_ed25519", "PRIVATE")
	for link, target := range map[string]string{
		".env.local": filepath.Join(elsewhere, "id_ed25519"),
		"up":         "../" + filepath.Base(elsewhere) + "/id_ed25519",
		"folder":     elsewhere,
	} {
		if err := os.Symlink(target, filepath.Join(primary, link)); err != nil {
			t.Fatal(err)
		}
	}
	names := []string{".env.local", "up", "folder", "folder/id_ed25519"}

	report := provision(t, clonesetup.Setup{Copy: names, Link: names}, primary, clone)

	for _, name := range names {
		absent(t, filepath.Join(clone, name))
		if why(report, name) == "" {
			t.Errorf("%s is not reported", name)
		}
	}
}

func TestProvisionStaysInsideTheClone(t *testing.T) {
	primary, clone, elsewhere := t.TempDir(), gitClone(t, ".env.local"), t.TempDir()
	write(t, primary, "apps/.env.local", "S")
	write(t, primary, ".env.local", "S")
	// The agent put a link where a folder belongs.
	if err := os.Symlink(elsewhere, filepath.Join(clone, "apps")); err != nil {
		t.Fatal(err)
	}

	report := provision(t, clonesetup.Setup{Copy: []string{"apps/.env.local", ".env.local"}}, primary, clone)

	absent(t, filepath.Join(elsewhere, ".env.local"))
	if why(report, "apps/.env.local") == "" || !reflect.DeepEqual(report.Copied, []string{".env.local"}) {
		t.Errorf("report = %+v, want the one refused and the other copied", report)
	}
}

func TestPathsOutsideTheRepositoryAreRefused(t *testing.T) {
	for _, bad := range []string{"/etc/passwd", "../other/.env", "apps/../../x", "..", "", ".git/config", "sub/.git/hooks/x", "!.env.local"} {
		for _, setup := range []clonesetup.Setup{{Copy: []string{bad}}, {Link: []string{bad}}} {
			primary, clone := t.TempDir(), gitClone(t, "*")
			report, err := clonesetup.Provision(context.Background(), setup, primary, clone)
			if err == nil || len(report.Copied)+len(report.Linked) != 0 {
				t.Errorf("%q: report %+v, err %v; want it refused", bad, report, err)
			}
		}
	}
}

func TestProvisionWithoutAMainCheckoutDoesNothing(t *testing.T) {
	_, err := clonesetup.Provision(context.Background(), clonesetup.Setup{Copy: []string{".env.local"}}, "", gitClone(t))
	if !errors.Is(err, clonesetup.ErrNoPrimary) {
		t.Errorf("err %v", err)
	}
}

func TestTheMainCheckoutsSetupWithItsLocalFile(t *testing.T) {
	primary := t.TempDir()
	write(t, primary, ".yggdrasil.toml", "[provision]\ncopy = [\"a\"]\nlink = [\"l\"]\n[hooks]\npre_create = [\"never\"]\npost_create = [\"one\"]\n")
	write(t, primary, ".yggdrasil.local.toml", "[provision]\ncopy = [\"b\"]\n[hooks]\npost_create = [\"two\"]\n")

	setup, err := clonesetup.LoadPrimary(primary)

	// As yg merges them: files added, hooks replaced.
	want := clonesetup.Setup{File: clonesetup.YggdrasilFile, Run: []string{"two"}, Copy: []string{"a", "b"}, Link: []string{"l"}}
	if err != nil || !reflect.DeepEqual(setup, want) {
		t.Errorf("setup %+v (%v), want %+v", setup, err, want)
	}

	write(t, primary, ".legato.toml", "[setup]\ncopy = [\"c\"]\n")
	if setup, err := clonesetup.LoadPrimary(primary); err != nil || !reflect.DeepEqual(setup.Copy, []string{"c"}) {
		t.Errorf("setup %+v (%v), want .legato.toml's", setup, err)
	}
}

// A link Legato made is replaced when the file is to be copied: the link
// leads nowhere in a sandbox that does not show the main checkout's file.
func TestACopyReplacesALinkToTheMainCheckout(t *testing.T) {
	primary, clone := t.TempDir(), gitClone(t, "local.settings.json", "certs", "other")
	write(t, primary, "local.settings.json", "settings")
	write(t, primary, "certs/dev.pem", "pem")
	write(t, primary, "other", "main checkout's")
	names := []string{"local.settings.json", "certs"}
	provision(t, clonesetup.Setup{Link: names}, primary, clone)
	if err := os.Symlink("README", filepath.Join(clone, "other")); err != nil { // the agent's own
		t.Fatal(err)
	}

	report := provision(t, clonesetup.Setup{Copy: append(names, "other")}, primary, clone)

	for _, name := range []string{"local.settings.json", "certs", "certs/dev.pem"} {
		if info, err := os.Lstat(filepath.Join(clone, name)); err != nil || info.Mode()&os.ModeSymlink != 0 {
			t.Errorf("%s is not a copy: %v", name, err)
		}
	}
	want := clonesetup.Report{Copied: []string{"local.settings.json", "certs/dev.pem"}, Kept: []string{"other"}}
	if !reflect.DeepEqual(report, want) {
		t.Errorf("report %+v, want %+v", report, want)
	}
}
