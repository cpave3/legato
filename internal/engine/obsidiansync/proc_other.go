//go:build !linux

package obsidiansync

import (
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// sysProcAttr puts ob in a process group of its own. There is no
// parent-death signal here: an ob left behind is found by its command line
// and stopped by the next Legato.
func sysProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }

// ReadCommandLine asks ps for the command line, as one line.
func ReadCommandLine(pid int) (CommandLine, error) {
	out, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return CommandLine{}, err
	}
	return CommandLine{Line: strings.TrimSpace(string(out))}, nil
}

// Alive says whether pid is a process that has not ended.
func Alive(pid int) bool {
	if pid <= 0 || syscall.Kill(pid, 0) != nil {
		return false
	}
	out, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && !strings.HasPrefix(strings.TrimSpace(string(out)), "Z")
}
