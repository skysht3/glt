package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func csvCompareJob(left, right string, lines bool) Job {
	args := []string{"compare", "--key", "ID"}
	if lines {
		args = append(args, "--lines")
	}
	return Job{Op: "csv", Args: append(args, left, right)}
}

func assertCSVReport(t *testing.T, text, want string) {
	t.Helper()
	var actual, expected any
	if err := json.Unmarshal([]byte(text), &actual); err != nil {
		t.Fatalf("invalid report JSON: %v", err)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("report = %s\nwant %s", text, want)
	}
}

func TestCSVCompareCountsAndOptionalLines(t *testing.T) {
	e := fixture(t, map[string]string{
		"left.csv":  "ID,Name\nA01,private-A\nA02,private-B\nA02,private-C\n",
		"right.csv": "Name,ID\nprivate-D,A01\nprivate-E,A03\n",
	}, 8192)
	const counts = `{"matched_keys":1,"review_keys":2,
		"left":{"rows":3,"only_keys":1,"duplicate_keys":1,"missing_rows":0,"review_rows":2},
		"right":{"rows":2,"only_keys":1,"duplicate_keys":0,"missing_rows":0,"review_rows":1}`
	r := run(t, e, csvCompareJob("left.csv", "right.csv", false), csvCompareJob("left.csv", "right.csv", true))
	for i, result := range r {
		if result.Status != "ok" || result.Incomplete || result.Truncated {
			t.Fatalf("job %d: %+v", i, result)
		}
	}
	assertCSVReport(t, r[0].Text, counts+`}`)
	assertCSVReport(t, r[1].Text, counts+`,"lines":[{"left":[3,4],"right":[]},{"left":[],"right":[3]}]}`)
}

func TestCSVTrailingLines(t *testing.T) {
	e := fixture(t, map[string]string{"left": "ID\na\n", "right": "ID\nb\n", "--lines": "ID\na\n"}, 8192)
	trailing := csvCompareJob("left", "right", false)
	trailing.Args = append(trailing.Args, "--lines")
	literal := csvCompareJob("left", "--lines", false)
	results := run(t, e, csvCompareJob("left", "right", true), trailing, literal)
	for _, result := range results {
		if result.Status != "ok" {
			t.Fatalf("%+v", result)
		}
	}
	if results[0].Text != results[1].Text || strings.Contains(results[2].Text, `"lines":`) ||
		!strings.Contains(results[2].Text, `"matched_keys":1`) {
		t.Fatalf("%+v", results)
	}
}

func TestCSVTrailingLinesDashes(t *testing.T) {
	e := fixture(t, map[string]string{"left": "--,ID\na,a\n", "--": "--,ID\nb,b\n", "right": "--,ID\nb,b\n"}, 8192)
	for _, args := range []string{
		"--key -- left right --lines",
		"-key -- left right --lines",
		"--key=-- left right --lines",
		"--key ID left -- --lines",
	} {
		t.Run(args, func(t *testing.T) {
			job := Job{Op: "csv", Args: strings.Fields("compare " + args)}
			r := run(t, e, job)[0]
			if r.Status != "ok" || !strings.Contains(r.Text, `"lines":[{"left":[2],"right":[]},{"left":[],"right":[2]}]`) {
				t.Fatalf("%+v", r)
			}
		})
	}
}

func TestCSVCompareExactKeysAndPhysicalLines(t *testing.T) {
	e := fixture(t, map[string]string{
		"left.csv":  "\ufeffID,Note\r\n\r\n0012,\"line one\r\nline two\"\r\n12,first\r\n12,second\r\n",
		"right.csv": "ID,Note\n12,shared\n\" \",space is not empty\n,missing one\n,missing two\n",
	}, 8192)
	r := run(t, e, csvCompareJob("left.csv", "right.csv", true))[0]
	if r.Status != "ok" || r.Incomplete || r.Truncated {
		t.Fatalf("%+v", r)
	}
	assertCSVReport(t, r.Text, `{"matched_keys":1,"review_keys":3,
		"left":{"rows":3,"only_keys":1,"duplicate_keys":1,"missing_rows":0,"review_rows":3},
		"right":{"rows":4,"only_keys":1,"duplicate_keys":0,"missing_rows":2,"review_rows":4},
		"lines":[{"left":[3],"right":[]},{"left":[5,6],"right":[2]},
			{"left":[],"right":[3]},{"left":[],"right":[4],"missing":true},{"left":[],"right":[5],"missing":true}]}`)
}

func TestCSVCompareRejectsInputsWithoutPartialReport(t *testing.T) {
	const sentinel = "private-cell-value"
	for _, tc := range []struct {
		name, contents string
	}{
		{"empty file", ""}, {"invalid utf8", "ID\n\xff"}, {"missing header", "Other,Note\n1," + sentinel + "\n"},
		{"duplicate header", "ID,ID\n1," + sentinel + "\n"},
		{"wrong width", "ID,Note\n1,valid\n2," + sentinel + ",extra\n"},
		{"bad quote", "ID,Note\n1,valid\n2,\"" + sentinel + "\n"},
		{"NUL", "ID,Note\n1,valid\n2," + sentinel + "\x00\n"},
		{"byte cap", "ID\n" + strings.Repeat("x", 4<<20)},
		{"row cap", "ID\n" + strings.Repeat("1\n", 50001)},
		{"comma cap", "ID,Note\n1,\"" + strings.Repeat(",", 200000) + "\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := fixture(t, map[string]string{"good.csv": "ID,Note\n1,valid\n", "bad.csv": tc.contents}, 4096)
			for i, result := range run(t, e, csvCompareJob("good.csv", "bad.csv", true), csvCompareJob("bad.csv", "good.csv", true)) {
				if !strings.HasPrefix(result.Error, []string{"right CSV", "left CSV"}[i]) || !result.Failed() || result.Text != "" || result.Truncated {
					t.Fatalf("invalid input produced a complete or pageable report: %+v", result)
				}
				wire, err := json.Marshal(result)
				if err != nil || strings.Contains(string(wire), sentinel) {
					t.Fatal("failed result leaked a cell value or was not serializable")
				}
			}
		})
	}
}

func TestCSVCompareBothPathsAreRootRelative(t *testing.T) {
	e := fixture(t, map[string]string{"ok.csv": "ID\n1\n"}, 4096)
	for _, bad := range []string{"../ok.csv", "/ok.csv", "ok.csv/"} {
		for _, result := range run(t, e, csvCompareJob("ok.csv", bad, false), csvCompareJob(bad, "ok.csv", false)) {
			if !result.Failed() || result.Text != "" {
				t.Fatalf("accepted %q: %+v", bad, result)
			}
		}
	}
}

func TestCSVComparePagedReport(t *testing.T) {
	job := csvCompareJob("left.csv", "right.csv", true)
	files := map[string]string{"left.csv": "ID\n" + strings.Repeat("\"\"\n", 100), "right.csv": "ID\n"}
	complete := run(t, fixture(t, files, 8192), job)[0]
	if complete.Status != "ok" || complete.Truncated || !json.Valid([]byte(complete.Text)) {
		t.Fatalf("invalid full report: %+v", complete)
	}
	e := fixture(t, files, 512)
	var joined strings.Builder
	for {
		r := run(t, e, job)[0]
		if r.Status != "ok" || r.Incomplete || r.Text == "" {
			t.Fatalf("invalid report page at %d: %+v", job.Offset, r)
		}
		joined.WriteString(r.Text)
		if !r.Truncated {
			if job.Offset == 0 || joined.String() != complete.Text {
				t.Fatal("pages did not reconstruct the complete report")
			}
			break
		}
		if r.NextOffset != job.Offset+len(r.Text) || r.NextOffset > len(complete.Text) {
			t.Fatalf("invalid continuation offset %d from %d", r.NextOffset, job.Offset)
		}
		job.Offset = r.NextOffset
	}
}

func TestCSVCompareNoIssuesAndRelay(t *testing.T) {
	e := fixture(t, map[string]string{"a": "ID,Note\n1,a\n02,b\n", "b": "ID,Note\n02,c\n1,d\n"}, 8192)
	j := csvCompareJob("a", "b", true)
	j.ID = "report"
	r := run(t, e, j, Job{Op: "data", Args: []string{"--pick", "/review_keys"}, InputFrom: "report"})
	if r[0].Failed() || !strings.Contains(r[0].Text, `"lines":[]`) || r[1].Text != "0\n" {
		t.Fatal(r)
	}
}

func TestCSVFileKinds(t *testing.T) {
	e := fixture(t, map[string]string{"ok": "ID\n1\n"}, 4096)
	if err := os.Mkdir(filepath.Join(e.root.Name(), "dir"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"missing", "dir", "link"} {
		t.Run(path, func(t *testing.T) {
			if path == "link" {
				if err := os.Symlink("ok", filepath.Join(e.root.Name(), "link")); err != nil {
					t.Skip(err)
				}
			}
			for i, r := range run(t, e, csvCompareJob(path, "ok", false), csvCompareJob("ok", path, false)) {
				if !r.Failed() || !strings.HasPrefix(r.Error, []string{"left CSV", "right CSV"}[i]) || path == "missing" && r.Status != "not_found" {
					t.Fatal(r)
				}
			}
		})
	}
}

func TestCSVSummaryMatchesDetails(t *testing.T) {
	for _, tc := range []struct {
		rows string
		want csvCounts
	}{
		{"", csvCounts{}},
		{"1,x,y\n1,y,z\n,,x\n,,z\n", csvCounts{Rows: 4, DuplicateKeys: 1, MissingRows: 2, ReviewRows: 4}},
	} {
		e := fixture(t, map[string]string{"a": "ID,N,N\n" + tc.rows}, 4096)
		for _, lines := range []bool{false, true} {
			r := run(t, e, csvCompareJob("a", "a", lines))[0]
			var got csvReport
			if r.Failed() || json.Unmarshal([]byte(r.Text), &got) != nil || got.Left != tc.want || got.Right != tc.want || got.ReviewKeys != tc.want.DuplicateKeys || got.MatchedKeys != tc.want.DuplicateKeys || (got.Lines != nil) != lines {
				t.Fatal(r)
			}
		}
	}
}
