package core

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestDecodedJSONLMerits(t *testing.T) {
	e := fixture(t, map[string]string{"sample.jsonl": "{\"text\":\"日本\"}\r\n" + `{"text":"\u65e5\u672c"}` + "\n" + `{"metadata":"日本"}`}, DefaultBudget)
	field := "/text"
	j := Job{Op: "search", Path: "sample.jsonl", Field: &field, Patterns: []string{"日本"}}
	r := run(t, e, j)[0]
	if len(r.Items) != 2 {
		t.Fatalf("%+v", r)
	}
	for i, m := range r.Items {
		if m.Line != i+1 || m.Text != "日本" || m.Span.Match != [2]int{0, 6} {
			t.Fatalf("record %d: %+v", i+1, m)
		}
	}
}

func TestSearchAllClosestInRecord(t *testing.T) {
	s := "採用" + strings.Repeat("前", 4096) + "判断" + strings.Repeat("後", 4096) + "採用と判断"
	e := fixture(t, map[string]string{"sample.jsonl": fmt.Sprintf("{\"text\":%q}\n", s) +
		`{"text":"採用","metadata":"判断"}` + "\n" + `{"text":"判断"}` + "\n" +
		`{"text":"判断で採用"}`}, 4096)
	zero, field := 0, "/text"
	j := Job{Op: "search", Path: "sample.jsonl", All: true, Field: &field, Chars: &zero,
		Patterns: []string{"採用", "判断"}, Limit: 1}
	first := run(t, e, j)[0]
	if len(first.Items) != 1 || first.Items[0].Text != "採用と判断" ||
		first.Items[0].Span.Match != [2]int{len(s) - len("採用と判断"), len(s)} || first.NextOffset != 1 {
		t.Fatalf("%+v", first)
	}
	j.Offset = first.NextOffset
	last := run(t, e, j)[0]
	if last.Truncated || len(last.Items) != 1 || last.Items[0].Line != 4 || last.Items[0].Text != "判断で採用" {
		t.Fatalf("%+v", last)
	}
	j.Offset, j.Limit, j.Count, j.Chars = 0, 0, true, nil
	r := run(t, e, j)[0]
	if r.Count == nil || *r.Count != 2 {
		t.Fatalf("%+v", r)
	}
}

func TestSearchAllRegexAndCandidateLimit(t *testing.T) {
	zero := 0
	j := Job{Op: "search", Path: "sample", Patterns: []string{"ab+", "cd"}, Regex: true, All: true, Chars: &zero}
	e := fixture(t, map[string]string{"sample": strings.Repeat("ABB ", maxOccurrences+1) + "cD\nAB\ncD"}, DefaultBudget)
	j.IgnoreCase = true
	r := run(t, e, j)[0]
	if len(r.Items) != 1 || !r.Items[0].Span.ProximityLimited ||
		r.Items[0].Span.Match[1] != (maxOccurrences+1)*len("ABB ")+2 {
		t.Fatalf("%+v", r)
	}
}

func TestSearchMarkdownSections(t *testing.T) {
	body := "preamble 採用 判断\r\n# 親\r\n採用\r\n## 子\r\n判断\r\n" +
		"# 空区切り\r\n採用\r\n##\r\n判断\r\n\r\n" +
		"選択\r\n====\r\n採用\r\n```\r\n# 見出しではない\r\n```\r\n判断\r\n" +
		"# 選択\r\n判断のうえ採用\r\n"
	e := fixture(t, map[string]string{"doc.md": body}, DefaultBudget)
	n := 0
	j := Job{Op: "search", Path: "doc.md", Patterns: []string{"採用", "判断"}, All: true, Sections: true, Chars: &n, Limit: 1}
	first := run(t, e, j)[0]
	if len(first.Items) != 1 || first.Items[0].Line != 11 || first.Items[0].Span.Section != "選択" || first.NextOffset != 1 {
		t.Fatalf("%+v", first)
	}
	m := first.Items[0]
	want := body[m.Span.Match[0]:m.Span.Match[1]]
	if want != m.Text || !strings.HasPrefix(want, "採用\r\n") || !strings.HasSuffix(want, "判断") {
		t.Fatalf("%q %+v", want, m)
	}
	j.Offset = first.NextOffset
	r := run(t, e, j)[0]
	if len(r.Items) != 1 || r.Items[0].Line != 18 || r.Items[0].Span.Section != "選択-1" || r.Truncated {
		t.Fatalf("%+v", r)
	}
}

func TestSplitWitnesses(t *testing.T) {
	body := "🙂採用" + strings.Repeat("間", 1000) + "前案は撤回" + strings.Repeat("間", 1000) + "再検討\n"
	md := "# Other\nno\n## Decision\n" + body
	field := "/text"
	files := map[string]string{"d.md": md, "d.jsonl": `{"text":"\ud83d\ude42採用` + body[len("🙂採用"):len(body)-1] + `\n"}`}
	e := fixture(t, files, 1024)
	radius := 1
	for _, j := range []Job{
		{Op: "search", Path: "d.md", Sections: true, All: true, Split: true, Chars: &radius},
		{Op: "search", Path: "d.jsonl", Field: &field, All: true, Split: true, Chars: &radius},
	} {
		source := body
		if j.Sections {
			source = md
		}
		j.Patterns = []string{"再検討", "採用"}
		r := run(t, e, j)[0]
		if len(r.Items) != 1 || len(r.Items[0].Fragments) != 2 {
			t.Fatal(r)
		}
		f := r.Items[0].Fragments
		for i, part := range f {
			span := part.TextBytes
			hit := part.Matches[0]
			if !part.Clipped || source[span[0]:span[1]] != part.Text || source[hit[0]:hit[1]] != j.Patterns[1-i] {
				t.Fatal(part)
			}
			if j.Sections && part.Section != "decision" || !j.Sections && *part.Field != field {
				t.Fatal(part)
			}
		}
		omitted := source[f[0].TextBytes[1]:f[1].TextBytes[0]]
		if !strings.Contains(omitted, "前案は撤回") || len(omitted) != f[1].GapBefore {
			t.Fatal(f)
		}
		j.Patterns = []string{"採用", "再検討"}
		if !reflect.DeepEqual(run(t, e, j)[0], r) {
			t.Fatal("order changed evidence")
		}
	}
}

func TestSplitPageAndBudget(t *testing.T) {
	files := map[string]string{"d": "abcde\nabcde\n"}
	e := fixture(t, files, 1024)
	radius := 1
	j := Job{Op: "search", Path: "d", All: true, Split: true, Chars: &radius, Patterns: []string{"ab", "de"}, Limit: 1}
	r := run(t, e, j)[0]
	f := r.Items[0].Fragments
	if r.NextOffset != 1 || len(f) != 1 || f[0].Text != "abcde" || len(f[0].Matches) != 2 {
		t.Fatal(r)
	}
	j.Offset = r.NextOffset
	if r := run(t, e, j)[0]; r.Truncated || r.Items[0].Line != 2 {
		t.Fatal(r)
	}
	j.Offset = 0
	j.Regex = true
	j.Patterns = []string{"^", "$"}
	radius = 0
	if r := run(t, e, j)[0]; len(r.Items[0].Fragments) != 2 {
		t.Fatal(r)
	}
	j.Patterns = []string{"a+", "b+"}
	if r := run(t, fixture(t, map[string]string{"d": strings.Repeat("a", 200) + strings.Repeat("b", 200)}, 512), j)[0]; r.Status != "limit" || len(r.Items) != 0 {
		t.Fatal(r)
	}
}

func TestArrayWitnesses(t *testing.T) {
	field, each := "/m", "/t~1x"
	rows := []string{`{"m":[{"t/x":"根拠","other":"上限"}]}`, `{"m":[{"t/x":"上限"}]}`,
		`{"m":[null,{"t/x":"🙂\n根拠"},{"t/x":1},{"t/x":"\u4e0a限"}]}`, `{"m":[{"t/x":"根拠上限"}]}`}
	e := fixture(t, map[string]string{"a.jsonl": strings.Join(rows, "\r\n")}, DefaultBudget)
	j := Job{Op: "search", Path: "a.jsonl", All: true, Field: &field, Each: &each, Patterns: []string{"根拠", "上限"}}
	r := run(t, e, j)[0]
	if len(r.Items) != 2 || r.Items[0].Line != 3 || len(r.Items[1].Fragments) != 1 {
		t.Fatal(r)
	}
	f := r.Items[0].Fragments
	if len(f) != 2 || *f[0].Field != "/m/1/t~1x" || *f[1].Field != "/m/3/t~1x" || f[0].Matches[0] != [2]int{5, 11} || f[1].GapBefore != 0 {
		t.Fatal(f)
	}
	j.Count = true
	if r := run(t, e, j)[0]; *r.Count != 2 {
		t.Fatal(r)
	}
	j.Count = false
	j.Regex = true
	j.Patterns = []string{"^根拠上限$"}
	if r := run(t, e, j)[0]; len(r.Items) != 1 || r.Items[0].Line != 4 {
		t.Fatal(r)
	}
	j.Each = nil
	if r := run(t, e, j)[0]; r.Status != "no_match" {
		t.Fatal(r)
	}
}

func TestSkipInvalidIndependentOfStrictPage(t *testing.T) {
	field := "/text"
	row := `{"text":"ok"}`
	e := fixture(t, map[string]string{"d.jsonl": row + "\n{\n" + row + "\n" + `{"text":`}, DefaultBudget)
	strict := Job{Op: "search", Path: "d.jsonl", Field: &field, Patterns: []string{"ok"}, Limit: 1}
	partial := strict
	partial.SkipInvalid = true
	r := run(t, e, strict, partial)
	if r[0].Status != "invalid" || len(r[0].Items) > 0 || r[1].Status != "incomplete" || !r[1].Incomplete || r[1].Skipped != 2 || r[1].NextOffset != 1 || len(r[1].Items) != 1 || r[1].Issues[1].Line != 4 {
		t.Fatal(r)
	}
	partial.Offset = 1
	if r := run(t, e, partial)[0]; r.Items[0].Line != 3 || r.Truncated {
		t.Fatal(r)
	}
	partial.Offset = 0
	partial.Patterns = []string{"absent"}
	if r := run(t, e, partial)[0]; r.Status != "incomplete" || len(r.Items) > 0 {
		t.Fatal(r)
	}
	for _, data := range []string{row, `{"text":"ok","text":"bad"}`, strings.Repeat("{\n", 40) + row} {
		r := run(t, fixture(t, map[string]string{"d.jsonl": data}, 512), partial)[0]
		if data == row && r.Status != "no_match" || strings.Contains(data, "bad") && r.Status != "invalid" || len(data) > 40 && (r.Skipped != 40 || len(r.Issues) > 8) {
			t.Fatal(r)
		}
	}
}

func TestEvidenceModesRequireExplicitScope(t *testing.T) {
	e := fixture(t, map[string]string{"d.json": `{"a":["x"]}`}, DefaultBudget)
	field, child, invalid := "/a", "", "/~2"
	for _, j := range []Job{
		{Split: true},
		{Split: true, All: true, Count: true},
		{Each: &child, All: true},
		{Field: &field, Each: &child},
		{Field: &field, Each: &invalid, All: true},
		{Field: &field, SkipInvalid: true},
	} {
		j.Op, j.Path, j.Patterns = "search", "d.json", []string{"x"}
		if r := run(t, e, j)[0]; r.Status != "invalid" {
			t.Fatal(j, r)
		}
	}
}

func TestStrictFailureDoesNotFollowTolerantSibling(t *testing.T) {
	field, child := "/text", "/value"
	e := fixture(t, map[string]string{"bad.jsonl": "{\"text\":\"hit\"}\n{\n{\"x\":1,\"x\":2}\n"}, DefaultBudget)
	strict := Job{Op: "search", Path: "bad.jsonl", Field: &field, Patterns: []string{"hit"}}
	partial := strict
	partial.SkipInvalid = true
	single := run(t, e, strict)[0]
	for _, jobs := range [][]Job{{strict, partial}, {partial, strict}} {
		for i, r := range run(t, e, jobs...) {
			if jobs[i].SkipInvalid {
				if r.Status != "invalid" || !strings.Contains(r.Error, "record 3: duplicate key") || len(r.Items) != 0 {
					t.Fatal(r)
				}
			} else if !reflect.DeepEqual(r, single) || !strings.Contains(r.Error, "record 2: invalid JSON") {
				t.Fatal(single, r)
			}
		}
	}
	bad := "missing-slash"
	strict.Field, strict.Each, strict.All = &bad, &child, true
	if r := run(t, e, strict)[0]; r.Status != "invalid" || !strings.HasPrefix(r.Error, "field requires") {
		t.Fatal(r)
	}
}

func TestIssueFitsAfterPathRemoval(t *testing.T) {
	for _, issue := range []Issue{{Line: 123456789, Reason: "invalid_json"}, {Path: strings.Repeat("x", 128), Reason: "denied"}} {
		r := Result{Op: "search", Status: "incomplete", Incomplete: true, Skipped: 1}
		meta, _ := json.Marshal(r)
		r.Issues = []Issue{issue}
		// Leave just 27 bytes for diagnostics, enough for a pathless "denied".
		q := task{r: &r, space: len(meta) + 24 + 27 - overhead}
		q.fitIssues()
		if issue.Line > 0 && len(r.Issues) != 0 {
			t.Fatal(r)
		}
		if issue.Path != "" && (len(r.Issues) != 1 || r.Issues[0].Path != "") {
			t.Fatal(r)
		}
	}
}
