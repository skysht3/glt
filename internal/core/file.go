package core

import (
	"bufio"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"io/fs"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

func (e *Engine) stat(t *task) error {
	info, err := fs.Lstat(e.tree, t.job.Path)
	if err != nil {
		return err
	}
	if t.job.dirOnly && !info.IsDir() {
		return errDir
	}
	kind := "file"
	if info.IsDir() {
		kind = "directory"
	} else if !info.Mode().IsRegular() {
		return errFile
	}
	t.r.Stat = &Metadata{Kind: kind, Size: info.Size(), Modified: info.ModTime().UTC().Format(time.RFC3339Nano)}
	return nil
}

func (e *Engine) regular(name string) (fs.File, error) {
	info, err := fs.Lstat(e.tree, name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errFile
	}
	f, err := e.tree.Open(name)
	if err != nil {
		return nil, err
	}
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		if err != nil {
			return nil, err
		}
		return nil, errFile
	}
	return f, nil
}

func runeCost(r rune) int {
	switch r {
	case '\n', '\r', '\t', '\b', '\f', '"', '\\':
		return 2
	case '<', '>', '&', '\u2028', '\u2029':
		return 6
	default:
		if r < 0x20 {
			return 6
		} else {
			return utf8.RuneLen(r)
		}
	}
}

// prefix fits a valid UTF-8 string in encoding/json's escaped content budget.
// The surrounding quotes and field names are charged separately.
func prefix(s string, budget int) string {
	for i, r := range s {
		budget -= runeCost(r)
		if budget < 0 {
			return s[:i]
		}
	}
	return s
}

func (e *Engine) read(ctx context.Context, t *task) error {
	f, err := e.regular(t.job.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	reader := bufio.NewReaderSize(f, 32<<10)
	j := t.job
	line, skip := 1, j.Offset
	if skip > 0 && j.From <= 1 && j.To == 0 {
		if seeker, ok := f.(io.Seeker); ok {
			if _, err := seeker.Seek(int64(skip), io.SeekStart); err != nil {
				return err
			}
			skip = 0
		}
	}
	limit := t.space
	if j.relay {
		limit = max(limit, MaxInput)
	}
	var b strings.Builder
	// Keep a few lookahead bytes for a UTF-8 rune crossing the budget.
	for j.To == 0 || line <= j.To {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk, err := reader.ReadSlice('\n')
		if line >= j.From {
			n := min(skip, len(chunk))
			skip -= n
			chunk = chunk[n:]
			b.Write(chunk[:min(len(chunk), limit+4-b.Len())])
			if b.Len() > limit {
				break
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err == nil {
			line++
		} else if !errors.Is(err, bufio.ErrBufferFull) {
			return err
		}
	}
	s := b.String()
	if len(s) > limit {
		n := limit
		for n > 0 && n > limit-utf8.UTFMax && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n]
	}
	if !utf8.ValidString(s) || strings.IndexByte(s, 0) >= 0 {
		return errText
	}
	if j.relay && b.Len() <= MaxInput {
		t.r.Text = s
		return nil
	}
	t.r.Text = prefix(s, t.space)
	if len(t.r.Text) < b.Len() {
		if j.relay {
			t.r.Text = strings.Clone(t.r.Text)
		}
		t.r.Truncated = true
		t.r.NextOffset = j.Offset + len(t.r.Text)
	}
	return nil
}

var hashes = map[string]func() hash.Hash{"sha256sum": sha256.New, "md5sum": md5.New, "sha1sum": sha1.New, "sha384sum": sha512.New384, "sha512sum": sha512.New}

func IsHash(op string) bool { return hashes[op] != nil }

// Empty the scratch space before sharing it across requests.
var streamBuffers = sync.Pool{New: func() any { return new([64 << 10]byte) }}

// wc and all digests over the same input consume one stream.
func (e *Engine) stream(ctx context.Context, g []*task) error {
	f, err := e.regular(g[0].job.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	hs := map[string]hash.Hash{}
	var c Counts
	count, inWord := false, false
	for _, t := range g {
		if t.job.Op == "wc" {
			count = true
		} else if hs[t.job.Op] == nil {
			hs[t.job.Op] = hashes[t.job.Op]()
		}
	}
	buf := streamBuffers.Get().(*[64 << 10]byte)
	defer func() { clear(buf[:]); streamBuffers.Put(buf) }()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := f.Read(buf[:])
		data := buf[:n]
		if count {
			c.Bytes += int64(n)
			c.Lines += int64(bytes.Count(data, []byte{'\n'}))
			for _, ch := range data {
				word := ch != ' ' && (ch < '\t' || ch > '\r')
				if word && !inWord {
					c.Words++
				}
				inWord = word
			}
		}
		for _, h := range hs {
			h.Write(data)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	for _, t := range g {
		if t.job.Op == "wc" {
			t.r.Counts = &c
		} else {
			d := hex.EncodeToString(hs[t.job.Op].Sum(nil))
			if t.job.Op == "sha256sum" {
				t.r.SHA256 = d
			} else {
				t.r.Digest = d
			}
		}
	}
	return nil
}
