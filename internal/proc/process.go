// Package proc owns one local process tree and its pipes per invocation.
package proc

import (
	"context"
	"errors"
	"io"
	"os"
	"regexp"
	"sync"
	"time"
	"unicode/utf8"
)

type Spec struct {
	Stdout    func([]byte) // optional synchronous consumer; bytes expire on return
	Path, Dir string
	Args, Env []string
	Capacity  int
}

// Output is a destructive, bounded read of both streams. Dropped counts
// bytes discarded while a buffer was full. More indicates buffered data.
type Output struct {
	Stdout, Stderr      string
	Dropped             int64
	More, Done, Matched bool
	WaitStatus          string
	Code                int
	Err                 error
}
type Process struct {
	stdout   func([]byte)
	input    *os.File
	writing  chan struct{}
	cancel   context.CancelFunc
	done     chan struct{}
	changed  chan struct{}
	mu       sync.Mutex
	buffers  [2][]byte
	lost     [2]bool
	gap      [2]bool // unread data may span a previous loss
	capacity int
	dropped  int64
	code     int
	err      error
}

func Start(parent context.Context, s Spec) (*Process, error) {
	if err := parent.Err(); err != nil {
		return nil, err
	}
	if s.Capacity <= 0 || s.Env == nil {
		return nil, os.ErrInvalid
	}
	var childEnds, parentEnds [3]*os.File
	success := false
	defer func() {
		for _, f := range childEnds {
			if f != nil {
				f.Close()
			}
		}
		if !success {
			for _, f := range parentEnds {
				if f != nil {
					f.Close()
				}
			}
		}
	}()
	for i := range childEnds {
		r, w, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		if i == 0 {
			childEnds[i], parentEnds[i] = r, w
		} else {
			childEnds[i], parentEnds[i] = w, r
		}
	}
	c, err := spawn(s, childEnds[:])
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	p := &Process{stdout: s.Stdout, input: parentEnds[0], cancel: cancel, done: make(chan struct{}), changed: make(chan struct{}, 1), writing: make(chan struct{}, 1), capacity: s.Capacity}
	success = true
	go p.manage(ctx, c, parentEnds[1:])
	return p, nil
}
func (p *Process) signal() {
	select {
	case p.changed <- struct{}{}:
	default:
	}
}
func (p *Process) drain(f *os.File, index int) error {
	defer f.Close()
	buf := make([]byte, 32<<10)
	for {
		n, err := f.Read(buf)
		if n > 0 && index == 0 && p.stdout != nil {
			p.stdout(buf[:n])
		} else if n > 0 {
			p.mu.Lock()
			b := p.buffers[index]
			keep := min(n, p.capacity-len(b))
			p.buffers[index] = append(b, buf[:keep]...)
			p.dropped += int64(n - keep)
			if n > keep {
				p.lost[index] = true
			}
			p.mu.Unlock()
			p.signal()
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (p *Process) manage(ctx context.Context, c *child, outputs []*os.File) {
	defer p.cancel()
	drained := make(chan error, 2)
	for i, f := range outputs {
		go func() { drained <- p.drain(f, i) }()
	}
	exited := make(chan error, 1)
	go func() { exited <- c.wait() }()
	var cause, waitErr error
	select {
	case waitErr = <-exited:
		cause = c.stop()
	case <-ctx.Done():
		cause = errors.Join(ctx.Err(), c.stop())
		waitErr = <-exited
	}
	code, reapErr := c.reap()
	p.input.Close()
	cause = errors.Join(cause, waitErr, reapErr)
	// A pipe inherited by a process outside the managed group cannot block
	// the request forever after the primary process exits.
	timer := time.AfterFunc(300*time.Millisecond, func() {
		for _, f := range outputs {
			f.Close()
		}
	})
	for range outputs {
		cause = errors.Join(cause, <-drained)
	}
	timer.Stop()
	p.mu.Lock()
	p.code, p.err = code, cause
	close(p.done)
	p.mu.Unlock()
	p.signal()
}

func (p *Process) Stop()                 { p.cancel(); <-p.done }
func (p *Process) Done() <-chan struct{} { return p.done }

// A blocked write cannot be retried safely after a partial transfer.
// Cancel the child on interruption and join the writer.
func (p *Process) Write(ctx context.Context, data string, eof bool) error {
	select {
	case p.writing <- struct{}{}:
		defer func() { <-p.writing }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	wrote := make(chan error, 1)
	go func() {
		var err error
		if data != "" {
			_, err = io.WriteString(p.input, data)
		}
		if eof {
			err = errors.Join(err, p.input.Close())
		}
		wrote <- err
	}()
	select {
	case err := <-wrote:
		return err
	case <-ctx.Done():
		p.cancel()
		<-wrote
		return ctx.Err()
	}
}

// OnlyClosedInput applies only after waiting for a foreground child. The
// manager can close stdin concurrently with Write or Close. A joined error
// is benign only if *every* cause is a closed pipe or that local close.
func OnlyClosedInput(err error) bool {
	if many, ok := err.(interface{ Unwrap() []error }); ok {
		for _, cause := range many.Unwrap() {
			if !OnlyClosedInput(cause) {
				return false
			}
		}
		return len(many.Unwrap()) > 0
	}
	if cause := errors.Unwrap(err); cause != nil {
		return OnlyClosedInput(cause)
	}
	return err == os.ErrClosed || brokenPipe(err)
}

// Read consumes only the selected prefixes. The optional sizing callback
// runs under the buffer lock so a concurrent drain cannot invalidate it.
func (p *Process) Read(ctx context.Context, wait time.Duration, re *regexp.Regexp, size func([2][]byte) [2]int) Output {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	expired := wait == 0
	for {
		p.mu.Lock()
		o := Output{Dropped: p.dropped, Code: p.code, Err: p.err}
		select {
		case <-p.done:
			o.Done = true
		default:
		}
		if re != nil {
			for i, b := range p.buffers {
				if !p.gap[i] && re.Match(b) {
					o.Matched = true
					break
				}
			}
			switch {
			case o.Matched:
				o.WaitStatus = "matched"
			case p.dropped > 0 || p.gap[0] || p.gap[1]:
				o.WaitStatus = "overflow"
			case o.Done:
				o.WaitStatus = "exited"
			case len(p.buffers[0]) == p.capacity || len(p.buffers[1]) == p.capacity:
				o.WaitStatus = "buffer_full"
			case expired:
				o.WaitStatus = "unmatched"
			}
		}
		if expired || o.Done || o.WaitStatus != "" || (re == nil && (len(p.buffers[0])+len(p.buffers[1]) > 0)) {
			available := p.buffers
			for i, b := range available {
				if o.Done || p.lost[i] {
					continue
				}
				for j := len(b) - 1; j >= 0 && j >= len(b)-utf8.UTFMax; j-- {
					if utf8.RuneStart(b[j]) {
						if !utf8.FullRune(b[j:]) {
							available[i] = b[:j]
						}
						break
					}
				}
			}
			limits := [2]int{len(available[0]), len(available[1])}
			if size != nil {
				limits = size(available)
			}
			streams := [2]*string{&o.Stdout, &o.Stderr}
			for i, b := range p.buffers {
				n := min(limits[i], len(available[i]))
				*streams[i] = string(b[:n])
				p.buffers[i] = b[n:]
				if len(b) > n {
					o.More = true
					p.gap[i] = p.gap[i] || p.lost[i]
				} else {
					p.buffers[i] = nil
					p.gap[i] = false
				}
				p.lost[i] = false
			}
			p.dropped = 0
			p.mu.Unlock()
			return o
		}
		p.mu.Unlock()
		select {
		case <-p.changed:
		case <-timer.C:
			expired = true
		case <-ctx.Done():
			return Output{Err: ctx.Err()}
		}
	}
}
