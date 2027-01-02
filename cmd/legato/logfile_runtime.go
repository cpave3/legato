package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/logfile"
	"github.com/cpave3/legato/internal/engine/version"
	"golang.org/x/sys/unix"
)

// Before a usable config exists only the default log path is known. Avoid
// persisting raw command arguments or fragments of invalid configuration.
func logEarlyExit(host, reason string) {
	path := logfile.Path(config.ResolveDataDir(&config.Config{}))
	w, err := logfile.Open(path, logfile.Options{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "log file: %v\n", err)
		return
	}
	defer w.Close()
	log.New(w, "", log.LstdFlags).Printf("[%d %s] %s stopping: %s", os.Getpid(), version.String(), host, reason)
}

// startHostLog runs once, before the host starts any workers. Keep ordinary
// Go diagnostics and child processes on the original stderr.
func startHostLog(cfg *config.Config, serve bool) func() {
	dir := filepath.Dir(logfile.Path(config.ResolveDataDir(cfg)))
	err := mirrorCrashes(dir)
	var also io.Writer
	if serve {
		also = os.Stderr
	}
	stop := startLogFile(cfg, also)
	if err != nil {
		log.Printf("cannot save runtime crash traces: %v", err)
	}
	return stop
}

// startLogFile sends this process's log to the data folder's log file, and
// also to also when it is not nil (`legato serve` keeps its stderr; the TUI
// owns its terminal and passes nil). stop puts the log back on also, or
// discards it, and closes the file.
func startLogFile(cfg *config.Config, also io.Writer) (stop func()) {
	// Several processes share the file: each line names its process and
	// binary, so the order of a restart can be read from it (LEG-689).
	prefix := log.Prefix()
	log.SetPrefix(fmt.Sprintf("[%d %s] ", os.Getpid(), version.String()))
	restore := also
	if restore == nil {
		restore = io.Discard
	}
	path := logfile.Path(config.ResolveDataDir(cfg))
	w, err := logfile.Open(path, logfile.Options{})
	if err != nil {
		if also != nil {
			fmt.Fprintf(also, "log file: %v\n", err)
		}
		log.SetOutput(restore)
		return func() { log.SetPrefix(prefix) }
	}
	if also != nil {
		log.SetOutput(io.MultiWriter(also, w))
	} else {
		log.SetOutput(w)
	}
	return func() {
		log.SetOutput(restore)
		log.SetPrefix(prefix)
		_ = w.Close()
	}
}

// Keep the original *os.File alive so its finalizer cannot close fd 2.
var runtimeStderr = os.Stderr

// Go 1.26 prints "fatal error: ..." on fd 2 before entering the panic
// path that also writes to SetCrashOutput. Put the file on fd 2 so it
// gets the reason too, and mirror the traceback to the original stderr.
// Leave it installed through deferred shutdown, even during a panic.
func mirrorCrashes(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "crash.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	saved, err := unix.FcntlInt(os.Stderr.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return err
	}
	if err := unix.Dup2(int(f.Fd()), int(runtimeStderr.Fd())); err != nil {
		_ = unix.Close(saved)
		return err
	}
	os.Stderr = os.NewFile(uintptr(saved), "/dev/stderr")
	log.New(f, "", log.LstdFlags).Printf("[%d %s] runtime crash output enabled", os.Getpid(), version.String())
	return debug.SetCrashOutput(os.Stderr, debug.CrashOptions{})
}
