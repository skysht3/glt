package core

import (
	"bytes"
	"context"
)

// locateUnit counts one result per matched line, field value, or section.
func (t *task) locateUnit(item Item, base int, source []byte, section string) {
	if !t.matches(source) {
		return
	}
	t.seen++
	if t.job.Count || t.seen <= t.job.Offset {
		return
	}
	if t.job.Limit > 0 && len(t.r.Items) >= t.job.Limit {
		t.stop()
		return
	}
	var hit [2]int
	meta := Span{Section: section}
	if t.job.All {
		hit, meta.ProximityLimited = t.closest(source)
	} else {
		hit = t.first(source)
	}
	radius := 48
	if t.job.Chars != nil {
		radius = *t.job.Chars
	}
	if !t.excerptSpan(item, source, base, hit, radius, meta) {
		if len(t.r.Items) > 0 {
			t.stop()
		} else {
			t.excerptLimit()
		}
	}
}

// For each pattern, both starts and ends of its non-overlapping matches
// increase. Advancing the earliest start enumerates candidate windows
// without pairing every match of each pattern with every other match.
func (t *task) closest(source []byte) ([2]int, bool) {
	groups := make([][][2]int, 0, len(t.terms)+len(t.regexps))
	limited := false
	add := func(group [][2]int) {
		if len(group) > maxOccurrences {
			group = group[:maxOccurrences]
			limited = true
		}
		groups = append(groups, group)
	}
	for _, term := range t.terms {
		var group [][2]int
		for from := 0; len(group) <= maxOccurrences; {
			i := bytes.Index(source[from:], term)
			if i < 0 {
				break
			}
			start := from + i
			from = start + len(term)
			group = append(group, [2]int{start, from})
		}
		add(group)
	}
	for _, re := range t.regexps {
		var group [][2]int
		for _, hit := range re.FindAllIndex(source, maxOccurrences+1) {
			group = append(group, [2]int(hit))
		}
		add(group)
	}
	best := [2]int{0, len(source) + 1}
	for {
		left, right, earliest := len(source)+1, 0, 0
		for i, group := range groups {
			hit := group[0]
			if hit[0] < left {
				left, earliest = hit[0], i
			}
			right = max(right, hit[1])
		}
		if right-left < best[1]-best[0] {
			best = [2]int{left, right}
		}
		groups[earliest] = groups[earliest][1:]
		if len(groups[earliest]) == 0 {
			return best, limited
		}
	}
}

func (e *Engine) searchSections(ctx context.Context, tasks []*task) error {
	name := tasks[0].job.Path
	source, err := e.source(ctx, name, "", MaxInput)
	if err != nil {
		return err
	}
	doc, err := parseMD(ctx, source)
	if err != nil {
		for _, t := range tasks {
			t.reject(err)
		}
		return nil
	}
	for i, h := range doc.headings {
		if err := ctx.Err(); err != nil {
			return err
		}
		start, end := doc.starts[h.Line-1], len(source)
		if i+1 < len(doc.headings) {
			end = doc.starts[doc.headings[i+1].Line-1]
		}
		for _, t := range tasks {
			if !t.done {
				t.locateUnit(Item{Path: name, Line: h.Line}, start, source[start:end], h.Slug)
			}
		}
		if !active(tasks) {
			break
		}
	}
	for _, t := range tasks {
		if t.job.Count {
			t.r.Count = &t.seen
		}
		if t.seen == 0 {
			t.r.Status = "no_match"
		}
	}
	return nil
}
