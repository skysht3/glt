package core

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

// A page (or count) is committed only after the file has been validated.
type checkpoint struct {
	items, space, seen int
	active, omitted    bool
}

type task struct {
	opt         *analysisOptions
	before      checkpoint
	job         Job
	r           *Result
	space, seen int
	done        bool
	terms       [][]byte
	regexps     []*regexp.Regexp
}

func (t *task) compile() string {
	for _, p := range t.job.Patterns {
		if !t.job.Regex && !t.job.IgnoreCase {
			t.terms = append(t.terms, []byte(p))
			continue
		}
		if !t.job.Regex {
			p = regexp.QuoteMeta(p)
		}
		if t.job.IgnoreCase {
			p = "(?i)" + p
		}
		re, err := regexp.Compile(p)
		if err != nil {
			return "invalid Go regular expression"
		}
		t.regexps = append(t.regexps, re)
	}
	return ""
}

func (t *task) matches(line []byte) bool {
	for _, term := range t.terms {
		if bytes.Contains(line, term) {
			return true
		}
	}
	for _, re := range t.regexps {
		if re.Match(line) {
			return true
		}
	}
	return false
}

func (t *task) stop() {
	t.done = true
	t.r.Truncated = true
	t.r.NextOffset = t.job.Offset + len(t.r.Items)
}

func (t *task) add(name string, num int, line []byte) {
	t.seen++
	if t.job.Count || t.seen <= t.job.Offset {
		return
	}
	if t.job.Limit > 0 && len(t.r.Items) >= t.job.Limit {
		t.stop()
		return
	}
	item := Item{Path: name, Line: num}
	var encoded []byte
	if len(line) < t.space {
		item.Text = string(line)
		encoded, _ = json.Marshal(item)
	}
	if encoded == nil || len(encoded)+1 > t.space {
		if len(t.r.Items) > 0 {
			t.stop()
			return
		}
		// Preserve a long match's location even when only a preview fits.
		item.Text = ""
		item.Clipped = true
		meta, _ := json.Marshal(item)
		room := t.space - len(meta) - 16
		if room < 8 || num == 0 {
			t.done = true
			t.r.Status = "limit"
			t.r.Error = "file path exceeds output budget; increase max-bytes"
			return
		}
		// Avoid retaining a very long line just to return its first few runes.
		n := min(len(line), room)
		for n > 0 && n < len(line) && !utf8.RuneStart(line[n]) {
			n--
		}
		item.Text = prefix(string(line[:n]), room)
		encoded, _ = json.Marshal(item)
	}
	t.space -= len(encoded) + 1
	t.r.Items = append(t.r.Items, item)
}

func active(tasks []*task) bool {
	for _, t := range tasks {
		if !t.done {
			return true
		}
	}
	return false
}

var errBinary = errors.New("NUL in file")
var errEncoding = errors.New("invalid UTF-8")

func reason(err error) string {
	switch {
	case errors.Is(err, errBinary):
		return "binary"
	case errors.Is(err, errEncoding):
		return "invalid_utf8"
	case errors.Is(err, errLine):
		return "line_too_long"
	case errors.Is(err, fs.ErrPermission):
		return "denied"
	case errors.Is(err, fs.ErrNotExist):
		return "not_found"
	case errors.Is(err, errFile):
		return "not_regular"
	default:
		return "io_error"
	}
}

func (t *task) skip(name, why string) {
	r := t.r
	r.Incomplete = true
	r.Skipped++
	if why == "binary" {
		r.SkippedBinary++
	}
	if len(r.Issues) < 8 {
		if len(name) > 4096 || !utf8.ValidString(name) {
			name = ""
		}
		r.Issues = append(r.Issues, Issue{name, why})
	}
}

// Hits take priority. Charge diagnostics against only the remaining JSON
// budget, including the unused part of the metadata reserve.
func (t *task) fitIssues() {
	r := t.r
	if len(r.Issues) == 0 {
		return
	}
	meta := *r
	meta.Issues = nil
	meta.Items = nil
	b, _ := json.Marshal(meta)
	space := t.space + overhead - len(b) - 24
	for i, issue := range r.Issues {
		b, _ := json.Marshal(issue)
		if len(b)+1 > space {
			if i == 0 && space >= len(issue.Reason)+15 {
				r.Issues[0].Path = ""
				i++
			}
			r.Issues = r.Issues[:i]
			break
		}
		space -= len(b) + 1
	}
}

func (t *task) rollback() {
	c := t.before
	clear(t.r.Items[c.items:])
	t.r.Items = t.r.Items[:c.items]
	t.space, t.seen = c.space, c.seen
	t.r.ContextOmitted = c.omitted
	t.done = false
	t.r.Status, t.r.Error = "ok", ""
	t.r.Truncated, t.r.NextOffset = false, 0
}

func (e *Engine) walk(ctx context.Context, g []*task) error {
	j := g[0].job
	info, err := fs.Lstat(e.tree, j.Path)
	if err != nil {
		return err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return errFile
	}
	var lists, queries []*task
	for _, t := range g {
		if t.job.dirOnly && !info.IsDir() {
			*t.r = failure(t.job.Op, errDir)
			t.done = true
			continue
		}
		if t.job.Op == "files" {
			lists = append(lists, t)
		} else {
			queries = append(queries, t)
		}
	}
	var reader *bufio.Reader
	if len(queries) > 0 {
		reader = bufio.NewReaderSize(nil, 64<<10)
	}
	err = fs.WalkDir(e.tree, j.Path, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			if name == j.Path || ctx.Err() != nil {
				return err
			}
			for _, t := range g {
				if !t.done {
					t.skip(name, reason(err))
				}
			}
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !active(g) {
			return fs.SkipAll
		}
		if name != j.Path && !j.Hidden && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !utf8.ValidString(name) {
			for _, t := range g {
				if !t.done {
					t.skip("", "invalid_path")
				}
			}
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if j.Glob != "" {
			if ok, _ := path.Match(j.Glob, d.Name()); !ok {
				return nil
			}
		}
		for _, t := range lists {
			if !t.done {
				t.add(name, 0, nil)
			}
		}
		if active(queries) {
			for _, q := range queries {
				q.before = checkpoint{len(q.r.Items), q.space, q.seen, !q.done, q.r.ContextOmitted}
			}
			if scanErr := e.scan(ctx, name, reader, queries); scanErr != nil {
				why := reason(scanErr)
				for _, q := range queries {
					if !q.before.active {
						continue
					}
					q.rollback()
					if ctx.Err() != nil {
						continue
					}
					if !info.IsDir() {
						*q.r = failure("search", scanErr)
						if scanErr == errBinary || scanErr == errEncoding {
							*q.r = failure("search", errText)
						}
					}
					q.skip(name, why)
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, t := range g {
		if t.r.Failed() {
			t.fitIssues()
			continue
		}
		if t.job.Count {
			n := t.seen
			t.r.Count = &n
		}
		if t.r.Skipped > t.r.SkippedBinary {
			t.r.Status = "incomplete"
			t.r.Error = "some paths could not be processed"
		} else if t.seen == 0 {
			t.r.Status = "no_match"
		}
		t.fitIssues()
	}
	return nil
}

func (e *Engine) scan(ctx context.Context, name string, r *bufio.Reader, queries []*task) error {
	f, err := e.regular(name)
	if err != nil {
		return err
	}
	defer f.Close()
	var ring history
	for _, q := range queries {
		if !q.done {
			ring.size = max(ring.size, q.job.Before)
		}
	}
	if ring.size > 0 {
		ring.lines = make([][]byte, ring.size)
	}
	r.Reset(f)
	head, err := r.Peek(8192)
	if err != nil && err != io.EOF {
		return err
	}
	// A short probe may end in the middle of a rune.
	if len(head) == 8192 {
		for i := len(head) - 1; i >= len(head)-utf8.UTFMax; i-- {
			if utf8.RuneStart(head[i]) {
				if !utf8.FullRune(head[i:]) {
					head = head[:i]
				}
				break
			}
		}
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return errBinary
	}
	if !utf8.Valid(head) {
		return errEncoding
	}
	// Even when this page fills, validate the remainder before accepting
	// matches from this file. No further matches are stored for filled pages.
	for num := 1; ; num++ {
		var long []byte
		var line []byte
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			line, err = r.ReadSlice('\n')
			if len(long)+len(line) > 1<<20 {
				return errLine
			}
			if err != bufio.ErrBufferFull {
				break
			}
			long = append(long, line...)
		}
		if err != nil && err != io.EOF {
			return err
		}
		if err == io.EOF && len(line)+len(long) == 0 {
			break
		}
		if len(long) > 0 {
			line = append(long, line...)
		}
		if len(line) > 0 && line[len(line)-1] == '\n' {
			line = bytes.TrimSuffix(line[:len(line)-1], []byte{'\r'})
		}
		if bytes.IndexByte(line, 0) >= 0 {
			return errBinary
		}
		if !utf8.Valid(line) {
			return errEncoding
		}
		for _, q := range queries {
			if q.done {
				continue
			}
			if q.job.Before+q.job.AfterLines > 0 {
				q.contextLine(name, num, line, &ring)
				continue
			}
			if q.matches(line) {
				q.add(name, num, line)
			}
		}
		if ring.size > 0 {
			ring.push(num, line)
		}
		if err == io.EOF {
			break
		}
	}
	return nil
}
