package core

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
	"go.yaml.in/yaml/v4"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

func parseData(ctx context.Context, b []byte, f string, p *projection) (any, error) {
	switch f {
	case "yaml":
		if len(b) > MaxInput {
			return nil, problem("YAML exceeds 1 MiB")
		}
		dec := yaml.NewDecoder(bytes.NewReader(b))
		var root yaml.Node
		if dec.Decode(&root) != nil || len(root.Content) != 1 {
			return nil, problem("invalid YAML document")
		}
		if dec.Decode(new(yaml.Node)) != io.EOF {
			return nil, problem("expected one YAML document")
		}
		nodes := 0
		return yamlValue(root.Content[0], 0, &nodes)
	case "toml":
		if len(b) > MaxInput {
			return nil, problem("TOML exceeds 1 MiB")
		}
		m := map[string]any{}
		if err := checkTOML(ctx, b); err != nil {
			return nil, err
		}
		if toml.Unmarshal(b, &m) != nil {
			return nil, problem("invalid TOML or duplicate key")
		}
		return convertNumbers(m, "", 0)
	default:
		return parseJSON(ctx, b, f == "jsonl", p)
	}
}
func yamlValue(n *yaml.Node, depth int, nodes *int) (any, error) {
	*nodes++
	if depth > 96 || *nodes > 100000 {
		return nil, problem("YAML depth or node limit")
	}
	bad := func() (any, error) {
		return nil, problem("unsupported YAML tag, alias, key or scalar at line %d", n.Line)
	}
	switch n.Kind {
	case yaml.MappingNode:
		if n.ShortTag() != "!!map" {
			return bad()
		}
		m := map[string]any{}
		for i := 0; i < len(n.Content); i += 2 {
			key := n.Content[i]
			if key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" {
				return nil, problem("expected string key at YAML line %d", key.Line)
			}
			if _, ok := m[key.Value]; ok {
				return nil, problem("duplicate YAML key at line %d", key.Line)
			}
			v, err := yamlValue(n.Content[i+1], depth+1, nodes)
			if err != nil {
				return nil, err
			}
			m[key.Value] = v
		}
		return m, nil
	case yaml.SequenceNode:
		if n.ShortTag() != "!!seq" {
			return bad()
		}
		a := make([]any, len(n.Content))
		for i, k := range n.Content {
			v, err := yamlValue(k, depth+1, nodes)
			if err != nil {
				return nil, err
			}
			a[i] = v
		}
		return a, nil
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!str":
			if utf8.ValidString(n.Value) {
				return n.Value, nil
			}
		case "!!null":
			if in("~ null Null NULL", n.Value) || n.Value == "" {
				return nil, nil
			}
		case "!!bool":
			switch strings.ToLower(n.Value) {
			case "true":
				return true, nil
			case "false":
				return false, nil
			}
		case "!!float", "!!int":
			s := n.Value
			if len(s) > 0 && (s[0] == '-' || s[0] >= '0' && s[0] <= '9') && json.Valid([]byte(s)) && strings.TrimSpace(s) == s {
				return json.Number(s), nil
			}
		}
	}
	return bad()
}
func part(k string) string {
	return "/" + strings.ReplaceAll(strings.ReplaceAll(k, "~", "~0"), "/", "~1")
}

// TOML's native floats are binary64. Refuse values that do not survive
// decimal re-encoding. Dates and non-finite numbers have no JSON equivalent.
func convertNumbers(v any, ptr string, depth int) (any, error) {
	if len(ptr) > 4096 {
		return nil, problem("TOML pointer exceeds 4096 bytes")
	}
	if depth > 96 {
		return nil, problem("TOML depth limit")
	}
	switch x := v.(type) {
	case []any:
		a := make([]any, len(x))
		for i, item := range x {
			y, err := convertNumbers(item, ptr+"/"+strconv.Itoa(i), depth+1)
			if err != nil {
				return nil, err
			}
			a[i] = y
		}
		return a, nil
	case map[string]any:
		m := map[string]any{}
		for _, k := range sortedKeys(x) {
			y, err := convertNumbers(x[k], ptr+part(k), depth+1)
			if err != nil {
				return nil, err
			}
			m[k] = y
		}
		return m, nil
	case bool, string:
		return x, nil
	case int64:
		return json.Number(strconv.FormatInt(x, 10)), nil
	case float64:
		if !math.IsInf(x, 0) && !math.IsNaN(x) {
			s := strconv.FormatFloat(x, 'g', -1, 64)
			if !strings.ContainsAny(s, ".e") {
				s += ".0"
			}
			return json.Number(s), nil
		}
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i, nil
		}
		if strings.ContainsAny(x.String(), ".eE") {
			if f, err := x.Float64(); err == nil {
				return f, nil
			}
		}
	case nil:
		return nil, problem("TOML cannot represent null at %q", ptr)
	}
	return nil, problem("unsupported datetime, number or type at %q", ptr)
}
func yamlOutput(v any) (*yaml.Node, error) {
	switch x := v.(type) {
	case map[string]any:
		n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		for _, k := range sortedKeys(x) {
			key, _ := yamlOutput(k)
			child, err := yamlOutput(x[k])
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, key, child)
		}
		return n, nil
	case []any:
		n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, item := range x {
			child, err := yamlOutput(item)
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, child)
		}
		return n, nil
	case json.Number:
		tag := "!!int"
		if strings.ContainsAny(x.String(), ".eE") {
			tag = "!!float"
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: x.String()}, nil
	case string:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: x}, nil
	}
	n := new(yaml.Node)
	return n, n.Encode(v)
}
func serialize(ctx context.Context, v any, to string) (string, error) {
	var out []byte
	var err error
	switch to {
	case "yaml":
		node, e := yamlOutput(v)
		if e != nil {
			return "", e
		}
		out, err = yaml.Marshal(node)
	case "toml":
		if _, ok := v.(map[string]any); !ok {
			return "", problem("TOML requires an object root")
		}
		obj, e := convertNumbers(v, "", 0)
		if e != nil {
			return "", e
		}
		out, err = toml.Marshal(obj)
	case "jsonl":
		a, ok := v.([]any)
		if !ok {
			return "", problem("JSONL requires an array of records")
		}
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		for _, item := range a {
			if err = enc.Encode(item); err != nil {
				break
			}
		}
		out = b.Bytes()
	default:
		return encoded(v)
	}
	if err != nil || len(out) > 4<<20 {
		return "", problem("conversion failed or exceeds 4 MiB")
	}
	back, err := parseData(ctx, out, to, &projection{all: true})
	if err != nil {
		return "", err
	}
	if !equalValue(back, v) {
		return "", problem("conversion would change type, number or value")
	}
	return string(out), nil
}

// Compare decimal significand and exponent without allocating 10^exponent.
func decimal(s string) (string, int64) {
	s = strings.ToLower(strings.TrimPrefix(s, "+"))
	a, b, exp := strings.Cut(s, "e")
	var e int64
	if exp {
		e, _ = strconv.ParseInt(b, 10, 32)
	}
	if i := strings.IndexByte(a, '.'); i >= 0 {
		e -= int64(len(a) - 1 - i)
		a = a[:i] + a[i+1:]
	}
	sign := ""
	if strings.HasPrefix(a, "-") {
		sign = "-"
		a = a[1:]
	}
	a = strings.TrimLeft(a, "0")
	if a == "" {
		return sign + "0", 0
	}
	v := strings.TrimRight(a, "0")
	return sign + v, e + int64(len(a)-len(v))
}
func checkTOML(ctx context.Context, b []byte) error {
	var p unstable.Parser
	p.Reset(b)
	nodes := 0
	var walk func(*unstable.Node, int) error
	walk = func(n *unstable.Node, depth int) error {
		nodes++
		if depth > 96 || nodes > 100000 {
			return problem("TOML node or depth limit")
		}
		if n.Kind == unstable.Float {
			s := strings.ReplaceAll(string(n.Data), "_", "")
			f, err := strconv.ParseFloat(s, 64)
			a, e := decimal(s)
			c, k := decimal(strconv.FormatFloat(f, 'g', -1, 64))
			if err != nil || math.IsInf(f, 0) || math.IsNaN(f) || a != c || e != k {
				return problem("TOML float would lose precision or is non-finite at byte %d", n.Raw.Offset)
			}
		}
		keys := 0
		for it := n.Children(); it.Next(); {
			if it.Node().Kind == unstable.Key {
				keys++
				if keys > 96 {
					return problem("dotted key too deep")
				}
			}
			if err := walk(it.Node(), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	for p.NextExpression() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := walk(p.Expression(), 0); err != nil {
			return err
		}
	}
	if p.Error() != nil {
		return problem("invalid TOML")
	}
	return nil
}
