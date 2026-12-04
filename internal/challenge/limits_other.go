//go:build !windows && !linux

package challenge

import (
	"os"
	"os/exec"
)

// On macOS and the other systems RLIMIT_DATA is not enforced and there are no job objects, so the
// child relies on the soft limits (the heap watchdog and Go's memory limit) and on the parent's
// hard timeout.

func prepare(*exec.Cmd) {}

func confine(*os.Process) (func(), error) { return func() {}, nil }

func limitSelf() {}
