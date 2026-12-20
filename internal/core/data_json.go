package core

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Build only requested subtrees. Still validate all keys, including keys in
// unselected objects. A nil selector skips materialization.
type projection struct {
	all      bool
	children map[string]*projection
}

func pointer(p string) ([]string, error) {
	if p == "" {
		return nil, nil
	}
	if len(p) > 4096 || p[0] != '/' || strings.Count(p, "/") > 96 {
		return nil, problem("invalid JSON pointer")
	}
	a := strings.Split(p[1:], "/")
	for i, s := range a {
		for j := 0; j < len(s); j++ {
			if s[j] == '~' {
				j++
				if j == len(s) || s[j] != '0' && s[j] != '1' {
					return nil, problem("invalid pointer escape")
				}
			}
		}
		a[i] = strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~")
	}
	return a, nil
}
func (p *projection) want(ptr string, whole bool) error {
	a, err := pointer(ptr)
	if err != nil {
		return err
	}
	for _, k := range a {
		if p.children == nil {
			p.children = map[string]*projection{}
		}
		if p.children[k] == nil {
			p.children[k] = new(projection)
		}
		p = p.children[k]
	}
	p.all = p.all || whole
	return nil
}
func (p *projection) child(k string) *projection {
	if p == nil || p.all {
		return p
	}
	return p.children[k]
}
func lookup(v any, ptr string) (any, bool, error) {
	a, err := pointer(ptr)
	if err != nil {
		return nil, false, err
	}
	v, ok := lookupParts(v, a)
	return v, ok, nil
}
func lookupParts(v any, a []string) (any, bool) {
	for _, k := range a {
		switch x := v.(type) {
		case map[string]any:
			var ok bool
			v, ok = x[k]
			if !ok {
				return nil, false
			}
		case []any:
			i, err := strconv.Atoi(k)
			if err != nil || i < 0 || i >= len(x) || strconv.Itoa(i) != k {
				return nil, false
			}
			v = x[i]
		default:
			return nil, false
		}
	}
	return v, true
}

// json.Valid checks grammar first. The second pass uses the validated token
// boundaries and keeps numbers in base ten, never passing through float64.
type jsonCursor struct {
	ctx      context.Context
	b        []byte
	i, nodes int
}

func (c *jsonCursor) skip() {
	for c.i < len(c.b) && c.b[c.i] <= ' ' {
		c.i++
	}
}
func (c *jsonCursor) str(keep bool) (string, error) {
	start := c.i
	c.i++
	escaped := false
	for c.b[c.i] != '"' {
		if c.b[c.i] == '\\' {
			escaped = true
			c.i++
			if c.b[c.i] == 'u' {
				n, _ := strconv.ParseUint(string(c.b[c.i+1:c.i+5]), 16, 16)
				c.i += 4
				if n >= 0xd800 && n <= 0xdfff {
					if n >= 0xdc00 || len(c.b) <= c.i+6 || string(c.b[c.i+1:c.i+3]) != "\\u" {
						return "", problem("unpaired surrogate at byte %d", c.i)
					}
					low, _ := strconv.ParseUint(string(c.b[c.i+3:c.i+7]), 16, 16)
					if low < 0xdc00 || low > 0xdfff {
						return "", problem("unpaired surrogate at byte %d", c.i)
					}
					c.i += 6
				}
			}
		}
		c.i++
	}
	c.i++
	if !keep {
		return "", nil
	}
	if !escaped {
		return string(c.b[start+1 : c.i-1]), nil
	}
	var s string
	err := json.Unmarshal(c.b[start:c.i], &s)
	return s, err
}
func (c *jsonCursor) value(p *projection, depth int) (any, error) {
	c.nodes++
	if depth > 96 || c.nodes > 250000 {
		return nil, problem("data exceeds depth or node limit")
	}
	if c.nodes%256 == 0 && c.ctx.Err() != nil {
		return nil, c.ctx.Err()
	}
	c.skip()
	switch c.b[c.i] {
	case '"':
		return c.str(p != nil)
	case '{':
		c.i++
		c.skip()
		var m map[string]any
		var keys map[string]struct{}
		if p != nil {
			m = map[string]any{}
		} else {
			keys = map[string]struct{}{}
		}
		for c.b[c.i] != '}' {
			k, err := c.str(true)
			if err != nil {
				return nil, err
			}
			_, duplicate := m[k]
			if p == nil {
				_, duplicate = keys[k]
				keys[k] = struct{}{}
			}
			if duplicate {
				return nil, problem("duplicate key at byte %d", c.i)
			}
			c.skip()
			c.i++
			v, err := c.value(p.child(k), depth+1)
			if err != nil {
				return nil, err
			}
			if p != nil {
				m[k] = v
			}
			c.skip()
			if c.b[c.i] == ',' {
				c.i++
				c.skip()
			}
		}
		c.i++
		if p == nil {
			return nil, nil
		}
		return m, nil
	case '[':
		c.i++
		c.skip()
		var a = []any{}
		for i := 0; c.b[c.i] != ']'; i++ {
			sub := p
			if p != nil && !p.all {
				sub = nil
				if len(p.children) > 0 {
					sub = p.child(strconv.Itoa(i))
				}
			}
			v, err := c.value(sub, depth+1)
			if err != nil {
				return nil, err
			}
			if p != nil {
				a = append(a, v)
			}
			c.skip()
			if c.b[c.i] == ',' {
				c.i++
				c.skip()
			}
		}
		c.i++
		return a, nil
	case 'n':
		c.i += 4
		return nil, nil
	case 'f':
		c.i += 5
		return false, nil
	case 't':
		c.i += 4
		return true, nil
	default:
		start := c.i
		for c.i < len(c.b) && !bytes.ContainsRune([]byte(" \r\n\t,]}"), rune(c.b[c.i])) {
			c.i++
		}
		if p == nil {
			return nil, nil
		}
		return json.Number(c.b[start:c.i]), nil
	}
}
func parseJSON(ctx context.Context, b []byte, lines bool, p *projection) (any, error) {
	if !utf8.Valid(b) {
		return nil, errText
	}
	c := jsonCursor{ctx: ctx, b: b}
	if !lines {
		if !json.Valid(b) {
			return nil, problem("invalid JSON")
		}
		return c.value(p, 0)
	}
	out := []any{}
	for len(b) > 0 {
		line, rest, _ := bytes.Cut(b, []byte{'\n'})
		b = rest
		if !json.Valid(line) {
			return nil, problem("invalid JSONL record %d", len(out)+1)
		}
		c.i = 0
		c.b = line
		v, err := c.value(p.child(strconv.Itoa(len(out))), 0)
		if err != nil {
			return nil, problem("record %d: %v", len(out)+1, err)
		}
		out = append(out, v)
	}
	return out, nil
}
