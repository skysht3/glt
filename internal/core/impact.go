package core

import (
	"context"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"
)

type impactChange struct {
	Side       string   `json:"side"`
	Path       string   `json:"path"`
	Other      string   `json:"other_path,omitempty"`
	Start      int      `json:"start,omitempty"`
	End        int      `json:"end,omitempty"`
	State      string   `json:"state"`
	Symbols    []string `json:"symbols,omitempty"`
	Tests      []string `json:"test_candidates,omitempty"`
	Dependents []string `json:"import_candidates,omitempty"`
	Relations  []edge   `json:"relations,omitempty"`
	lines      []string
}

var hunk = lazyPattern(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

func patchPath(s, prefix string) (string, error) {
	s, _, _ = strings.Cut(s, "\t")
	if strings.HasPrefix(s, "\"") {
		v, err := strconv.Unquote(s)
		if err != nil {
			return "", problem("invalid quoted patch path")
		}
		s = v
	}
	if s == "/dev/null" {
		return "", nil
	}
	name, dir, err := rootPath(strings.TrimPrefix(s, prefix))
	if err != nil || dir || name == "." || !utf8.ValidString(name) || len(name) > 1024 {
		return "", problem("invalid patch path")
	}
	return name, nil
}
func parsePatch(b []byte) ([]impactChange, error) {
	var paths [2]string
	var pos, remaining [2]int
	var out []impactChange
	last := -1
	ready := false
	for line := range strings.SplitSeq(string(b), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "\\ No newline at end of file") {
			continue
		}
		if len(out) > 2048 {
			return nil, problem("too many changed intervals")
		}
		if remaining[0]+remaining[1] > 0 {
			if len(line) == 0 || !strings.ContainsRune(" +-", rune(line[0])) {
				return nil, problem("incomplete unified diff")
			}
			for i, sign := range []byte{'-', '+'} {
				if line[0] != sign && line[0] != ' ' {
					continue
				}
				if remaining[i] <= 0 || pos[i] < 1 || paths[i] == "" {
					return nil, problem("invalid hunk count or path")
				}
				if line[0] == sign {
					if last != i {
						out = append(out, impactChange{Side: []string{"old", "new"}[i], Path: paths[i], Other: paths[1-i], Start: pos[i]})
						last = i
					}
					c := &out[len(out)-1]
					c.End = pos[i]
					c.lines = append(c.lines, line[1:])
				} else {
					last = -1
				}
				pos[i]++
				remaining[i]--
			}
			continue
		}
		var err error
		switch {
		case strings.HasPrefix(line, "diff --git "):
			paths = [2]string{}
			ready = false
		case strings.HasPrefix(line, "rename from "):
			paths[0], err = patchPath(line[12:], "")
		case strings.HasPrefix(line, "rename to "):
			paths[1], err = patchPath(line[10:], "")
			if paths[0] == "" || paths[1] == "" {
				return nil, problem("incomplete rename")
			}
			out = append(out, impactChange{Side: "new", Path: paths[1], Other: paths[0], State: "rename"})
		case strings.HasPrefix(line, "--- "):
			paths[0], err = patchPath(line[4:], "a/")
			ready = false
		case strings.HasPrefix(line, "+++ "):
			paths[1], err = patchPath(line[4:], "b/")
			ready = true
		case strings.HasPrefix(line, "@@"):
			m := hunk().FindStringSubmatch(line)
			if !ready || m == nil {
				return nil, problem("expected unified diff headers")
			}
			for i := range 2 {
				start, e := strconv.ParseUint(m[1+i*2], 10, 31)
				if e != nil {
					return nil, problem("invalid hunk line")
				}
				pos[i] = int(start)
				remaining[i] = 1
				if s := m[2+i*2]; s != "" {
					n, e := strconv.ParseUint(s, 10, 30)
					if e != nil {
						return nil, problem("invalid hunk size")
					}
					remaining[i] = int(n)
				}
			}
			last = -1
		case strings.HasPrefix(line, "Binary files "), line == "GIT binary patch":
			return nil, problem("binary diff unsupported")
		case strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-"):
			return nil, problem("unexpected patch line")
		}
		if err != nil {
			return nil, err
		}
	}
	if len(out) == 0 || remaining[0]+remaining[1] != 0 {
		return nil, problem("empty or incomplete unified diff")
	}
	return out, nil
}
func testSymbol(s symbol) bool {
	f := path.Base(s.File)
	return strings.HasPrefix(s.Name, "Test") || strings.HasPrefix(s.Name, "test_") || strings.HasSuffix(f, "_test.go") || strings.Contains(f, ".test.") || strings.Contains(f, ".spec.") || strings.HasPrefix(f, "test_") || strings.HasSuffix(f, "_test.py")
}
func (e *Engine) impact(ctx context.Context, t *task, g *graph, files map[string][]byte, r *report) error {
	o := t.opt
	patch, err := e.source(ctx, o.diff, t.job.Input, MaxInput)
	if err != nil {
		return err
	}
	changes, err := parsePatch(patch)
	if err != nil {
		return err
	}
	var old *graph
	var prior map[string][]byte
	if o.old != "" {
		root, _, err := rootPath(o.old)
		if err != nil {
			return problem("invalid old root")
		}
		old, prior, err = e.index(ctx, root, "")
		if err != nil {
			return err
		}
		o.old = root
		r.OldVersion = old.version
		r.Partial = r.Partial || old.partial
	}
	type key struct{ side, file string }
	indexed := map[key][]string{}
	work := 0
	for i := range changes {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c := &changes[i]
		graph, source, base := g, files, o.file
		if c.Side == "old" {
			graph, source, base = old, prior, o.old
		}
		if graph == nil {
			c.State = "no_old_tree"
			r.Partial = true
			continue
		}
		file := path.Join(base, c.Path)
		if file == base || c.Path == base {
			file = base
		}
		data, ok := source[file]
		if !ok {
			c.State = "unavailable"
			r.Partial = true
			continue
		}
		if c.State == "rename" {
			continue
		}
		k := key{c.Side, file}
		if indexed[k] == nil {
			// A final LF terminates a line; it does not start another.
			lines := strings.Split(string(data), "\n")
			if lines[len(lines)-1] == "" {
				lines = lines[:len(lines)-1]
			}
			indexed[k] = lines
		}
		lines := indexed[k]
		valid := c.End <= len(lines)
		if valid {
			for n, line := range c.lines {
				if strings.TrimSuffix(lines[c.Start+n-1], "\r") != line {
					valid = false
					break
				}
			}
		}
		if !valid {
			c.State = "content_mismatch"
			r.Partial = true
			continue
		}
		c.State = "no_declaration"
		work += len(graph.symbols) + len(graph.imports)
		if work > 4000000 {
			return problem("impact query too broad; narrow diff")
		}
		// Collapse candidate IDs per interval, retaining each source edge.
		tests := make(map[string]bool)
		addTest := func(s symbol) {
			if !tests[s.ID] && testSymbol(s) {
				tests[s.ID] = true
				c.Tests = append(c.Tests, s.ID)
			}
		}
		for _, s := range graph.symbols {
			if s.File != file || s.End < c.Start || s.Line > c.End {
				continue
			}
			if len(c.Symbols) == 0 {
				c.State = "mapped"
			}
			c.Symbols = append(c.Symbols, s.ID)
			addTest(s)
			for _, idx := range graph.reverse[s.ID] {
				if len(c.Relations) >= 128 {
					r.Partial = true
					c.State = "relation_limit"
					break
				}
				rel := graph.edges[idx]
				c.Relations = append(c.Relations, rel)
				addTest(graph.symbols[graph.ids[rel.From]])
			}
		}
		stem := strings.TrimSuffix(path.Base(file), path.Ext(file))
		imports := make(map[string]bool)
		for _, im := range graph.imports {
			if im.From == file || imports[im.From] {
				continue
			}
			if importCandidate(im.To, stem, path.Base(path.Dir(file))) {
				if len(c.Dependents) >= 64 {
					r.Partial = true
					break
				}
				imports[im.From] = true
				c.Dependents = append(c.Dependents, im.From)
			}
		}
	}
	r.Changes = changes
	return nil
}

// Do not promote spelling matches to resolved module identities.
func importCandidate(target, stem, dir string) bool {
	if path.Base(target) == stem || (dir != "." && path.Base(target) == dir) {
		return true
	}
	for _, name := range strings.FieldsFunc(target, func(r rune) bool { return strings.ContainsRune(" \t.:/{},;", r) }) {
		if name == stem || name == dir {
			return true
		}
	}
	return false
}
