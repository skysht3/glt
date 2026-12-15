package proc

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

type child struct{ p *os.Process }

func spawn(s Spec, files []*os.File) (*child, error) {
	p, err := os.StartProcess(s.Path, append([]string{s.Path}, s.Args...), &os.ProcAttr{
		Dir: s.Dir, Env: s.Env, Files: files, Sys: &syscall.SysProcAttr{Setpgid: true},
	})
	if err != nil {
		return nil, err
	}
	return &child{p}, nil
}

// Keep the group leader waitable until after group cleanup. Reaping it
// earlier would allow its numeric PID to be reused by an unrelated group.
func (c *child) wait() error {
	for {
		var info unix.Siginfo
		err := unix.Waitid(unix.P_PID, c.p.Pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}
func (c *child) stop() error {
	err := unix.Kill(-c.p.Pid, unix.SIGKILL)
	if errors.Is(err, unix.ESRCH) {
		return nil
	}
	if err != nil {
		_ = c.p.Kill()
	}
	return err
}
func (c *child) reap() (int, error) {
	st, err := c.p.Wait()
	if err != nil {
		return -1, err
	}
	if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal()), nil
	}
	return st.ExitCode(), nil
}

func brokenPipe(err error) bool { return err == unix.EPIPE }
