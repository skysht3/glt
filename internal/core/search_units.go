package core

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"slices"
)

// locateUnit counts one result per matched line, field value, or section.
func (t *task) locateUnit(item Item, base int, source []byte, section string) {
	if !t.matches(source) {
		return
	}
	if !t.takeUnit() {
		return
	}
	var hit [2]int
	meta := Span{Section: section}
	if t.job.All {
		var selected [][2]int
		hit, meta.ProximityLimited, selected = t.closest(source)
		if t.job.Split {
			t.emitFragments(item, []evidence{{source, base, t.job.Field, selected}}, section, meta.ProximityLimited)
			return
		}
	} else {
		hit = t.first(source)
	}
	if !t.excerptSpan(item, source, base, hit, t.radius(), meta) {
		t.unitLimit()
	}
}

func (t *task) takeUnit() bool {
	t.seen++
	if t.job.Count || t.seen <= t.job.Offset {
		return false
	}
	if t.job.Limit > 0 && len(t.r.Items) >= t.job.Limit {
		t.stop()
		return false
	}
	return true
}
func (t *task) radius() int {
	if t.job.Chars != nil {
		return *t.job.Chars
	}
	return 48
}
func (t *task) unitLimit() {
	if len(t.r.Items) > 0 {
		t.stop()
	} else {
		t.excerptLimit()
	}
}

// For each pattern, both starts and ends of its non-overlapping matches
// increase. Advancing the earliest start enumerates candidate windows
// without pairing every match of each pattern with every other match.
func (t *task) closest(source []byte) ([2]int, bool, [][2]int) {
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
	var selected [][2]int
	if t.job.Split {
		selected = make([][2]int, len(groups))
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
			for i := range selected {
				selected[i] = groups[i][0]
			}
		}
		groups[earliest] = groups[earliest][1:]
		if len(groups[earliest]) == 0 {
			return best, limited, selected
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

// Keep a page boundary between units, never between evidence for two terms.
type Fragment struct {
	Text             string   `json:"text"`
	TextBytes        [2]int   `json:"text_bytes"`
	Matches          [][2]int `json:"matches"`
	Field            *string  `json:"field,omitempty"`
	Section          string   `json:"section,omitempty"`
	GapBefore        int      `json:"gap_before,omitempty"`
	Clipped          bool     `json:"clipped,omitempty"`
	ProximityLimited bool     `json:"proximity_limited,omitempty"`
}

type evidence struct {
	source []byte
	base   int
	field  *string
	hits   [][2]int
}

func (t *task) emitFragments(item Item, values []evidence, section string, limited bool) {
	for _, v := range values {
		slices.SortFunc(v.hits, func(a, b [2]int) int { return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1])) })
	}
	for radius := t.radius(); ; radius /= 2 {
		page := item
		var parts []Fragment
		room := t.space
		for _, v := range values {
			first := len(parts)
			var part *Fragment
			for _, hit := range v.hits {
				lo, hi := runeWindow(v.source, hit, radius)
				lo += v.base
				hi += v.base
				if part == nil || lo > part.TextBytes[1] {
					gap := 0
					if part != nil {
						gap = lo - part.TextBytes[1]
					}
					parts = append(parts, Fragment{Field: v.field, Section: section, GapBefore: gap, TextBytes: [2]int{lo, hi}, ProximityLimited: limited})
					part = &parts[len(parts)-1]
				}
				part.TextBytes[1] = max(part.TextBytes[1], hi)
				part.Matches = append(part.Matches, [2]int{v.base + hit[0], v.base + hit[1]})
			}
			for i := first; i < len(parts); i++ {
				f := &parts[i]
				lo, hi := f.TextBytes[0]-v.base, f.TextBytes[1]-v.base
				room -= hi - lo
				if room < 0 {
					break
				}
				f.Text = string(v.source[lo:hi])
				f.Clipped = lo > 0 || hi < len(v.source)
				page.Clipped = page.Clipped || f.Clipped
			}
			if room < 0 {
				break
			}
		}
		if room >= 0 {
			page.Excerpt = &Excerpt{Fragments: parts}
			encoded, _ := json.Marshal(page)
			if len(encoded)+1 <= t.space {
				t.space -= len(encoded) + 1
				t.r.Items = append(t.r.Items, page)
				return
			}
		}
		if radius == 0 {
			t.unitLimit()
			return
		}
	}
}
