package core

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Span offsets are half-open UTF-8 byte ranges. With Field set they are
// relative to the decoded string; otherwise they are absolute file offsets.
type Span struct {
	Match            [2]int  `json:"match_bytes"`
	Text             [2]int  `json:"text_bytes"`
	Field            *string `json:"field,omitempty"`
	Section          string  `json:"section,omitempty"`
	ProximityLimited bool    `json:"proximity_limited,omitempty"`
	MatchClipped     bool    `json:"match_clipped,omitempty"`
}

func (t *task) excerptLimit() {
	t.done = true
	t.r.Status = "limit"
	t.r.Error = "match or path exceeds output budget; increase max-bytes"
}

func runeWindow(line []byte, hit [2]int, radius int) (int, int) {
	lo, hi := hit[0], hit[1]
	for n := 0; lo > 0 && n < radius; n++ {
		_, size := utf8.DecodeLastRune(line[:lo])
		lo -= size
	}
	for n := 0; hi < len(line) && n < radius; n++ {
		_, size := utf8.DecodeRune(line[hi:])
		hi += size
	}
	return lo, hi
}

func (t *task) excerpt(item Item, line []byte, base int, hit [2]int, radius int) bool {
	return t.excerptSpan(item, line, base, hit, radius, Span{})
}

func (t *task) excerptSpan(item Item, line []byte, base int, hit [2]int, radius int, span Span) bool {
	lo, hi := runeWindow(line, hit, radius)
	span.Match, span.Field = [2]int{base + hit[0], base + hit[1]}, t.job.Field
	item.Excerpt = &Excerpt{Span: &span}
	for {
		item.Clipped = lo > 0 || hi < len(line)
		item.Text = ""
		span.Text = [2]int{base + lo, base + hi}
		span.MatchClipped = hi < hit[1]
		meta, _ := json.Marshal(item)
		// The empty text field is omitted. Leave room for the field and
		// separator and account for escaping before allocating the string.
		room := t.space - len(meta) - len(`,"text":""`) - 1
		fits := true
		cut := hi
		if hi > lo {
			cut = lo
			for cut < hi {
				r, size := utf8.DecodeRune(line[cut:hi])
				room -= runeCost(r)
				if room < 0 {
					fits = false
					break
				}
				cut += size
			}
		}
		if fits {
			item.Text = string(line[lo:hi])
			b, _ := json.Marshal(item)
			if len(b)+1 > t.space {
				return false
			}
			t.space -= len(b) + 1
			t.r.Items = append(t.r.Items, item)
			return true
		}
		if lo < hit[0] || hi > hit[1] {
			radius /= 2
			lo, hi = runeWindow(line, hit, radius)
			continue
		}
		if cut == lo || len(t.r.Items) > 0 {
			return false
		}
		hi = cut
	}
}

func (t *task) compileOccurrences() string {
	var parts []string
	for _, p := range t.job.Patterns {
		if !t.job.Regex {
			p = regexp.QuoteMeta(p)
		}
		parts = append(parts, "(?:"+p+")")
	}
	query := strings.Join(parts, "|")
	if t.job.IgnoreCase {
		query = "(?i)" + query
	}
	re, err := regexp.Compile(query)
	if err != nil {
		return "invalid Go regular expression"
	}
	t.occurrences = re
	return ""
}

// Explicit excerpts page by non-overlapping occurrences. Cap the work done
// on one line/value even for dense and empty matches.
const maxOccurrences = 4096

func (t *task) locate(name string, num, base int, line []byte) {
	radius := 48
	if t.job.Chars != nil {
		radius = *t.job.Chars
	}
	n := maxOccurrences + 1
	if t.job.Limit > 0 {
		// Bound matching work for a small page even on very dense lines.
		left := min(max(0, t.job.Offset-t.seen), n)
		n = min(n, left+min(t.job.Limit-len(t.r.Items), n)+1)
	}
	matches := t.occurrences.FindAllIndex(line, n)
	for i, m := range matches {
		if i == maxOccurrences {
			t.r.Incomplete = true
			t.r.MatchLimit = true
			return
		}
		t.seen++
		if t.seen <= t.job.Offset {
			continue
		}
		if t.job.Limit > 0 && len(t.r.Items) >= t.job.Limit {
			t.stop()
			return
		}
		if !t.excerpt(Item{Path: name, Line: num}, line, base, [2]int(m), radius) {
			if len(t.r.Items) > 0 {
				t.stop()
			} else {
				t.excerptLimit()
			}
			return
		}
	}
}
