// Command glt provides local tools by CLI and MCP stdio.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/skysht3/glt/internal/core"
)

const help = `glt [options] command [flags] [arguments]

  help [topic]   Start here. Use --json help for a topic index.
  read [--from N] [--to N] [--offset N] FILE   UTF-8, inclusive line range
  files [filters] [PATH]                         recursive regular files
  search [filters] [--before N --after N | --chars N] [--field POINTER] [-i] [--regex] [--count] PATTERN [PATH]
  search [filters] [--all [--split]] -e TERM -e TERM [PATH]
  search --field POINTER [--skip-invalid] PATTERN FILE
  search --field POINTER [--skip-invalid] --all [--each POINTER] [--split] TERM TERM FILE
  search [--all] --sections [--chars N] -e TERM FILE
  csv [--offset N] compare --key COLUMN [--lines] LEFT RIGHT
  data [--offset N] [--stdin] [--format FORMAT] [--get PTR | --size PTR | --pick PTR [--to FORMAT] | --to FORMAT | --hash | --compare FILE] [FILE]
  md [--offset N] [--stdin] [--section SLUG | --blocks | --links | --check] [FILE]
  code [--offset N] [--mermaid] [--depth N] [--edges FILE] [--symbol NAME | --body NAME | --refs NAME | --calls NAME | --route A,B | --imports] [PATH]
  impact [--offset N] [--stdin | --diff PATCH] [--edges FILE] [--old OLD_TREE] [PATH]
  wc FILE                                        LF, ASCII words, bytes
  stat PATH                                      type, size, modified time
  sha256sum FILE                                 SHA-256 digest
  md5sum|sha1sum|sha384sum|sha512sum FILE
  exec [--stdin] [--compact | --events go-test] -- PROGRAM ARG...   explicitly allowed program
  session                                        JSON lines on stdin
  batch                                          JSON {"jobs":[...]} on stdin
  mcp                                            MCP server on stdin/stdout

Tools (use --stdin or a file for filters, --offset N resumes text):
  ` + core.Tools + `
Changes (--write only): ` + core.Changes + `
Aliases: cat/slice=read, rg/grep=search, fd/ls/find=files
Host options before command: --allow-exec NAME[=/absolute/path] --pass-env KEY
  --allow-host (hostname and absolute paths) --write (built-in changes)
External programs have OS permissions outside --root, including writes and network.
Filters: --glob '*.go' --hidden --limit N --offset N
Options: --code-cache (MCP only) --root DIR (default .) --jobs N --timeout 5s --max-bytes N --json
Paths are relative to root. Pass flags before positional arguments.
Only results with next_offset can be resumed with --offset.
`

type options struct {
	topic           string
	codeCache       bool
	policy          core.Policy
	root            string
	workers, budget int
	timeout         time.Duration
	json            bool
}

func (o *options) flags(f *flag.FlagSet) {
	f.StringVar(&o.root, "root", o.root, "directory to read")
	f.IntVar(&o.workers, "jobs", o.workers, "maximum concurrent groups")
	f.IntVar(&o.budget, "max-bytes", o.budget, "JSON result budget")
	f.DurationVar(&o.timeout, "timeout", o.timeout, "request timeout (0 disables)")
	f.BoolVar(&o.json, "json", o.json, "print JSON")
}

type batchInput struct {
	Jobs []core.Job `json:"jobs" jsonschema:"1 to 32 jobs; results retain input order"`
}

func decodeBatch(r io.Reader) ([]core.Job, error) {
	data, err := io.ReadAll(io.LimitReader(r, core.MaxInput+1))
	if err != nil {
		return nil, err
	}
	if len(data) > core.MaxInput || !utf8.Valid(data) {
		return nil, errors.New("expected UTF-8 JSON up to 1 MiB")
	}
	var in batchInput
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return nil, err
	}
	if dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("unexpected data after batch")
	}
	return in.Jobs, nil
}

func parse(args []string, o *options, in io.Reader) (string, []core.Job, error) {
	flags := func() *flag.FlagSet {
		f := flag.NewFlagSet("glt", flag.ContinueOnError)
		f.SetOutput(io.Discard)
		o.flags(f)
		return f
	}
	top := flags()
	top.BoolVar(&o.codeCache, "code-cache", false, "reuse one verified code graph in MCP")
	top.BoolVar(&o.policy.Write, "write", false, "enable file changes")
	top.BoolVar(&o.policy.AllowHost, "allow-host", false, "enable hostname and absolute paths")
	top.Func("allow-exec", "permit program", func(v string) error { o.policy.Programs = append(o.policy.Programs, v); return nil })
	top.Func("pass-env", "pass and expose environment key", func(v string) error { o.policy.PassEnv = append(o.policy.PassEnv, v); return nil })
	if err := top.Parse(args); err != nil {
		return "", nil, err
	}
	if top.Arg(0) == "help" {
		if top.NArg() > 2 {
			return "", nil, errors.New("usage: glt help [topic]")
		}
		o.topic = top.Arg(1)
		return "help", nil, nil
	}
	if top.NArg() == 0 {
		return "", nil, flag.ErrHelp
	}
	op := top.Arg(0)
	switch op {
	case "cat", "slice":
		op = "read"
	case "rg", "grep":
		op = "search"
	case "fd", "find", "ls":
		op = "files"
	}
	if op == "version" {
		return op, nil, nil
	}
	f := flags()
	j := core.Job{Op: op}
	if op == "read" {
		f.IntVar(&j.From, "from", 0, "first line")
		f.IntVar(&j.To, "to", 0, "last line")
	}
	if op == "search" || op == "files" {
		f.StringVar(&j.Glob, "glob", "", "match base name")
		f.BoolVar(&j.Hidden, "hidden", false, "include dot entries")
		f.IntVar(&j.Limit, "limit", 0, "page size")
	}
	if op == "read" || op == "search" || op == "files" {
		f.IntVar(&j.Offset, "offset", 0, "resume at offset")
	}
	if op == "search" {
		f.BoolVar(&j.All, "all", false, "require every pattern in the same search unit")
		f.BoolVar(&j.Split, "split", false, "split distant AND matches into excerpts")
		f.Func("each", "JSON pointer within each element of the --field array (requires --all)", func(v string) error { j.Each = &v; return nil })
		f.BoolVar(&j.SkipInvalid, "skip-invalid", false, "report and skip malformed JSONL records in field search")
		f.BoolVar(&j.Sections, "sections", false, "search Markdown heading sections in one file")
		f.IntVar(&j.Before, "before", 0, "leading context")
		f.IntVar(&j.AfterLines, "after", 0, "trailing context")
		f.BoolVar(&j.IgnoreCase, "i", false, "ignore case")
		f.BoolVar(&j.Regex, "regex", false, "Go regular expression")
		f.BoolVar(&j.Count, "count", false, "count matching lines")
		f.Func("chars", "Unicode code points on each side of a match", func(value string) error {
			n, err := strconv.Atoi(value)
			j.Chars = &n
			return err
		})
		f.Func("field", "JSON pointer to a string in a structured file or JSONL record", func(value string) error {
			j.Field = &value
			return nil
		})
		f.StringVar(&j.Format, "format", "", "structured input format override")
		f.Func("e", "search term", func(s string) error { j.Patterns = append(j.Patterns, s); return nil })
	}
	restArgs := top.Args()[1:]
	stdin := false
	csvCompare := false
	if core.IsAnalysis(op) || core.IsTool(op) || core.IsChange(op) || op == "exec" {
		for len(restArgs) > 0 {
			if op == "csv" && !csvCompare && restArgs[0] == "compare" {
				csvCompare = true
				restArgs = restArgs[1:]
				continue
			}
			if restArgs[0] == "--" && !csvCompare {
				restArgs = restArgs[1:]
				break
			}
			if restArgs[0] == "--help" || restArgs[0] == "-h" {
				return "", nil, flag.ErrHelp
			}
			if restArgs[0] == "--stdin" {
				stdin = true
				restArgs = restArgs[1:]
				continue
			}
			if restArgs[0] == "--events" && op == "exec" && len(restArgs) >= 2 {
				j.Events = restArgs[1]
				restArgs = restArgs[2:]
				continue
			}
			if restArgs[0] == "--compact" && op == "exec" {
				j.Compact = true
				restArgs = restArgs[1:]
				continue
			}
			if key, value, inline := strings.Cut(restArgs[0], "="); key == "--offset" && (core.IsTool(op) || core.IsAnalysis(op)) {
				restArgs = restArgs[1:]
				if !inline && len(restArgs) > 0 {
					value = restArgs[0]
					restArgs = restArgs[1:]
				}
				n, err := strconv.Atoi(value)
				if err != nil || n < 0 {
					return "", nil, errors.New("--offset requires a non-negative integer")
				}
				j.Offset = n
				continue
			}
			break
		}
		if op == "tee" && !stdin {
			return "", nil, errors.New("tee requires --stdin")
		}
		if stdin && op == "csv" {
			return "", nil, errors.New("csv requires two files")
		}
		if stdin {
			data, err := io.ReadAll(io.LimitReader(in, core.MaxInput+1))
			if err != nil || len(data) > core.MaxInput || !utf8.Valid(data) {
				return "", nil, errors.New("expected UTF-8 stdin up to 1 MiB")
			}
			j.Input = string(data)
		}
		if o.timeout < 0 {
			return "", nil, errors.New("negative timeout")
		}
		if csvCompare {
			restArgs = append([]string{"compare"}, restArgs...)
		}
		j.Args = restArgs
		return op, []core.Job{j}, nil
	}
	if err := f.Parse(restArgs); err != nil {
		return "", nil, err
	}
	rest := f.Args()
	if o.timeout < 0 {
		return "", nil, errors.New("negative timeout")
	}
	switch op {
	case "session", "mcp", "batch":
		if len(rest) != 0 {
			return "", nil, errors.New("unexpected positional arguments")
		}
		if op != "batch" {
			return op, nil, nil
		}
		jobs, err := decodeBatch(in)
		return op, jobs, err
	case "search", "files":
		if op == "search" && len(j.Patterns) == 0 {
			if len(rest) == 0 {
				return "", nil, errors.New("missing pattern")
			}
			if j.All && len(rest) > 1 {
				j.Patterns, rest = rest[:len(rest)-1], rest[len(rest)-1:]
			} else {
				j.Patterns, rest = rest[:1], rest[1:]
			}
		}
		if len(rest) > 1 {
			return "", nil, errors.New("expected one search root")
		}
	case "wc", "stat", "read", "sha256sum", "md5sum", "sha1sum", "sha384sum", "sha512sum":
		if len(rest) != 1 {
			return "", nil, errors.New("expected one path")
		}
	default:
		return "", nil, errors.New("unknown command; use glt --help")
	}
	if len(rest) == 1 {
		j.Path = rest[0]
	}
	return op, []core.Job{j}, nil
}

type app struct {
	engine  *core.Engine
	timeout time.Duration
}

func (a app) run(ctx context.Context, jobs []core.Job) ([]core.Result, error) {
	if a.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, a.timeout)
		defer cancel()
	}
	return a.engine.Run(ctx, jobs)
}

func plain(w, diag io.Writer, r core.Result, name string) error {
	if r.Op == "exec" {
		if _, err := io.WriteString(w, r.Text); err != nil {
			return err
		}
		if _, err := io.WriteString(diag, r.Stderr); err != nil {
			return err
		}
		if r.Truncated {
			fmt.Fprintf(diag, "truncated: dropped_bytes=%d lossy=%t\n", r.Dropped, r.Lossy)
		}
		if r.Incomplete {
			fmt.Fprintln(diag, "incomplete event report")
		}
		if r.Status == "ok" || r.Status == "exit" {
			return nil
		}
	}
	if r.Warning != "" {
		fmt.Fprintln(diag, r.Warning)
	}
	if r.Status == "false" {
		return nil
	}
	if r.Incomplete && core.IsAnalysis(r.Op) {
		fmt.Fprintln(diag, "incomplete analysis; check report")
	} else if r.Incomplete {
		fmt.Fprintf(diag, "incomplete: skipped=%d\n", r.Skipped)
		if r.Status == "incomplete" && r.Op == "search" && r.Skipped > 0 {
			fmt.Fprintln(diag, "partial results (exit 2): check --json status and issues before using matches")
		}
		for _, issue := range r.Issues {
			if issue.Line > 0 {
				fmt.Fprintf(diag, "%s at line %d\n", issue.Reason, issue.Line)
				continue
			}
			fmt.Fprintf(diag, "%s: %q\n", issue.Reason, issue.Path)
		}
	}
	if r.Failed() && r.Status != "incomplete" {
		_, err := fmt.Fprintf(diag, "%s: %s\n", r.Status, r.Error)
		return err
	}
	if r.Truncated {
		fmt.Fprintf(diag, "truncated: next_offset=%d\n", r.NextOffset)
	}
	if r.MatchLimit {
		fmt.Fprintln(diag, "incomplete: occurrence limit reached in a line or value")
	}
	if r.ContextOmitted {
		fmt.Fprintln(diag, "context omitted: increase max-bytes or use read")
	}
	if r.SkippedBinary > 0 {
		fmt.Fprintf(diag, "skipped_binary=%d\n", r.SkippedBinary)
	}
	var err error
	switch {
	case core.IsAnalysis(r.Op) || r.Op == "read" || core.IsTool(r.Op) || core.IsChange(r.Op):
		_, err = io.WriteString(w, r.Text)
	case r.Count != nil:
		_, err = fmt.Fprintln(w, *r.Count)
	case r.Counts != nil:
		_, err = fmt.Fprintf(w, "%d %d %d %s\n", r.Counts.Lines, r.Counts.Words, r.Counts.Bytes, name)
	case r.Stat != nil:
		_, err = fmt.Fprintf(w, "%s\t%d\t%s\t%s\n", r.Stat.Kind, r.Stat.Size, r.Stat.Modified, name)
	case r.Digest != "":
		_, err = fmt.Fprintf(w, "%s  %s\n", r.Digest, name)
	case r.SHA256 != "":
		_, err = fmt.Fprintf(w, "%s  %s\n", r.SHA256, name)
	default:
		hinted := false
		for _, h := range r.Items {
			if h.Excerpt != nil && len(h.Fragments) > 0 {
				lastClipped := ""
				for _, part := range h.Fragments {
					where := h.Path
					if h.Line > 0 {
						where += ":" + strconv.Itoa(h.Line)
					}
					if part.Field != nil {
						where += ":" + *part.Field
					}
					if part.GapBefore > 0 {
						if !hinted {
							if part.Section != "" {
								fmt.Fprintln(diag, "gap: check the original section (glt md --section SLUG FILE) Replace FILE with the source path.")
							} else if h.Line > 0 {
								fmt.Fprintf(diag, "gap: check the original line (glt read --from %d --to %d FILE) Replace FILE with the source path.\n", h.Line, h.Line)
							} else {
								fmt.Fprintln(diag, "gap: check the full decoded field (glt data --get POINTER FILE) Replace FILE with the source path.")
							}
							hinted = true
						}
						if _, err = fmt.Fprintf(w, "... [%d bytes omitted]\n", part.GapBefore); err != nil {
							return err
						}
					}
					if _, err = fmt.Fprintf(w, "%s:[%d,%d):%s\n", where, part.TextBytes[0], part.TextBytes[1], part.Text); err != nil {
						return err
					}
					if part.Clipped && where != lastClipped {
						fmt.Fprintf(diag, "clipped: %s (use --json for byte ranges)\n", where)
						lastClipped = where
					}
				}
			} else if len(h.Hits) > 0 {
				hit := 0
				for i, line := range h.Lines {
					mark := "-"
					if hit < len(h.Hits) && h.Hits[hit] == h.Line+i {
						hit++
						mark = ":"
					}
					if _, err = fmt.Fprintf(w, "%s:%d%s%s\n", h.Path, h.Line+i, mark, line); err != nil {
						return err
					}
				}
			} else if h.Excerpt != nil && h.Span != nil && h.Span.Field != nil {
				where := h.Path
				if h.Line > 0 {
					where += ":" + strconv.Itoa(h.Line)
				}
				where += ":" + *h.Span.Field
				_, err = fmt.Fprintf(w, "%s:%s\n", where, h.Text)
				if h.Clipped {
					fmt.Fprintf(diag, "clipped: %s (use --json for byte ranges)\n", where)
				}
			} else if h.Line == 0 {
				_, err = fmt.Fprintln(w, h.Path)
			} else {
				_, err = fmt.Fprintf(w, "%s:%d:%s\n", h.Path, h.Line, h.Text)
				if h.Clipped {
					fmt.Fprintf(diag, "clipped: %s:%d (use --json for byte ranges)\n", h.Path, h.Line)
				}
			}
			if err != nil {
				break
			}
		}
	}
	return err
}

func cli(ctx context.Context, args []string, in io.Reader, out, diag io.Writer) int {
	o := options{root: ".", workers: min(4, runtime.GOMAXPROCS(0)), budget: core.DefaultBudget}
	op, jobs, err := parse(args, &o, in)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(out, help)
		return 0
	}
	if err != nil {
		fmt.Fprintln(diag, err)
		return 2
	}
	if op == "help" {
		return showHelp(o, out, diag)
	}
	if op == "version" {
		fmt.Fprintln(out, version)
		return 0
	}
	engine, err := core.Open(o.root, o.workers, o.budget)
	if err != nil {
		fmt.Fprintln(diag, err)
		return 2
	}
	defer engine.Close()
	if err = engine.Configure(o.policy); err != nil {
		fmt.Fprintln(diag, err)
		return 2
	}
	a := app{engine, o.timeout}
	if op == "session" {
		if err := a.sessions(ctx, in, out); err != nil {
			fmt.Fprintln(diag, err)
			return 2
		}
		return 0
	}
	if op == "mcp" {
		if o.codeCache {
			engine.EnableCodeCache()
		}
		if err := a.serve(ctx); err != nil && !errors.Is(err, context.Canceled) {
			fmt.Fprintln(diag, err)
			return 2
		}
		return 0
	}
	results, err := a.run(ctx, jobs)
	if err != nil {
		fmt.Fprintln(diag, err)
		return 2
	}
	if op == "batch" {
		err = json.NewEncoder(out).Encode(results)
	} else if o.json {
		err = json.NewEncoder(out).Encode(results[0])
	} else {
		err = plain(out, diag, results[0], jobs[0].Path)
	}
	if err != nil {
		fmt.Fprintln(diag, err)
		return 2
	}
	code := 0
	for _, r := range results {
		if r.Status == "timeout" {
			return 124
		}
		if r.Status == "canceled" {
			return 130
		}
		if r.Failed() {
			code = 2
		}
	}
	if op == "exec" && results[0].Status == "exit" {
		return *results[0].ExitCode
	}
	if op != "batch" && results[0].Status == "false" {
		return 1
	}
	if op == "search" && results[0].Status == "no_match" {
		return 1
	}
	return code
}

// A console or inherited stdin may not support an interruptible Close.
// Start a bridge only if the command consumes input. The process exits
// after cli returns, even if the OS still has a read pending on stdin.
type commandInput struct {
	ctx    context.Context
	once   sync.Once
	reader *io.PipeReader
}

func (in *commandInput) Read(b []byte) (int, error) {
	in.once.Do(func() {
		r, w := io.Pipe()
		in.reader = r
		context.AfterFunc(in.ctx, func() { w.CloseWithError(in.ctx.Err()) })
		go func() { _, err := io.Copy(w, os.Stdin); w.CloseWithError(err) }()
	})
	return in.reader.Read(b)
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli(ctx, os.Args[1:], &commandInput{ctx: ctx}, os.Stdout, os.Stderr)
	if ctx.Err() != nil {
		code = 130
	}
	stop()
	os.Exit(code)
}

const version = "1.3.0"

func (a app) session(ctx context.Context, in core.Session) core.Result {
	if a.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, a.timeout)
		defer cancel()
	}
	return a.engine.Session(ctx, in)
}
func (a app) sessions(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(nil, core.MaxInput+1)
	enc := json.NewEncoder(out)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var s core.Session
		d := json.NewDecoder(bytes.NewReader(scanner.Bytes()))
		d.DisallowUnknownFields()
		if !utf8.Valid(scanner.Bytes()) || d.Decode(&s) != nil || d.Decode(new(any)) != io.EOF {
			return errors.New("expected one session JSON object per line")
		}
		if err := enc.Encode(a.session(ctx, s)); err != nil {
			return err
		}
	}
	return scanner.Err()
}
