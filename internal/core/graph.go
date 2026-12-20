package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// EnableCodeCache is a host option set before serving a single connection.
func (e *Engine) EnableCodeCache() { e.cacheEnabled = true }

const maxCodeBytes = 8 << 20

type codeFile struct {
	path, lang string
	body       []byte
}
type symbol struct {
	ID          string `json:"id"`
	File        string `json:"path"`
	Name        string `json:"name"`
	Language    string `json:"language"`
	Kind        string `json:"kind"`
	Line        int    `json:"line"`
	End         int    `json:"end"`
	Signature   string `json:"signature"`
	Basis       string `json:"basis"`
	start, stop int
}
type edge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Line  int    `json:"line"`
	Kind  string `json:"kind"`
	Basis string `json:"basis"`
}
type graph struct {
	version             string
	symbols             []symbol
	ids                 map[string]int
	byName              map[string][]int
	edges               []edge
	forward, reverse    map[string][]int
	imports             []edge
	unresolved, skipped int
	partial             bool
	problems            []Issue
}

func language(name string) string {
	switch path.Ext(name) {
	case ".go":
		return "go"
	case ".ts", ".tsx", ".mts", ".cts":
		return "typescript"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "javascript"
	case ".rs":
		return "rust"
	case ".py", ".pyi":
		return "python"
	}
	return ""
}
func (g *graph) issue(name, why string) {
	g.partial = true
	g.skipped++
	if len(g.problems) < 8 {
		g.problems = append(g.problems, Issue{Path: name, Reason: why})
	}
}
func (g *graph) add(s symbol) string {
	if len(g.symbols) >= 20000 || len(s.Name) > 256 {
		g.issue(s.File, "symbol_limit")
		return ""
	}
	s.ID = s.File + "#" + s.Name + "@" + strconv.Itoa(s.Line)
	if _, ok := g.ids[s.ID]; ok {
		g.issue(s.File, "duplicate_id")
		return ""
	}
	s.Signature = strings.Clone(prefix(strings.TrimSpace(s.Signature), 512))
	i := len(g.symbols)
	g.symbols = append(g.symbols, s)
	g.ids[s.ID] = i
	g.byName[s.Name] = append(g.byName[s.Name], i)
	if k := strings.LastIndex(s.Name, "."); k >= 0 {
		g.byName[s.Name[k+1:]] = append(g.byName[s.Name[k+1:]], i)
	}
	return s.ID
}
func (g *graph) link(a, b string, line int, kind, basis string) {
	if a == "" || b == "" {
		g.unresolved++
		return
	}
	i := len(g.edges)
	if i >= 80000 {
		g.partial = true
		g.unresolved++
		return
	}
	g.edges = append(g.edges, edge{a, b, line, kind, basis})
	g.forward[a] = append(g.forward[a], i)
	g.reverse[b] = append(g.reverse[b], i)
}
func (g *graph) dependency(name, target string, line int) {
	if len(g.imports) >= 16000 || len(target) > 1024 {
		g.issue(name, "import_limit")
		return
	}
	basis := "syntax"
	if language(name) != "go" {
		basis = "lexical"
	}
	g.imports = append(g.imports, edge{name, target, line, "import", basis})
}
func (g *graph) candidate(from, name, lang string, line int, kind string) {
	list := g.byName[name]
	if len(list) > 16 {
		g.unresolved++
		return
	}
	count := 0
	for _, i := range list {
		s := g.symbols[i]
		if s.Language == lang || in("typescript javascript", lang) && in("typescript javascript", s.Language) {
			count++
			g.link(from, s.ID, line, kind, "candidate")
		}
	}
	if count == 0 && kind == "call" {
		g.unresolved++
	}
}
func (g *graph) resolve(s string) (string, error) {
	if _, ok := g.ids[s]; ok {
		return s, nil
	}
	list := g.byName[s]
	if len(list) == 0 {
		return "", problem("symbol not found")
	}
	if len(list) != 1 {
		return "", problem("ambiguous symbol; select a path#name@line id")
	}
	return g.symbols[list[0]].ID, nil
}
func (e *Engine) index(ctx context.Context, root, external string) (*graph, map[string][]byte, error) {
	g := &graph{ids: map[string]int{}, byName: map[string][]int{}, forward: map[string][]int{}, reverse: map[string][]int{}}
	var files []codeFile
	bodies := map[string][]byte{}
	hash := sha256.New()
	fmt.Fprintf(hash, "%q\n", root)
	total := 0
	attempts := 0
	err := fs.WalkDir(e.tree, root, func(name string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if name == root {
				return err
			}
			g.issue(name, reason(err))
			return nil
		}
		if name != root && (strings.HasPrefix(d.Name(), ".") || d.IsDir() && in("node_modules target vendor", d.Name())) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		lang := language(name)
		if lang == "" || !d.Type().IsRegular() {
			if name == root {
				return errFile
			}
			return nil
		}
		if len(name) > 1024 || !utf8.ValidString(name) {
			g.issue("", "invalid_path")
			return nil
		}
		attempts++
		if total >= maxCodeBytes || attempts > 2048 {
			g.issue(name, "tree_limit")
			return fs.SkipAll
		}
		b, err := e.source(ctx, name, "", min(1<<20, maxCodeBytes-total))
		if err != nil || bytes.IndexByte(b, 0) >= 0 {
			why := "unsupported"
			if err != nil {
				why = reason(err)
				if _, ok := err.(diagnostic); ok {
					why = "source_limit"
				}
			}
			g.issue(name, why)
			return nil
		}
		total += len(b)
		files = append(files, codeFile{name, lang, b})
		bodies[name] = b
		fmt.Fprintf(hash, "%q:%x\n", name, sha256.Sum256(b))
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	g.version = hex.EncodeToString(hash.Sum(nil))
	cacheable := !g.partial
	if !g.partial && external == "" && e.cacheEnabled {
		if cached := e.cached.Load(); cached != nil && cached.version == g.version {
			return cached, bodies, nil
		}
	}
	if err := g.parseGo(ctx, files); err != nil {
		return nil, nil, err
	}
	if err := g.parseOthers(ctx, files); err != nil {
		return nil, nil, err
	}
	if external != "" {
		b, err := e.source(ctx, external, "", MaxInput)
		if err != nil {
			return nil, nil, err
		}
		if err := g.importEdges(b); err != nil {
			return nil, nil, err
		}
	} else if e.cacheEnabled && cacheable && total <= 4<<20 && len(g.symbols) <= 8000 && len(g.edges) <= 32000 && ctx.Err() == nil {
		e.cached.Store(g)
	}
	return g, bodies, ctx.Err()
}

// Explicit exchange format. External claims cannot elevate confidence, open
// new paths or silently bind to another checkout.
func (g *graph) importEdges(b []byte) error {
	var x struct {
		Version string `json:"version"`
		Edges   []edge `json:"edges"`
	}
	if json.Unmarshal(b, &x) != nil || x.Version != g.version || len(x.Edges) == 0 || len(x.Edges) > 4096 {
		return problem("invalid external edges or stale source version")
	}
	for _, r := range x.Edges {
		a, ok := g.ids[r.From]
		_, ok2 := g.ids[r.To]
		if !ok || !ok2 || !in("call ref", r.Kind) || r.Line < g.symbols[a].Line || r.Line > g.symbols[a].End {
			return problem("invalid external endpoints, line or kind")
		}
		g.link(r.From, r.To, r.Line, r.Kind, "external_candidate")
	}
	return nil
}

type report struct {
	Version    string         `json:"version"`
	Partial    bool           `json:"partial,omitempty"`
	Issues     []Issue        `json:"issues,omitempty"`
	Skipped    int            `json:"diagnostics,omitempty"`
	Unresolved int            `json:"unresolved,omitempty"`
	Symbols    []symbol       `json:"symbols,omitempty"`
	Relations  []edge         `json:"relations,omitempty"`
	Body       string         `json:"body,omitempty"`
	Changes    []impactChange `json:"changes,omitempty"`
	OldVersion string         `json:"old_version,omitempty"`
}

func (g *graph) report() report {
	return report{Version: g.version, Partial: g.partial, Issues: g.problems, Skipped: g.skipped, Unresolved: g.unresolved}
}
func (e *Engine) analyzeCode(ctx context.Context, tasks []*task) error {
	o := tasks[0].opt
	g, bodies, err := e.index(ctx, o.file, o.edges)
	if err != nil {
		for _, t := range tasks {
			t.reject(err)
		}
		return nil
	}
	for _, t := range tasks {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if t.job.dirOnly {
			info, statErr := fs.Lstat(e.tree, t.opt.file)
			if statErr != nil || !info.IsDir() {
				t.reject(problem("expected directory"))
				continue
			}
		}
		r := g.report()
		if t.job.Op == "impact" {
			err = e.impact(ctx, t, g, bodies, &r)
		} else {
			err = g.query(t.opt, bodies, &r)
		}
		if err != nil {
			t.reject(err)
			continue
		}
		t.r.Incomplete = r.Partial
		var s string
		if t.opt.mermaid {
			s, err = g.diagram(r, t.opt.mode == "")
		} else {
			if !r.fits() {
				err = problem("graph result too large; narrow query")
			} else {
				s, err = encoded(r)
			}
		}
		t.deliver(ctx, s, err)
	}
	return nil
}
func (g *graph) query(o *analysisOptions, bodies map[string][]byte, r *report) error {
	switch o.mode {
	case "":
		r.Symbols = g.symbols
	case "imports":
		r.Relations = g.imports
	case "symbol":
		if i, ok := g.ids[o.arg]; ok {
			r.Symbols = []symbol{g.symbols[i]}
		} else {
			for _, i := range g.byName[o.arg] {
				r.Symbols = append(r.Symbols, g.symbols[i])
			}
		}
	case "body":
		id, err := g.resolve(o.arg)
		if err != nil {
			return err
		}
		s := g.symbols[g.ids[id]]
		r.Symbols = []symbol{s}
		r.Body = string(bodies[s.File][s.start:s.stop])
	case "refs", "calls", "route":
		a, b, _ := strings.Cut(o.arg, ",")
		if o.mode != "route" {
			a = o.arg
		}
		from, err := g.resolve(a)
		if err != nil {
			return err
		}
		to := ""
		if o.mode == "route" {
			to, err = g.resolve(b)
			if err != nil {
				return err
			}
			o.depth = 32
		}
		r.Relations = g.explore(from, to, o.depth, o.mode == "refs")
		r.Symbols = []symbol{g.symbols[g.ids[from]]}
		if to != "" && from != to && len(r.Relations) == 0 {
			r.Partial = true
			r.Issues = append(slices.Clone(r.Issues), Issue{Reason: "no_path_within_depth_32"})
		}
	}
	return nil
}
func (g *graph) explore(start, target string, depth int, reverse bool) []edge {
	q := []string{start}
	seen := map[string]int{start: 0}
	via := map[string]edge{}
	var out []edge
	for len(q) > 0 {
		id := q[0]
		q = q[1:]
		if seen[id] >= depth {
			continue
		}
		list := g.forward[id]
		if reverse {
			list = g.reverse[id]
		}
		for _, i := range list {
			r := g.edges[i]
			if !reverse && r.Kind != "call" {
				continue
			}
			if target == "" {
				out = append(out, r)
			}
			next := r.To
			if reverse {
				next = r.From
			}
			if _, ok := seen[next]; ok {
				continue
			}
			seen[next] = seen[id] + 1
			via[next] = r
			if next == target {
				for next != start {
					v := via[next]
					out = append(out, v)
					next = v.From
				}
				slices.Reverse(out)
				return out
			}
			q = append(q, next)
		}
	}
	return out
}
func (g *graph) diagram(r report, all bool) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "flowchart LR\n%%%% version %s partial=%t unresolved=%d\n", r.Version, r.Partial, r.Unresolved)
	edges := r.Relations
	if all {
		edges = g.edges
	}
	if len(edges) > 2048 || len(r.Symbols) > 2048 {
		return "", problem("over 2048 diagram edges; narrow query")
	}
	ids := map[string]int{}
	node := func(id string) int {
		if i, ok := ids[id]; ok {
			return i
		}
		i := len(ids)
		ids[id] = i
		label := strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._/@-", r) {
				return r
			}
			return '_'
		}, id)
		fmt.Fprintf(&b, "n%d[\"%s\"]\n", i, label)
		return i
	}
	for _, s := range r.Symbols {
		node(s.ID)
	}
	for _, e := range edges {
		a, c := node(e.From), node(e.To)
		fmt.Fprintf(&b, "n%d -->|%s %s| n%d\n", a, e.Kind, e.Basis, c)
	}
	return b.String(), nil
}

// Check the repeated identifier cost before marshaling high fan-out reports.
func (r report) fits() bool {
	size := 0
	for _, s := range r.Symbols {
		size += len(s.ID) + len(s.File) + len(s.Name) + len(s.Signature) + 144
	}
	add := func(rows []edge) {
		for _, x := range rows {
			size += len(x.From) + len(x.To) + 72
		}
	}
	add(r.Relations)
	for _, c := range r.Changes {
		size += len(c.Path) + len(c.Other) + 100
		add(c.Relations)
		for _, list := range [][]string{c.Symbols, c.Tests, c.Dependents} {
			for _, v := range list {
				size += len(v) + 3
			}
		}
	}
	return size <= 8<<20
}
