package core

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRootPaths(t *testing.T) {
	e := fixture(t, map[string]string{"sub/日本 語": "ok"}, 8192)
	if err := e.Configure(Policy{Write: true, AllowHost: true}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.FromSlash("./sub/")
	src := dir + "日本 語"
	dst := dir + "copy"
	for _, j := range []Job{
		{Op: "cp", Args: []string{src, dst}}, {Op: "stat", Path: dir}, {Op: "files", Path: dir},
		{Op: "du", Args: []string{dir}}, {Op: "test", Args: []string{"-d", dir}},
		{Op: "realpath", Args: []string{dir}}, {Op: "mkdir", Args: []string{"./new/"}},
		{Op: "rm", Args: []string{"./new/"}},
	} {
		if r := run(t, e, j)[0]; r.Failed() {
			t.Fatalf("%v: %+v", j, r)
		}
	}
	for _, j := range []Job{
		{Op: "rm", Args: []string{dst + "/"}}, {Op: "rm", Args: []string{"./"}},
		{Op: "touch", Args: []string{"./sub/../out"}}, {Op: "stat", Path: src + "/"},
		{Op: "du", Args: []string{src + "/"}}, {Op: "head", Args: []string{dst + "/"}},
		{Op: "tee", Args: []string{"./file/"}}, {Op: "read", Path: ".//absolute"},
	} {
		if r := run(t, e, j)[0]; !r.Failed() {
			t.Fatalf("unexpected success: %v", j)
		}
	}
	r := run(t, e, Job{Op: "head", Args: []string{dst}}, Job{Op: "search", Path: src + "/", Patterns: []string{"ok"}}, Job{Op: "files", Path: src})
	if r[0].Text != "ok\n" || !r[1].Failed() || len(r[2].Items) != 1 {
		t.Fatal(r)
	}
	if _, err := os.Stat(filepath.Join(e.root.Name(), "out")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestEnvKey(t *testing.T) {
	e := fixture(t, nil, 4096)
	t.Setenv("GLT_Test_Key", "value")
	keys := []string{"GLT_Test_Key", "keep"}
	if err := e.Configure(Policy{PassEnv: keys[:1]}); err != nil {
		t.Fatal(err)
	}
	r := run(t, e, Job{Op: "printenv", Args: keys[:1]}, Job{Op: "env", Args: []string{"glt_test_key"}})
	if keys[1] != "keep" || r[0].Text != "value\n" || (r[1].Text == "value\n") != (runtime.GOOS == "windows") {
		t.Fatal(r)
	}
}

func TestMixedTerminators(t *testing.T) {
	e := fixture(t, nil, 4096)
	for _, tc := range []struct{ op, flag, input, want string }{
		{"sort", "", "a\r\na\t1\r\n", "a\na\t1\n"},
		{"sort", "-r", "a\r\na\t1\n", "a\t1\na\n"},
		{"uniq", "-c", "foo\r\nfoo", "2\tfoo\n"},
		{"uniq", "", "foo\r\nfoo\nfoo\r", "foo\nfoo\r\n"},
	} {
		j := Job{Op: tc.op, Input: tc.input}
		if tc.flag != "" {
			j.Args = []string{tc.flag}
		}
		if r := run(t, e, j)[0]; r.Text != tc.want {
			t.Fatalf("%s: %q", tc.op, r.Text)
		}
	}
}
