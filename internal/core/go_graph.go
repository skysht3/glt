package core

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

type goDeclaration struct {
	id   string
	node ast.Node
	file string
}
type goGroup struct {
	files []*ast.File
	decls []goDeclaration
	names map[token.Pos]string
}

func receiver(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.StarExpr:
		return receiver(x.X)
	case *ast.IndexExpr:
		return receiver(x.X)
	case *ast.IndexListExpr:
		return receiver(x.X)
	case *ast.ParenExpr:
		return receiver(x.X)
	}
	return "?"
}
func callee(e ast.Expr) *ast.Ident {
	switch x := e.(type) {
	case *ast.Ident:
		return x
	case *ast.SelectorExpr:
		return x.Sel
	case *ast.IndexExpr:
		return callee(x.X)
	case *ast.IndexListExpr:
		return callee(x.X)
	case *ast.ParenExpr:
		return callee(x.X)
	}
	return nil
}
func (g *graph) parseGo(ctx context.Context, files []codeFile) error {
	fs := token.NewFileSet()
	groups := map[string]*goGroup{}
	for _, src := range files {
		if src.lang != "go" {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		f, err := parser.ParseFile(fs, src.path, src.body, parser.SkipObjectResolution)
		if err != nil {
			g.issue(src.path, "go_syntax")
			continue
		}
		key := path.Dir(src.path) + ":" + f.Name.Name
		group := groups[key]
		if group == nil {
			group = &goGroup{names: map[token.Pos]string{}}
			groups[key] = group
		}
		group.files = append(group.files, f)
		pos := func(p token.Pos) token.Position { return fs.PositionFor(p, false) }
		for _, im := range f.Imports {
			name, _ := strconv.Unquote(im.Path.Value)
			g.dependency(src.path, name, pos(im.Pos()).Line)
		}
		add := func(ident *ast.Ident, name, kind string, d ast.Node, sig token.Pos) {
			if name == "_" {
				return
			}
			a, b := pos(d.Pos()), pos(d.End())
			end := pos(sig).Offset
			if end-a.Offset > 4096 {
				end = a.Offset + 4096
				for !utf8.RuneStart(src.body[end]) {
					end--
				}
			}
			signature := string(src.body[a.Offset:end])
			id := g.add(symbol{File: src.path, Name: name, Kind: kind, Language: "go", Line: a.Line, End: b.Line, Signature: signature, Basis: "syntax", start: a.Offset, stop: b.Offset})
			if id != "" {
				group.names[ident.Pos()] = id
				if spec, ok := d.(*ast.ValueSpec); ok && len(spec.Names) > 1 {
					if len(spec.Names) == len(spec.Values) {
						// Avoid walking the same declaration once per name.
						d = spec.Values[sort.Search(len(spec.Names), func(i int) bool { return spec.Names[i].Pos() >= ident.Pos() })]
					} else if ident != spec.Names[0] {
						g.partial = true
						return
					}
				}
				group.decls = append(group.decls, goDeclaration{id, d, src.path})
			}
		}
		for _, d := range f.Decls {
			switch n := d.(type) {
			case *ast.FuncDecl:
				kind, name := "function", n.Name.Name
				if n.Recv != nil && len(n.Recv.List) > 0 {
					kind = "method"
					name = receiver(n.Recv.List[0].Type) + "." + name
				}
				end := n.End()
				if n.Body != nil {
					end = n.Body.Pos()
				}
				add(n.Name, name, kind, n, end)
			case *ast.GenDecl:
				for _, s := range n.Specs {
					switch spec := s.(type) {
					case *ast.TypeSpec:
						add(spec.Name, spec.Name.Name, "type", spec, spec.Type.Pos())
					case *ast.ValueSpec:
						for _, id := range spec.Names {
							add(id, id.Name, n.Tok.String(), spec, id.End())
						}
					}
				}
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		group := groups[key]
		info := &types.Info{Uses: map[*ast.Ident]types.Object{}}
		// Deliberately nil Importer: no external package loading or build commands.
		config := types.Config{Error: func(error) {}, Sizes: types.SizesFor("gc", "amd64")}
		if _, err := config.Check(key, fs, group.files, info); err != nil {
			g.issue(strings.Split(key, ":")[0], "go_partial_types")
		}
		for _, d := range group.decls {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			calls := map[*ast.Ident]bool{}
			ast.Inspect(d.node, func(n ast.Node) bool {
				switch v := n.(type) {
				case *ast.CallExpr:
					if id := callee(v.Fun); id != nil {
						calls[id] = true
					}
				case *ast.Ident:
					kind := "ref"
					if calls[v] {
						kind = "call"
					}
					line := fs.PositionFor(v.Pos(), false).Line
					if obj := info.Uses[v]; obj != nil {
						if dest := group.names[obj.Pos()]; dest != "" {
							if _, ok := obj.(*types.Func); !ok {
								kind = "ref"
							}
							g.link(d.id, dest, line, kind, "static")
						} else if kind == "call" && obj.Pkg() != nil {
							g.unresolved++
						}
					} else if kind == "call" {
						g.candidate(d.id, v.Name, "go", line, kind)
					}
				}
				return true
			})
		}
	}
	return nil
}
