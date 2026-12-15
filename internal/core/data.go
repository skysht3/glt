package core

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"unicode/utf8"
)

func sortedKeys(m map[string]any) []string { return slices.Sorted(maps.Keys(m)) }
func equalValue(a, b any) bool             { return reflect.DeepEqual(a, b) }
func valueKind(v any) string {
	switch v.(type) {
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case nil:
		return "null"
	case string:
		return "string"
	case json.Number:
		return "number"
	default:
		return "boolean"
	}
}
func sizeOf(v any) (int, bool) {
	switch x := v.(type) {
	case map[string]any:
		return len(x), true
	case []any:
		return len(x), true
	case string:
		return utf8.RuneCountInString(x), true
	}
	return 0, false
}

type change struct {
	Pointer string `json:"pointer"`
	Kind    string `json:"kind"`
}

func differences(a, b any) ([]change, error) {
	out := []change{}
	work := 0
	var visit func(any, any, bool, bool, string)
	visit = func(a, b any, left, right bool, p string) {
		work += len(p)
		if len(p) > 4096 || work > 16<<20 {
			work = 17 << 20
			return
		}
		if len(out) > 4096 {
			return
		}
		kind := "changed"
		if !left {
			kind = "added"
		} else if !right {
			kind = "removed"
		} else {
			switch x := a.(type) {
			case map[string]any:
				if y, ok := b.(map[string]any); ok {
					keys := maps.Clone(x)
					maps.Copy(keys, y)
					for _, k := range sortedKeys(keys) {
						if work > 16<<20 {
							return
						}
						l, lok := x[k]
						r, rok := y[k]
						visit(l, r, lok, rok, p+part(k))
					}
					return
				}
			case []any:
				if y, ok := b.([]any); ok {
					for i := 0; i < max(len(x), len(y)); i++ {
						if work > 16<<20 {
							return
						}
						var l, r any
						if i < len(x) {
							l = x[i]
						}
						if i < len(y) {
							r = y[i]
						}
						visit(l, r, i < len(x), i < len(y), p+"/"+strconv.Itoa(i))
					}
					return
				}
			default:
				if equalValue(a, b) {
					return
				}
			}
		}
		out = append(out, change{p, kind})
	}
	visit(a, b, true, true, "")
	if work > 16<<20 {
		return nil, problem("comparison pointer budget exceeded")
	}
	if len(out) > 4096 {
		return nil, problem("over 4096 changed paths")
	}
	return out, nil
}
func (e *Engine) data(ctx context.Context, g []*task, b []byte) error {
	p := new(projection)
	for _, t := range g {
		o := t.opt
		if o.mode == "pick" {
			_ = p.want(o.arg, true)
		} else if len(o.queries) == 0 {
			p.all = true
		}
		for _, q := range o.queries {
			_ = p.want(q.key, !q.size)
		}
	}
	v, err := parseData(ctx, b, g[0].opt.format, p)
	for _, t := range g {
		if err != nil {
			t.reject(err)
			continue
		}
		s, issue := e.renderData(ctx, t.opt, v)
		dump := t.opt.mode == "" && len(t.opt.queries) == 0
		if issue == nil && (t.opt.format == "yaml" || t.opt.format == "toml") && (t.opt.to != "" || dump) {
			t.r.Warning = "values only; comments, layout and key order not preserved"
		}
		t.deliver(ctx, s, issue)
	}
	return nil
}
func (e *Engine) renderData(ctx context.Context, o *analysisOptions, v any) (string, error) {
	switch o.mode {
	case "compare":
		b, err := e.source(ctx, o.compare, "", 4<<20)
		if err != nil {
			return "", err
		}
		other, err := parseData(ctx, b, formatOf(o.compare), &projection{all: true})
		if err != nil {
			return "", err
		}
		diff, err := differences(v, other)
		if err != nil {
			return "", err
		}
		return encoded(diff)
	case "hash":
		b, err := json.Marshal(v)
		if err != nil {
			return "", problem("cannot canonicalize")
		}
		return fmt.Sprintf("%x\n", sha256.Sum256(b)), nil
	case "pick":
		x, ok, err := lookup(v, o.arg)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", problem("missing pointer")
		}
		if o.to != "" {
			return serialize(ctx, x, o.to)
		}
		return encoded(x)
	case "to":
		return serialize(ctx, v, o.to)
	}
	if len(o.queries) == 0 {
		return encoded(v)
	}
	var out []json.RawMessage
	total := 0
	for _, q := range o.queries {
		x, ok, err := lookup(v, q.key)
		if err != nil {
			return "", err
		}
		row := map[string]any{"pointer": q.key, "type": "missing"}
		if ok {
			row["type"] = valueKind(x)
			if q.size {
				if n, ok := sizeOf(x); ok {
					row["size"] = n
				} else {
					row["size"] = nil
				}
			} else {
				row["value"] = x
			}
		}
		b, err := json.Marshal(row)
		if err != nil {
			return "", problem("invalid selection")
		}
		total += len(b)
		if total > 8<<20 {
			return "", problem("selection exceeds 8 MiB")
		}
		out = append(out, b)
	}
	return encoded(out)
}
