package core

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"
)

type deniedFS struct{ *observed }

func (f deniedFS) Open(name string) (fs.File, error) {
	if name == "e" {
		return nil, fs.ErrPermission
	}
	return f.observed.Open(name)
}
func (f deniedFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == "sub" {
		return nil, fs.ErrPermission
	}
	return f.observed.ReadDir(name)
}
func TestSearchIssuesAndPaging(t *testing.T) {
	before := "hit\nhit\n" + strings.Repeat("x", 9000)
	e := fixture(t, map[string]string{"a": "hit", "b": before + "\xff", "c": before + "\x00", "d": "hit\n" + strings.Repeat("x", 1<<20+1), "e": "hit", "f": "hit\nhit", "g": "\xff", "sub/h": "hit", "z": "hit"}, 8192)
	o := &observed{FS: e.tree}
	e.tree = deniedFS{o}
	q := Job{Op: "search", Patterns: []string{"hit"}, Limit: 1}
	count := Job{Op: "search", Patterns: q.Patterns, Count: true}
	r := run(t, e, q, count, Job{Op: "files"})
	if r[0].Status != "incomplete" || !r[0].Incomplete || r[0].NextOffset != 1 || len(r[0].Items) != 1 || r[0].Items[0].Path != "a" || r[0].Skipped != 4 {
		t.Fatal(r[0])
	}
	if !r[1].Incomplete || r[1].Count == nil || *r[1].Count != 4 || r[1].Skipped != 6 || r[1].SkippedBinary != 1 {
		t.Fatal(r[1])
	}
	want := []Issue{{Path: "b", Reason: "invalid_utf8"}, {Path: "c", Reason: "binary"}, {Path: "d", Reason: "line_too_long"}, {Path: "e", Reason: "denied"}, {Path: "g", Reason: "invalid_utf8"}, {Path: "sub", Reason: "denied"}}
	for i, w := range want {
		if r[1].Issues[i] != w {
			t.Fatal(r[1])
		}
	}
	if r[2].Skipped != 1 || len(r[2].Items) != 8 || o.dirs.Load() != 1 || o.opens.Load() != 7 {
		t.Fatal(r[2], o.dirs.Load(), o.opens.Load())
	}
	for i, w := range []Item{{Path: "a", Line: 1}, {Path: "f", Line: 1}, {Path: "f", Line: 2}, {Path: "z", Line: 1}} {
		q.Offset = i
		page := run(t, e, q)[0]
		if len(page.Items) != 1 || page.Items[0].Path != w.Path || page.Items[0].Line != w.Line || page.Truncated != (i < 3) || i < 3 && page.NextOffset != i+1 {
			t.Fatal(page)
		}
	}
	q.Path = "b"
	q.Offset = 0
	if single := run(t, e, q)[0]; single.Status != "unsupported" || len(single.Items) != 0 || !single.Incomplete || single.Truncated || single.Issues[0] != want[0] {
		t.Fatal(single)
	}
}
func TestSearchBoundedIssues(t *testing.T) {
	files := map[string]string{"z": "hit" + strings.Repeat("<", 1024) + "\nhit"}
	for i := range 100 {
		files[fmt.Sprintf("%03d%s", i, strings.Repeat("&", 60))] = "\xff"
	}
	e := fixture(t, files, 772)
	q := Job{Op: "search", Patterns: []string{"hit"}}
	for _, r := range run(t, e, q, q) {
		if !r.Incomplete || r.Skipped != 100 || len(r.Issues) > 8 || !r.Truncated || r.NextOffset != 1 || !r.Items[0].Clipped {
			t.Fatal(r)
		}
	}
}

func TestSharedContextRollback(t *testing.T) {
	e := fixture(t, map[string]string{"a": "x\nhit\n" + strings.Repeat("a", 9000) + "\xff", "b": "a\r\nhit\nx\nhit\ny\nz\nend\nhit"}, 4096)
	o := &observed{FS: e.tree}
	e.tree = o
	j := Job{Op: "search", Patterns: []string{"hit"}, Before: 1, AfterLines: 1, Limit: 2}
	r := run(t, e, j, Job{Op: "search", Patterns: j.Patterns, Count: true})
	if !r[0].Incomplete || r[0].NextOffset != 2 || len(r[0].Items) != 1 || fmt.Sprint(r[0].Items[0].Hits) != "[2 4]" || strings.Join(r[0].Items[0].Lines, ",") != "a,hit,x,hit,y" || *r[1].Count != 3 || o.opens.Load() != 2 {
		t.Fatal(r)
	}
	j.Offset = 2
	if p := run(t, e, j)[0]; p.Truncated || len(p.Items) != 1 || p.Items[0].Line != 7 {
		t.Fatal(p)
	}
}
func TestWindowBudget(t *testing.T) {
	for budget := 512; budget < 1600; budget += 31 {
		e := fixture(t, map[string]string{"x": strings.Repeat("<&>日\nhit\n", 30)}, budget)
		j := Job{Op: "search", Patterns: []string{"hit"}, Before: 2, AfterLines: 4}
		total := 0
		for {
			r := run(t, e, j)[0]
			for _, it := range r.Items {
				total += max(1, len(it.Hits))
			}
			if !r.Truncated {
				break
			}
			if r.NextOffset <= j.Offset {
				t.Fatal(r)
			}
			j.Offset = r.NextOffset
		}
		if total != 30 {
			t.Fatal(total)
		}
	}
}
