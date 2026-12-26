package main

import (
	"encoding/json"
	"fmt"
	"io"
)

type guide struct {
	Topic string `json:"topic"`
	Tier  string `json:"tier"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

type helpResult struct {
	guide
	Topics []string `json:"topics,omitempty"`
}

func (g guide) result() helpResult {
	r := helpResult{guide: g}
	if g.Topic == "start" {
		for _, other := range guides[1:] {
			r.Topics = append(r.Topics, other.Topic)
		}
	}
	return r
}

var guides = []guide{
	{"start", "T1", "Find, read and convert", `glt files --glob '*.md'
glt search --before 1 --after 1 TODO .
glt read --from 1 --to 20 README.md
glt data --to json config.yaml
Use root-relative paths and put flags before arguments. Built-ins default to read-only.
External programs can write and access the network with host permissions.
Next: glt help TOPIC or glt --json help TOPIC. MCP: read glt://help/TOPIC.
T2   search (fields and sections), analyze (code, CSV and data), batch (reuse hits)
T3   limits (paging, spans and cache), safety (permissions)
all  Full CLI syntax and aliases. See docs/commands.md for the CLI to MCP map.`},
	{"search", "T2", "Find evidence in one line, value or section", `glt --json search --chars 8 timeout app.log
glt --json search --all --field /message retry timeout events.jsonl
glt --json search --all --sections retry timeout notes.md
glt md --section decisions notes.md
glt --json search --all --split --chars 12 adopted revoked notes.txt
glt --json search --all --field /message/content --each /text --skip-invalid retry timeout events.jsonl
For omitted bytes in a line or JSONL record, reread the source line, e.g. glt read --from 7 --to 7 notes.txt. A gap may hide a correction.
split groups nearby AND excerpts. Each fragment has half-open UTF-8 text_bytes and matches, relative to the decoded field when field is present, otherwise the file. gap_before counts omitted bytes within that source.
each selects an array child with a JSON Pointer (empty for strings). Only the first match per pattern is shown. Check the full record for later corrections. skip_invalid reports skipped JSONL syntax errors as incomplete even with zero hits.
rc=0; result=$(glt --json search --skip-invalid --field /text retry events.jsonl) || rc=$?
Exit 2 can also mean failure. Inspect status before using stdout: incomplete means partial results. Check issues[].line and repair the source.
For glt_search use patterns and all=true for AND. Choose field (JSON Pointer in one JSON, JSONL, YAML or TOML file) or sections (one Markdown file). Each heading starts a unit. Pass span.section to glt_md via args ["--section",slug,path].
Use before and after_lines for ordinary lines. For chars or line AND, see help batch. For byte ranges see help limits.`},
	{"analyze", "T2", "Inspect data, code and changes", `glt data --pick /users --to jsonl response.json
glt data --compare new.yaml old.yaml
glt csv compare --key id --lines applications.csv arrivals.csv
glt md --links README.md
glt code --refs Start .
glt impact --diff changes.patch .
data --compare NEW OLD shows changes from OLD to NEW.
CSV: exact keys, no cell values. Check both review_rows counts for duplicates, missing or one-sided keys. Check truncated before parsing text.
Use csv compare --offset N --key ID LEFT RIGHT to continue. Each page reads both files again. Start with counts, then append --lines for positions. For multiline records, read beyond the start line.
Use glt_data, glt_csv, glt_md, glt_code or glt_impact with args containing the flags and path. Verify static candidates in the source. See docs/analysis.md.`},
	{"batch", "T2", "Read overlapping hits together", `Pass this JSON to glt batch on stdin or to glt_batch:
{"jobs":[{"op":"search","id":"s","patterns":["TODO"],"chars":8,"omit_items":true},{"op":"read","hits_from":"s","before":1,"after_lines":1}]}
Use a line search without count. Reads revisit live files. Check each status, truncated and context_omitted. For fixed context alone use search --before 1 --after 1. See docs/operations.md for input_from and permissions.`},
	{"limits", "T3", "Resume pages and interpret ranges", `glt --json --max-bytes 4096 search --limit 5 --chars 8 TODO .
Reuse next_offset as --offset with unchanged arguments. Search pages count lines, occurrences (chars), values or sections. Read offsets count bytes within the selected range.
chars counts Unicode code points per side (0..4096). span.match_bytes and text_bytes are zero-based half-open UTF-8 ranges. Use read --offset on file ranges only. span.field means decoded value offsets.
Check match_clipped, proximity_limited, incomplete, match_limit and issues. For limit increase --max-bytes or reduce batch size. --code-cache is opt-in for MCP code analysis. See docs/usage.md.`},
	{"safety", "T3", "Check permissions before enabling tools", `Use paths relative to --root. Traversal skips symlinks. Intermediate links in explicit paths may resolve inside the root. --write enables built-in changes. --allow-host exposes host metadata. --pass-env exposes selected keys. --allow-exec permits named programs with OS privileges including writes and network beyond --root. Only enable trusted programs. Check tools/list for available MCP tools. See docs/operations.md.`},
	{"all", "Reference", "CLI syntax", help},
}

func showHelp(o options, out, diag io.Writer) int {
	for _, page := range guides {
		if o.topic == page.Topic || (o.topic == "" && page.Topic == "start") {
			if o.json {
				if err := json.NewEncoder(out).Encode(page.result()); err != nil {
					fmt.Fprintln(diag, err)
					return 2
				}
			} else {
				fmt.Fprintf(out, "%s  %s\n%s\n", page.Tier, page.Title, page.Text)
			}
			return 0
		}
	}
	fmt.Fprintln(diag, "unknown topic; use glt help")
	return 2
}
