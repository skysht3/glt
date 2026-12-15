package core

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

func TestContextCompletion(t *testing.T) {
	for _, tc := range []struct {
		name, first, second string
		limit               int
		omitted             bool
	}{
		{"same", "lead\nhit\none\ntwo\nhit", "", 1, false},
		{"next-file", "lead\nhit\none\ntwo", "hit", 1, false},
		{"eof", "hit", "hit", 1, false},
		{"overlap", "hit\none\nhit\nend", "", 1, true},
		{"byte-page", "hit\none\ntwo\n" + strings.Repeat("x", 1500) + "hit", "", 0, false},
		{"byte-overlap", "hit\n" + strings.Repeat("x", 1500) + "hit", "", 0, true},
		{"sticky", "hit\n" + strings.Repeat("x", 1500) + "\ntwo\nhit", "", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := fixture(t, map[string]string{"a": tc.first, "b": tc.second}, 1024)
			q := Job{Op: "search", Patterns: []string{"hit"}, Before: 1, AfterLines: 2, Limit: tc.limit}
			r := run(t, e, q)[0]
			if !r.Truncated || r.NextOffset != 1 || r.ContextOmitted != tc.omitted || len(r.Items) != 1 {
				t.Fatalf("first: %+v", r)
			}
			q.Offset = r.NextOffset
			if p := run(t, e, q)[0]; p.Truncated || len(p.Items) != 1 || p.Failed() {
				t.Fatalf("next: %+v", p)
			}
		})
	}
}

func TestImpactLimitAndCandidates(t *testing.T) {
	for _, n := range []int{2, 128, 130} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			names := "func A(){}\nfunc B(){}\n"
			calls := strings.Repeat("A()\n", n)
			if n == 2 {
				calls += "B()\n"
			}
			e := fixture(t, map[string]string{"a.go": "package p\n" + names + "func TestUse(){\n" + calls + "}\n"}, DefaultBudget)
			j := Job{Op: "impact", Input: "--- a/a.go\n+++ b/a.go\n@@ -1,0 +2,2 @@\n+func A(){}\n+func B(){}\n"}
			r := reportFor(t, run(t, e, j)[0])
			c := r.Changes[0]
			want := "mapped"
			if n > 128 {
				want = "relation_limit"
			}
			if c.State != want || r.Partial != (n > 128) || len(c.Symbols) != 2 || len(c.Tests) != 1 || c.Tests[0] != "a.go#TestUse@4" || len(c.Relations) != min(128, len(strings.Fields(calls))) {
				t.Fatalf("state=%s partial=%t symbols=%d tests=%d edges=%d", c.State, r.Partial, len(c.Symbols), len(c.Tests), len(c.Relations))
			}
			for _, rel := range c.Relations {
				if rel.Line < 5 || rel.From != c.Tests[0] {
					t.Fatal(rel)
				}
			}
		})
	}
}

func TestImpactUniqueImports(t *testing.T) {
	for _, n := range []int{64, 65} {
		files := map[string]string{"base.ts": "export function F() {}\n"}
		for i := range n {
			files[fmt.Sprintf("m%02d.ts", i)] = "import {F} from './base'\nimport {G} from './base'\n"
		}
		e := fixture(t, files, DefaultBudget)
		r := reportFor(t, run(t, e, Job{Op: "impact", Input: "--- /dev/null\n+++ b/base.ts\n@@ -0,0 +1 @@\n+export function F() {}\n"})[0])
		a := r.Changes[0].Dependents
		if len(a) != 64 || r.Partial != (n > 64) || a[63] != "m63.ts" {
			t.Fatalf("partial=%t imports=%v", r.Partial, a)
		}
	}
}

func TestImpactRealLines(t *testing.T) {
	for _, tc := range []struct {
		body     string
		line     int
		mismatch bool
	}{
		{"", 1, true}, {"package p\n", 2, true}, {"package p\r\n", 2, true}, {"package p\n\n", 2, false}, {"package p\r\n\r\n", 2, false}, {"package p", 2, true},
	} {
		e := fixture(t, map[string]string{"x.go": tc.body}, DefaultBudget)
		for _, side := range []string{"old", "new"} {
			hunk := fmt.Sprintf("@@ -0,0 +%d @@\n+\n", tc.line)
			if side == "old" {
				hunk = fmt.Sprintf("@@ -%d +0,0 @@\n-\n", tc.line)
			}
			r := reportFor(t, run(t, e, Job{Op: "impact", Args: []string{"--old", "."}, Input: "--- a/x.go\n+++ b/x.go\n" + hunk})[0])
			if c := r.Changes[0]; (c.State == "content_mismatch") != tc.mismatch || c.Side != side {
				t.Errorf("%q: %+v", tc.body, c)
			}
		}
	}
}

func checkedLinks(t *testing.T, files map[string]string, doc string) ([]mdLink, int64) {
	t.Helper()
	e := fixture(t, files, DefaultBudget)
	o := &observed{FS: e.tree}
	e.tree = o
	job := Job{Op: "md", Args: []string{"--check"}, Input: doc}
	r := run(t, e, job, job)
	var links []mdLink
	if r[0].Failed() || r[0].Text != r[1].Text || json.Unmarshal([]byte(r[0].Text), &links) != nil {
		t.Fatal(r)
	}
	return links, o.opens.Load()
}

func TestMarkdownSharedTargets(t *testing.T) {
	for _, pair := range []string{"[a](b.md) [b](./b.md#part)", "[b](b.md#part) [a](./b.md)"} {
		doc := pair + " " + strings.Repeat("[a](b.md) ", 35) + "[x](日本.md#見出し) [y](b.md#other) [img](img.bin#invalid) ![img](img.bin)"
		links, opens := checkedLinks(t, map[string]string{"b.md": "# Part\n", "日本.md": "# 見出し\n", "img.bin": "\x00"}, doc)
		if opens != 3 || len(links) != 41 {
			t.Fatalf("opens=%d links=%d", opens, len(links))
		}
		for i, v := range links {
			want := "ok"
			if i == 38 {
				want = "unknown_anchor"
			}
			if i == 39 {
				want = "unavailable"
			}
			if v.Status != want {
				t.Fatalf("%d: %+v", i, v)
			}
		}
	}
}

func TestMarkdownTargetLimit(t *testing.T) {
	doc := strings.Repeat("[x](missing) ", 40)
	files := map[string]string{}
	for i := range 32 {
		file := fmt.Sprintf("file%d.md", i)
		files[file] = "# Yes"
		doc += "[z](" + file + ") "
	}
	doc += "[again](file0.md#yes) [m](missing#x)"
	links, opens := checkedLinks(t, files, doc)
	if len(links) != 74 || opens != 31 || links[39].Status != "unavailable" || links[70].Status != "ok" || links[71].Status != "unchecked" || links[72].Status != "ok" || links[73].Status != "unavailable" {
		t.Fatalf("opens=%d links=%v", opens, links)
	}
}

func TestMarkdownNativePaths(t *testing.T) {
	doc := `[a](sub\c.md) [b](sub%5Cc.md#sec) [c](./sub/c.md#sec) [d](../x) [e](../x#out) [f](sub/c.md/)`
	links, opens := checkedLinks(t, map[string]string{"sub/c.md": "# Sec"}, doc)
	native := "outside"
	if runtime.GOOS == "windows" {
		native = "ok"
	}
	if opens != 1 || len(links) != 6 {
		t.Fatal(opens, links)
	}
	for i, status := range []string{native, native, "ok", "outside", "outside", "unavailable"} {
		if links[i].Status != status {
			t.Errorf("%d: %+v", i, links[i])
		}
	}
}

func TestValueWarnings(t *testing.T) {
	e := fixture(t, map[string]string{"x.yaml": "x: 1", "x.toml": "x=1"}, DefaultBudget)
	for _, file := range []string{"x.yaml", "x.toml"} {
		for _, args := range [][]string{nil, {"--get", "/x"}, {"--size", ""}, {"--pick", "/x"}, {"--to", "json"}, {"--pick", "/x", "--to", "yaml"}, {"--hash"}, {"--compare", file}} {
			want := len(args) == 0 || strings.Contains(strings.Join(args, " "), "--to")
			r := run(t, e, Job{Op: "data", Args: append(args, file)})[0]
			if r.Failed() || (r.Warning != "") != want {
				t.Errorf("%s %v: %+v", file, args, r)
			}
		}
	}
}

func TestEventDetailOnce(t *testing.T) {
	var l eventLog
	l.feed([]byte(`{"Action":"build-output","ImportPath":"pkg","Output":"syntax error"}
{"Action":"output","Test":"A","Output":"warning: once"}
{"Action":"build-fail","ImportPath":"pkg"}
{"Action":"fail","Test":"A"}
{"Action":"build-output","ImportPath":"other","Output":"standalone"}
`))
	got := l.finish(true)
	for _, s := range []string{"syntax error", "warning: once", "standalone", "FAIL pkg", "fail=2", "unfinished=1"} {
		if strings.Count(got, s) != 1 {
			t.Errorf("%q in %s", s, got)
		}
	}
}

func TestIndependentEventDetails(t *testing.T) {
	var l eventLog
	l.feed([]byte(`{"Action":"build-output","ImportPath":"p","Output":"same"}
{"Action":"build-output","ImportPath":"q","Output":"same"}
{"Action":"build-fail","ImportPath":"p"}
{"Action":"pass","ImportPath":"q"}
`))
	if out := l.finish(true); l.partial || strings.Count(out, "same") != 2 || !strings.Contains(out, "FAIL p \nsame") || !strings.Contains(out, "q  same") {
		t.Fatal(out)
	}
	for _, n := range []int{1399, 1400, 1401, 1600} {
		var log eventLog
		log.feed([]byte(`{"Action":"output","Test":"A","Output":"` + strings.Repeat("a", n) + `"}
{"Action":"fail","Test":"A"}
`))
		out := log.finish(true)
		if log.partial != (n >= 1400) || strings.Contains(out, "…") != log.partial {
			t.Errorf("%d: %.140s", n, out)
		}
	}
}

func TestGoUnresolvedCandidate(t *testing.T) {
	e := fixture(t, map[string]string{"a.go": `package p
import "os"
type Engine struct{}
func (Engine) Close(){}
func Read(f *os.File){ f.Close() }
`}, DefaultBudget)
	r := reportFor(t, run(t, e, query("--calls", "Read"))[0])
	if !r.Partial || len(r.Relations) != 1 || r.Relations[0].Basis != "candidate" {
		t.Fatal(r)
	}
}

func TestSharedHistoryBudget(t *testing.T) {
	e := fixture(t, map[string]string{"a": strings.Repeat("z", 4097) + "\nhit\n"}, DefaultBudget)
	j := Job{Op: "search", Patterns: []string{"hit"}, Before: 1}
	if run(t, e, j)[0].ContextOmitted {
		t.Fatal("unexpected omission")
	}
	k := j
	k.Before = 256
	for _, r := range run(t, e, j, k) {
		if !r.ContextOmitted || r.Truncated || len(r.Items) != 1 || r.Items[0].Line != 2 || r.Items[0].Text != "hit" {
			t.Fatal(r)
		}
	}
}

func TestMarkdownReadBudget(t *testing.T) {
	files := map[string]string{}
	var doc strings.Builder
	for i := range 5 {
		name := fmt.Sprintf("a%d.md", i)
		files[name] = "# Hi\n" + strings.Repeat("x", MaxInput-5)
		fmt.Fprintf(&doc, "[link](%s#hi) ", name)
	}
	doc.WriteString("[again](a0.md) [here](#missing)")
	links, opens := checkedLinks(t, files, doc.String())
	if opens != 4 || len(links) != 7 || links[3].Status != "ok" || links[4].Status != "unchecked" || links[5].Status != "ok" || links[6].Status != "unknown_anchor" {
		t.Fatal(opens, links)
	}
}
