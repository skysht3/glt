package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// The stdout reader owns this object until process completion. Keep recent
// output per test, so parallel package output cannot displace failure context.
type eventLog struct {
	buf                                                       []byte
	oversize, partial                                         bool
	active                                                    map[string]eventTail
	seen, passed, failed, skipped, warnings, unknown, omitted int
	failures                                                  strings.Builder
	reports                                                   []string
	reportBytes                                               int
	follow                                                    int
}

func (l *eventLog) feed(data []byte) {
	for len(data) > 0 {
		a, rest, ok := bytes.Cut(data, []byte{'\n'})
		if len(a)+len(l.buf) > 64<<10 {
			l.oversize = true
		}
		if !l.oversize {
			l.buf = append(l.buf, a...)
		}
		if !ok {
			return
		}
		l.line()
		data = rest
	}
}

// General diagnostics are bounded separately. When a failure also
// includes one in full, suppress only that event, not equal text elsewhere.
type eventTail struct {
	text  string
	bytes int64
	notes []notePosition
}
type notePosition struct {
	index  int
	offset int64
}

func (l *eventLog) report(s string) bool {
	if len(s) > 2048 {
		n := 2048
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n] + "…"
		l.omitted++
	}
	if l.reportBytes+len(s)+1 > 24<<10 {
		l.omitted++
		return false
	}
	l.reports = append(l.reports, s+"\n")
	l.reportBytes += len(s) + 1
	return true
}

func (l *eventLog) detail(key string, failed bool) {
	tail := l.active[key]
	start := tail.bytes - int64(len(tail.text))
	label := "unfinished "
	if failed {
		label = "FAIL "
	}
	marker := ""
	if start > 0 {
		marker = "…"
		l.omitted++
	}
	msg := label + key + "\n" + marker + tail.text
	if failed {
		if l.failures.Len()+len(msg)+1 > 24<<10 {
			l.omitted++
			return
		}
		l.failures.WriteString(msg)
		l.failures.WriteByte('\n')
	} else if !l.report(msg) {
		return
	}
	for _, n := range tail.notes {
		if n.offset >= start {
			l.reports[n.index] = ""
		}
	}
}

func (l *eventLog) line() {
	raw := l.buf
	l.buf = l.buf[:0]
	l.seen++
	if l.oversize {
		l.oversize = false
		l.unknown++
		l.omitted++
		return
	}
	var ev struct{ Action, Package, Test, Output, ImportPath string }
	if !utf8.Valid(raw) || json.Unmarshal(raw, &ev) != nil {
		l.unknown++
		l.report("unknown " + strings.ToValidUTF8(string(raw), "�"))
		return
	}
	if ev.Package == "" {
		ev.Package = ev.ImportPath
	}
	key := ev.Package + " " + ev.Test
	if len(key) > 512 {
		l.unknown++
		l.omitted++
		return
	}
	if l.active == nil {
		l.active = map[string]eventTail{}
	}
	switch ev.Action {
	case "start", "run":
		if len(l.active) < 512 {
			l.active[key] = eventTail{}
		} else {
			l.partial = true
		}
	case "cont", "pause", "bench":
	case "output", "build-output":
		msg := strings.TrimSpace(ev.Output)
		if msg == "" {
			return
		}
		low := strings.ToLower(msg)
		warning := strings.Contains(low, "warning:") || strings.HasPrefix(low, "warn ")
		if warning {
			l.warnings++
		}
		tail, tracked := l.active[key]
		if warning || ev.Action == "build-output" || l.follow > 0 {
			if l.report(key + " " + msg) {
				tail.notes = append(tail.notes, notePosition{len(l.reports) - 1, tail.bytes})
			}
			if l.follow > 0 {
				l.follow--
			}
		}
		if len(l.active) < 512 || tracked {
			tail.bytes += int64(len(msg) + 1)
			s := tail.text + msg + "\n"
			if len(s) > 1400 {
				s = s[len(s)-1400:]
				for len(s) > 0 && !utf8.RuneStart(s[0]) {
					s = s[1:]
				}
				s = strings.Clone(s)
			}
			tail.text = s
			l.active[key] = tail
		} else {
			l.partial = true
		}
	case "pass", "skip", "fail", "build-fail":
		if ev.Action == "fail" || ev.Action == "build-fail" {
			l.failed++
			l.detail(key, true)
			l.follow = 2
		} else if ev.Action == "skip" {
			l.skipped++
		} else {
			l.passed++
		}
		delete(l.active, key)
	default:
		l.unknown++
		l.report("unknown " + string(raw))
	}
}
func (l *eventLog) finish(abnormal bool) string {
	if l.oversize || len(l.buf) > 0 {
		l.line()
	}
	interrupted := len(l.active)
	for _, k := range slices.Sorted(maps.Keys(l.active)) {
		l.detail(k, false)
	}
	if interrupted > 0 || l.unknown > 0 || l.omitted > 0 || l.passed+l.failed+l.skipped == 0 || abnormal && l.failed == 0 {
		l.partial = true
	}
	return fmt.Sprintf("events=%d pass=%d fail=%d skip=%d warnings=%d unfinished=%d unknown=%d omitted=%d incomplete=%t\n", l.seen, l.passed, l.failed, l.skipped, l.warnings, interrupted, l.unknown, l.omitted, l.partial) + l.failures.String() + strings.Join(l.reports, "")
}
