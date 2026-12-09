package crispasr

import "syscall"

// sysProcAttr puts the server in a process group of its own and has Linux
// send it SIGTERM when the thread that started it ends.
func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
}
