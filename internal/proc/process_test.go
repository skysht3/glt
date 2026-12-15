package proc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Reuse the test binary so the same pipe and lifecycle tests can run on Windows.
func TestChild(t *testing.T) {
	switch os.Getenv("GLT_TEST_CHILD") {
	case "":
		return
	case "stdio":
		fmt.Fprint(os.Stdout, "ready\n")
		io.Copy(os.Stdout, os.Stdin)
		fmt.Fprint(os.Stderr, "diagnostic")
		os.Exit(7)
	case "flood":
		b := strings.Repeat("x", 1<<20)
		io.WriteString(os.Stdout, b)
		io.WriteString(os.Stderr, b)
	case "tree":
		exe, err := os.Executable()
		if err != nil {
			os.Exit(2)
		}
		cmd := exec.Command(exe, "-test.run=^TestChild$")
		cmd.Env = append(os.Environ(), "GLT_TEST_CHILD=block")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if cmd.Start() != nil {
			os.Exit(3)
		}
		fmt.Fprintln(os.Stdout, cmd.Process.Pid)
	case "block":
		fmt.Fprint(os.Stdout, "ready\n")
		time.Sleep(10 * time.Second)
	}
	os.Exit(0)
}
func helper(t *testing.T, mode string, cap int) *Process {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"GLT_TEST_CHILD=" + mode}
	if runtime.GOOS == "windows" {
		env = append(env, "SystemRoot="+os.Getenv("SystemRoot"))
	}
	p, err := Start(t.Context(), Spec{Path: exe, Dir: t.TempDir(), Args: []string{"-test.run=^TestChild$"}, Env: env, Capacity: cap})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Stop)
	return p
}
func finish(t *testing.T, p *Process) Output {
	t.Helper()
	select {
	case <-p.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("process did not finish")
	}
	return p.Read(t.Context(), 0, nil, nil)
}
func TestDuplex(t *testing.T) {
	p := helper(t, "stdio", 4096)
	if o := p.Read(t.Context(), 3*time.Second, regexp.MustCompile("ready"), nil); !o.Matched || o.Stdout != "ready\n" {
		t.Fatal(o)
	}
	if err := p.Write(t.Context(), "日本語", true); err != nil {
		t.Fatal(err)
	}
	a := p.Read(t.Context(), 3*time.Second, nil, func([2][]byte) [2]int { return [2]int{3, 4} })
	o := finish(t, p)
	if a.Stdout+o.Stdout != "日本語" || a.Stderr+o.Stderr != "diagnostic" || !o.Done || o.Err != nil || o.Code != 7 {
		t.Fatal(a, o)
	}
}
func TestFlood(t *testing.T) {
	o := finish(t, helper(t, "flood", 512))
	if o.Err != nil || o.Code != 0 || len(o.Stdout) != 512 || len(o.Stderr) != 512 || o.Dropped != 2*(1<<20-512) {
		t.Fatal(o)
	}
}
func TestBlockedWrite(t *testing.T) {
	p := helper(t, "block", 4096)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := p.Write(ctx, strings.Repeat("x", 1<<20), true); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if o := finish(t, p); !errors.Is(o.Err, context.Canceled) {
		t.Fatal(o)
	}
}
func TestParentExitClosesDescendantPipes(t *testing.T) {
	// A surviving descendant would hold both outputs open, causing the
	// drain timer to close the pipes and return an I/O error.
	o := finish(t, helper(t, "tree", 1024))
	if o.Err != nil || o.Code != 0 || o.Stdout == "" {
		t.Fatal(o)
	}
}

func TestOnlyClosedInput(t *testing.T) {
	if !OnlyClosedInput(&os.PathError{Op: "write", Err: os.ErrClosed}) {
		t.Fatal("manager close")
	}
	for _, err := range []error{context.Canceled, context.DeadlineExceeded, io.ErrShortWrite, io.ErrUnexpectedEOF} {
		if OnlyClosedInput(errors.Join(os.ErrClosed, err)) {
			t.Fatal(err)
		}
	}
}

func TestWaitForDataLoss(t *testing.T) {
	re := regexp.MustCompile("END")
	p := &Process{capacity: 4, done: make(chan struct{}), changed: make(chan struct{}, 1)}
	read := func() Output { return p.Read(t.Context(), 0, re, nil) }
	if o := read(); o.WaitStatus != "unmatched" {
		t.Fatal(o)
	}
	p.buffers[0] = []byte("abcd")
	if o := read(); o.WaitStatus != "buffer_full" {
		t.Fatal(o)
	}
	p.buffers[0] = []byte("abEN")
	p.dropped = 4
	p.lost[0] = true
	o := p.Read(t.Context(), time.Second, re, func([2][]byte) [2]int { return [2]int{2, 0} })
	if o.WaitStatus != "overflow" || o.Dropped != 4 || !o.More {
		t.Fatal(o)
	}
	p.buffers[0] = append(p.buffers[0], 'D')
	if o = read(); o.Matched || o.WaitStatus != "overflow" {
		t.Fatal("match spanning discarded bytes", o)
	}
	p.buffers[1] = []byte("END")
	if o = read(); !o.Matched || o.WaitStatus != "matched" {
		t.Fatal(o)
	}
	close(p.done)
	if o = read(); o.WaitStatus != "exited" {
		t.Fatal(o)
	}
}

func TestWaitAfterFlood(t *testing.T) {
	p := helper(t, "flood", 512)
	<-p.Done()
	o := p.Read(t.Context(), time.Second, regexp.MustCompile("missing"), nil)
	if o.WaitStatus != "overflow" || o.Matched || o.Dropped == 0 {
		t.Fatal(o)
	}
}
