//go:build linux

package search

import (
	"os/exec"
	"syscall"
)

// killWithParent has nothing to do on Linux: prepare asks the kernel to kill the child with its parent.
func killWithParent() {}

// prepare makes the child die with this process (Pdeathsig fires when the thread that started it
// exits, and launch keeps that thread alive while the child runs) and gives it its own process group.
func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}

func killTree(cmd *exec.Cmd) {
	if syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) != nil {
		_ = cmd.Process.Kill()
	}
}
