package proc

import (
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

type child struct{ process, job windows.Handle }

func spawn(s Spec, files []*os.File) (*child, error) {
	exe, err := windows.UTF16PtrFromString(s.Path)
	if err != nil {
		return nil, err
	}
	cmd, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{s.Path}, s.Args...)))
	if err != nil {
		return nil, err
	}
	dir, err := windows.UTF16PtrFromString(s.Dir)
	if err != nil {
		return nil, err
	}
	var env []uint16
	for _, entry := range s.Env {
		v, err := windows.UTF16FromString(entry)
		if err != nil {
			return nil, err
		}
		env = append(env, v...)
	}
	env = append(env, 0, 0)
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	owned := true
	defer func() {
		if owned {
			windows.CloseHandle(job)
		}
	}()
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return nil, err
	}
	// Assign at creation, so the first user instruction already runs in the job.
	// An incompatible host job is a launch failure, never a reason to run untracked.
	const jobList = 0x0002000d // PROC_THREAD_ATTRIBUTE_JOB_LIST, Windows 10+
	attrs, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return nil, err
	}
	defer attrs.Delete()
	if err = attrs.Update(jobList, unsafe.Pointer(&job), unsafe.Sizeof(job)); err != nil {
		return nil, err
	}
	handles := make([]windows.Handle, 3)
	self := windows.CurrentProcess()
	for i, f := range files {
		err = windows.DuplicateHandle(self, windows.Handle(f.Fd()), self, &handles[i], 0, true, windows.DUPLICATE_SAME_ACCESS)
		if err != nil {
			return nil, err
		}
		defer windows.CloseHandle(handles[i])
	}
	if err = attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]), 3*unsafe.Sizeof(handles[0])); err != nil {
		return nil, err
	}
	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput, si.StdOutput, si.StdErr = handles[0], handles[1], handles[2]
	si.ProcThreadAttributeList = attrs.List()
	var pi windows.ProcessInformation
	err = windows.CreateProcess(exe, cmd, nil, nil, true, windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT|windows.CREATE_NO_WINDOW, &env[0], dir, &si.StartupInfo, &pi)
	runtime.KeepAlive(handles)
	if err != nil {
		return nil, err
	}
	windows.CloseHandle(pi.Thread)
	owned = false
	return &child{pi.Process, job}, nil
}
func (c *child) wait() error {
	_, err := windows.WaitForSingleObject(c.process, windows.INFINITE)
	return err
}
func (c *child) stop() error {
	err := windows.TerminateJobObject(c.job, 1)
	windows.CloseHandle(c.job)
	return err
}
func (c *child) reap() (int, error) {
	defer windows.CloseHandle(c.process)
	var code uint32
	err := windows.GetExitCodeProcess(c.process, &code)
	return int(code), err
}

func brokenPipe(err error) bool {
	return err == windows.ERROR_BROKEN_PIPE || err == windows.ERROR_NO_DATA
}
