package core

import (
	"encoding/json"
	"strconv"
)

// Shared leading context, bounded to 1 MiB even for very long lines.
type history struct {
	size  int
	lines [][]byte
	large [256]bool
}

func (h *history) push(n int, line []byte) {
	i := n % h.size
	h.large[i] = len(line) > MaxInput/h.size
	if h.large[i] {
		h.lines[i] = nil
	} else {
		if cap(h.lines[i]) < len(line) {
			h.lines[i] = make([]byte, len(line))
		}
		h.lines[i] = append(h.lines[i][:0], line...)
	}
}

// A context page counts matches, not windows. A file is still provisional
// until scan validates its last byte, including after the page fills.
func (t *task) contextLine(name string, n, base int, line []byte, h *history) {
	hit := t.matches(line)
	if hit && t.seen < t.job.Offset {
		t.seen++
		return
	}
	var prev *Item
	end := 0
	if len(t.r.Items) > t.before.items {
		p := &t.r.Items[len(t.r.Items)-1]
		if len(p.Hits) > 0 {
			prev = p
			end = p.Line + len(p.Lines) - 1
		}
	}
	// A hit on the next page cuts context only inside the last
	// returned hit's trailing range in this file.
	trailing := prev != nil && n <= prev.Hits[len(prev.Hits)-1]+t.job.AfterLines
	if hit && t.job.Limit > 0 && t.seen-t.job.Offset >= t.job.Limit {
		t.endContext(trailing)
		return
	}
	if !hit && (!trailing || n > end+1) {
		return
	}
	start := n
	if hit {
		start = max(1, n-t.job.Before, end+1)
	}
	// Charge individual strings once, without re-encoding a growing window.
	join := prev != nil && start == end+1
	cost := 0
	if !join {
		b, _ := json.Marshal(Item{Path: name, Line: start, Lines: []string{""}, Hits: []int{n}})
		cost = len(b) - 1
	} else if hit {
		cost = len(strconv.Itoa(n)) + 1
	}
	for i := start; i <= n; i++ {
		var s string
		if i == n {
			if len(line) > t.space {
				cost = t.space + 1
				break
			}
			s = string(line)
		} else {
			if h.large[i%h.size] {
				cost = t.space + 1
				break
			}
			s = string(h.lines[i%h.size])
		}
		b, _ := json.Marshal(s)
		cost += len(b) + 1
		if cost > t.space {
			break
		}
	}
	if cost > t.space {
		if !hit {
			t.r.ContextOmitted = true
			return
		}
		if t.seen > t.job.Offset {
			t.endContext(trailing)
			return
		}
		// Fall back to an ordinary (possibly clipped) match so a page advances.
		t.r.ContextOmitted = true
		t.add(name, n, base, line)
		return
	}
	if !join {
		t.r.Items = append(t.r.Items, Item{Path: name, Line: start})
		prev = &t.r.Items[len(t.r.Items)-1]
	}
	for i := start; i < n; i++ {
		prev.Lines = append(prev.Lines, string(h.lines[i%h.size]))
	}
	prev.Lines = append(prev.Lines, string(line))
	if hit {
		prev.Hits = append(prev.Hits, n)
		t.seen++
	}
	t.space -= cost
}

func (t *task) endContext(trailing bool) {
	t.done = true
	t.r.Truncated = true
	t.r.NextOffset = t.seen
	t.r.ContextOmitted = t.r.ContextOmitted || trailing
}
