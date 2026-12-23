package core

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path"
	"strings"
	"unicode/utf8"
)

func IsAnalysis(op string) bool { return in("data csv md code impact", op) }

type selection struct {
	key  string
	size bool
}
type analysisOptions struct {
	file, format, to, compare, mode, arg, diff, old, edges string
	queries                                                []selection
	mermaid                                                bool
	depth                                                  int
}

func (t *task) prepare() string {
	j := t.job
	o := new(analysisOptions)
	t.opt = o
	fs := flag.NewFlagSet(j.Op, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	actions := 0
	arg := func(name string) {
		fs.Func(name, "", func(s string) error { actions++; o.mode = name; o.arg = s; return nil })
	}
	toggle := func(name string) {
		fs.BoolFunc(name, "", func(s string) error {
			if s != "true" {
				return errArgs
			}
			actions++
			o.mode = name
			return nil
		})
	}
	switch j.Op {
	case "data":
		fs.StringVar(&o.format, "format", "", "")
		for _, key := range []string{"get", "size"} {
			fs.Func(key, "", func(p string) error { o.queries = append(o.queries, selection{p, key == "size"}); return nil })
		}
		arg("pick")
		arg("compare")
		fs.StringVar(&o.to, "to", "", "")
		toggle("hash")
	case "md":
		arg("section")
		toggle("blocks")
		toggle("links")
		toggle("check")
	case "code", "impact":
		fs.StringVar(&o.edges, "edges", "", "")
		if j.Op == "impact" {
			fs.StringVar(&o.diff, "diff", "", "")
			fs.StringVar(&o.old, "old", "", "")
		} else {
			for _, n := range []string{"body", "symbol", "refs", "calls", "route"} {
				arg(n)
			}
			toggle("imports")
			fs.BoolVar(&o.mermaid, "mermaid", false, "")
			fs.IntVar(&o.depth, "depth", 1, "")
		}
	}
	if fs.Parse(j.Args) != nil || fs.NArg() > 1 || actions > 1 || len(o.queries) > 32 || actions > 0 && len(o.queries) > 0 {
		return "invalid analysis arguments; use one action and flags before the path"
	}
	if o.mermaid && o.mode == "body" {
		return "choose body or mermaid"
	}
	graph := j.Op == "code" || j.Op == "impact"
	if graph {
		o.file = "."
		if j.Op == "code" && (o.depth < 1 || o.depth > 32 || j.Input != "" || j.InputFrom != "") {
			return "code requires a path and depth 1..32"
		}
		if j.Op == "impact" && (o.diff != "") == (j.Input != "" || j.InputFrom != "") {
			return "supply one patch via input or --diff"
		}
	} else if fs.NArg() > 0 && (j.Input != "" || j.InputFrom != "") {
		return "choose a file or input"
	}
	if fs.NArg() == 1 {
		name, dir, err := rootPath(fs.Arg(0))
		if err != nil || dir && !graph {
			return "invalid relative path"
		}
		o.file = name
		t.job.dirOnly = dir
	}
	if j.Op == "data" {
		if o.format == "" {
			o.format = formatOf(o.file)
		}
		if !in("json jsonl yaml toml", o.format) {
			return "expected format json, jsonl, yaml or toml"
		}
		if o.to != "" {
			if o.mode == "" && len(o.queries) == 0 {
				o.mode = "to"
			} else if o.mode != "pick" {
				return "use --to alone or with --pick"
			}
			if !in("json jsonl yaml toml", o.to) {
				return "invalid destination format"
			}
		}
		if o.mode == "compare" {
			o.compare = o.arg
		}
	}
	if graph {
		o.format = o.edges
	}
	return ""
}
func formatOf(name string) string {
	ext := strings.ToLower(path.Ext(name))
	switch ext {
	case ".yaml", ".yml":
		return "yaml"
	case ".toml":
		return "toml"
	case ".jsonl", ".ndjson":
		return "jsonl"
	}
	return "json"
}

type diagnostic string

func (d diagnostic) Error() string     { return string(d) }
func problem(s string, v ...any) error { return diagnostic(fmt.Sprintf(s, v...)) }
func (t *task) reject(err error) {
	var d diagnostic
	if errors.As(err, &d) {
		t.r.Status = "invalid"
		t.r.Error = prefix(d.Error(), t.space)
	} else {
		*t.r = failure(t.job.Op, err)
	}
	if source, ok := err.(*csvSourceError); ok {
		t.r.Error = prefix(source.side+" CSV: "+t.r.Error, t.space)
	}
}
func (t *task) deliver(ctx context.Context, s string, err error) {
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err == nil {
		err = t.page(s)
	}
	if err != nil {
		t.reject(err)
	}
}
func encoded(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", problem("cannot represent result as JSON")
	}
	if len(b) > 8<<20 {
		return "", problem("analysis output exceeds 8 MiB; narrow query")
	}
	return string(b) + "\n", nil
}

func (e *Engine) source(ctx context.Context, name, input string, limit int) ([]byte, error) {
	var b []byte
	if name == "" {
		b = []byte(input)
	} else {
		name, dir, err := rootPath(name)
		if err != nil || dir {
			return nil, problem("invalid relative file path")
		}
		f, err := e.regular(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		b, err = io.ReadAll(io.LimitReader(f, int64(limit)+1))
		if err != nil {
			return nil, err
		}
	}
	if len(b) > limit {
		return nil, problem("input exceeds %d bytes", limit)
	}
	if !utf8.Valid(b) {
		return nil, errText
	}
	return b, ctx.Err()
}
func (e *Engine) analyze(ctx context.Context, g []*task) error {
	t := g[0]
	if t.job.Op == "code" || t.job.Op == "impact" {
		return e.analyzeCode(ctx, g)
	}
	b, err := e.source(ctx, t.opt.file, t.job.Input, 4<<20)
	if err != nil {
		for _, q := range g {
			q.reject(err)
		}
		return nil
	}
	if t.job.Op == "md" {
		return e.markdown(ctx, g, b)
	}
	return e.data(ctx, g, b)
}
