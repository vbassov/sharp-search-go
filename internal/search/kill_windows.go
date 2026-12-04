//go:build windows

package search

import (
	"fmt"
	"os"
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var jobOnce sync.Once

// killWithParent puts this process in a Job Object that kills all its members when the last handle
// to it closes. The handle is never closed here, so Windows closes it when this process dies, however
// it dies, and children started afterwards are in the job too.
func killWithParent() {
	jobOnce.Do(func() {
		if err := joinKillOnCloseJob(); err != nil {
			fmt.Fprintf(os.Stderr, "sharp-search: the search engine may outlive this process: %v\n", err)
		}
	})
}

func joinKillOnCloseJob() error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fmt.Errorf("CreateJobObject: %w", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return fmt.Errorf("SetInformationJobObject: %w", err)
	}
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		windows.CloseHandle(job)
		return fmt.Errorf("AssignProcessToJobObject: %w", err)
	}
	return nil
}

func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = nil
}

func killTree(cmd *exec.Cmd) {
	_ = cmd.Process.Kill()
}
