package core

import (
	"fmt"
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
