package obsidiansync

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// sysProcAttr puts ob in a process group of its own and has Linux send it
// SIGTERM when the thread that started it ends.
func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
}

// ReadCommandLine reads /proc/<pid>/cmdline.
func ReadCommandLine(pid int) (CommandLine, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return CommandLine{}, err
	}
	b = bytes.TrimSuffix(b, []byte{0})
	if len(b) == 0 {
		return CommandLine{}, nil
	}
	return CommandLine{Args: strings.Split(string(b), "\x00")}, nil
}

// Alive says whether pid is a process that has not ended: a zombie, which
// waits only for its parent to reap it, has.
func Alive(pid int) bool {
	if pid <= 0 || syscall.Kill(pid, 0) != nil {
		return false
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	fields := strings.Fields(s[i+1:])
	return len(fields) == 0 || fields[0] != "Z"
}
