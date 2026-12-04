//go:build windows

package challenge

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Job object notifications that mean a memory limit was hit.
const (
	jobMsgJobMemoryLimit     = 10
	jobMsgProcessMemoryLimit = 9
)

// jobObjectAssociateCompletionPortInformation is the information class that takes a
// JOBOBJECT_ASSOCIATE_COMPLETION_PORT, which x/sys/windows does not define.
const jobObjectAssociateCompletionPortInformation = 7

type jobAssociateCompletionPort struct {
	CompletionKey  uintptr
	CompletionPort windows.Handle
}

// prepare keeps the child from opening a console window.
func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP,
	}
}

// confine puts the started child in a job object. The job caps the memory the process may commit
// and kills the child when the job handle closes, even if the parent dies. When the child runs into
// the cap, Go dies with "out of memory", but on Windows the dying process can then linger for a long
// time, so the parent also gets the job's notification and kills it at once. The returned function
// closes the job.
func confine(p *os.Process) (func(), error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("creating a job object: %w", err)
	}
	fail := func(what string, err error) (func(), error) {
		_ = windows.CloseHandle(job)
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY |
		windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE |
		windows.JOB_OBJECT_LIMIT_DIE_ON_UNHANDLED_EXCEPTION
	info.ProcessMemoryLimit = memoryLimit
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return fail("limiting the job object", err)
	}

	// A completion port tells the parent about limit violations.
	port, err := windows.CreateIoCompletionPort(windows.InvalidHandle, 0, 0, 1)
	if err != nil {
		return fail("creating a completion port", err)
	}
	assoc := jobAssociateCompletionPort{CompletionPort: port}
	if _, err := windows.SetInformationJobObject(job, jobObjectAssociateCompletionPortInformation,
		uintptr(unsafe.Pointer(&assoc)), uint32(unsafe.Sizeof(assoc))); err != nil {
		_ = windows.CloseHandle(port)
		return fail("watching the job object", err)
	}

	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.Pid))
	if err != nil {
		_ = windows.CloseHandle(port)
		return fail("opening the child", err)
	}
	defer windows.CloseHandle(proc)
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		_ = windows.CloseHandle(port)
		return fail("assigning the child to the job", err)
	}

	go func() {
		for {
			var message uint32
			var key uintptr
			var overlapped *windows.Overlapped
			if err := windows.GetQueuedCompletionStatus(port, &message, &key, &overlapped, windows.INFINITE); err != nil {
				return // the port was closed
			}
			if message == jobMsgProcessMemoryLimit || message == jobMsgJobMemoryLimit {
				_ = p.Kill()
			}
		}
	}()
	return func() {
		_ = windows.CloseHandle(port)
		_ = windows.CloseHandle(job)
	}, nil
}

// limitSelf keeps Windows Error Reporting out of a child that crashes, for instance on "out of
// memory". The memory limit itself is the job object of the parent.
func limitSelf() {
	_ = windows.SetErrorMode(windows.SEM_FAILCRITICALERRORS | windows.SEM_NOGPFAULTERRORBOX | windows.SEM_NOOPENFILEERRORBOX)
}
