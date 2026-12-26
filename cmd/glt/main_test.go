package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/skysht3/glt/internal/core"
)

func sample(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "sample.txt"), []byte("first\r\n日本語\nlast"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{"json", "jsonl"} {
		if err := os.WriteFile(filepath.Join(root, "data."+ext), []byte("{\"x\":\"前判断後\"}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestCLI(t *testing.T) {
	root := sample(t)
	for _, tc := range []struct {
		args, stdin    string
		code           int
		stdout, stderr string
	}{
		{"read --from 2 --to 2 sample.txt", "", 0, "日本語\n", ""},
		{"read sample.txt", "", 0, "first\r\n日本語\nlast", ""},
		{"search -e first -e last --count", "", 0, "2\n", ""},
		{"search -i --regex ^LAST$", "", 0, "sample.txt:3:last\n", ""},
		{"search nothing", "", 1, "", ""},
		{"files --glob *.txt", "", 0, "sample.txt\n", ""},
		{"--json batch", `{"jobs":[{"op":"read","path":"sample.txt","from":3},{"op":"wc","path":"../x"}]}`, 2, "", ""},
		{"batch", `{"jobs":[]}`, 2, "", "jobs"},
		{"batch", `{"jobs":[{"op":"read","path":"sample.txt","extra":true}]}`, 2, "", "unknown field"},
		{"batch", `{"jobs":[{"op":"files"}]} {}`, 2, "", "unexpected data"},
		{"batch", strings.Repeat(" ", core.MaxInput+1), 2, "", "1 MiB"},
		{"search --limit 1 -e first -e last", "", 0, "sample.txt:1:first\n", "next_offset=1"},
		{"read ../secret", "", 2, "", "invalid"},
		{"help unknown", "", 2, "", "unknown topic"},
		{"search --field /x --chars 0 判断 data.json", "", 0, "data.json:/x:判断\n", "clipped: data.json:/x"},
		{"search --field /x --chars 0 判断 data.jsonl", "", 0, "data.jsonl:1:/x:判断\n", "clipped: data.jsonl:1:/x"},
		{"head --help", "", 0, help, ""},
		{"head --offset=2 -n 1 sample.txt", "", 0, "rst\n", ""},
		{"head --offset", "", 2, "", "non-negative"},
		{"echo -- --help", "", 0, "--help\n", ""},
		{"head -n 1 sample.txt", "", 0, "first\n", ""},
		{"sort --stdin", "b\na", 0, "a\nb\n", ""},
		{"cat sample.txt", "", 0, "first\r\n日本語\nlast", ""},
		{"exec -- unknown", "", 2, "", "denied"},
		{"touch other", "", 2, "", "denied"},
		{"--write touch new", "", 0, "", ""},
		{"false", "", 1, "", ""},
		{"run name", "", 2, "", "unknown command"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			var out, diag bytes.Buffer
			code := cli(t.Context(), append([]string{"--root", root}, strings.Fields(tc.args)...), strings.NewReader(tc.stdin), &out, &diag)
			if code != tc.code {
				t.Fatalf("exit %d, %s", code, diag.String())
			}
			if tc.args == "--json batch" {
				var r []core.Result
				if err := json.Unmarshal(out.Bytes(), &r); err != nil || len(r) != 2 || r[0].Text != "last" || r[1].Status != "invalid" {
					t.Fatalf("%v: %s", err, out.Bytes())
				}
			} else if out.String() != tc.stdout {
				t.Errorf("stdout %q", out.String())
			}
			if !strings.Contains(diag.String(), tc.stderr) || tc.stderr == "" && diag.Len() > 0 {
				t.Errorf("stderr %q", diag.String())
			}
		})
	}
}

func TestMCP(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	root := sample(t)
	if err := os.WriteFile(filepath.Join(root, "arr.jsonl"), []byte(`{"a":[{"t":"x"},{"t":"y"}]}
{`), 0600); err != nil {
		t.Fatal(err)
	}
	e, err := core.Open(root, 2, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	a := app{engine: e}
	srv, client := mcp.NewInMemoryTransports()
	ss, err := a.server().Connect(ctx, srv, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	c := mcp.NewClient(&mcp.Implementation{Name: "glt-test", Version: "1"}, nil)
	cs, err := c.Connect(ctx, client, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	listed, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	resources, err := cs.ListResources(ctx, nil)
	if err != nil || len(resources.Resources) != len(guides) {
		t.Fatalf("resources=%v err=%v", resources, err)
	}
	for _, topic := range []string{"start", "search", "limits", "all"} {
		var out, diag bytes.Buffer
		if cli(ctx, []string{"--json", "help", topic}, nil, &out, &diag) != 0 {
			t.Fatal(diag.String())
		}
		page, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "glt://help/" + topic})
		if err != nil || len(page.Contents) != 1 || page.Contents[0].Text != strings.TrimSpace(out.String()) {
			t.Fatalf("%s: %v %v", topic, page, err)
		}
		var got helpResult
		if json.Unmarshal(out.Bytes(), &got) != nil || got.Topic != topic || got.Text == "" || topic == "start" && len(got.Topics) == 0 {
			t.Fatal(out.String())
		}
	}
	if len(listed.Tools) != 13 {
		t.Fatalf("tools=%d", len(listed.Tools))
	}
	hasCSV := false
	for _, tool := range listed.Tools {
		if tool.Name == "glt_csv" {
			hasCSV = true
			raw, err := json.Marshal(tool.InputSchema)
			var schema struct {
				Properties map[string]any
				Required   []string
			}
			if err != nil || json.Unmarshal(raw, &schema) != nil || len(schema.Properties) != 2 || schema.Properties["args"] == nil || schema.Properties["offset"] == nil || strings.Join(schema.Required, ",") != "args" {
				t.Fatalf("unexpected CSV input schema %s", raw)
			}
		}
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Fatal(tool.Name)
		}
	}
	if !hasCSV {
		t.Fatal("missing glt_csv")
	}
	writeCSVSample(t, root)
	for _, tc := range []struct {
		name, args, contains string
		failed               bool
	}{
		{"csv", `{"args":["compare","--key","ID","a.csv","b.csv"]}`, `review_keys\":1`, false},
		{"csv", `{"args":["compare","--key","ID","a.csv","b.csv","--lines"]}`, "lines", false},
		{"csv", `{"args":["compare","--key","ID","--lines=false","a.csv","b.csv","--lines"]}`, "invalid", true},
		{"batch", `{"jobs":[{"op":"csv","args":["compare","--key","ID","a.csv","b.csv","--lines"]}]}`, "lines", false},
		{"csv", `{"args":["compare","--key","ID","a.csv","../b.csv"]}`, "invalid", true},
		{"batch", `{"jobs":[{"op":"csv","args":["compare","--key","ID","--lines","a.csv","b.csv"]}]}`, "lines", false},
		{"read", `{"path":"sample.txt","from":2,"to":2}`, "日本語", false},
		{"files", `{}`, "sample.txt", false},
		{"search", `{"patterns":["日本"],"glob":"*.txt"}`, `"line":2`, false},
		{"search", `{"patterns":["missing"]}`, "no_match", false},
		{"search", `{"patterns":["x","y"],"all":true,"split":true,"field":"/a","each":"/t","skip_invalid":true,"path":"arr.jsonl"}`, `"field":"/a/1/t"`, true},
		{"search", `{"patterns":["前","後"],"all":true,"split":true,"chars":0,"field":"/x","path":"data.jsonl"}`, `"gap_before":6`, false},
		{"stat", `{"path":"sample.txt"}`, `"kind":"file"`, false},
		{"wc", `{"path":"sample.txt"}`, `"words":3`, false},
		{"sha256sum", `{"path":"sample.txt"}`, `"sha256":`, false},
		{"batch", `{"jobs":[{"op":"files"},{"op":"read","path":"other"}]}`, "not_found", false},
		{"batch", `{"jobs":[{"op":"read","path":"../outside"}]}`, "invalid", true},
		{"read", `{"path":"sample.txt","root":".."}`, "root", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "glt_" + tc.name, Arguments: json.RawMessage(tc.args)})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Content) != 1 {
				t.Fatal(res)
			}
			s := res.Content[0].(*mcp.TextContent).Text
			if res.IsError != tc.failed || !strings.Contains(s, tc.contains) || !tc.failed && !json.Valid([]byte(s)) {
				t.Errorf("error=%v, text=%q", res.IsError, s)
			}
		})
	}
}

func TestMCPCapabilities(t *testing.T) {
	e, err := core.Open(sample(t), 2, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = e.Configure(core.Policy{Programs: []string{"helper=" + exe}, Write: true}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	a, b := mcp.NewInMemoryTransports()
	server, err := (app{engine: e}).server().Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	listed, err := client.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Tools) != 16 {
		t.Fatal(len(listed.Tools))
	}
	for _, tool := range listed.Tools {
		if tool.Name == "glt_batch" || tool.Name == "glt_exec" || tool.Name == "glt_change" || tool.Name == "glt_session" {
			if tool.Annotations == nil || tool.Annotations.ReadOnlyHint || tool.Annotations.OpenWorldHint == nil || *tool.Annotations.OpenWorldHint != (tool.Name != "glt_change") {
				t.Fatal(tool.Name)
			}
		}
	}
	for _, tc := range []struct {
		name, args, contains string
		failed               bool
	}{
		{"tool", `{"op":"sha512sum"}`, "one file path", true},
		{"tool", `{"op":"tail","args":["-n","1","sample.txt"]}`, "last", false},
		{"tool", `{"op":"rm","args":["sample.txt"]}`, "invalid", true},
		{"tool", `{"op":"exec","args":["helper"]}`, "invalid", true},
		{"change", `{"op":"touch","args":["new"]}`, "ok", false},
		{"exec", `{"args":["other"]}`, "denied", true},
		{"exec", `{"args":["helper","-test.run=^$"]}`, "exit_code", false},
		{"session", `{"action":"start","args":["helper","-test.run=^$"]}`, "handle", false},
		{"session", `{"action":"kill","handle":1}`, "stopped", false},
		{"batch", `{"jobs":[{"id":"src","op":"read","path":"sample.txt"},{"op":"sort","input_from":"src"}]}`, "last", false},
	} {
		res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "glt_" + tc.name, Arguments: json.RawMessage(tc.args)})
		if err != nil {
			t.Fatal(err)
		}
		text := res.Content[0].(*mcp.TextContent).Text
		if res.IsError != tc.failed || !strings.Contains(text, tc.contains) {
			t.Errorf("%s: %s", tc.name, text)
		}
	}
}

func TestPartialSearchCLI(t *testing.T) {
	root := sample(t)
	if err := os.WriteFile(filepath.Join(root, "bad.txt"), []byte{0xff}, 0600); err != nil {
		t.Fatal(err)
	}
	var out, diag bytes.Buffer
	code := cli(t.Context(), []string{"--root", root, "search", "first"}, strings.NewReader(""), &out, &diag)
	if code != 2 || out.String() != "sample.txt:1:first\n" || !strings.Contains(diag.String(), `invalid_utf8: "bad.txt"`) {
		t.Fatal(code, out.String(), diag.String())
	}
}

func TestAnalysisOffsetHelp(t *testing.T) {
	for _, op := range []string{"data", "csv", "md", "code", "impact"} {
		var opts options
		_, jobs, err := parse([]string{op, "--offset", "7", "file"}, &opts, strings.NewReader(""))
		if err != nil || len(jobs) != 1 || jobs[0].Offset != 7 || !strings.Contains(help, "\n  "+op+" [--offset N]") {
			t.Fatal(op, jobs, err)
		}
	}
}

func TestCompleteContextCLI(t *testing.T) {
	root := sample(t)
	var out, diag bytes.Buffer
	code := cli(t.Context(), []string{"--root", root, "search", "--limit", "1", "--after", "1", "-e", "first", "-e", "last"}, strings.NewReader(""), &out, &diag)
	if code != 0 || diag.String() != "truncated: next_offset=1\n" || !strings.Contains(out.String(), "2-日本語") {
		t.Fatal(code, out.String(), diag.String())
	}
}

func TestArrayCLIWhileAppending(t *testing.T) {
	root := sample(t)
	file := filepath.Join(root, "a.jsonl")
	body := `{"a":["ab","cd"]}
{"a":`
	for _, complete := range []bool{false, true} {
		if complete {
			body += `["abcd"]}`
		}
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		var out, diag bytes.Buffer
		code := cli(t.Context(), []string{"--root", root, "search", "--all", "--split", "--field", "/a", "--each", "", "--skip-invalid", "ab", "cd", "a.jsonl"}, strings.NewReader(""), &out, &diag)
		if !strings.Contains(out.String(), "a.jsonl:1:/a/1:[0,2):cd") {
			t.Fatal(code, out.String(), diag.String())
		}
		if complete {
			if code != 0 || diag.Len() != 0 || !strings.Contains(out.String(), "a.jsonl:2:/a/0:[0,4):abcd") {
				t.Fatal(code, out.String(), diag.String())
			}
		} else if code != 2 || !strings.Contains(diag.String(), "invalid_json at line 2") {
			t.Fatal(code, out.String(), diag.String())
		}
	}
}

func TestFragmentDiagnostics(t *testing.T) {
	root := sample(t)
	data := `{"a":["none"]}
{"a":["xxAxxBxx","C","xxD"]}`
	if err := os.WriteFile(filepath.Join(root, "a.jsonl"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	var out, diag bytes.Buffer
	code := cli(t.Context(), []string{"--root", root, "search", "--all", "--field", "/a", "--each", "", "--chars", "0", "A", "B", "C", "D", "a.jsonl"}, strings.NewReader(""), &out, &diag)
	if code != 0 || strings.Count(diag.String(), "clipped:") != 2 || !strings.Contains(diag.String(), "a.jsonl:2:/a/0 ") || !strings.Contains(diag.String(), "a.jsonl:2:/a/2 ") {
		t.Fatal(code, out.String(), diag.String())
	}
}

func TestSearchRecoveryHints(t *testing.T) {
	root := t.TempDir()
	line := "承認" + strings.Repeat("背", 30) + "撤回" + strings.Repeat("景", 30) + "配布"
	for name, data := range map[string]string{
		"notes.txt":  "header\n" + line + "\n" + line,
		"section.md": "# Title\n" + line,
		"value.json": `{"v":"` + line + `"}`,
		"log.jsonl":  "{\"v\":\"承認\"}\n{",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		args, hint string
		code       int
	}{
		{"--all --split --chars 1 承認 配布 notes.txt", "glt read --from 2 --to 2 FILE", 0},
		{"--all --split --chars 1 --sections 承認 配布 section.md", "glt md --section", 0},
		{"--all --split --chars 1 --field /v 承認 配布 value.json", "glt data --get", 0},
		{"--all --split --chars 100 承認 配布 notes.txt", "", 0},
		{"--skip-invalid --field /v 承認 log.jsonl", "partial results (exit 2)", 2},
		{"--skip-invalid --field /v absent log.jsonl", "partial results (exit 2)", 2},
		{"--skip-invalid --field /v absent missing.jsonl", "", 2},
	} {
		for _, machine := range []bool{false, true} {
			opts := []string{"--root", root}
			if machine {
				opts = append(opts, "--json")
			}
			var out, diag bytes.Buffer
			code := cli(t.Context(), append(append(opts, "search"), strings.Fields(tc.args)...), nil, &out, &diag)
			want := 0
			if tc.hint != "" && !machine {
				want = 1
			}
			got := strings.Count(diag.String(), "gap: ") + strings.Count(diag.String(), "partial results")
			if code != tc.code || got != want || (want == 1 && !strings.Contains(diag.String(), tc.hint)) || (machine && (!json.Valid(out.Bytes()) || diag.Len() != 0)) || strings.Contains(out.String(), "gap: ") {
				t.Errorf("%s json=%v exit=%d stdout=%s stderr=%s", tc.args, machine, code, out.String(), diag.String())
			}
		}
	}
}

func writeCSVSample(t *testing.T, root string) {
	t.Helper()
	for name, body := range map[string]string{"a.csv": "ID\n01\n02\n", "b.csv": "ID\n01\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCSVCLI(t *testing.T) {
	root := t.TempDir()
	writeCSVSample(t, root)
	for _, tc := range []struct {
		args    string
		success bool
	}{
		{"compare --key ID --lines a.csv b.csv", true},
		{"compare --key ID a.csv b.csv --lines", true},
		{"compare --key ID -- a.csv b.csv --lines", false},
		{"compare --key ID --lines a.csv b.csv --lines", false},
		{"compare --key ID --lines=false a.csv b.csv --lines", false},
		{"compare --key ID -lines=true a.csv b.csv --lines", false},
		{"compare --key ID a.csv b.csv --lines=true", false},
		{"compare --key ID --lines --lines a.csv b.csv", true},
		{"compare --key ID a.csv b.csv --typo", false},
		{"compare --key ID a.csv ../b.csv --lines", false},
		{"compare --key ID --key ID a.csv b.csv", false},
		{"compare a.csv b.csv", false},
		{"--stdin compare --key ID a.csv b.csv", false},
		{"compare --key ID a.csv", false},
		{"compare --key ID a.csv ../b.csv", false},
	} {
		var out, diag bytes.Buffer
		code := cli(t.Context(), append([]string{"--root", root, "csv"}, strings.Fields(tc.args)...), strings.NewReader(""), &out, &diag)
		if (code == 0) != tc.success || tc.success && (!json.Valid(out.Bytes()) || !strings.Contains(out.String(), `"lines":[{"left":[3],"right":[]}]`)) {
			t.Fatal(tc.args, code, out.String(), diag.String())
		}
	}
}

func TestCSVOffsetOrder(t *testing.T) {
	root := t.TempDir()
	writeCSVSample(t, root)
	for _, suffix := range []string{"", " --lines"} {
		var full string
		for i, flags := range []string{"compare", "--offset 5 compare", "compare --offset=5", "compare --offset 5"} {
			var out, diag bytes.Buffer
			code := cli(t.Context(), append([]string{"--root", root, "csv"}, strings.Fields(flags+" --key ID a.csv b.csv"+suffix)...), strings.NewReader(""), &out, &diag)
			if code != 0 {
				t.Fatal(diag.String())
			}
			if i == 0 {
				full = out.String()
			} else if out.String() != full[5:] {
				t.Fatal(flags, out.String())
			}
		}
	}
}
