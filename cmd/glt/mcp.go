package main

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/skysht3/glt/internal/core"
)

type pathInput struct {
	Path string `json:"path" jsonschema:"Path relative to the configured root"`
}

type readInput struct {
	Path   string `json:"path"`
	From   int    `json:"from,omitempty" jsonschema:"First line (1-based)"`
	To     int    `json:"to,omitempty" jsonschema:"Last line inclusive"`
	Offset int    `json:"offset,omitempty" jsonschema:"Byte position within this range from next_offset"`
}

type Filters struct {
	Path   string `json:"path,omitempty" jsonschema:"File or directory under root, default ."`
	Glob   string `json:"glob,omitempty" jsonschema:"Go glob on the base name only"`
	Hidden bool   `json:"hidden,omitempty" jsonschema:"Include dot entries"`
	Offset int    `json:"offset,omitempty" jsonschema:"Resume at next_offset"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum items to return"`
}

func (f Filters) job(op string) core.Job {
	return core.Job{Op: op, Path: f.Path, Glob: f.Glob, Hidden: f.Hidden, Limit: f.Limit, Offset: f.Offset}
}

type searchInput struct {
	All         bool    `json:"all,omitempty" jsonschema:"Require all patterns within one line, field or Markdown section"`
	Split       bool    `json:"split,omitempty" jsonschema:"Group nearby excerpts for one witness per AND pattern"`
	Each        *string `json:"each,omitempty" jsonschema:"With all and field, resolve this JSON pointer within each array element"`
	SkipInvalid bool    `json:"skip_invalid,omitempty" jsonschema:"Report and skip malformed JSON syntax in JSONL field search"`
	Sections    bool    `json:"sections,omitempty" jsonschema:"Search sections in a single Markdown file"`
	Chars       *int    `json:"chars,omitempty" jsonschema:"Code points on each side of each nonoverlapping match; 0 shows only matches"`
	Field       *string `json:"field,omitempty" jsonschema:"JSON pointer to a decoded string in a structured file or each JSONL record"`
	Format      string  `json:"format,omitempty" jsonschema:"Optional structured format override: json, jsonl, yaml or toml"`
	Before      int     `json:"before,omitempty"`
	After       int     `json:"after_lines,omitempty"`
	Filters
	Patterns   []string `json:"patterns" jsonschema:"1 to 32 terms, combined with OR unless all is enabled"`
	Regex      bool     `json:"regex,omitempty" jsonschema:"Use Go regular expressions"`
	IgnoreCase bool     `json:"ignore_case,omitempty"`
	Count      bool     `json:"count,omitempty" jsonschema:"Only count matching lines (no pagination)"`
}

func (a app) annotations(name string) *mcp.ToolAnnotations {
	external := name == "session" || name == "exec" || name == "batch" && a.engine.CanExec()
	readOnly := !external && name != "change" && !(name == "batch" && a.engine.CanWrite())
	return &mcp.ToolAnnotations{ReadOnlyHint: readOnly, OpenWorldHint: &external}
}
func register[T any](s *mcp.Server, a app, name, description string, makeJobs func(T) []core.Job) {
	tool := &mcp.Tool{Name: "glt_" + name, Description: description, Annotations: a.annotations(name)}
	mcp.AddTool(s, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in T) (*mcp.CallToolResult, any, error) {
		results, err := a.run(ctx, makeJobs(in))
		if err != nil {
			return nil, nil, err
		}
		failed := true
		for _, r := range results {
			if !r.Failed() {
				failed = false
			}
		}
		var response any = results
		if name != "batch" {
			response = results[0]
		}
		// One JSON text block keeps the payload accessible to text-only clients
		// without sending a second copy of the file contents.
		b, err := json.Marshal(response)
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{IsError: failed, Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
	})
}

func (a app) server() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "glt", Version: version}, &mcp.ServerOptions{Capabilities: &mcp.ServerCapabilities{Resources: &mcp.ResourceCapabilities{}}, Instructions: "Start with glt_files, glt_search, glt_read or glt_data. Read glt://help/start for topics. Use root-relative paths. External programs have host permissions."})
	for _, page := range guides {
		uri := "glt://help/" + page.Topic
		s.AddResource(&mcp.Resource{URI: uri, Name: page.Topic, Description: page.Title, MIMEType: "application/json"}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			b, err := json.Marshal(page.result())
			if err != nil {
				return nil, err
			}
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: "application/json", Text: string(b)}}}, nil
		})
	}
	register(s, a, "read", "Read a UTF-8 file or line range. Resume truncated pages with offset and unchanged range.", func(in readInput) []core.Job {
		return []core.Job{{Op: "read", Path: in.Path, From: in.From, To: in.To, Offset: in.Offset}}
	})
	register(s, a, "files", "List regular files recursively in path order, excluding dot entries by default.", func(f Filters) []core.Job { return []core.Job{f.job("files")} })
	register(s, a, "search", "Search UTF-8 files. Use chars for excerpts, field for decoded strings, sections for Markdown headings, and all to require every pattern in the same unit. span ranges are UTF-8 bytes in the file or decoded field. Check incomplete and issues. See glt://help/search.", func(in searchInput) []core.Job {
		j := in.job("search")
		j.Before, j.AfterLines = in.Before, in.After
		j.Chars, j.Field, j.Format = in.Chars, in.Field, in.Format
		j.All, j.Sections = in.All, in.Sections
		j.Split, j.Each, j.SkipInvalid = in.Split, in.Each, in.SkipInvalid
		j.Patterns, j.Regex, j.IgnoreCase, j.Count = in.Patterns, in.Regex, in.IgnoreCase, in.Count
		return []core.Job{j}
	})
	for op, description := range map[string]string{"wc": "Count LF, ASCII whitespace-delimited words and bytes.", "stat": "Get type, size and modification time.", "sha256sum": "Hash one file with SHA-256."} {
		register(s, a, op, description, func(in pathInput) []core.Job { return []core.Job{{Op: op, Path: in.Path}} })
	}
	register(s, a, "csv", "Compare exact CSV keys. args: compare --key COLUMN [--lines] LEFT RIGHT. Two files only. Counts; --lines adds review record start lines without values. Each offset re-reads both files. Check truncated before parsing text.", func(in csvInput) []core.Job {
		return []core.Job{{Op: "csv", Args: in.Args, Offset: in.Offset}}
	})
	for op, desc := range map[string]string{
		"data":   "Read JSON/JSONL/YAML/TOML. args: --format F, repeated --get /pointer or --size /pointer, --pick /pointer, --to F, --compare file or --hash, then file (omit for input).",
		"md":     "Markdown headings. args: --section slug, --links, --check or --blocks, then file.",
		"code":   "Go/TS/JS/Rust/Python declarations. args: --body name, --symbol name, --refs name, --calls name, --route A,B, --imports, --mermaid then path.",
		"impact": "Map supplied unified diff (input or --diff file) to declarations, callers and tests. args: --old dir then current path.",
	} {
		register(s, a, op, desc+" Use offset for truncated text.", func(in analysisInput) []core.Job {
			return []core.Job{{Op: op, Args: in.Args, Input: in.Input, Offset: in.Offset}}
		})
	}
	register(s, a, "tool", "Local tools: "+core.Tools+". Use args for flags and a file, or input for text. head/tail -n N, sort -r, uniq -c, fold -w N, cut SEP FIELD, tr FROM TO. Hashes: md5sum sha1sum sha384sum sha512sum (one file argument).", func(in toolInput) []core.Job {
		if core.IsHash(in.Op) {
			if len(in.Args) != 1 || in.Input != "" || in.Offset != 0 {
				return []core.Job{{Op: in.Op}}
			}
			return []core.Job{{Op: in.Op, Path: in.Args[0]}}
		}
		if !core.IsTool(in.Op) {
			in.Op = "unknown"
		}
		return []core.Job{{Op: in.Op, Args: in.Args, Input: in.Input, Offset: in.Offset}}
	})
	if a.engine.CanWrite() {
		register(s, a, "change", "Modify files under root: "+core.Changes+". Destinations must be new.", func(in toolInput) []core.Job {
			if !core.IsChange(in.Op) {
				in.Op = "unknown"
			}
			return []core.Job{{Op: in.Op, Args: in.Args, Input: in.Input, Offset: in.Offset}}
		})
	}
	if a.engine.CanExec() {
		register(s, a, "exec", "Run an allowed program with host OS permissions, including writes and network. args[0] must be one of: "+a.engine.Programs(), func(in execInput) []core.Job {
			return []core.Job{{Op: "exec", Args: in.Args, Input: in.Input, TimeoutMS: in.TimeoutMS, Events: in.Events, Compact: in.Compact}}
		})
		mcp.AddTool(s, &mcp.Tool{Name: "glt_session", Annotations: a.annotations("session"), Description: "Run allowed processes with host OS permissions. start/read/write/list/kill. Use kill to release handles. Check wait_status for overflow or buffer_full when waiting for a pattern. Allowed: " + a.engine.Programs()}, func(ctx context.Context, _ *mcp.CallToolRequest, in core.Session) (*mcp.CallToolResult, any, error) {
			r := a.session(ctx, in)
			b, err := json.Marshal(r)
			if err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{IsError: r.Failed(), Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
		})
	}
	register(s, a, "batch", "Ordered results. Jobs may depend on ids via after, after_any or input_from. A read with hits_from uses locations from a text search in this batch. Use omit_items on the source to suppress successfully reread hits. Check every status. Enabled exec runs with host permissions.", func(in batchInput) []core.Job { return in.Jobs })
	return s
}

func (a app) serve(ctx context.Context) error {
	return a.server().Run(ctx, &mcp.StdioTransport{MaxLineLength: core.MaxInput})
}

type toolInput struct {
	Op     string   `json:"op"`
	Args   []string `json:"args,omitempty"`
	Input  string   `json:"input,omitempty"`
	Offset int      `json:"offset,omitempty"`
}
type execInput struct {
	Events    string   `json:"events,omitempty" jsonschema:"go-test summarizes go test -json stdout"`
	Args      []string `json:"args"`
	Input     string   `json:"input,omitempty"`
	TimeoutMS int      `json:"timeout_ms,omitempty"`
	Compact   bool     `json:"compact,omitempty"`
}

type csvInput struct {
	Args   []string `json:"args"`
	Offset int      `json:"offset,omitempty"`
}

type analysisInput struct {
	Args   []string `json:"args,omitempty"`
	Input  string   `json:"input,omitempty"`
	Offset int      `json:"offset,omitempty"`
}
