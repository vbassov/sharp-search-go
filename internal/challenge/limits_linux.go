//go:build linux

package challenge

import (
	"os"
	"os/exec"
	"syscall"
)

// prepare puts the child in its own process group, so that nothing it did could outlive a kill.
func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// confine has nothing to do in the parent on Linux: the child limits itself in limitSelf.
func confine(*os.Process) (func(), error) { return func() {}, nil }

// limitSelf caps the data segment of the child. RLIMIT_DATA counts the heap and private writable
// mappings, which is where the Go heap lives, and it ignores address space that Go only reserves.
// (RLIMIT_AS would kill the Go runtime at start, because the runtime reserves far more than it uses.)
// It runs first in ChildMain. If the limit cannot be set the soft limits still apply.
func limitSelf() {
	lim := syscall.Rlimit{Cur: memoryLimit, Max: memoryLimit}
	_ = syscall.Setrlimit(syscall.RLIMIT_DATA, &lim)
}
