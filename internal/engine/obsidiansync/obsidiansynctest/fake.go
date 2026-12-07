// Package obsidiansynctest is a fake `ob` (Obsidian Headless), for tests of
// Legato's Obsidian Sync supervisor. A test binary runs itself as the fake:
// its TestMain calls Serve first, which acts as `ob` and exits when the
// process was started as `<binary> sync --continuous --path <vault>`, and
// returns otherwise. A test binary is never started with those arguments
// by go test.
//
// The fake is driven through files in <vault>/.fake-ob, so tests need no
// environment and may run in parallel:
//
//   - script: what each start does, one command a line: "say <text>"
//     (stdout), "err <text>" (stderr), "exit <code>", "ignore-term" (SIGTERM
//     is ignored, from before the start is recorded). Without an exit, the
//     fake then follows.
//   - starts/<n>: written by the n-th start (from 1): its process ID, then
//     its arguments, one a line.
//   - say-<n>: lines the n-th start prints once it follows, as they are
//     appended ("err <text>" to stderr, anything else to stdout).
package obsidiansynctest

import (
	"bufio"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Dir is the folder that drives the fake for a vault.
func Dir(vault string) string { return filepath.Join(vault, ".fake-ob") }

// Script sets what each later start of the fake does.
func Script(vault string, lines ...string) error {
	if err := os.MkdirAll(Dir(vault), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(Dir(vault), "script"), []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

// Say has the n-th start print a line once it follows.
func Say(vault string, n int, line string) error {
	if err := os.MkdirAll(Dir(vault), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(Dir(vault), "say-"+strconv.Itoa(n)), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, line)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Start is one start of the fake.
type Start struct {
	PID  int
	Args []string
}

// Starts are the starts of the fake for a vault, in order.
func Starts(vault string) []Start {
	var out []Start
	for n := 1; ; n++ {
		b, err := os.ReadFile(filepath.Join(Dir(vault), "starts", strconv.Itoa(n)))
		if err != nil || !strings.HasSuffix(string(b), "\n") {
			return out
		}
		lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
		pid, _ := strconv.Atoi(lines[0])
		out = append(out, Start{PID: pid, Args: lines[1:]})
	}
}

// Serve acts as `ob` and exits when this process was started as one;
// otherwise it returns at once.
func Serve() {
	args := os.Args[1:]
	if len(args) != 4 || args[0] != "sync" || args[1] != "--continuous" || args[2] != "--path" {
		return
	}
	os.Exit(run(args[3]))
}

func run(vault string) int {
	dir := Dir(vault)
	script, _ := os.ReadFile(filepath.Join(dir, "script"))
	lines := strings.Split(string(script), "\n")
	if slices.Contains(lines, "ignore-term") {
		signal.Ignore(syscall.SIGTERM)
	}
	n, err := record(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake ob:", err)
		return 70
	}
	for _, line := range lines {
		cmd, arg, _ := strings.Cut(line, " ")
		switch cmd {
		case "say":
			fmt.Fprintln(os.Stdout, arg)
		case "err":
			fmt.Fprintln(os.Stderr, arg)
		case "exit":
			code, _ := strconv.Atoi(arg)
			return code
		}
	}
	follow(filepath.Join(dir, "say-"+strconv.Itoa(n)))
	return 0
}

// record writes the next starts/<n> and returns n.
func record(dir string) (int, error) {
	starts := filepath.Join(dir, "starts")
	if err := os.MkdirAll(starts, 0o755); err != nil {
		return 0, err
	}
	body := strconv.Itoa(os.Getpid()) + "\n" + strings.Join(os.Args[1:], "\n") + "\n"
	for n := 1; ; n++ {
		f, err := os.OpenFile(filepath.Join(starts, strconv.Itoa(n)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return 0, err
		}
		_, err = f.WriteString(body)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return n, err
	}
}

// follow prints each line appended to path, for ever.
func follow(path string) {
	var offset int64
	for {
		time.Sleep(20 * time.Millisecond)
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		_, _ = f.Seek(offset, 0)
		r := bufio.NewReader(f)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				break
			}
			offset += int64(len(line))
			if text, ok := strings.CutPrefix(line, "err "); ok {
				fmt.Fprint(os.Stderr, text)
			} else {
				fmt.Fprint(os.Stdout, line)
			}
		}
		_ = f.Close()
	}
}
