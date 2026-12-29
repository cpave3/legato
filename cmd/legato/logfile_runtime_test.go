package main

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
)

func TestBackgroundPanicLogsStackAndNextSweepRuns(t *testing.T) {
	if os.Getenv("LEGATO_TEST_SWEEP") == "1" {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		first := true
		whileBrokerOwner(ctx, func() bool { return true }, time.Millisecond, func(context.Context) {
			if first {
				first = false
				panic("sweep failed")
			}
			cancel()
		})
		return
	}
	t.Parallel()
	cmd := exec.Command(os.Args[0], "-test.run=^TestBackgroundPanic", "-test.timeout=10s", "-test.v")
	cmd.Env = append(os.Environ(), "LEGATO_TEST_SWEEP=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "sweep failed") || !strings.Contains(string(out), "logfile_runtime_test.go:") {
		t.Fatalf("sweep child: %v, output %s", err, out)
	}
}

func TestRuntimeCrashReachesLogs(t *testing.T) {
	if dir := os.Getenv("LEGATO_TEST_CRASH_DIR"); dir != "" {
		defer startHostLog(&config.Config{DataDir: dir}, true)()
		runtime.GC() // fd 2 must outlive the original os.Stderr wrapper
		runtime.GC()
		fmt.Fprintln(os.Stderr, "ordinary diagnostic")
		go func() {
			if os.Getenv("LEGATO_TEST_FATAL") == "true" {
				var mu sync.Mutex
				mu.Unlock() // runtime fatal, cannot be recovered
			}
			panic("background failure")
		}()
		select {}
	}
	t.Parallel()
	for _, tc := range []struct{ fatal, want string }{
		{"false", "panic: background failure"},
		{"true", "fatal error: sync: unlock of unlocked mutex"},
	} {
		dir := t.TempDir()
		cmd := exec.Command(os.Args[0], "-test.run=^TestRuntimeCrashReachesLogs$")
		cmd.Env = append(os.Environ(), "LEGATO_TEST_CRASH_DIR="+dir, "LEGATO_TEST_FATAL="+tc.fatal, "GOTRACEBACK=single")
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "ordinary diagnostic") || !strings.Contains(string(out), "logfile_runtime_test.go:") {
			t.Fatalf("child = %v, output = %s", err, out)
		}
		trace, err := os.ReadFile(filepath.Join(dir, "logs", "crash.log"))
		if err != nil || !strings.Contains(string(trace), tc.want) || !strings.Contains(string(trace), "logfile_runtime_test.go:") || strings.Contains(string(trace), "ordinary diagnostic") {
			t.Errorf("missing trace for %q in logs: %v, %s", tc.want, err, trace)
		}
	}
}

func TestHostExitBeforeConfigurationLoads(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	if code := runServeCmd([]string{"extra"}); code != exitUsage {
		t.Fatalf("invalid serve arguments returned %d", code)
	}
	data, err := os.ReadFile(filepath.Join(os.Getenv("XDG_DATA_HOME"), "legato", "logs", "legato.log"))
	if err != nil || !strings.Contains(string(data), "serve stopping: invalid arguments") {
		t.Fatalf("missing early exit reason: %v, %s", err, data)
	}
}

func TestServeLogsToTheFileAndStderr(t *testing.T) {
	// Sequential: startLogFile swaps the standard logger's output and prefix.
	cfg := &config.Config{DataDir: t.TempDir()}
	var stderr bytes.Buffer
	stop := startLogFile(cfg, &stderr)
	log.Printf("serve says hello")
	stop()
	got, _ := os.ReadFile(filepath.Join(cfg.DataDir, "logs", "legato.log"))
	if !strings.Contains(string(got), "serve says hello") {
		t.Fatalf("log file = %q", got)
	}
	if !strings.Contains(stderr.String(), "serve says hello") {
		t.Fatalf("stderr = %q, want the line there too", stderr.String())
	}
}

func TestTUILogsOnlyToTheFile(t *testing.T) {
	// Sequential: startLogFile swaps the standard logger's output and prefix.
	cfg := &config.Config{DataDir: t.TempDir()}
	stop := startLogFile(cfg, nil)
	log.Printf("tui says hello")
	stop()
	got, _ := os.ReadFile(filepath.Join(cfg.DataDir, "logs", "legato.log"))
	if !strings.Contains(string(got), "tui says hello") {
		t.Fatalf("log file = %q", got)
	}
}
