package core

import (
	"io/fs"
	"strings"
	"testing"
	"unicode/utf8"
)

type shortenedOnReopen struct{ *observed }

func (f shortenedOnReopen) Open(name string) (fs.File, error) {
	if name == "log" && f.opens.Load() > 0 {
		return f.observed.Open("short")
	}
	return f.observed.Open(name)
}

func TestKeepSearchItemsWhenHitLineDisappears(t *testing.T) {
	e := fixture(t, map[string]string{"log": "前\r\n判断\r\n", "short": "前\r\n"}, DefaultBudget)
	e.tree = shortenedOnReopen{&observed{FS: e.tree}}
	r := run(t, e,
		Job{Op: "search", ID: "s", Path: "log", Patterns: []string{"判断"}, OmitItems: true},
		Job{Op: "read", HitsFrom: "s", Before: 1})
	if r[1].Status != "incomplete" || len(r[1].Issues) != 1 || r[1].Issues[0].Reason != "source_changed" ||
		r[0].ItemsOmitted != 0 || len(r[0].Items) != 1 || r[0].Items[0].Text != "判断" {
		t.Fatalf("%+v", r)
	}
}

func TestLongSearchPreservesLateMatch(t *testing.T) {
	prefix := "other\r\n" + strings.Repeat("前", 50000)
	body := prefix + "判断" + strings.Repeat("後", 5000) + "\r\n"
	for _, budget := range []int{512, DefaultBudget} {
		e := fixture(t, map[string]string{"x.jsonl": body}, budget)
		for _, before := range []int{0, 1} {
			r := run(t, e, Job{Op: "search", Path: "x.jsonl", Patterns: []string{"判断"}, Before: before})[0]
			if r.Failed() || len(r.Items) != 1 {
				t.Fatalf("%+v", r)
			}
			item := r.Items[0]
			if item.Line != 2 || !item.Clipped || !strings.Contains(item.Text, "判断") || item.Span.MatchClipped ||
				item.Span.Match != [2]int{len(prefix), len(prefix) + len("判断")} || item.Text != body[item.Span.Text[0]:item.Span.Text[1]] {
				t.Fatalf("%+v", item)
			}
		}
	}
}

func TestMatchLongerThanBudget(t *testing.T) {
	e := fixture(t, map[string]string{"x": "prefix" + strings.Repeat("🪐", 1000)}, 512)
	r := run(t, e, Job{Op: "search", Path: "x", Regex: true, Patterns: []string{"🪐+"}})[0]
	item := r.Items[0]
	if !item.Span.MatchClipped || item.Span.Match != [2]int{6, 4006} || !strings.HasPrefix(item.Text, "🪐") || !utf8.ValidString(item.Text) {
		t.Fatalf("%+v", item)
	}
}

func TestExcerptPagination(t *testing.T) {
	e := fixture(t, map[string]string{"x": "前🙂判断後そして判断末\r\n次判断"}, 512)
	n := 1
	j := Job{Op: "search", Path: "x", Chars: &n, Patterns: []string{"判断"}, Limit: 1}
	for i, want := range []string{"🙂判断後", "て判断末", "次判断"} {
		r := run(t, e, j)[0]
		if len(r.Items) != 1 || r.Items[0].Text != want || r.Truncated != (i < 2) {
			t.Fatalf("page %d: %+v", i, r)
		}
		if i < 2 && r.NextOffset != i+1 {
			t.Fatal(r.NextOffset)
		}
		j.Offset = r.NextOffset
	}
}

func TestFieldSearch(t *testing.T) {
	files := map[string]string{
		"a.jsonl":   `{"body":"\\u5224\\u65ad","args":"判断"}` + "\n" + `{"body":"前\u5224\u65ad後"}` + "\n" + `{"body":null}`,
		"a.json":    `{"body":"前判断後"}`,
		"a.yaml":    "body: 前判断後",
		"a.toml":    "body = \"前判断後\"",
		"bad.jsonl": `{"body":"判断"}` + "\n" + `{"body":"重複","body":"別"}`,
	}
	e := fixture(t, files, DefaultBudget)
	field, n := "/body", 0
	j := Job{Op: "search", Path: "a.jsonl", Field: &field, Chars: &n, Patterns: []string{"判断"}}
	for _, path := range []string{"a.jsonl", "a.json", "a.yaml", "a.toml"} {
		j.Path = path
		r := run(t, e, j)[0]
		if len(r.Items) != 1 {
			t.Fatalf("%s: %+v", path, r)
		}
		it := r.Items[0]
		if it.Text != "判断" || *it.Span.Field != field || it.Span.Match != [2]int{3, 9} || (path == "a.jsonl" && it.Line != 2) {
			t.Fatalf("%s: %+v", path, it)
		}
	}
	j.Path = "bad.jsonl"
	if r := run(t, e, j)[0]; !r.Failed() || len(r.Items) != 0 || !strings.Contains(r.Error, "record 2") {
		t.Fatal(r)
	}
}

func TestReadSearchHitsInBatch(t *testing.T) {
	e := fixture(t, map[string]string{"a": "first\n判断\nmiddle\n判断\nlast\n", "b": "判断\nelse"}, DefaultBudget)
	n := 1
	search := Job{Op: "search", ID: "s", Patterns: []string{"判断"}, Chars: &n, OmitItems: true}
	read := Job{Op: "read", HitsFrom: "s", Before: 1, AfterLines: 1}
	r := run(t, e, read, search)
	if r[1].ItemsOmitted != 3 || len(r[1].Items) != 0 || len(r[0].Items) != 2 ||
		strings.Join(r[0].Items[0].Lines, "|") != "first|判断|middle|判断|last" ||
		strings.Join(r[0].Items[1].Lines, "|") != "判断|else" {
		t.Fatalf("%+v", r)
	}
	search.Limit = 1
	r = run(t, e, search, read)
	if !r[0].Truncated || r[0].ItemsOmitted != 0 || len(r[1].Items) != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestReadHitsNoRoom(t *testing.T) {
	e := fixture(t, map[string]string{
		strings.Repeat("a", 50): strings.Repeat("前", 500) + "\r\nh",
		"b":                     "h",
	}, 2*(overhead+128)+4)
	r := run(t, e,
		Job{Op: "search", ID: "s", Patterns: []string{"h"}, OmitItems: true},
		Job{Op: "read", HitsFrom: "s", Before: 1})
	if r[1].Status != "limit" || len(r[1].Items) != 0 || len(r[0].Items) != 2 || r[0].ItemsOmitted != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestSharedFieldRecordScan(t *testing.T) {
	e := fixture(t, map[string]string{"x.jsonl": `{"a":"判断","b":"確認"}`}, DefaultBudget)
	o := &observed{FS: e.tree}
	e.tree = o
	a, b := "/a", "/b"
	r := run(t, e, Job{Op: "search", Path: "x.jsonl", Field: &a, Patterns: []string{"判断"}},
		Job{Op: "search", Path: "x.jsonl", Field: &b, Patterns: []string{"確認"}, Count: true})
	if len(r[0].Items) != 1 || r[1].Count == nil || *r[1].Count != 1 || o.opens.Load() != 1 {
		t.Fatalf("opens=%d, results=%+v", o.opens.Load(), r)
	}
}

func TestOccurrenceBound(t *testing.T) {
	e := fixture(t, map[string]string{"x": strings.Repeat("a", maxOccurrences+1)}, 4<<20)
	n := 0
	j := Job{Op: "search", Path: "x", Chars: &n, Patterns: []string{"a"}}
	r := run(t, e, j)[0]
	if len(r.Items) != maxOccurrences || !r.MatchLimit || !r.Incomplete || r.Truncated {
		t.Fatalf("items=%d incomplete=%v cap=%v truncated=%v", len(r.Items), r.Incomplete, r.MatchLimit, r.Truncated)
	}
}
