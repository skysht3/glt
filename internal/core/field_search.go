package core

import (
	"bufio"
	"context"
)

func (e *Engine) searchFields(ctx context.Context, tasks []*task) error {
	j := tasks[0].job
	space := tasks[0].space
	p := new(projection)
	for _, t := range tasks {
		_ = p.want(*t.job.Field, true)
	}
	search := func(record int, value any) {
		for _, t := range tasks {
			if t.done {
				continue
			}
			v, _, _ := lookup(value, *t.job.Field)
			if s, ok := v.(string); ok {
				if t.job.Count || t.job.All {
					t.locateUnit(Item{Path: j.Path, Line: record}, 0, []byte(s), "")
				} else {
					t.locate(j.Path, record, 0, []byte(s))
				}
			}
		}
	}
	var err error
	if j.Format == "jsonl" {
		f, openErr := e.regular(j.Path)
		if openErr != nil {
			return openErr
		}
		defer f.Close()
		err = scanLines(ctx, bufio.NewReaderSize(f, 64<<10), func(record, _ int, line []byte) error {
			v, err := parseJSON(ctx, line, false, p)
			if err != nil {
				return problem("record %d: %v", record, err)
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
		if err != nil {
			// As with a raw single-file search, invalid input invalidates
			// the whole file, including a page filled before the error.
			*t.r = Result{Op: "search"}
			t.space = space
			t.reject(err)
		} else if t.job.Count {
			t.r.Count = &t.seen
		}
		if err == nil && t.seen == 0 {
			t.r.Status = "no_match"
		}
	}
	return nil
}
