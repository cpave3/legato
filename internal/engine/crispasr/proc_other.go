//go:build !linux

package crispasr

import "syscall"

// sysProcAttr puts the server in a process group of its own. There is no
// parent-death signal here: a server left behind is found by its PID file
// and stopped by the next supervisor.
func sysProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }
