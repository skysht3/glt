package core

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"unicode/utf8"
)

type lineRange struct{ first, last int }

var errMissingHit = errors.New("search line no longer exists")

// Range reads revisit the live source within the same permission boundary.
// Group ranges by path and read each file once, even for overlapping windows.
func (e *Engine) readHits(ctx context.Context, t *task) error {
	type target struct {
		ranges  []lineRange
		spans   map[int]*Span
		lastHit int
	}
	var paths []string
	targets := map[string]*target{}
	for _, item := range t.job.hits {
		dst := targets[item.Path]
		if dst == nil {
			paths = append(paths, item.Path)
			dst = &target{spans: map[int]*Span{}}
			targets[item.Path] = dst
		}
		add := func(line int) {
			dst.lastHit = max(dst.lastHit, line)
			dst.ranges = append(dst.ranges, lineRange{max(1, line-t.job.Before), line + t.job.AfterLines})
		}
		if len(item.Hits) > 0 {
			for _, line := range item.Hits {
				add(line)
			}
		} else {
			add(item.Line)
			if item.Excerpt != nil && item.Span != nil && dst.spans[item.Line] == nil {
				dst.spans[item.Line] = item.Span
			}
		}
	}
	if len(paths) == 0 {
		t.r.Status = "no_match"
		return nil
	}
	r := bufio.NewReaderSize(nil, 64<<10)
	for _, name := range paths {
		dst := targets[name]
		err := e.visitHitFile(ctx, name, r, t, dst.ranges, dst.spans, dst.lastHit)
		if ctx.Err() != nil {
			*t.r = failure("read", ctx.Err())
			return nil
		}
		if err != nil {
			why := reason(err)
			if err == errMissingHit {
				why = "source_changed"
			}
			t.skip(name, why)
			t.r.Status = "incomplete"
			t.r.Error = "some ranges could not be read"
		}
		if t.r.Truncated || t.r.Status == "limit" {
			break
		}
	}
	t.fitIssues()
	return nil
}

func (e *Engine) visitHitFile(ctx context.Context, name string, r *bufio.Reader, t *task, ranges []lineRange, spans map[int]*Span, lastHit int) error {
	slices.SortFunc(ranges, func(a, b lineRange) int { return a.first - b.first })
	merged := ranges[:0]
	for _, rr := range ranges {
		if len(merged) > 0 && rr.first <= merged[len(merged)-1].last+1 {
			at := &merged[len(merged)-1]
			at.last = max(at.last, rr.last)
		} else {
			merged = append(merged, rr)
		}
	}
	f, err := e.regular(name)
	if err != nil {
		return err
	}
	defer f.Close()
	r.Reset(f)
	var window *Item
	var lastSeen int
	err = scanLines(ctx, r, func(num, base int, line []byte) error {
		lastSeen = num
		if num < merged[0].first {
			return nil
		}
		var ok bool
		window, ok = t.addReadLine(window, name, num, base, line, spans[num])
		if !ok {
			if len(t.r.Items) == 0 && !t.r.Failed() {
				t.r.Status = "limit"
				t.r.Error = "no hit range fits; increase max-bytes or reduce context"
			} else {
				t.r.Truncated = true
			}
			return io.EOF
		}
		if num == merged[0].last {
			window = nil
			merged = merged[1:]
			if len(merged) == 0 {
				return io.EOF
			}
		}
		return nil
	})
	if err == io.EOF {
		return nil
	}
	if err == nil && lastSeen < lastHit {
		return errMissingHit
	}
	return err
}

// Full lines share path and start-line metadata within each window.
func (t *task) addReadLine(window *Item, name string, num, base int, line []byte, span *Span) (*Item, bool) {
	if len(line) <= t.space {
		text := string(line)
		if window != nil {
			b, _ := json.Marshal(text)
			if len(b)+1 <= t.space {
				window.Lines = append(window.Lines, text)
				t.space -= len(b) + 1
				return window, true
			}
		} else {
			item := Item{Path: name, Line: num, Lines: []string{text}}
			b, _ := json.Marshal(item)
			if len(b)+1 <= t.space {
				t.r.Items = append(t.r.Items, item)
				t.space -= len(b) + 1
				return &t.r.Items[len(t.r.Items)-1], true
			}
		}
	}
	hit := [2]int{}
	if span != nil {
		a, z := span.Match[0]-base, span.Match[1]-base
		boundary := func(i int) bool { return i == len(line) || i >= 0 && i < len(line) && utf8.RuneStart(line[i]) }
		if a <= z && boundary(a) && boundary(z) {
			hit = [2]int{a, z}
		}
	}
	if !t.excerpt(Item{Path: name, Line: num}, line, base, hit, 48) {
		return nil, false
	}
	t.r.ContextOmitted = true
	return nil, true
}
