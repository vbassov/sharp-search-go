//go:build !windows && !linux

package search

import "os/exec"

// There is no way to tie the child to this process here (macOS and others): the caller's Close, run
// on exit and on SIGINT and SIGTERM, is the only thing that kills it.
func killWithParent() {}

func prepare(cmd *exec.Cmd) {}

func killTree(cmd *exec.Cmd) {
	_ = cmd.Process.Kill()
}
