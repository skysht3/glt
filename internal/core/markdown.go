package core

import (
	"bytes"
	"context"
	"io"
	"net/url"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

type heading struct {
	Title string `json:"title"`
	Slug  string `json:"slug"`
	Level int    `json:"level"`
	Line  int    `json:"line"`
}
type mdLink struct {
	Target string `json:"target"`
	Image  bool   `json:"image,omitempty"`
	Status string `json:"status,omitempty"`
}
type snippet struct {
	Line     int    `json:"line,omitempty"`
	Language string `json:"language,omitempty"`
	Body     string `json:"body"`
}
type document struct {
	headings []heading
	anchors  map[string]bool
	starts   []int
	links    []mdLink
	blocks   []snippet
}

// Goldmark leaves some empty ATX headings without source segments. Record
// their positions so they can still divide the original source into sections.
type positionedATX struct {
	parser.BlockParser
	empty map[ast.Node]int
}

func (p positionedATX) Open(parent ast.Node, reader text.Reader, state parser.Context) (ast.Node, parser.State) {
	line, _ := reader.Position()
	node, next := p.BlockParser.Open(parent, reader, state)
	if node != nil && node.Lines().Len() == 0 {
		p.empty[node] = line + 1
	}
	return node, next
}

func parseMD(ctx context.Context, b []byte) (*document, error) {
	if len(b) > MaxInput || bytes.IndexByte(b, 0) >= 0 {
		return nil, problem("expected Markdown text up to 1 MiB")
	}
	d := &document{anchors: map[string]bool{}, headings: []heading{}, links: []mdLink{}, blocks: []snippet{}, starts: []int{0}}
	for i, c := range b {
		if c == '\n' {
			d.starts = append(d.starts, i+1)
		}
	}
	// Use goldmark's default grammar without initializing an HTML renderer.
	blocks := parser.DefaultBlockParsers()
	atx := positionedATX{parser.NewATXHeadingParser(), make(map[ast.Node]int)}
	// Run the wrapped ATX parser just ahead of the default ATX parser.
	blocks = append(blocks, util.Prioritized(atx, 599))
	p := parser.NewParser(
		parser.WithBlockParsers(blocks...),
		parser.WithInlineParsers(parser.DefaultInlineParsers()...),
		parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
	)
	root := p.Parse(text.NewReader(b))
	next := map[string]int{}
	targetBytes := 0
	err := ast.Walk(root, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		if ctx.Err() != nil {
			return ast.WalkStop, ctx.Err()
		}
		if len(d.headings)+len(d.blocks)+len(d.links) > 8192 || targetBytes > 2<<20 {
			return ast.WalkStop, problem("too many Markdown elements")
		}
		line := func() int {
			if n.Lines().Len() == 0 {
				return 0
			}
			off := n.Lines().At(0).Start
			return sort.Search(len(d.starts), func(i int) bool { return d.starts[i] > off })
		}
		switch a := n.(type) {
		case *ast.Heading:
			pos := line()
			if pos == 0 {
				pos = atx.empty[n]
			}
			if pos <= 0 || pos > len(d.starts) {
				break
			}
			title := string(a.Text(b))
			base := strings.Map(func(r rune) rune {
				switch {
				case unicode.IsLetter(r) || unicode.IsNumber(r) || r == '-' || r == '_':
					return unicode.ToLower(r)
				case unicode.IsSpace(r):
					return '-'
				}
				return -1
			}, title)
			if base == "" {
				base = "section"
			}
			slug := base
			for d.anchors[slug] {
				next[base]++
				slug = base + "-" + strconv.Itoa(next[base])
			}
			d.anchors[slug] = true
			d.headings = append(d.headings, heading{title, slug, a.Level, pos})
		case *ast.FencedCodeBlock:
			d.blocks = append(d.blocks, snippet{line(), string(a.Language(b)), string(a.Lines().Value(b))})
		case *ast.CodeBlock:
			d.blocks = append(d.blocks, snippet{line(), "", string(a.Lines().Value(b))})
		case *ast.Link:
			targetBytes += len(a.Destination)
			d.links = append(d.links, mdLink{Target: string(a.Destination)})
		case *ast.Image:
			targetBytes += len(a.Destination)
			d.links = append(d.links, mdLink{Target: string(a.Destination), Image: true})
		}
		return ast.WalkContinue, nil
	})
	return d, err
}

// Plan by normalized target in first-use order. A later anchor can then be
// checked with the same open as a plain link, including at the 32-path limit.
func (e *Engine) checkLinks(ctx context.Context, d *document, file string) []mdLink {
	type reference struct {
		index    int
		fragment string
	}
	type target struct {
		name        string
		refs        []reference
		needAnchors bool
	}
	local := &target{name: file}
	targets := []*target{local}
	byName := map[string]*target{file: local}
	links := append([]mdLink{}, d.links...)
	for i, l := range links {
		if ctx.Err() != nil {
			return links
		}
		links[i].Status = "unchecked"
		u, err := url.Parse(l.Target)
		if err != nil {
			links[i].Status = "invalid"
			continue
		}
		rel := filepath.ToSlash(u.Path)
		if u.IsAbs() || u.Host != "" || strings.HasPrefix(rel, "/") {
			links[i].Status = "external"
			continue
		}
		name := file
		if rel != "" {
			name, _, err = rootPath(path.Join(path.Dir(file), rel))
			if err != nil {
				links[i].Status = "outside"
				continue
			}
			if strings.HasSuffix(rel, "/") || path.Base(rel) == "." || path.Base(rel) == ".." {
				links[i].Status = "unavailable"
				continue
			}
		}
		t := byName[name]
		if t == nil {
			if len(targets)-1 >= 32 {
				continue
			}
			t = &target{name: name}
			byName[name] = t
			targets = append(targets, t)
		}
		t.needAnchors = t.needAnchors || u.Fragment != ""
		t.refs = append(t.refs, reference{i, u.Fragment})
	}
	remaining := 4 << 20
	for _, t := range targets {
		if ctx.Err() != nil {
			return links
		}
		exists, anchors := true, d.anchors
		if t != local {
			if remaining <= 0 {
				break
			}
			exists, anchors = e.linkTarget(ctx, t.name, t.needAnchors, &remaining)
		}
		for _, ref := range t.refs {
			status := "ok"
			if !exists || ref.fragment != "" && anchors == nil {
				status = "unavailable"
			} else if ref.fragment != "" && !anchors[ref.fragment] {
				status = "unknown_anchor"
			}
			links[ref.index].Status = status
		}
	}
	return links
}

// Existence is independent of whether the target can be parsed as Markdown.
func (e *Engine) linkTarget(ctx context.Context, name string, needAnchors bool, remaining *int) (bool, map[string]bool) {
	f, err := e.regular(name)
	if err != nil {
		return false, nil
	}
	defer f.Close()
	if !needAnchors {
		return true, nil
	}
	limit := min(*remaining, MaxInput)
	b, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	*remaining -= len(b)
	if err != nil || len(b) > limit || !utf8.Valid(b) {
		return true, nil
	}
	other, err := parseMD(ctx, b)
	if err != nil {
		return true, nil
	}
	return true, other.anchors
}

func (e *Engine) markdown(ctx context.Context, g []*task, b []byte) error {
	d, err := parseMD(ctx, b)
	var checked []mdLink
	for _, t := range g {
		if err != nil {
			t.reject(err)
			continue
		}
		var s string
		var issue error
		switch t.opt.mode {
		case "links":
			s, issue = encoded(d.links)
		case "check":
			if checked == nil {
				checked = e.checkLinks(ctx, d, t.opt.file)
			}
			s, issue = encoded(checked)
		case "blocks":
			s, issue = encoded(d.blocks)
		case "section":
			issue = problem("section not found")
			for i, h := range d.headings {
				if h.Slug != t.opt.arg {
					continue
				}
				stop := len(b)
				for _, next := range d.headings[i+1:] {
					if next.Level <= h.Level {
						stop = d.starts[next.Line-1]
						break
					}
				}
				s = string(b[d.starts[h.Line-1]:stop])
				issue = nil
				break
			}
		default:
			s, issue = encoded(d.headings)
		}
		t.deliver(ctx, s, issue)
	}
	return nil
}
