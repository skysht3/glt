package core

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/skysht3/glt/internal/proc"
)

// Only the host configures capabilities, before accepting any requests.
type Policy struct {
	Programs, PassEnv []string
	Write, AllowHost  bool
}

func lazyPattern(p string) func() *regexp.Regexp {
	return sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(p) })
}

var label = lazyPattern("^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,63}$")

type external struct {
	dir              string
	programs         map[string]string
	env              []string
	write, allowHost bool
	mu               sync.Mutex
	next             int
	sessions         map[int]*proc.Process
	closed           bool
}

func envKey(key string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(key)
	}
	return key
}
func (e *Engine) Configure(p Policy) error {
	x := &e.external
	var err error
	x.dir, err = filepath.Abs(e.root.Name())
	if err != nil {
		return err
	}
	x.write = p.Write
	x.allowHost = p.AllowHost
	x.programs = map[string]string{}
	x.sessions = map[int]*proc.Process{}
	for _, s := range p.Programs {
		name, path, alias := strings.Cut(s, "=")
		if !alias {
			path = name
		} else if !filepath.IsAbs(path) {
			return errors.New("expected name=absolute-path")
		}
		if !label().MatchString(name) || x.programs[name] != "" {
			return errors.New("invalid or duplicate program name")
		}
		path, err = exec.LookPath(path)
		if err != nil || !filepath.IsAbs(path) {
			return errors.New("program unavailable or relative path")
		}
		if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(path), ".exe") {
			return errors.New("only .exe programs supported on Windows")
		}
		x.programs[name] = path
	}
	env := map[string]string{}
	keys := p.PassEnv
	if runtime.GOOS == "windows" {
		keys = append(slices.Clone(keys), "SystemRoot")
	}
	for _, k := range keys {
		if !label().MatchString(k) {
			return errors.New("invalid environment name")
		}
		k = envKey(k)
		if v, ok := os.LookupEnv(k); ok {
			env[k] = v
		}
	}
	x.env = []string{}
	for k, v := range env {
		x.env = append(x.env, k+"="+v)
	}
	slices.Sort(x.env)
	return nil
}
func (e *Engine) Programs() string { return strings.Join(slices.Sorted(maps.Keys(e.programs)), ", ") }
func (e *Engine) CanExec() bool    { return len(e.programs) > 0 }
func (e *Engine) CanWrite() bool   { return e.write }
func (e *Engine) Close() error {
	e.cached.Store(nil)
	e.mu.Lock()
	e.closed = true
	sessions := e.sessions
	e.sessions = nil
	e.mu.Unlock()
	for _, p := range sessions {
		p.Stop()
	}
	return e.root.Close()
}
func (e *Engine) start(ctx context.Context, args []string, cap int, stdout func([]byte)) (*proc.Process, error) {
	if len(args) == 0 || e.programs[args[0]] == "" {
		return nil, os.ErrPermission
	}
	return proc.Start(ctx, proc.Spec{Path: e.programs[args[0]], Args: args[1:], Env: e.env, Dir: e.dir, Capacity: cap, Stdout: stdout})
}

func (e *Engine) exec(ctx context.Context, t *task) error {
	j := t.job
	if j.TimeoutMS > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(j.TimeoutMS)*time.Millisecond)
		defer cancel()
	}
	start := time.Now()
	capacity := min(4<<20, max(64<<10, t.space))
	if j.relay {
		capacity = max(capacity, MaxInput)
	}
	var events *eventLog
	var consume func([]byte)
	if j.Events != "" {
		events = new(eventLog)
		consume = events.feed
	}
	p, err := e.start(ctx, j.Args, capacity, consume)
	if err != nil {
		return err
	}
	inputErr := p.Write(ctx, j.Input, true)
	<-p.Done()
	o := p.Read(context.Background(), 0, nil, nil)
	if inputErr != nil && o.Err == nil && !proc.OnlyClosedInput(inputErr) {
		o.Err = inputErr
	}
	t.r.ElapsedMS = time.Since(start).Milliseconds()
	if events != nil {
		events.partial = events.partial || o.Err != nil
		o.Stdout = events.finish(o.Code != 0)
		t.r.Incomplete = events.partial
		t.r.output(o, t.space, false)
		if t.r.Truncated {
			t.r.Incomplete = true
		}
		return nil
	}
	// Keep only complete stdout outside the reply budget. Stderr,
	// failures and any truncated or lossy streams retain ordinary limits.
	if j.relay && o.Code == 0 && o.Err == nil && o.Dropped == 0 && len(o.Stdout) <= MaxInput && utf8.ValidString(o.Stdout) {
		text := o.Stdout
		o.Stdout = ""
		t.r.output(o, t.space, false)
		if t.r.Truncated {
			t.r.Omitted = len(text)
		} else {
			t.r.Text = text
		}
	} else {
		t.r.output(o, t.space, j.Compact)
	}
	return nil
}

func (r *Result) output(o proc.Output, space int, compact bool) {
	r.Dropped = o.Dropped
	r.More = o.More
	r.Matched = o.Matched
	r.WaitStatus = o.WaitStatus
	if o.Done {
		r.ExitCode = &o.Code
	}
	switch {
	case o.Err != nil:
		f := failure(r.Op, o.Err)
		r.Status, r.Error = f.Status, f.Error
		if r.Status == "io_error" {
			r.Error = "process I/O or cleanup failed"
		}
	case o.Done && o.Code != 0:
		r.Status = "exit"
		r.Error = "non-zero exit"
	}
	if !utf8.ValidString(o.Stdout) || !utf8.ValidString(o.Stderr) {
		r.Lossy = true
		o.Stdout = strings.ToValidUTF8(o.Stdout, "�")
		o.Stderr = strings.ToValidUTF8(o.Stderr, "�")
	}
	if compact {
		r.Log = &Summary{}
		o.Stdout = r.Log.reduce(o.Stdout)
		o.Stderr = r.Log.reduce(o.Stderr)
	}
	if r.Op == "session" {
		r.Text, r.Stderr = o.Stdout, o.Stderr
	} else {
		// Charge the actual metadata plus space for field names and loss counters.
		meta, _ := json.Marshal(r)
		room := max(0, space+overhead-len(meta)-80)
		r.Stderr = prefix(o.Stderr, room/2)
		size, _ := json.Marshal(r.Stderr)
		r.Text = prefix(o.Stdout, room-len(size)+2)
		if len(r.Text) == len(o.Stdout) && len(r.Stderr) < len(o.Stderr) {
			size, _ = json.Marshal(r.Text)
			r.Stderr = prefix(o.Stderr, room-len(size)+2)
		}
		if len(r.Text) < len(o.Stdout) {
			r.Text = strings.Clone(r.Text)
		}
		if len(r.Stderr) < len(o.Stderr) {
			r.Stderr = strings.Clone(r.Stderr)
		}
		r.Dropped += int64(len(o.Stdout) - len(r.Text) + len(o.Stderr) - len(r.Stderr))
	}
	r.Truncated = r.Truncated || r.Dropped > 0 || r.Lossy
}

type Summary struct {
	Lines       int `json:"lines"`
	Repeated    int `json:"repeated"`
	Errors      int `json:"errors"`
	Warnings    int `json:"warnings"`
	FailedTests int `json:"failed_tests"`
}

func (s *Summary) reduce(text string) string {
	var b strings.Builder
	var last string
	n := 0
	flush := func() {
		if n > 1 {
			marker := "[repeat x" + strconv.Itoa(n-1) + "]\n"
			if len(marker) < len(last)*(n-1) {
				b.WriteString(marker)
			} else {
				for i := 1; i < n; i++ {
					b.WriteString(last)
				}
			}
		}
	}
	for line := range strings.SplitAfterSeq(text, "\n") {
		if line == "" {
			continue
		}
		s.Lines++
		lower := strings.ToLower(strings.TrimSpace(line))
		if strings.Contains(lower, "error:") || strings.HasPrefix(lower, "error ") {
			s.Errors++
		}
		if strings.Contains(lower, "warning:") || strings.HasPrefix(lower, "warning ") {
			s.Warnings++
		}
		if strings.HasPrefix(lower, "--- fail:") {
			s.FailedTests++
		}
		if line == last {
			s.Repeated++
			n++
			continue
		}
		flush()
		last = line
		n = 1
		b.WriteString(line)
	}
	flush()
	return b.String()
}

type Session struct {
	Action    string   `json:"action" jsonschema:"start, read, write, list or kill"`
	Handle    int      `json:"handle,omitempty"`
	Args      []string `json:"args,omitempty"`
	Input     string   `json:"input,omitempty"`
	EOF       bool     `json:"eof,omitempty"`
	TimeoutMS int      `json:"timeout_ms,omitempty" jsonschema:"Process lifetime for start, default 300000"`
	WaitMS    int      `json:"wait_ms,omitempty"`
	WaitFor   string   `json:"wait_for,omitempty" jsonschema:"Go regexp on unread stdout or stderr"`
}

// Size the escaped payload before consuming the two buffers. An invalid
// input byte costs at most one replacement rune. Both streams get a turn,
// and the busier one can use all remaining space.
func sessionPage(streams [2][]byte, room int) (n [2]int) {
	take := func(i, budget int) int {
		start := budget
		for n[i] < len(streams[i]) {
			r, width := utf8.DecodeRune(streams[i][n[i]:])
			cost := runeCost(r)
			if cost > budget {
				break
			}
			budget -= cost
			n[i] += width
		}
		return start - budget
	}
	room -= take(1, room/2)
	room -= take(0, room)
	if room > 0 {
		take(1, room)
	}
	return n
}

const maxMS = 86400000

func (e *Engine) Session(ctx context.Context, s Session) Result {
	r := Result{Op: "session", Status: "ok", Handle: s.Handle}
	invalid := Result{Op: "session", Status: "invalid", Error: "invalid session arguments"}
	if !e.CanExec() {
		return failure("session", os.ErrPermission)
	}
	if s.WaitMS < 0 || s.WaitMS > maxMS || s.TimeoutMS < 0 || s.TimeoutMS > maxMS || len(s.WaitFor) > 4096 || len(s.Input) > MaxInput {
		return invalid
	}
	var re *regexp.Regexp
	if s.WaitFor != "" {
		var err error
		if re, err = regexp.Compile(s.WaitFor); err != nil {
			return invalid
		}
	}
	if s.Action != "start" && (len(s.Args) > 0 || s.TimeoutMS != 0) || s.Action != "write" && s.Action != "start" && (s.Input != "" || s.EOF) {
		return invalid
	}
	if ctx.Err() != nil {
		return failure("session", ctx.Err())
	}
	e.mu.Lock()
	p := e.sessions[s.Handle]
	switch s.Action {
	case "list":
		for id := range e.sessions {
			r.Handles = append(r.Handles, id)
		}
		e.mu.Unlock()
		slices.Sort(r.Handles)
		return r
	case "start":
		if e.closed || s.Handle != 0 || len(e.sessions) >= 8 {
			e.mu.Unlock()
			invalid.Error = "session limit or invalid start"
			return invalid
		}
		if s.TimeoutMS == 0 {
			s.TimeoutMS = 300000
		}
		life, cancel := context.WithTimeout(context.Background(), time.Duration(s.TimeoutMS)*time.Millisecond)
		var err error
		p, err = e.start(life, s.Args, min(1<<20, max(e.budget, 64<<10)), nil)
		if err != nil {
			cancel()
			e.mu.Unlock()
			return failure("session", err)
		}
		go func() { <-p.Done(); cancel() }()
		e.next++
		r.Handle = e.next
		e.sessions[r.Handle] = p
	case "read", "write", "kill":
		if p == nil {
			e.mu.Unlock()
			return failure("session", os.ErrNotExist)
		}
		if s.Action == "kill" {
			delete(e.sessions, s.Handle)
		}
	default:
		e.mu.Unlock()
		return invalid
	}
	e.mu.Unlock()
	if s.Action == "kill" {
		p.Stop()
	}
	if s.Input != "" || s.EOF {
		if err := p.Write(ctx, s.Input, s.EOF); err != nil {
			if s.Action == "start" {
				e.release(r.Handle, p)
			}
			return failure("session", err)
		}
	}
	o := p.Read(ctx, time.Duration(s.WaitMS)*time.Millisecond, re, func(streams [2][]byte) [2]int { return sessionPage(streams, e.budget-320) })
	if s.Action == "start" && ctx.Err() != nil {
		e.release(r.Handle, p)
		return failure("session", ctx.Err())
	}
	if s.Action == "kill" {
		if errors.Is(o.Err, context.Canceled) {
			o.Err = nil
			r.Status = "stopped"
		}
		if o.More {
			r.Truncated = true
			o.More = false
		}
	}
	r.output(o, e.budget-overhead, false)
	if s.Action == "kill" && o.Err == nil {
		r.Status = "stopped"
		r.Error = ""
	}
	return r
}
func (e *Engine) release(id int, p *proc.Process) {
	e.mu.Lock()
	delete(e.sessions, id)
	e.mu.Unlock()
	p.Stop()
}
