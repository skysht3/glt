package core

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func fixture(t testing.TB, files map[string]string, budget int) *Engine {
	t.Helper()
	d := t.TempDir()
	for name, content := range files {
		p := filepath.Join(d, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	e, err := Open(d, 2, budget)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	return e
}

func run(t testing.TB, e *Engine, jobs ...Job) []Result {
	t.Helper()
	r, err := e.Run(t.Context(), jobs)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(r)
	if err != nil || len(raw)+1 > e.budget {
		t.Fatalf("bytes=%d budget=%d err=%v", len(raw)+1, e.budget, err)
	}
	return r
}

func TestReadPages(t *testing.T) {
	body := strings.Repeat("日本🙂と<&>\t\"\r\n", 40) + strings.Repeat("あ", 30000)
	e := fixture(t, map[string]string{"file": "first\r\n" + body + "\nlast"}, 512)
	j := Job{Op: "read", Path: "file", From: 2, To: 42}
	var text strings.Builder
	for {
		r := run(t, e, j)[0]
		if r.Failed() || !utf8.ValidString(r.Text) {
			t.Fatal(r.Status)
		}
		text.WriteString(r.Text)
		if !r.Truncated {
			break
		}
		if r.NextOffset != text.Len() || r.NextOffset <= j.Offset {
			t.Fatal("cursor did not advance")
		}
		j.Offset = r.NextOffset
	}
	if text.String() != body+"\n" {
		t.Fatal("lost range data")
	}
	r := run(t, e, Job{Op: "read", Path: "file", From: 43})[0]
	if r.Text != "last" || r.Truncated {
		t.Fatal(r)
	}
}

func TestEscapedPrefix(t *testing.T) {
	s := "\x00\t\b\f\u2028\u2029\r\n\x01\\\"日本🙂<&>"
	b, _ := json.Marshal(s)
	for n := 0; n <= len(b); n++ {
		got := prefix(s, n)
		enc, _ := json.Marshal(got)
		if !utf8.ValidString(got) || len(enc)-2 > n {
			t.Errorf("invalid prefix at %d", n)
		}
		if len(got) < len(s) {
			_, k := utf8.DecodeRuneInString(s[len(got):])
			more, _ := json.Marshal(s[:len(got)+k])
			if len(more)-2 <= n {
				t.Errorf("short prefix at %d", n)
			}
		}
	}
}

type observed struct {
	fs.FS
	opens, dirs atomic.Int64
}

func (o *observed) Open(name string) (fs.File, error) { o.opens.Add(1); return o.FS.Open(name) }

func (o *observed) ReadDir(name string) ([]fs.DirEntry, error) {
	o.dirs.Add(1)
	return fs.ReadDir(o.FS, name)
}

func (o *observed) Stat(name string) (fs.FileInfo, error) { return fs.Stat(o.FS, name) }

func (o *observed) Lstat(name string) (fs.FileInfo, error) { return fs.Lstat(o.FS, name) }

func (o *observed) ReadLink(name string) (string, error) { return fs.ReadLink(o.FS, name) }

func TestSharedWalkAndPages(t *testing.T) {
	e := fixture(t, map[string]string{"a.go": "ALPHA beta\r\nalpha\nbeta", "b.go": "alpha", "c.bin": "\x00alpha", ".private/a.go": "alpha", "other": "none"}, 8192)
	o := &observed{FS: e.tree}
	e.tree = o
	j := Job{Op: "search", Patterns: []string{"alpha", "beta"}, IgnoreCase: true, Limit: 2}
	q := Job{Op: "search", Regex: true, Patterns: []string{"^alpha$"}, Count: true}
	r := run(t, e, j, Job{Op: "files"}, q, Job{Op: "search", Patterns: []string{"xxx"}})
	if o.dirs.Load() != 1 || o.opens.Load() != 4 {
		t.Fatal(o.dirs.Load(), o.opens.Load())
	}
	if len(r[0].Items) != 2 || r[0].NextOffset != 2 || r[0].Items[0].Text != "ALPHA beta" || r[0].Items[1].Line != 2 {
		t.Fatal(r)
	}
	if len(r[1].Items) != 4 || *r[2].Count != 2 || r[2].SkippedBinary != 1 || r[3].Status != "no_match" {
		t.Fatal(r)
	}
	j.Offset = r[0].NextOffset
	next := run(t, e, j)[0]
	if len(next.Items) != 2 || next.Items[0].Line != 3 || next.Items[1].Path != "b.go" || next.Truncated {
		t.Fatal(next)
	}
	q.Hidden = true
	q.Glob = "*.go"
	if v := run(t, e, q)[0]; *v.Count != 3 || v.SkippedBinary != 0 {
		t.Fatal(v)
	}
}

func TestSharedStream(t *testing.T) {
	s := strings.Repeat("a", 65537) + "\r\nb\tc "
	e := fixture(t, map[string]string{"data": s}, 4096)
	o := &observed{FS: e.tree}
	e.tree = o
	got := run(t, e, Job{Op: "wc", Path: "data"}, Job{Op: "sha256sum", Path: "data"}, Job{Op: "stat", Path: "data"})
	if o.opens.Load() != 1 || *got[0].Counts != (Counts{1, 3, int64(len(s))}) || got[1].SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(s))) || got[2].Stat.Size != int64(len(s)) {
		t.Fatal(got)
	}
}

func TestBoundaryAndFailureIsolation(t *testing.T) {
	e := fixture(t, map[string]string{"ok": "text", "bin": "a\x00b"}, 8192)
	got := run(t, e, Job{Op: "read", Path: "../x"}, Job{Op: "read", Path: "/etc"}, Job{Op: "wc", Path: "C:/file"}, Job{Op: "stat", Path: "missing"}, Job{Op: "read", Path: "bin"}, Job{Op: "bad"}, Job{Op: "search", Regex: true, Patterns: []string{"["}}, Job{Op: "read", Path: "ok"}, Job{Op: "files", Glob: "["}, Job{Op: "read", Path: "ok", From: 3, To: 1})
	for i, want := range []string{"invalid", "invalid", "invalid", "not_found", "unsupported", "invalid", "invalid", "ok", "invalid", "invalid"} {
		if got[i].Status != want {
			t.Fatalf("%d: %+v", i, got[i])
		}
	}
	if got[7].Text != "text" {
		t.Fatal(got)
	}
	for _, jobs := range [][]Job{nil, make([]Job, MaxJobs+1)} {
		if _, err := e.Run(t.Context(), jobs); err == nil {
			t.Fatal("job count accepted")
		}
	}
}

func TestOutsideSymlinks(t *testing.T) {
	e := fixture(t, nil, 4096)
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "data"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(e.root.Name(), "link")); err != nil {
		t.Skip(err)
	}
	got := run(t, e, Job{Op: "read", Path: "link/data"}, Job{Op: "files"}, Job{Op: "search", Path: "link", Patterns: []string{"outside"}})
	if !got[0].Failed() || got[1].Status != "no_match" || !got[2].Failed() {
		t.Fatal(got)
	}
}

func TestLongMatch(t *testing.T) {
	e := fixture(t, map[string]string{"file": strings.Repeat("日", 40000) + "x\nx\n", "huge": strings.Repeat("x", 1<<20+1)}, 512)
	j := Job{Op: "search", Path: "file", Patterns: []string{"x"}, Limit: 1}
	r := run(t, e, j)[0]
	if len(r.Items) != 1 || !r.Items[0].Clipped || !utf8.ValidString(r.Items[0].Text) || r.NextOffset != 1 {
		t.Fatal(r)
	}
	j.Offset = r.NextOffset
	if r = run(t, e, j)[0]; len(r.Items) != 1 || r.Items[0].Text != "x" || r.Truncated {
		t.Fatal(r)
	}
	j.Path = "huge"
	if r = run(t, e, j)[0]; r.Status != "unsupported" {
		t.Fatal(r)
	}
}

func TestCancellation(t *testing.T) {
	e := fixture(t, nil, 4096)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	jobs := []Job{{Op: "files"}, {Op: "stat", Path: "."}}
	r, err := e.Run(ctx, jobs)
	if err != nil || r[0].Status != "canceled" || r[1].Status != "canceled" {
		t.Fatal(r, err)
	}
	// Hold every worker to exercise cancellation while waiting for a slot.
	e.slots <- struct{}{}
	e.slots <- struct{}{}
	ctx, cancel = context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	r, err = e.Run(ctx, jobs)
	if err != nil || r[0].Status != "timeout" || r[1].Status != "timeout" {
		t.Fatal(r, err)
	}
}

func BenchmarkSearch(b *testing.B) {
	files := map[string]string{}
	for i := range 512 {
		files[fmt.Sprintf("%02d/%03d.go", i/32, i)] = strings.Repeat("func sample() { return }\n", 128)
	}
	e := fixture(b, files, DefaultBudget)
	jobs := []Job{}
	for _, term := range []string{"func", "sample", "return"} {
		jobs = append(jobs, Job{Op: "search", Patterns: []string{term}, Count: true})
	}
	for _, together := range []bool{false, true} {
		b.Run(map[bool]string{true: "shared", false: "separate"}[together], func(b *testing.B) {
			batches := [][]Job{jobs}
			if !together {
				batches = [][]Job{jobs[:1], jobs[1:2], jobs[2:]}
			}
			b.ReportAllocs()
			for b.Loop() {
				for _, batch := range batches {
					r, err := e.Run(b.Context(), batch)
					if err != nil {
						b.Fatal(err)
					}
					for _, v := range r {
						if v.Count == nil || *v.Count != 65536 {
							b.Fatal(v)
						}
					}
				}
			}
		})
	}
}

func TestWholeFileSeekAndTotalBudget(t *testing.T) {
	s := strings.Repeat("aあ\r\n", 400)
	e := fixture(t, map[string]string{"a": s, "b": s}, 1024)
	jobs := []Job{{Op: "read", Path: "a"}, {Op: "read", Path: "b"}}
	got := run(t, e, jobs...)
	if !got[0].Truncated || !got[1].Truncated {
		t.Fatal(got)
	}
	for i := range jobs {
		jobs[i].Offset = got[i].NextOffset
	}
	next := run(t, e, jobs...)
	for i, r := range next {
		if r.Failed() || r.Text == "" || !strings.HasPrefix(s, got[i].Text+r.Text) {
			t.Fatal(r)
		}
	}
	if _, err := e.Run(t.Context(), make([]Job, MaxJobs)); err == nil {
		t.Fatal("accepted insufficient batch budget")
	}
}
