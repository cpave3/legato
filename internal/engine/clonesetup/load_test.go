package clonesetup_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/clonesetup"
)

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadReadsLegatosOwnFile(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, ".legato.toml", `
[setup]
run = ["bun install", "task gen"]
copy = [".env.local"]
link = ["local.settings.json"]
`)

	setup, err := clonesetup.Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	want := clonesetup.Setup{File: ".legato.toml", Run: []string{"bun install", "task gen"}, Copy: []string{".env.local"}, Link: []string{"local.settings.json"}}
	if !reflect.DeepEqual(setup, want) {
		t.Errorf("setup = %+v, want %+v", setup, want)
	}
}

func TestLoadReadsAYggdrasilFileWhenThereIsNoLegatoOne(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, ".yggdrasil.toml", `
[general]
trunk = "main"
path_template = "../{repo}.{branch}"

[provision]
copy = [".env.local", "apps/web/.env.local"]
link = ["local.settings.json"]

[hooks]
pre_create = ["echo never"]
post_create = ['cd apps && bun install', 'command -v st >/dev/null || true']
pre_remove = ["echo never"]
`)

	setup, err := clonesetup.Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	want := clonesetup.Setup{File: ".yggdrasil.toml", Run: []string{"cd apps && bun install", "command -v st >/dev/null || true"},
		Copy: []string{".env.local", "apps/web/.env.local"}, Link: []string{"local.settings.json"}}
	if !reflect.DeepEqual(setup, want) {
		t.Errorf("setup = %+v, want %+v", setup, want)
	}
}

func TestLegatosFileWinsOverYggdrasils(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, ".legato.toml", "[setup]\nrun = [\"make deps\"]\n")
	write(t, dir, ".yggdrasil.toml", "[hooks]\npost_create = [\"bun install\"]\n")

	setup, err := clonesetup.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if setup.File != ".legato.toml" || !reflect.DeepEqual(setup.Run, []string{"make deps"}) {
		t.Errorf("setup = %+v", setup)
	}
}

func TestLoadWithNoFileHasNothingToDo(t *testing.T) {
	setup, err := clonesetup.Load(t.TempDir())
	if !errors.Is(err, clonesetup.ErrNoSetup) {
		t.Errorf("err = %v, want ErrNoSetup (setup %+v)", err, setup)
	}
}

func TestLoadSaysWhatIsWrongWithAFile(t *testing.T) {
	for name, content := range map[string]string{
		"not TOML":     "[setup\nrun = 1",
		"unknown key":  "[setup]\nrnu = [\"x\"]\n",
		"wrong type":   "[setup]\nrun = \"bun install\"\n",
		"absolute":     "[setup]\ncopy = [\"/etc/passwd\"]\n",
		"outside":      "[setup]\nlink = [\"../secrets\"]\n",
		"outside deep": "[setup]\ncopy = [\"a/../../b\"]\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, ".legato.toml", content)
			_, err := clonesetup.Load(dir)
			if err == nil || !strings.Contains(err.Error(), ".legato.toml") {
				t.Errorf("err = %v, want one naming .legato.toml", err)
			}
		})
	}
}

func TestTheMainCheckoutsCommandsAreForACloneWithNoSetupOfItsOwn(t *testing.T) {
	clone := t.TempDir()
	if err := os.Mkdir(filepath.Join(clone, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := clonesetup.LoadCommands(clone); !errors.Is(err, clonesetup.ErrNoSetup) {
		t.Fatalf("err %v", err)
	}

	given := clonesetup.Setup{File: ".yggdrasil.toml", Run: []string{"bun install"}, Copy: []string{".env.local"}}
	for range 2 { // again, over what is there
		if err := clonesetup.GiveCommands(clone, given); err != nil {
			t.Fatal(err)
		}
	}
	got, err := clonesetup.LoadCommands(clone)
	if err != nil || got.File != ".yggdrasil.toml" || !reflect.DeepEqual(got.Run, given.Run) || len(got.Copy) != 0 {
		t.Errorf("%+v (%v), want the commands only", got, err)
	}

	write(t, clone, ".legato.toml", "[setup]\nrun = [\"own\"]\n")
	if got, err := clonesetup.LoadCommands(clone); err != nil || !reflect.DeepEqual(got.Run, []string{"own"}) {
		t.Errorf("%+v (%v), want the clone's own", got, err)
	}
}

func TestCommandsAreNotWrittenOutsideTheClone(t *testing.T) {
	clone, elsewhere := t.TempDir(), t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(clone, ".git")); err != nil {
		t.Fatal(err)
	}
	if err := clonesetup.GiveCommands(clone, clonesetup.Setup{Run: []string{"x"}}); err == nil {
		t.Error("written through a link out of the clone")
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Errorf("wrote %v", entries)
	}
}

// The clone may be an agent's, and the host reads its setup files.
func TestAClonesSetupFilesAreReadSafely(t *testing.T) {
	outside := t.TempDir()
	write(t, outside, "setup.toml", "[setup]\nrun = [\"outside\"]\n")
	for name, put := range map[string]func(path string) error{
		"a FIFO":          func(path string) error { return syscall.Mkfifo(path, 0o600) },
		"a link out":      func(path string) error { return os.Symlink(filepath.Join(outside, "setup.toml"), path) },
		"an endless file": func(path string) error { return os.Symlink("/dev/zero", path) },
		"a huge file":     func(path string) error { return os.WriteFile(path, bytes.Repeat([]byte("#\n"), 1<<20), 0o600) },
	} {
		for _, file := range []string{".legato.toml", ".yggdrasil.toml", filepath.Join(".git", "legato-setup.json")} {
			t.Run(name+" at "+file, func(t *testing.T) {
				clone := t.TempDir()
				if err := os.Mkdir(filepath.Join(clone, ".git"), 0o755); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(clone, file)
				if err := put(path); err != nil {
					t.Fatal(err)
				}
				if name == "a FIFO" { // with a writer, so that reading it waits
					w, err := os.OpenFile(path, os.O_RDWR, 0)
					if err != nil {
						t.Fatal(err)
					}
					defer w.Close()
				}
				done := make(chan error, 1)
				go func() { _, err := clonesetup.LoadCommands(clone); done <- err }()
				select {
				case err := <-done:
					if err == nil || errors.Is(err, clonesetup.ErrNoSetup) {
						t.Errorf("err = %v, want it refused", err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("still reading")
				}
			})
		}
	}
}

// The main checkout is the operator's, who may keep its file elsewhere.
func TestTheMainCheckoutsFileMayBeALink(t *testing.T) {
	primary, dotfiles := t.TempDir(), t.TempDir()
	write(t, dotfiles, "ygg.toml", "[provision]\ncopy = [\"a\"]\n")
	if err := os.Symlink(filepath.Join(dotfiles, "ygg.toml"), filepath.Join(primary, ".yggdrasil.toml")); err != nil {
		t.Fatal(err)
	}
	if setup, err := clonesetup.LoadPrimary(primary); err != nil || len(setup.Copy) != 1 {
		t.Errorf("%+v (%v)", setup, err)
	}
}
