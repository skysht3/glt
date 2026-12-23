// Package core runs local jobs for both front ends.
package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"
)

const (
	MaxJobs       = 32
	DefaultBudget = 64 << 10
	MaxInput      = 1 << 20
	// Reserve space for status, pagination and omission metadata in each result.
	overhead = 256
)

type Job struct {
	dirOnly  bool
	hits     []Item
	relay    bool // set only by the scheduler for hidden input_from sources
	OmitText bool `json:"omit_text,omitempty" jsonschema:"Omit successful text from final response after use by dependencies"`

	OmitItems   bool    `json:"omit_items,omitempty" jsonschema:"Omit a complete search result's items after a batch read consumes them"`
	HitsFrom    string  `json:"hits_from,omitempty" jsonschema:"Batch read of the line ranges from a text search job id"`
	All         bool    `json:"all,omitempty" jsonschema:"Require every pattern in the same line, selected string, or section"`
	Split       bool    `json:"split,omitempty" jsonschema:"Group nearby excerpts for one witness per AND pattern"`
	Each        *string `json:"each,omitempty" jsonschema:"With all and field, resolve this JSON pointer within each array element"`
	SkipInvalid bool    `json:"skip_invalid,omitempty" jsonschema:"Report and skip malformed JSON syntax in JSONL field search"`
	Sections    bool    `json:"sections,omitempty" jsonschema:"Search each heading and its body up to the next Markdown heading in one file"`
	Chars       *int    `json:"chars,omitempty" jsonschema:"Search excerpt radius in Unicode code points; 0 shows just matches"`
	Field       *string `json:"field,omitempty" jsonschema:"JSON pointer to a string in one structured file or each JSONL record"`
	Format      string  `json:"format,omitempty" jsonschema:"Override structured search format"`

	ID        string   `json:"id,omitempty"`
	After     []string `json:"after,omitempty" jsonschema:"Require successful predecessors by id"`
	AfterAny  []string `json:"after_any,omitempty" jsonschema:"Wait for completion even on failure"`
	InputFrom string   `json:"input_from,omitempty" jsonschema:"Use complete text output from job id"`
	Args      []string `json:"args,omitempty" jsonschema:"Tool arguments, including program name for exec"`
	Input     string   `json:"input,omitempty"`
	TimeoutMS int      `json:"timeout_ms,omitempty" jsonschema:"Per-exec deadline in milliseconds"`
	Events    string   `json:"events,omitempty"`
	Compact   bool     `json:"compact,omitempty" jsonschema:"Summarize adjacent duplicate exec output lines"`

	Op         string   `json:"op" jsonschema:"Built-in operation or explicitly permitted exec"`
	Path       string   `json:"path,omitempty" jsonschema:"Relative path. Defaults to . for files and search."`
	From       int      `json:"from,omitempty" jsonschema:"First line for read (one based)"`
	To         int      `json:"to,omitempty" jsonschema:"Last line for read (inclusive)"`
	Before     int      `json:"before,omitempty"`
	AfterLines int      `json:"after_lines,omitempty"`
	Patterns   []string `json:"patterns,omitempty" jsonschema:"Search terms combined with OR unless all is enabled"`
	Regex      bool     `json:"regex,omitempty"`
	IgnoreCase bool     `json:"ignore_case,omitempty"`
	Count      bool     `json:"count,omitempty" jsonschema:"Only count matching lines"`
	Glob       string   `json:"glob,omitempty" jsonschema:"Go glob on the file name only"`
	Hidden     bool     `json:"hidden,omitempty" jsonschema:"Include dot entries in directory walks"`
	Limit      int      `json:"limit,omitempty" jsonschema:"Maximum items for files or search"`
	Offset     int      `json:"offset,omitempty" jsonschema:"Use next_offset with unchanged arguments"`
}

type Issue struct {
	Line   int    `json:"line,omitempty"`
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason"`
}

// Only excerpt hits need these mutually exclusive representations.
// Embed them so ordinary lines pay for one pointer and JSON stays flat.
type Excerpt struct {
	Span      *Span      `json:"span,omitempty"`
	Fragments []Fragment `json:"fragments,omitempty"`
}

type Item struct {
	Path string `json:"path"`
	*Excerpt
	Line    int      `json:"line,omitempty"`
	Text    string   `json:"text,omitempty"`
	Lines   []string `json:"lines,omitempty"`
	Hits    []int    `json:"hits,omitempty"`
	Clipped bool     `json:"clipped,omitempty"`
}

type Counts struct {
	Lines int64 `json:"lines"`
	Words int64 `json:"words"`
	Bytes int64 `json:"bytes"`
}

type Metadata struct {
	Kind     string `json:"kind"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
}

type Result struct {
	ItemsOmitted int    `json:"items_omitted,omitempty"`
	Warning      string `json:"warning,omitempty"`
	Omitted      int    `json:"omitted_bytes,omitempty"`

	Stderr     string   `json:"stderr,omitempty"`
	ExitCode   *int     `json:"exit_code,omitempty"`
	ElapsedMS  int64    `json:"elapsed_ms,omitempty"`
	Dropped    int64    `json:"dropped_bytes,omitempty"`
	Lossy      bool     `json:"lossy,omitempty"`
	More       bool     `json:"more,omitempty"`
	WaitStatus string   `json:"wait_status,omitempty"`
	Matched    bool     `json:"matched,omitempty"`
	Handle     int      `json:"handle,omitempty"`
	Handles    []int    `json:"handles,omitempty"`
	Log        *Summary `json:"log,omitempty"`
	Digest     string   `json:"digest,omitempty"`

	Op             string    `json:"op"`
	Status         string    `json:"status"`
	Error          string    `json:"error,omitempty"`
	Text           string    `json:"text,omitempty"`
	Items          []Item    `json:"items,omitempty"`
	Count          *int      `json:"count,omitempty"`
	Counts         *Counts   `json:"counts,omitempty"`
	Stat           *Metadata `json:"stat,omitempty"`
	SHA256         string    `json:"sha256,omitempty"`
	Incomplete     bool      `json:"incomplete,omitempty"`
	Skipped        int       `json:"skipped,omitempty"`
	Issues         []Issue   `json:"issues,omitempty"`
	ContextOmitted bool      `json:"context_omitted,omitempty"`
	MatchLimit     bool      `json:"match_limit,omitempty"`
	SkippedBinary  int       `json:"skipped_binary,omitempty"`
	Truncated      bool      `json:"truncated,omitempty"`
	NextOffset     int       `json:"next_offset,omitempty"`
}

func (r *Result) omitText() {
	if !r.Failed() && !r.Truncated && r.Text != "" {
		r.Omitted = len(r.Text)
		r.Text = ""
	}
}

func (r Result) Failed() bool {
	return r.Status != "ok" && r.Status != "no_match" && r.Status != "stopped"
}

type Engine struct {
	cached       atomic.Pointer[graph]
	cacheEnabled bool
	external
	root   *os.Root
	tree   fs.FS
	slots  chan struct{}
	budget int
}

func Open(dir string, workers, budget int) (*Engine, error) {
	if workers < 1 || workers > MaxJobs {
		return nil, fmt.Errorf("jobs must be 1..%d", MaxJobs)
	}
	if budget < 512 || budget > 4<<20 {
		return nil, errors.New("max-bytes must be 512..4194304")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &Engine{root: root, tree: root.FS(), slots: make(chan struct{}, workers), budget: budget}, nil
}

var errDir = errors.New("trailing separator requires a directory")
var errFile = errors.New("expected a regular file")
var errText = errors.New("expected UTF-8 text without NUL")
var errLine = errors.New("search line exceeds 1 MiB; use read for this file")

func failure(op string, err error) Result {
	status, detail := "io_error", "filesystem operation failed"
	switch {
	case errors.Is(err, context.Canceled):
		status, detail = "canceled", "request canceled"
	case errors.Is(err, context.DeadlineExceeded):
		status, detail = "timeout", "deadline exceeded"
	case errors.Is(err, errPartial):
		status, detail = "partial", err.Error()
	case errors.Is(err, fs.ErrExist):
		status, detail = "exists", "destination exists"
	case errors.Is(err, fs.ErrPermission):
		status, detail = "denied", "permission denied"
	case errors.Is(err, fs.ErrNotExist):
		status, detail = "not_found", "path not found"
	case errors.Is(err, errDir), errors.Is(err, errFile), errors.Is(err, errText), errors.Is(err, errLine):
		status, detail = "unsupported", err.Error()
	}
	return Result{Op: op, Status: status, Error: detail}
}

// Normalize only spelling variants. Cleaning the whole path would silently
// accept ".." and could change which object a mutation targets.
func rootPath(s string) (name string, dirOnly bool, err error) {
	name = filepath.ToSlash(s)
	for strings.HasPrefix(name, "./") && len(name) > 2 {
		name = name[2:]
	}
	dirOnly = strings.HasSuffix(name, "/")
	name = strings.TrimSuffix(name, "/")
	if !fs.ValidPath(name) || !filepath.IsLocal(name) || strings.ContainsAny(name, "\x00\\:") {
		return "", false, errArgs
	}
	return name, dirOnly, nil
}

func (j *Job) validate() string {
	if j.Events != "" && (j.Op != "exec" || j.Events != "go-test" || j.Compact) {
		return "events requires exec and go-test without compact"
	}
	if j.Chars != nil && (j.Op != "search" || j.Count || *j.Chars < 0 || *j.Chars > 4096) {
		return "chars requires search without count and a radius of 0..4096"
	}
	if j.All && j.Op != "search" {
		return "all requires search"
	}
	if j.Split && (!j.All || j.Count) {
		return "split requires all without count"
	}
	if j.Sections && (j.Op != "search" || j.Path == "" || j.Field != nil || j.Glob != "" || j.Hidden) {
		return "sections requires one Markdown file"
	}
	if j.Format != "" && j.Field == nil {
		return "format requires field"
	}
	if j.Field != nil {
		if _, err := pointer(*j.Field); err != nil || j.Op != "search" || j.Path == "" || j.Glob != "" || j.Hidden {
			return "field requires a JSON pointer and one structured file"
		}
		if j.Format == "" {
			j.Format = formatOf(j.Path)
		}
		if !in("json jsonl yaml toml", j.Format) {
			return "expected format json, jsonl, yaml or toml"
		}
	}
	if j.Each != nil {
		if _, err := pointer(*j.Each); err != nil || !j.All || j.Field == nil {
			return "each requires all, field and a relative JSON pointer"
		}
		// Reserve six digits for the concrete index under the structured input limits.
		if _, err := pointer(*j.Field + "/999999" + *j.Each); err != nil {
			return "expanded element pointer exceeds limits"
		}
	}
	if j.SkipInvalid && (j.Field == nil || j.Format != "jsonl") {
		return "skip_invalid requires JSONL field search"
	}
	if j.HitsFrom != "" && j.Op == "read" && j.hits != nil {
		return ""
	}
	if j.Before != 0 || j.AfterLines != 0 {
		if j.Op != "search" || j.Count || j.Chars != nil || j.Field != nil || j.All || j.Sections || j.Before < 0 || j.AfterLines < 0 || j.Before > 256 || j.AfterLines > 256 {
			return "line context requires ordinary text search with 0..256 lines; use hits_from for all"
		}
	}
	if IsAnalysis(j.Op) || j.Op == "exec" || IsTool(j.Op) || IsChange(j.Op) {
		if j.Path != "" || j.From != 0 || j.To != 0 || j.Regex || j.IgnoreCase || j.Count || j.Hidden || j.Limit != 0 || j.Glob != "" || len(j.Patterns) > 0 || j.Offset < 0 {
			return "unexpected options"
		}
		if j.Op == "exec" {
			if len(j.Args) == 0 || j.TimeoutMS < 0 || j.TimeoutMS > maxMS || j.Offset != 0 {
				return "invalid exec arguments"
			}
		} else if j.TimeoutMS != 0 || j.Compact || IsChange(j.Op) && j.Offset != 0 {
			return "unexpected execution options"
		}
		return ""
	}
	if len(j.Args) > 0 || j.Input != "" || j.InputFrom != "" || j.TimeoutMS != 0 || j.Compact {
		j.Op = "unknown"
		return "unexpected tool arguments"
	}
	if IsHash(j.Op) && j.Path == "" {
		return "hash requires one file path and no text options"
	}
	listing := j.Op == "files" || j.Op == "search"
	if !listing && j.Op != "read" && j.Op != "wc" && j.Op != "stat" && !IsHash(j.Op) {
		j.Op = "unknown"
		return "unknown operation"
	}
	if listing && j.Path == "" {
		j.Path = "."
	}
	var err error
	j.Path, j.dirOnly, err = rootPath(j.Path)
	if err != nil {
		return "expected a root-relative path without .."
	}
	if j.dirOnly && (!listing && j.Op != "stat" || j.Field != nil || j.Sections) {
		return errDir.Error()
	}
	if len(j.Glob) > 4096 {
		return "file name glob exceeds 4096 bytes"
	}
	if j.From < 0 || j.To < 0 || (j.To > 0 && j.To < j.From) || j.Offset < 0 || j.Limit < 0 {
		return "invalid range, offset or limit"
	}
	if j.Op != "read" && (j.From != 0 || j.To != 0) {
		return "from and to require read"
	}
	if !listing && (j.Hidden || j.Glob != "" || j.Limit != 0 || (j.Op != "read" && j.Offset != 0)) {
		return "unsupported listing options"
	}
	if _, err := path.Match(j.Glob, ""); err != nil || strings.Contains(j.Glob, "/") {
		return "expected a valid file name glob"
	}
	if j.Op != "search" && (len(j.Patterns) > 0 || j.Regex || j.IgnoreCase || j.Count) {
		return "search options require search"
	}
	if j.Op == "search" {
		if len(j.Patterns) == 0 || len(j.Patterns) > 32 {
			return "supply 1..32 patterns"
		}
		if j.Count && (j.Offset != 0 || j.Limit != 0) {
			return "count cannot be paged"
		}
		for _, p := range j.Patterns {
			if len(p) == 0 || len(p) > 4096 || !utf8.ValidString(p) {
				return "each pattern must be 1..4096 bytes of UTF-8"
			}
		}
	}
	return ""
}

// Jobs with identical traversal rules share the directory walk and file streams.
// Each result has one writer and retains its position even on partial failure.
func (e *Engine) Run(ctx context.Context, jobs []Job) ([]Result, error) {
	n := len(jobs)
	if n == 0 || n > MaxJobs {
		return nil, fmt.Errorf("expected 1..%d jobs", MaxJobs)
	}
	// Account for array brackets, separators and the CLI newline.
	per := (e.budget - 2 - n) / n
	if per < overhead+128 {
		return nil, errors.New("increase max-bytes or reduce batch size")
	}
	results, err := e.schedule(ctx, jobs, per)
	for i := range results {
		if jobs[i].OmitText {
			results[i].omitText()
		}
	}
	return results, err
}

func (e *Engine) wave(ctx context.Context, jobs []Job, per int) []Result {
	out := make([]Result, len(jobs))
	type key struct {
		op, name, glob string
		hidden         bool
		unique         int
	}
	groups := map[key][]*task{}
	var order []key
	for i, j := range jobs {
		problem := j.validate()
		if err := ctx.Err(); err != nil {
			out[i] = failure(j.Op, err)
			continue
		}
		out[i] = Result{Op: j.Op, Status: "ok"}
		t := &task{job: j, r: &out[i], space: per - overhead}
		k := key{op: j.Op, name: j.Path}
		if problem == "" {
			switch j.Op {
			case "data", "md", "code", "impact":
				problem = t.prepare()
				if problem == "" {
					k.name = t.opt.file
					k.glob = t.opt.format
					if j.Op == "impact" {
						k.op = "code"
					} else if j.Op != "code" && k.name == "" {
						k.glob += "\x00" + j.Input
					}
				}
			case "files", "search":
				k = key{op: "walk", name: j.Path, glob: j.Glob, hidden: j.Hidden}
				if j.Op == "search" {
					problem = t.compile()
					if j.Field != nil {
						k = key{op: "fields", name: j.Path, glob: j.Format}
					} else if j.Sections {
						k = key{op: "sections", name: j.Path}
					}
				}
			case "wc", "sha256sum", "md5sum", "sha1sum", "sha384sum", "sha512sum":
				k.op = "stream"
			default:
				k.unique = i
			}
		}
		if problem != "" {
			out[i].Status = "invalid"
			out[i].Error = problem
			continue
		}
		if groups[k] == nil {
			order = append(order, k)
		}
		groups[k] = append(groups[k], t)
	}
	var wg sync.WaitGroup
	for _, k := range order {
		group := groups[k]
		run := func() {
			var err error
			select {
			case e.slots <- struct{}{}:
				defer func() { <-e.slots }()
				if err = ctx.Err(); err == nil {
					switch k.op {
					case "data", "md", "code":
						err = e.analyze(ctx, group)
					case "walk":
						err = e.walk(ctx, group)
					case "fields":
						err = e.searchFields(ctx, group)
					case "sections":
						err = e.searchSections(ctx, group)
					case "stream":
						err = e.stream(ctx, group)
					case "csv":
						s, issue := e.compareCSV(ctx, group[0].job)
						group[0].deliver(ctx, s, issue)
					case "stat":
						err = e.stat(group[0])
					case "read":
						if group[0].job.HitsFrom != "" {
							err = e.readHits(ctx, group[0])
						} else {
							err = e.read(ctx, group[0])
						}
					case "exec":
						err = e.exec(ctx, group[0])
					default:
						err = e.tool(ctx, group[0])
					}
				}
			case <-ctx.Done():
				err = ctx.Err()
			}
			for _, t := range group {
				if err != nil && !t.done {
					*t.r = failure(t.job.Op, err)
				}
			}
		}
		if len(order) == 1 {
			run()
		} else {
			wg.Go(run)
		}
	}
	wg.Wait()
	return out
}
