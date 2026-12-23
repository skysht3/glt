package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const Filters = "head tail nl sort uniq cut tr fold compact outline"
const Tools = Filters + " du basename dirname realpath echo printf true false : test [ pwd sleep date which env printenv hostname whoami"
const Changes = "mkdir rm cp mv touch tee"

func in(list, s string) bool {
	return s != "" && !strings.Contains(s, " ") && strings.Contains(" "+list+" ", " "+s+" ")
}
func IsTool(op string) bool   { return in(Tools, op) }
func IsChange(op string) bool { return in(Changes, op) }
func acceptsInput(op string) bool {
	return (IsAnalysis(op) && op != "csv") || op == "exec" || op == "tee" || in(Filters, op)
}
func producesText(op string) bool {
	return IsAnalysis(op) || op == "exec" || op == "read" || op == "tee" || IsTool(op)
}

var errArgs = errors.New("invalid tool arguments")
var errLimit = errors.New("filter input exceeds 4 MiB or 200000 lines")

func (e *Engine) tool(ctx context.Context, t *task) error {
	j := t.job
	var text string
	var err error
	switch {
	case j.Input != "" && !acceptsInput(j.Op):
		err = errArgs
	case IsChange(j.Op):
		text, err = e.change(ctx, j)
	case in(Filters, j.Op):
		text, err = e.filter(ctx, j)
	default:
		text, err = e.utility(ctx, j)
	}
	if errors.Is(err, errArgs) || errors.Is(err, errLimit) {
		t.r.Status = "invalid"
		t.r.Error = err.Error()
		return nil
	}
	if errors.Is(err, errFalse) {
		t.r.Status = "false"
		t.r.Error = "condition false"
		return nil
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil && !IsChange(j.Op) {
		return err
	}
	return t.page(text)
}
func (t *task) page(text string) error {
	j := t.job
	if !utf8.ValidString(text) {
		return errText
	}
	if j.Offset > len(text) || j.Offset < len(text) && !utf8.RuneStart(text[j.Offset]) {
		t.r.Status = "invalid"
		t.r.Error = "invalid offset"
		return nil
	}
	text = text[j.Offset:]
	if j.relay && len(text) <= MaxInput {
		t.r.Text = text
		return nil
	}
	t.r.Text = prefix(text, t.space)
	if len(t.r.Text) < len(text) {
		t.r.Text = strings.Clone(t.r.Text)
		t.r.Truncated = true
		t.r.NextOffset = j.Offset + len(t.r.Text)
	}
	return nil
}

var errFalse = errors.New("false")

func (e *Engine) utility(ctx context.Context, j Job) (string, error) {
	a := j.Args
	switch j.Op {
	case "echo":
		return strings.Join(a, " ") + "\n", nil
	case "printf":
		if len(a) < 1 {
			break
		}
		var b strings.Builder
		rest := a[0]
		a = a[1:]
		for {
			before, after, ok := strings.Cut(rest, "%")
			b.WriteString(before)
			if !ok {
				if len(a) == 0 {
					return b.String(), nil
				}
				break
			}
			if strings.HasPrefix(after, "%") {
				b.WriteByte('%')
			} else if strings.HasPrefix(after, "s") && len(a) > 0 {
				b.WriteString(a[0])
				a = a[1:]
			} else {
				break
			}
			rest = after[1:]
		}
	case "true", ":":
		return "", nil
	case "false":
		return "", errFalse
	case "[", "test":
		if j.Op == "[" {
			if len(a) == 0 || a[len(a)-1] != "]" {
				break
			}
			a = a[:len(a)-1]
		}
		if len(a) == 3 && in("= !=", a[1]) {
			if (a[0] == a[2]) == (a[1] == "=") {
				return "", nil
			}
			return "", errFalse
		}
		if len(a) != 2 || !in("-e -f -d", a[0]) {
			break
		}
		name, dir, err := rootPath(a[1])
		if err != nil {
			return "", err
		}
		info, err := e.root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			return "", errFalse
		}
		if err != nil {
			return "", err
		}
		if dir && !info.IsDir() {
			return "", errFalse
		}
		if a[0] == "-e" || a[0] == "-f" && info.Mode().IsRegular() || a[0] == "-d" && info.IsDir() {
			return "", nil
		}
		return "", errFalse
	case "sleep":
		if len(a) != 1 {
			break
		}
		d, err := time.ParseDuration(a[0])
		if err != nil || d < 0 || d > 24*time.Hour {
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(d):
			return "", nil
		}
	case "basename", "dirname", "realpath", "which":
		if len(a) != 1 {
			break
		}
		switch j.Op {
		case "basename":
			return filepath.Base(a[0]) + "\n", nil
		case "dirname":
			return filepath.Dir(a[0]) + "\n", nil
		case "which":
			if path := e.programs[a[0]]; path != "" {
				return path + "\n", nil
			}
			return "", fs.ErrNotExist
		default:
			if !e.allowHost {
				return "", os.ErrPermission
			}
			p, dir, err := rootPath(a[0])
			if err != nil {
				break
			}
			// Resolve only unlinked components inside the configured root.
			name := ""
			for _, part := range strings.Split(p, "/") {
				name = filepath.Join(name, part)
				info, err := e.root.Lstat(name)
				if err != nil {
					return "", err
				}
				if dir && !info.IsDir() {
					return "", errDir
				}
				if info.Mode()&fs.ModeSymlink != 0 {
					return "", errFile
				}
			}
			return filepath.Join(e.dir, name) + "\n", nil
		}
	case "du":
		if len(a) > 1 {
			break
		}
		path := "."
		if len(a) == 1 {
			path = a[0]
		}
		path, dir, err := rootPath(path)
		if err != nil {
			break
		}
		var size int64
		err = fs.WalkDir(e.tree, path, func(name string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if dir && name == path && !d.IsDir() {
				return errDir
			}
			if d.Type().IsRegular() {
				info, err := d.Info()
				if err != nil {
					return err
				}
				if info.Mode().IsRegular() {
					size += info.Size()
				}
			}
			return nil
		})
		return fmt.Sprintf("%d\t%s\n", size, path), err
	case "env", "printenv", "whoami":
		if j.Op == "whoami" {
			if len(a) != 0 {
				break
			}
			a = []string{"USER", "USERNAME"}
		} else if len(a) > 1 {
			break
		}
		if len(a) == 0 {
			return strings.Join(e.env, "\n") + strings.Repeat("\n", min(1, len(e.env))), nil
		}
		for _, key := range a {
			key = envKey(key)
			for _, entry := range e.env {
				k, v, _ := strings.Cut(entry, "=")
				if k == key {
					return v + "\n", nil
				}
			}
		}
		return "", fs.ErrNotExist
	case "pwd", "date", "hostname":
		if len(a) != 0 {
			break
		}
		if j.Op == "pwd" && !e.allowHost {
			return ".\n", nil
		}
		if j.Op == "pwd" {
			return e.dir + "\n", nil
		}
		if j.Op == "date" {
			return time.Now().UTC().Format(time.RFC3339) + "\n", nil
		}
		if !e.allowHost {
			return "", fs.ErrPermission
		}
		h, err := os.Hostname()
		return h + "\n", err
	}
	return "", errArgs
}

var declaration = lazyPattern(`^\s*((export|pub|public|private|async|static|abstract)\s+)*(func|function|class|def|type|interface|struct|enum|fn|trait|impl|mod|const|package)\s+|^#{1,6} `)

func (e *Engine) filter(ctx context.Context, j Job) (string, error) {
	a := j.Args
	n := 10
	reverse, count := false, false
	if j.Op == "fold" {
		n = 80
	}
	if len(a) > 0 {
		switch {
		case j.Op == "sort" && a[0] == "-r":
			reverse = true
			a = a[1:]
		case j.Op == "uniq" && a[0] == "-c":
			count = true
			a = a[1:]
		case (in("head tail", j.Op) && a[0] == "-n") || (j.Op == "fold" && a[0] == "-w"):
			if len(a) < 2 {
				return "", errArgs
			}
			v, err := strconv.Atoi(a[1])
			if err != nil || v < 1 || v > 4<<20 {
				return "", errArgs
			}
			n = v
			a = a[2:]
		}
	}
	var first, second string
	if j.Op == "cut" || j.Op == "tr" {
		if len(a) < 2 {
			return "", errArgs
		}
		first, second = a[0], a[1]
		a = a[2:]
		if utf8.RuneCountInString(first) != 1 || j.Op == "tr" && utf8.RuneCountInString(second) != 1 {
			return "", errArgs
		}
		if j.Op == "cut" {
			var err error
			n, err = strconv.Atoi(second)
			if err != nil || n < 1 {
				return "", errArgs
			}
		}
	}
	data := j.Input
	if len(a) > 0 {
		if len(a) != 1 || j.InputFrom != "" || data != "" {
			return "", errArgs
		}
		name, dir, err := rootPath(a[0])
		if err != nil || dir {
			return "", errArgs
		}
		f, err := e.regular(name)
		if err != nil {
			return "", err
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 4<<20+1))
		if err != nil {
			return "", err
		}
		data = string(b)
	}
	if len(data) > 4<<20 || strings.Count(data, "\n") >= 200000 {
		return "", errLimit
	}
	if !utf8.ValidString(data) || strings.ContainsRune(data, 0) {
		return "", errText
	}
	if data == "" {
		return "", nil
	}
	if j.Op == "tr" {
		return strings.ReplaceAll(data, first, second), nil
	}
	if j.Op == "compact" {
		return new(Summary).reduce(data), nil
	}
	lines := strings.Split(strings.TrimSuffix(data, "\n"), "\n")
	// A CR belongs to the terminator only when followed by LF.
	if strings.Contains(data, "\r") {
		for i, line := range lines {
			if i < len(lines)-1 || strings.HasSuffix(data, "\n") {
				lines[i] = strings.TrimSuffix(line, "\r")
			}
		}
	}
	switch j.Op {
	case "head":
		lines = lines[:min(n, len(lines))]
	case "tail":
		lines = lines[max(0, len(lines)-n):]
	case "sort":
		slices.Sort(lines)
		if reverse {
			slices.Reverse(lines)
		}
	}
	var b strings.Builder
	for i := 0; i < len(lines); i++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		line := lines[i]
		switch j.Op {
		case "nl":
			fmt.Fprintf(&b, "%d\t", i+1)
		case "outline":
			if !declaration().MatchString(line) {
				continue
			}
			fmt.Fprintf(&b, "%d\t", i+1)
		case "uniq":
			start := i
			for i+1 < len(lines) && lines[i+1] == lines[i] {
				i++
			}
			if count {
				fmt.Fprintf(&b, "%d\t", i-start+1)
			}
		case "cut":
			for k := 1; k < n; k++ {
				var ok bool
				_, line, ok = strings.Cut(line, first)
				if !ok {
					break
				}
			}
			line, _, _ = strings.Cut(line, first)
		case "fold":
			col := 0
			for _, r := range line {
				if col == n {
					b.WriteByte('\n')
					col = 0
				}
				b.WriteRune(r)
				col++
			}
			line = ""
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String(), nil
}
