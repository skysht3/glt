package core

import (
	"bytes"
	"context"
	"strconv"
	"strings"
)

var (
	pyDecl     = lazyPattern(`^\s*(?:async\s+)?(def|class)\s+([\pL_][\pL\d_]*)`)
	rustDecl   = lazyPattern(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:(?:async|unsafe|const|extern)\s+)*(fn|struct|trait|impl|enum|type|mod|const|static)\s+(?:<[^>]*>\s*)?([\pL_][\pL\d_]*)`)
	webDecl    = lazyPattern(`^\s*(?:(?:export|declare|default|async|abstract)\s+)*(function\s*\*?|class|interface|type|enum|const|let|var)\s+([\pL_$][\pL\d_$]*)`)
	methodDecl = lazyPattern(`^\s*(?:(?:async|public|private|protected|static|readonly|override|get|set)\s+)*([\pL_$][\pL\d_$]*)\s*(?:<[^>]+>)?\s*\(`)
	word       = lazyPattern(`[\pL_$][\pL\d_$]*`)
	webImport  = lazyPattern(`(?:\bfrom\s*|^\s*import\s*|\brequire\(\s*)["']([^"']+)["']`)
)

type maskState struct{ end string }

// Preserve byte offsets while masking common comments and string literals.
// This is intentionally lexical, not a language parser.
func (m *maskState) mask(b []byte, lang string) {
	py := lang == "python"
	for i := 0; i < len(b); {
		if m.end != "" {
			width := 1
			if bytes.HasPrefix(b[i:], []byte(m.end)) {
				width = len(m.end)
				m.end = ""
			} else if b[i] == '\\' && m.end != "*/" && i+1 < len(b) {
				width = 2
			}
			for j := range width {
				b[i+j] = ' '
			}
			i += width
			continue
		}
		c := b[i]
		if py && c == '#' || !py && c == '/' && i+1 < len(b) && b[i+1] == '/' {
			for j := i; j < len(b); j++ {
				b[j] = ' '
			}
			return
		}
		if !py && c == '/' && i+1 < len(b) && b[i+1] == '*' {
			m.end = "*/"
			b[i] = ' '
			b[i+1] = ' '
			i += 2
			continue
		}
		if c == '"' || c == '\'' || c == 96 {
			if lang == "rust" && c == '\'' && i+2 < len(b) && b[i+2] != '\'' {
				i++
				continue
			}
			width := 1
			if py && i+2 < len(b) && b[i+1] == c && b[i+2] == c {
				width = 3
			}
			m.end = string(b[i : i+width])
			for j := range width {
				b[i+j] = ' '
			}
			i += width
			continue
		}
		i++
	}
	if len(m.end) == 1 && m.end != "`" {
		m.end = ""
	}
}

type scope struct {
	id, name, kind string
	indent, level  int
	opened         bool
}

func (g *graph) parseOthers(ctx context.Context, files []codeFile) error {
	// Record declarations first, including ones below a caller or in another file.
	for pass := 0; pass < 2; pass++ {
		for _, f := range files {
			if f.lang == "go" {
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := g.lex(ctx, f, pass); err != nil {
				return err
			}
		}
	}
	return nil
}
func (g *graph) lex(ctx context.Context, f codeFile, pass int) error {
	var state maskState
	var scopes []scope
	py := f.lang == "python"
	web := in("typescript javascript", f.lang)
	decl := rustDecl
	if py {
		decl = pyDecl
	} else if web {
		decl = webDecl
	}
	line, offset, level := 0, 0, 0
	finish := func(end, stop int) {
		last := scopes[len(scopes)-1]
		scopes = scopes[:len(scopes)-1]
		if pass == 0 && last.id != "" {
			s := &g.symbols[g.ids[last.id]]
			s.End = end
			s.stop = stop
		}
	}
	for raw := range bytes.SplitAfterSeq(f.body, []byte{'\n'}) {
		if len(raw) == 0 {
			continue
		}
		line++
		start := offset
		offset += len(raw)
		if line%128 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		if len(raw) > 64<<10 {
			g.issue(f.path, "long_source_line")
			break
		}
		b := bytes.Clone(raw)
		state.mask(b, f.lang)
		text := strings.TrimSpace(string(b))
		if text == "" {
			continue
		}
		indent := len(b) - len(bytes.TrimLeft(b, " \t"))
		if py {
			for len(scopes) > 0 && scopes[len(scopes)-1].indent >= indent {
				finish(line-1, start)
			}
		}
		if pass == 0 {
			switch {
			case py && (strings.HasPrefix(text, "from ") || strings.HasPrefix(text, "import ")), f.lang == "rust" && (strings.HasPrefix(text, "use ") || strings.HasPrefix(text, "pub use ")):
				g.dependency(f.path, text, line)
			case web && (strings.HasPrefix(text, "import ") || strings.Contains(text, "require(") || strings.HasPrefix(text, "export ")):
				if m := webImport().FindSubmatch(raw); m != nil {
					g.dependency(f.path, string(m[1]), line)
				}
			}
		}
		kind, name := "", ""
		if m := decl().FindSubmatch(b); m != nil {
			kind, name = strings.TrimSpace(string(m[1])), string(m[2])
			if web && strings.Contains(text, "=>") {
				kind = "arrow"
			}
		} else if web && len(scopes) > 0 && in("class interface", scopes[len(scopes)-1].kind) {
			if m := methodDecl().FindSubmatch(b); m != nil {
				kind, name = "method", string(m[1])
			}
		}
		if name != "" {
			if len(scopes) >= 96 {
				g.issue(f.path, "nesting_limit")
				break
			}
			full := name
			if len(scopes) > 0 {
				parent := scopes[len(scopes)-1]
				if in("impl class interface trait", parent.kind) {
					full = parent.name + "." + name
				}
			}
			id := f.path + "#" + full + "@" + strconv.Itoa(line)
			if pass == 0 {
				sig := strings.TrimSpace(string(raw))
				if i := bytes.IndexByte(b, '{'); i > 0 {
					sig = strings.TrimSpace(string(raw[:i]))
				}
				id = g.add(symbol{File: f.path, Line: line, End: line, Name: full, Language: f.lang, Kind: kind, Basis: "lexical", Signature: sig, start: start, stop: offset})
			} else if _, ok := g.ids[id]; !ok {
				id = ""
			}
			scopes = append(scopes, scope{id: id, name: name, kind: kind, indent: indent, level: level})
		}
		if pass == 1 && len(scopes) > 0 {
			caller := scopes[len(scopes)-1].id
			for _, ix := range word().FindAllIndex(b, -1) {
				w := string(b[ix[0]:ix[1]])
				if name != "" && w == name {
					name = ""
					continue
				}
				if in("if while for match switch return catch fn def function class import from super this self", w) {
					continue
				}
				k := "ref"
				if rest := bytes.TrimLeft(b[ix[1]:], " \t"); len(rest) > 0 && rest[0] == '(' {
					k = "call"
				}
				if k == "call" || len(g.byName[w]) > 0 {
					g.candidate(caller, w, f.lang, line, k)
				}
			}
		}
		if py {
			continue
		}
		for _, c := range b {
			if c == '{' {
				if len(scopes) > 0 {
					scopes[len(scopes)-1].opened = true
				}
				level++
			}
			if c == '}' {
				level--
				if level < 0 {
					level = 0
					g.issue(f.path, "brace_mismatch")
				}
			}
		}
		for len(scopes) > 0 {
			top := scopes[len(scopes)-1]
			if top.opened && level > top.level {
				break
			}
			if !top.opened && !strings.HasSuffix(text, ";") && (!web || strings.HasSuffix(text, ")") || strings.HasSuffix(text, "(") || strings.HasSuffix(text, "=>")) {
				break
			}
			finish(line, offset)
		}
	}
	if level != 0 || state.end != "" {
		g.issue(f.path, "lexical_incomplete")
	}
	for len(scopes) > 0 {
		finish(line, offset)
	}
	return ctx.Err()
}
