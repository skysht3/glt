package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTools(t *testing.T) {
	e := fixture(t, map[string]string{"f": "z\na\na\n"}, DefaultBudget)
	for _, tc := range []struct{ op, args, input, want string }{
		{"head", "-n 1 f", "", "z\n"}, {"tail", "-n 2 f", "", "a\na\n"}, {"nl", "f", "", "1\tz\n2\ta\n3\ta\n"},
		{"sort", "f", "", "a\na\nz\n"}, {"sort", "-r", "a\nb", "b\na\n"}, {"uniq", "-c f", "", "1\tz\n2\ta\n"},
		{"cut", ": 2", "a:b:c", "b\n"}, {"tr", "a あ", "a漢", "あ漢"}, {"fold", "-w 2", "日本語", "日本\n語\n"},
		{"compact", "", strings.Repeat("repeated\n", 4), "repeated\n[repeat x3]\n"},
		{"outline", "", "package me\n\nfunc main() {}", "1\tpackage me\n3\tfunc main() {}\n"},
		{"printf", "%s%% abc", "", "abc%"}, {"echo", "foo bar", "", "foo bar\n"},
		{"basename", "a/b", "", "b\n"}, {"dirname", "a/b", "", "a\n"}, {"du", ".", "", "6\t.\n"},
		{"test", "-f f", "", ""}, {"[", "x != y ]", "", ""}, {"true", "", "", ""}, {":", "", "", ""},
	} {
		r := run(t, e, Job{Op: tc.op, Args: strings.Fields(tc.args), Input: tc.input})[0]
		if r.Status != "ok" || r.Text != tc.want {
			t.Errorf("%s: %+v", tc.op, r)
		}
	}
	for _, op := range []string{"rm", "tee", "touch", "mkdir", "mv", "cp", "hostname", "realpath", "exec"} {
		args := []string{"f"}
		if op == "hostname" {
			args = nil
		}
		if r := run(t, e, Job{Op: op, Args: args})[0]; r.Status != "denied" {
			t.Error(r)
		}
	}
	for _, op := range []string{"sort", "tail", "nl", "du", "test"} {
		if r := run(t, e, Job{Op: op, Args: []string{"../f"}})[0]; r.Status != "invalid" {
			t.Error(r)
		}
	}
	r := run(t, e, Job{Op: "md5sum", Path: "f"}, Job{Op: "sha1sum", Path: "f"}, Job{Op: "sha384sum", Path: "f"}, Job{Op: "sha512sum", Path: "f"})
	for i, w := range []int{32, 40, 96, 128} {
		if len(r[i].Digest) != w {
			t.Fatal(r[i])
		}
	}
}
func TestGraphAndChanges(t *testing.T) {
	e := fixture(t, map[string]string{"big": strings.Repeat("x", 20000)}, 8192)
	if err := e.Configure(Policy{Write: true}); err != nil {
		t.Fatal(err)
	}
	mkdir := Job{ID: "dir", Op: "mkdir", Args: []string{"d"}}
	for _, invalid := range [][]Job{
		{mkdir, mkdir}, {mkdir, {Op: "true", After: []string{"missing"}}},
		{mkdir, {Op: "true", ID: "loop", AfterAny: []string{"loop"}}},
		{mkdir, {Op: "true", InputFrom: "dir"}},
	} {
		if _, err := e.Run(t.Context(), invalid); err == nil {
			t.Fatal("invalid graph accepted")
		}
	}
	r := run(t, e,
		Job{Op: "read", Path: "end", After: []string{"move"}},
		Job{Op: "sort", ID: "sorted", Input: "2\n1\n1\n", OmitText: true},
		mkdir,
		Job{Op: "uniq", ID: "uniq", InputFrom: "sorted"},
		Job{Op: "tee", ID: "tee", Args: []string{"d/f"}, InputFrom: "uniq", After: []string{"dir"}},
		Job{Op: "cp", ID: "copy", Args: []string{"d/f", "f"}, After: []string{"tee"}},
		Job{Op: "mv", ID: "move", Args: []string{"f", "end"}, After: []string{"copy"}},
		Job{Op: "false", ID: "fail"},
		Job{Op: "rm", Args: []string{"end"}, After: []string{"fail"}},
		Job{Op: "touch", Args: []string{"new"}, AfterAny: []string{"fail"}},
		Job{Op: "read", ID: "long", Path: "big"},
		Job{Op: "tee", Args: []string{"short"}, InputFrom: "long"},
	)
	if r[0].Text != "1\n2\n" || r[1].Text != "" || r[1].Omitted != 6 || r[8].Status != "skipped" || r[9].Failed() || r[11].Status != "skipped" {
		t.Fatalf("%+v", r)
	}
	r = run(t, e, Job{Op: "tee", Args: []string{"end"}, Input: "new"}, Job{Op: "rm", Args: []string{"d"}}, Job{Op: "touch", Args: []string{"../x"}}, Job{Op: "rm", Args: []string{"."}}, Job{Op: "test", Args: []string{"-e", "short"}})
	if r[0].Status != "exists" || !r[1].Failed() || r[2].Status != "invalid" || r[3].Status != "invalid" || r[4].Status != "false" {
		t.Fatal(r)
	}
	if r := run(t, e, Job{Op: "rm", Args: []string{"end"}})[0]; r.Failed() {
		t.Fatal(r)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(e.root.Name(), "link")); err == nil {
		if r := run(t, e, Job{Op: "touch", Args: []string{"link/file"}})[0]; !r.Failed() {
			t.Fatal(r)
		}
		if _, err := os.Stat(filepath.Join(outside, "file")); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}

func TestProgram(t *testing.T) {
	if os.Getenv("GLT_SAMPLE") != "test" {
		return
	}
	if os.Getenv("GLT_UNSHARED") != "" {
		os.Exit(42)
	}
	switch os.Args[len(os.Args)-1] {
	case "first":
		io.CopyN(os.Stdout, os.Stdin, 1)
	case "logs":
		fmt.Print(strings.Repeat("repeated output\n", 100))
		fmt.Fprint(os.Stderr, "warning: something\n--- FAIL: example\nerror: failed\n")
		os.Exit(9)
	case "big":
		fmt.Print(strings.Repeat("<&>", 100000))
		fmt.Fprint(os.Stderr, "\xffdiagnostic")
	case "wait":
		time.Sleep(10 * time.Second)
	case "session":
		fmt.Println("ready")
		io.Copy(os.Stdout, os.Stdin)
	default:
		io.Copy(os.Stdout, os.Stdin)
	}
	os.Exit(0)
}
func program(t *testing.T, budget int) *Engine {
	t.Helper()
	e := fixture(t, nil, budget)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLT_SAMPLE", "test")
	t.Setenv("GLT_UNSHARED", "not passed")
	if err := e.Configure(Policy{Programs: []string{"sample=" + exe}, PassEnv: []string{"GLT_SAMPLE"}}); err != nil {
		t.Fatal(err)
	}
	return e
}
func argv(mode string) []string { return []string{"sample", "-test.run=^TestProgram$", "--", mode} }
func TestExecution(t *testing.T) {
	e := program(t, 4096)
	r := run(t, e, Job{Op: "exec", Args: argv("echo"), Input: "<ok>"},
		Job{Op: "exec", Args: argv("logs"), Compact: true, ID: "logs"},
		Job{Op: "exec", Args: argv("big")}, Job{Op: "exec", Args: argv("wait"), TimeoutMS: 100},
		Job{Op: "exec", Args: []string{"other"}}, Job{Op: "sort", InputFrom: "logs"})
	if r[0].Text != "<ok>" || r[0].Failed() || r[1].Status != "exit" || *r[1].ExitCode != 9 || *r[1].Log != (Summary{103, 99, 1, 1, 1}) || !r[2].Lossy || r[2].Dropped == 0 || !r[2].Truncated || r[3].Status != "timeout" || r[4].Status != "denied" || r[5].Status != "skipped" {
		t.Fatal(r)
	}
}
func TestSessions(t *testing.T) {
	e := program(t, 512)
	call := func(s Session) Result {
		r := e.Session(t.Context(), s)
		b, err := json.Marshal(r)
		if err != nil || len(b)+1 > e.budget {
			t.Fatal(string(b))
		}
		return r
	}
	r := call(Session{Action: "start", Args: argv("session"), WaitFor: "ready", WaitMS: 4000})
	if !r.Matched || r.Handle == 0 || !slices.Equal(call(Session{Action: "list"}).Handles, []int{r.Handle}) {
		t.Fatal(r)
	}
	h := r.Handle
	r = call(Session{Action: "write", Handle: h, Input: "こんにちは！", EOF: true, WaitMS: 3000})
	text := r.Text
	for i := 0; i < 5 && (r.More || r.ExitCode == nil); i++ {
		r = call(Session{Action: "read", Handle: h, WaitMS: 3000})
		text += r.Text
	}
	if text != "こんにちは！" || r.ExitCode == nil || *r.ExitCode != 0 || r.Failed() {
		t.Fatal(text, r)
	}
	if call(Session{Action: "kill", Handle: h}).Failed() || !call(Session{Action: "read", Handle: h}).Failed() {
		t.Fatal("handle not released")
	}
	r = call(Session{Action: "start", Args: argv("wait"), TimeoutMS: 100, WaitMS: 3000})
	if r.Status != "timeout" {
		t.Fatal(r)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	r = e.Session(ctx, Session{Action: "start", Args: argv("wait"), WaitFor: "ready", WaitMS: 3000})
	if r.Status != "timeout" || len(call(Session{Action: "list"}).Handles) != 1 {
		t.Fatal(r)
	}
}

func BenchmarkDigestAndCount(b *testing.B) {
	text := strings.Repeat("a b c d\n", 512)
	e := fixture(b, map[string]string{"file": text}, DefaultBudget)
	jobs := []Job{{Op: "wc", Path: "file"}, {Op: "sha256sum", Path: "file"}, {Op: "sha512sum", Path: "file"}}
	b.ReportAllocs()
	for b.Loop() {
		r, err := e.Run(b.Context(), jobs)
		if err != nil || r[0].Counts == nil || r[0].Counts.Words != 2048 || len(r[1].SHA256) != 64 || len(r[2].Digest) != 128 {
			b.Fatal(err, r)
		}
	}
}

func TestEarlySuccess(t *testing.T) {
	e := program(t, 4096)
	r := run(t, e, Job{Op: "exec", Args: argv("first"), Input: strings.Repeat("x", MaxInput), ID: "first"}, Job{Op: "head", InputFrom: "first"})
	if r[0].Failed() || r[0].Text != "x" || r[1].Text != "x\n" {
		t.Fatal(r)
	}
}

func TestSessionPages(t *testing.T) {
	for _, tc := range []struct {
		budget int
		body   string
	}{
		{DefaultBudget, strings.Repeat("a", 40000)},
		{512, strings.Repeat("<&>\x01日本🙂\n", 75)},
	} {
		e := program(t, tc.budget)
		r := e.Session(t.Context(), Session{Action: "start", Args: argv("echo"), Input: tc.body, EOF: true, WaitMS: 5000, WaitFor: "not-in-output"})
		if r.WaitStatus != "exited" {
			t.Fatal(r.WaitStatus, r.Status)
		}
		var text strings.Builder
		for {
			data, err := json.Marshal(r)
			if err != nil || len(data)+1 > tc.budget || r.Truncated || r.Failed() || !utf8.ValidString(r.Text) || r.Text == "" {
				t.Fatal(len(data), r.Status)
			}
			text.WriteString(r.Text)
			if !r.More {
				break
			}
			if tc.budget == DefaultBudget {
				t.Fatal("unnecessary pagination")
			}
			r = e.Session(t.Context(), Session{Action: "read", Handle: r.Handle})
		}
		if text.String() != tc.body {
			t.Fatal("page loss")
		}
	}
}

func TestHiddenTextBudget(t *testing.T) {
	e := program(t, 4096)
	text := "ok\n" + strings.Repeat("<", MaxInput-3)
	if err := os.WriteFile(filepath.Join(e.root.Name(), "data"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	jobs := []Job{
		{Op: "read", ID: "raw", Path: "data", OmitText: true},
		{Op: "exec", Args: argv("echo"), ID: "echo", InputFrom: "raw", OmitText: true},
		{Op: "tr", Args: []string{"<", ">"}, InputFrom: "echo", OmitText: true, ID: "result"},
		{Op: "head", Args: []string{"-n", "1"}, InputFrom: "result"},
		{Op: "exec", Args: argv("first"), InputFrom: "raw"},
		{Op: "read", Path: "data", ID: "visible"},
		{Op: "head", InputFrom: "visible"},
	}
	r := run(t, e, jobs...)
	for _, v := range r[:3] {
		if v.Failed() || v.Omitted != MaxInput || v.Truncated || v.Text != "" {
			t.Fatal(v)
		}
	}
	if r[3].Text != "ok\n" || r[4].Text != "o" || !r[5].Truncated || r[6].Status != "skipped" {
		t.Fatal(r[3:])
	}
	if err := os.WriteFile(filepath.Join(e.root.Name(), "data"), []byte(text+"x"), 0600); err != nil {
		t.Fatal(err)
	}
	r = run(t, e, jobs...)
	if !r[0].Truncated || r[1].Status != "skipped" || r[4].Status != "skipped" {
		t.Fatal(r[0])
	}
}
