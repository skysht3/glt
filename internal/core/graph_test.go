package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func query(args ...string) Job { return Job{Op: "code", Args: args} }
func reportFor(t testing.TB, r Result) report {
	t.Helper()
	var x report
	if r.Failed() || r.Truncated || json.Unmarshal([]byte(r.Text), &x) != nil {
		t.Fatalf("%+v", r)
	}
	return x
}
func TestGraphLocal(t *testing.T) {
	e := fixture(t, map[string]string{"a.go": "package p\ntype A struct{};type B struct{}\nfunc (A) Run(){}\nfunc (B) Run(){}\nfunc Mid(){ A{}.Run() }\n", "b.go": "package p\nfunc TestUse(){ Mid(); B{}.Run() }"}, DefaultBudget)
	o := &observed{FS: e.tree}
	e.tree = o
	r := run(t, e, query("--refs", "A.Run"), query("--body", "Mid"), query("--route", "TestUse,A.Run"), query("--body", "Run"), query("--mermaid"))
	a := reportFor(t, r[0])
	m := reportFor(t, r[1])
	b := reportFor(t, r[2])
	if o.opens.Load() != 2 || o.dirs.Load() != 1 || len(a.Relations) != 1 || a.Relations[0].Basis != "static" || a.Relations[0].Line != 5 || !strings.Contains(m.Body, "A{}.Run()") || len(b.Relations) != 2 || !r[3].Failed() || !strings.Contains(r[4].Text, "flowchart LR") {
		t.Fatal(r)
	}
	raw, _ := json.Marshal(struct {
		Version string
		Edges   []edge
	}{a.Version, a.Relations})
	if err := os.WriteFile(e.root.Name()+"/import.json", raw, 0600); err != nil {
		t.Fatal(err)
	}
	ext := reportFor(t, run(t, e, query("--refs", "A.Run", "--edges", "import.json"))[0])
	if len(ext.Relations) != 2 || ext.Relations[1].Basis != "external_candidate" {
		t.Fatal(ext)
	}
}
func TestLanguages(t *testing.T) {
	e := fixture(t, map[string]string{
		"app.ts":    "import {f} from './lib'\nexport const start = () => { f(); }\n",
		"lib.js":    "export function f() { /* start() */ }\n",
		"lib.rs":    "pub fn foo() {}\nfn bar() { foo(); }\n",
		"test_a.py": "from pkg import lib\ndef ping():\n pass\ndef test_ping():\n ping()\n # ping()\n",
	}, DefaultBudget)
	for _, name := range []string{"f", "foo", "ping"} {
		r := reportFor(t, run(t, e, query("--refs", name))[0])
		if len(r.Relations) != 1 || r.Relations[0].Basis != "candidate" {
			t.Fatal(name, r)
		}
	}
	if len(reportFor(t, run(t, e, query("--imports"))[0]).Relations) != 2 {
		t.Fatal("imports")
	}
}
func TestImpact(t *testing.T) {
	e := fixture(t, map[string]string{"now/b.go": "package p\nfunc X(){ Y() }\nfunc Y(){}\nfunc TestX(){ X() }", "old/a.go": "package p\nfunc X(){}"}, DefaultBudget)
	patch := "diff --git a/a.go b/b.go\nrename from a.go\nrename to b.go\n--- a/a.go\n+++ b/b.go\n@@ -2 +2 @@\n-func X(){}\n+func X(){ Y() }\n"
	j := Job{Op: "impact", Input: patch, Args: []string{"--old", "old", "now"}}
	r := reportFor(t, run(t, e, j)[0])
	if len(r.Changes) != 3 || r.OldVersion == r.Version || r.Changes[0].State != "rename" || r.Changes[1].State != "mapped" || len(r.Changes[2].Tests) != 1 {
		t.Fatal(r)
	}
	j.Args = []string{"now"}
	j.Input = strings.Replace(patch, "Y()", "Z()", 1)
	r = reportFor(t, run(t, e, j)[0])
	if !r.Partial || r.Changes[1].State != "no_old_tree" || r.Changes[2].State != "content_mismatch" {
		t.Fatal(r)
	}
	j.Input = patch + "+bogus\n"
	if !run(t, e, j)[0].Failed() {
		t.Fatal("bad hunk accepted")
	}
}
func TestCacheRevalidation(t *testing.T) {
	e := fixture(t, map[string]string{"a.go": "package p\nfunc A(){}", "b.go": "package p\nfunc B(){A()}"}, DefaultBudget)
	e.EnableCodeCache()
	get := func() report { return reportFor(t, run(t, e, query("--refs", "A"))[0]) }
	v := get()
	g := e.cached.Load()
	if g == nil || get().Version != v.Version || e.cached.Load() != g {
		t.Fatal("not reused")
	}
	name := e.root.Name() + "/b.go"
	fi, _ := os.Stat(name)
	if err := os.WriteFile(name, []byte("package p\nfunc B(){B()}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(name, time.Now(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	if u := get(); u.Version == v.Version || len(u.Relations) != 0 {
		t.Fatal(u)
	}
	if err := os.Rename(name, e.root.Name()+"/c.go"); err != nil {
		t.Fatal(err)
	}
	if u := get(); u.Version == v.Version {
		t.Fatal(u)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			r, err := e.Run(t.Context(), []Job{query()})
			if err != nil || r[0].Failed() {
				t.Error("concurrent")
			}
		})
	}
	wg.Wait()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r, _ := e.Run(ctx, []Job{query()})
	if r[0].Status != "canceled" {
		t.Fatal(r)
	}
}
func BenchmarkGraphReuse(b *testing.B) {
	for _, n := range []int{64, 1024} {
		files := map[string]string{}
		for i := range n {
			files[fmt.Sprintf("file%d.go", i)] = fmt.Sprintf("package p\nfunc F%d(){ F%d() }", i, (i+1)%n)
		}
		for _, cache := range []bool{false, true} {
			b.Run(fmt.Sprintf("files%d/cache%t", n, cache), func(b *testing.B) {
				e := fixture(b, files, DefaultBudget)
				if cache {
					e.EnableCodeCache()
				}
				jobs := []Job{query("--refs", "F0"), query("--body", "F1"), query("--route", "F1,F3")}
				check := func() {
					r, err := e.Run(b.Context(), jobs)
					if err != nil || !strings.Contains(r[0].Text, "static") || !strings.Contains(r[1].Text, "F2") || strings.Count(r[2].Text, "static") != 2 {
						b.Fatal(err)
					}
				}
				check()
				for b.Loop() {
					check()
				}
			})
		}
	}
}

func TestGraphArguments(t *testing.T) {
	e := fixture(t, map[string]string{"a.go": "package p; func F(){}"}, DefaultBudget)
	r := run(t, e, query("a.go/"), query("a.go"), query("--body", "F", "--mermaid"), query("--edges", "../outside"))
	if !r[0].Failed() || r[1].Failed() || !r[2].Failed() || !r[3].Failed() {
		t.Fatal(r)
	}
}
