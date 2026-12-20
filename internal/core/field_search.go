package core

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"strconv"
)

func (e *Engine) searchFields(ctx context.Context, tasks []*task) error {
	j := tasks[0].job
	space := tasks[0].space
	p := new(projection)
	tolerant := false
	for _, t := range tasks {
		tolerant = tolerant || t.job.SkipInvalid
		_ = p.want(*t.job.Field, true)
	}
	search := func(record int, value any) {
		for _, t := range tasks {
			if t.done {
				continue
			}
			v, _, _ := lookup(value, *t.job.Field)
			if t.job.Each != nil {
				if a, ok := v.([]any); ok {
					t.locateElements(Item{Path: j.Path, Line: record}, a)
				}
			} else if s, ok := v.(string); ok {
				if t.job.Count || t.job.All {
					t.locateUnit(Item{Path: j.Path, Line: record}, 0, []byte(s), "")
				} else {
					t.locate(j.Path, record, 0, []byte(s))
				}
			}
		}
	}
	var err, strictErr error
	if j.Format == "jsonl" {
		f, openErr := e.regular(j.Path)
		if openErr != nil {
			return openErr
		}
		defer f.Close()
		err = scanLines(ctx, bufio.NewReaderSize(f, 64<<10), func(record, _ int, line []byte) error {
			v, err := parseJSON(ctx, line, false, p)
			if err != nil {
				// Only relax JSON syntax. Keep resource limits, duplicate keys,
				// decoding errors and cancellation fatal for every job.
				if !tolerant || ctx.Err() != nil || json.Valid(line) {
					return problem("record %d: %v", record, err)
				}
				if strictErr == nil {
					strictErr = problem("record %d: %v", record, err)
				}
				for _, t := range tasks {
					if !t.job.SkipInvalid {
						t.done = true
						continue
					}
					t.r.Incomplete = true
					t.r.Skipped++
					if len(t.r.Issues) < 8 {
						t.r.Issues = append(t.r.Issues, Issue{Line: record, Reason: "invalid_json"})
					}
				}
				return nil
			}
			search(record, v)
			return nil
		})
	} else {
		var b []byte
		var v any
		if b, err = e.source(ctx, j.Path, "", 4<<20); err == nil {
			v, err = parseData(ctx, b, j.Format, p)
		}
		if err == nil {
			search(0, v)
		}
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	for _, t := range tasks {
		failure := err
		// A tolerant sibling may have continued to a later fatal record.
		if strictErr != nil && !t.job.SkipInvalid && ctx.Err() == nil {
			failure = strictErr
		}
		if failure != nil {
			// As with a raw single-file search, invalid input invalidates
			// the whole file, including a page filled before the error.
			*t.r = Result{Op: "search"}
			t.space = space
			t.reject(failure)
			continue
		}
		if t.job.Count {
			t.r.Count = &t.seen
		}
		if t.r.Skipped > 0 {
			if !t.r.Failed() {
				t.r.Status = "incomplete"
				t.r.Error = "invalid JSONL records skipped"
			}
			t.fitIssues()
		} else if t.seen == 0 {
			t.r.Status = "no_match"
		}
	}
	return nil
}

// Select the first witness for each pattern in array order. Never concatenate
// strings: anchors, phrases and offsets all belong to one decoded value.
func (t *task) locateElements(item Item, elements []any) {
	path, _ := pointer(*t.job.Each)
	found := make([]bool, len(t.job.Patterns))
	left := len(found)
	var values []evidence
	for index, element := range elements {
		v, _ := lookupParts(element, path)
		value, ok := v.(string)
		if !ok {
			continue
		}
		source := []byte(value)
		var hits [][2]int
		for i, done := range found {
			if done {
				continue
			}
			var hit [2]int
			if len(t.terms) > 0 {
				start := bytes.Index(source, t.terms[i])
				if start < 0 {
					continue
				}
				hit = [2]int{start, start + len(t.terms[i])}
			} else {
				match := t.regexps[i].FindIndex(source)
				if match == nil {
					continue
				}
				hit = [2]int(match)
			}
			found[i] = true
			left--
			hits = append(hits, hit)
		}
		if len(hits) > 0 {
			ptr := *t.job.Field + "/" + strconv.Itoa(index) + *t.job.Each
			values = append(values, evidence{source, 0, &ptr, hits})
		}
		if left == 0 {
			if t.takeUnit() {
				t.emitFragments(item, values, "", false)
			}
			return
		}
	}
}
