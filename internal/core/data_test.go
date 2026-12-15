package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDataFormats(t *testing.T) {
	e := fixture(t, map[string]string{"a.json": `{"x":9007199254740993,"a/b":[null,"😀",true],"n":1.25}`, "b.yml": "x: 9007199254740993\na/b: [null, 😀, true]\nn: 1.25\n", "c.toml": "x=9007199254740993\nn=1.25\n"}, 8192)
	o := &observed{FS: e.tree}
	e.tree = o
	job := func(args ...string) Job { return Job{Op: "data", Args: args} }
	r := run(t, e, job("--get", "/x", "--get", "/a~1b/0", "--get", "/missing", "--size", "/a~1b", "a.json"), job("--pick", "/a~1b/1", "a.json"))
	if o.opens.Load() != 1 || !strings.Contains(r[0].Text, "9007199254740993") || !strings.Contains(r[0].Text, `"value":null`) || !strings.Contains(r[0].Text, `"type":"missing"`) || !strings.Contains(r[0].Text, `"size":3`) || r[1].Text != "\"😀\"\n" {
		t.Fatal(r)
	}
	r = run(t, e, job("--hash", "a.json"), job("--hash", "b.yml"), job("--compare", "c.toml", "b.yml"), job("--to", "toml", "a.json"), job("--to", "toml", "c.toml"), job("--to", "yaml", "a.json"))
	if r[0].Text == "" || r[0].Text != r[1].Text || !strings.Contains(r[2].Text, "removed") || !r[3].Failed() || r[4].Failed() || r[5].Failed() {
		t.Fatal(r)
	}
	r = run(t, e, Job{Op: "data", ID: "d", OmitText: true, Args: []string{"--pick", "/a~1b", "a.json"}}, Job{Op: "data", InputFrom: "d", Args: []string{"--to", "jsonl"}})
	if r[0].Text != "" || r[1].Text != "null\n\"😀\"\ntrue\n" {
		t.Fatal(r)
	}
	fused := run(t, e, job("--pick", "/a~1b", "--to", "jsonl", "a.json"), job("--get", "/x", "--to", "yaml", "a.json"))
	if fused[0].Text != r[1].Text || !fused[1].Failed() {
		t.Fatal(fused)
	}
	for _, pair := range [][2]string{{"json", `{"a":1,"\u0061":2}`}, {"json", `{"a":"\udc00"}`}, {"json", `{}[]`}, {"yaml", "a: 2\na: 3"}, {"yaml", "a: &a 1\nb: *a"}, {"yaml", "a: 1\n---\nb: 2"}, {"toml", "n=1.234567890123456789"}, {"toml", "a=2026-01-01"}, {"jsonl", "{}\nxxx"}} {
		if !run(t, e, Job{Op: "data", Input: pair[1], Args: []string{"--format", pair[0], "--get", "/nothing"}})[0].Failed() {
			t.Fatal(pair)
		}
	}
}
func FuzzData(f *testing.F) {
	for _, s := range []string{`{"n":1}`, `["\ud83d\ude00"]`, "  null ", "[null,true,false]", `{"k":2,"k":3}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if !json.Valid([]byte(s)) {
			return
		}
		v, err := parseJSON(t.Context(), []byte(s), false, &projection{all: true})
		if err == nil {
			var ref any
			d := json.NewDecoder(strings.NewReader(s))
			d.UseNumber()
			if d.Decode(&ref) != nil || !equalValue(v, ref) {
				t.Fatal("inconsistent JSON")
			}
		}
	})
}

func TestMarkdown(t *testing.T) {
	e := fixture(t, map[string]string{"a.md": "# 見出し\r\n## Child\r\n~~~go\n# code\n~~~\n[ok](b.md#start) [x](#none) [web](https://example.invalid/) [out](../x)\n# 見出し\n", "b.md": "Start\n===\n"}, 4096)
	job := func(args ...string) Job { return Job{Op: "md", Args: append(args, "a.md")} }
	r := run(t, e, job(), job("--section", "見出し"), job("--blocks"), job("--check"))
	if !strings.Contains(r[0].Text, "見出し-1") || strings.Count(r[1].Text, "見出し") != 1 || !strings.Contains(r[1].Text, "Child\r\n") || !strings.Contains(r[2].Text, "# code") {
		t.Fatal(r)
	}
	for _, s := range []string{"ok", "external", "outside", "unknown_anchor"} {
		if !strings.Contains(r[3].Text, s) {
			t.Fatal(r)
		}
	}
}
func TestStreamEvents(t *testing.T) {
	var l eventLog
	for range 3000 {
		l.feed([]byte("{\"Action\":\"pass\",\"Test\":\"ok\"}\n"))
	}
	for _, s := range []string{"{\"Action\":\"run\",\"Test\":\"bad\"}\n", "{\"Action\":\"output\",\"Test\":\"bad\",\"Output\":\"warning: tail\"}\n", "{\"Action\":\"fail\",\"Test\":\"bad\"}\n", "{\"Action\":\"skip\"}"} {
		for i := range len(s) {
			l.feed([]byte{s[i]})
		}
	}
	got := l.finish(true)
	if l.partial || l.passed != 3000 || l.failed != 1 || l.warnings != 1 || l.skipped != 1 || !strings.Contains(got, "tail") {
		t.Fatal(got)
	}
	var u eventLog
	u.feed([]byte("{\"Action\":\"run\"}\nunknown\n" + strings.Repeat("a", 65538)))
	u.finish(false)
	if !u.partial || u.unknown != 2 {
		t.Fatal(u)
	}
}

func TestLateFailure(t *testing.T) {
	var l eventLog
	for range 1500 {
		l.feed([]byte(`{"Action":"output","Test":"Chatty","Output":"warning: test message"}` + "\n"))
	}
	l.feed([]byte(`{"Action":"fail","Test":"Last"}`))
	out := l.finish(true)
	if !l.partial || l.omitted == 0 || !strings.Contains(out[:min(len(out), 256)], "FAIL  Last") {
		t.Fatalf("failure not prioritized: %.256s", out)
	}
}
