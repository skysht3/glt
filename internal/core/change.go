package core

import (
	"context"
	"errors"
	"io"
	"os"
	"time"
)

// Use exclusive creation and non-recursive removal. Never clean up by
// deleting a pathname that may now refer to another caller's file.
func (e *Engine) change(ctx context.Context, j Job) (string, error) {
	if !e.write {
		return "", os.ErrPermission
	}
	var a [2]string
	pair := j.Op == "mv" || j.Op == "cp"
	if pair && len(j.Args) != 2 || !pair && len(j.Args) != 1 {
		return "", errArgs
	}
	var dirOnly bool
	for i, raw := range j.Args {
		p, dir, err := rootPath(raw)
		if err != nil || p == "." || dir && j.Op != "mkdir" && j.Op != "rm" {
			return "", errArgs
		}
		a[i] = p
		dirOnly = dir
	}
	name := a[0]
	switch j.Op {
	case "mkdir":
		return "", e.root.Mkdir(name, 0700)
	case "rm":
		if dirOnly {
			info, err := e.root.Lstat(name)
			if err != nil {
				return "", err
			}
			if !info.IsDir() {
				return "", errDir
			}
		}
		return "", e.root.Remove(name)
	case "touch":
		info, err := e.root.Lstat(name)
		if err == nil {
			if !info.Mode().IsRegular() {
				return "", errFile
			}
			now := time.Now()
			return "", e.root.Chtimes(name, now, now)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	case "mv":
		info, err := e.root.Lstat(name)
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", errFile
		}
		if err = e.root.Link(name, a[1]); err != nil {
			return "", err
		}
		if err = e.root.Remove(name); err != nil {
			return "", errPartial
		}
		return "", nil
	}
	var src io.Reader
	if j.Op == "cp" {
		f, err := e.regular(name)
		if err != nil {
			return "", err
		}
		defer f.Close()
		src = f
		name = a[1]
	}
	f, err := e.root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	if src != nil {
		buf := make([]byte, 64<<10)
		for err == nil {
			if err = ctx.Err(); err != nil {
				break
			}
			var n int
			n, err = src.Read(buf)
			if n > 0 {
				if _, werr := f.Write(buf[:n]); werr != nil {
					err = werr
					break
				}
			}
			if err == io.EOF {
				err = nil
				break
			}
		}
	} else if j.Op == "tee" {
		_, err = f.WriteString(j.Input)
	}
	if f.Close() != nil || err != nil {
		return "", errPartial
	}
	return j.Input, nil
}

var errPartial = errors.New("destination created; check both paths")
