package core

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"flag"
	"io"
	"strings"
)

type csvSourceError struct {
	error
	side string
}

func (e *csvSourceError) Unwrap() error { return e.error }

type csvCounts struct {
	Rows          int `json:"rows"`
	OnlyKeys      int `json:"only_keys"`
	DuplicateKeys int `json:"duplicate_keys"`
	MissingRows   int `json:"missing_rows"`
	ReviewRows    int `json:"review_rows"`
}

type csvLines struct {
	Left    []int `json:"left"`
	Right   []int `json:"right"`
	Missing bool  `json:"missing,omitempty"`
}

type csvReport struct {
	MatchedKeys int         `json:"matched_keys"`
	ReviewKeys  int         `json:"review_keys"`
	Left        csvCounts   `json:"left"`
	Right       csvCounts   `json:"right"`
	Lines       *[]csvLines `json:"lines,omitempty"`
}

// Counts alone need neither per-record positions nor stable group order.
type csvIndex struct {
	counts  map[string][2]int
	missing [2]int
	byKey   map[string]int
	groups  []csvLines
}

func (idx *csvIndex) read(ctx context.Context, b []byte, key, side string) error {
	if bytes.IndexByte(b, 0) >= 0 || bytes.Count(b, []byte(",")) > 200000 {
		return problem("%s CSV: NUL or more than 200000 commas", side)
	}
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))))
	r.ReuseRecord = true
	column := -1
	for n := 0; ; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		row, err := r.Read()
		if err == io.EOF {
			if n == 0 {
				return problem("%s CSV: missing header", side)
			}
			return nil
		}
		if err != nil {
			var parse *csv.ParseError
			if errors.As(err, &parse) {
				return problem("%s CSV line %d: %s", side, parse.Line, parse.Err)
			}
			return err
		}
		if n == 0 {
			for i, name := range row {
				if name == key {
					if column >= 0 {
						return problem("%s CSV: duplicate key column", side)
					}
					column = i
				}
			}
			if column < 0 {
				return problem("%s CSV: key column not found", side)
			}
			continue
		}
		if n > 50000 {
			return problem("%s CSV exceeds 50000 data records", side)
		}
		value := row[column]
		if idx.counts != nil {
			sideIndex := 0
			if side == "right" {
				sideIndex = 1
			}
			if value == "" {
				idx.missing[sideIndex]++
				continue
			}
			counts := idx.counts[value]
			counts[sideIndex]++
			idx.counts[value] = counts
			continue
		}
		line, _ := r.FieldPos(0)
		i, found := idx.byKey[value]
		if !found {
			i = len(idx.groups)
			if value != "" {
				idx.byKey[strings.Clone(value)] = i
			}
			idx.groups = append(idx.groups, csvLines{Left: []int{}, Right: []int{}, Missing: value == ""})
		}
		g := &idx.groups[i]
		if side == "left" {
			g.Left = append(g.Left, line)
		} else {
			g.Right = append(g.Right, line)
		}
	}
}

func (c *csvCounts) add(n, other int, missing bool) {
	c.Rows += n
	if missing {
		c.MissingRows += n
	} else if n > 0 && other == 0 {
		c.OnlyKeys++
	}
	if !missing && n > 1 {
		c.DuplicateKeys++
	}
	if n != 1 || other != 1 {
		c.ReviewRows += n
	}
}

// Only inspect the prefix consumed by flag.Parse. A standalone key option
// takes the next token as its value even when that token is "--".
func csvTerminated(prefix []string) bool {
	for i := 0; i < len(prefix); i++ {
		switch prefix[i] {
		case "-key", "--key":
			i++
		case "--":
			return true
		}
	}
	return false
}

func (e *Engine) compareCSV(ctx context.Context, j Job) (string, error) {
	if len(j.Args) == 0 || j.Args[0] != "compare" || j.Input != "" || j.InputFrom != "" {
		return "", problem("csv compare requires --key COLUMN and two files")
	}
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var key string
	fs.Func("key", "", func(s string) error {
		if key != "" || s == "" {
			return errArgs
		}
		key = s
		return nil
	})
	lines := fs.Bool("lines", false, "")
	const usage = "usage: csv compare --key COLUMN [--lines] LEFT RIGHT"
	if fs.Parse(j.Args[1:]) != nil || key == "" {
		return "", problem(usage)
	}
	paths := fs.Args()
	// Accept only the exact trailing spelling after two paths. A flag
	// already set in the prefix (even --lines=false) must not be overridden.
	if len(paths) == 3 && paths[2] == "--lines" {
		prefix := j.Args[1 : len(j.Args)-len(paths)]
		specified := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "lines" {
				specified = true
			}
		})
		if specified || csvTerminated(prefix) {
			return "", problem(usage)
		}
		*lines = true
		paths = paths[:2]
	}
	if len(paths) != 2 {
		return "", problem(usage)
	}
	var idx csvIndex
	if *lines {
		idx.byKey = make(map[string]int)
	} else {
		idx.counts = make(map[string][2]int)
	}
	for i, side := range []string{"left", "right"} {
		b, err := e.source(ctx, paths[i], "", 4<<20)
		if err != nil {
			return "", &csvSourceError{err, side}
		}
		if err = idx.read(ctx, b, key, side); err != nil {
			return "", err
		}
	}
	var report csvReport
	if !*lines {
		for _, c := range idx.counts {
			report.add(c[0], c[1], false)
		}
		report.add(idx.missing[0], 0, true)
		report.add(0, idx.missing[1], true)
	} else {
		review := idx.groups[:0]
		for _, g := range idx.groups {
			if report.add(len(g.Left), len(g.Right), g.Missing) {
				review = append(review, g)
			}
		}
		if review == nil {
			review = []csvLines{}
		}
		report.Lines = &review
	}
	return encoded(report)
}

func (report *csvReport) add(l, r int, missing bool) bool {
	report.Left.add(l, r, missing)
	report.Right.add(r, l, missing)
	if l > 0 && r > 0 {
		report.MatchedKeys++
	}
	if l == 1 && r == 1 {
		return false
	}
	if !missing {
		report.ReviewKeys++
	}
	return true
}
