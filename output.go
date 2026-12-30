package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func clearIntermediates(paths ...string) error {
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("工作文件被占用，请关闭后再试：%s (%w)", filepath.Base(path), err)
		}
	}
	return nil
}

// Never truncate an earlier result: a designer may already have edited it.
// Use exclusive create even if another worker chooses the same name.
func writeResult(want string, write func(io.Writer) error) (string, error) {
	folder, err := resultFolder(filepath.Dir(want))
	if err != nil {
		return "", err
	}
	if err := ensureFolder(folder); err != nil {
		return "", fmt.Errorf("无法使用输出目录。%w", err)
	}
	ext := filepath.Ext(want)
	for n := 1; n <= 10000; n++ {
		path := want
		if n > 1 {
			path = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(want, ext), n, ext)
		}
		out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		err = write(out)
		if err == nil {
			err = out.Sync()
		}
		if e := out.Close(); err == nil {
			err = e
		}
		if err != nil {
			_ = os.Remove(path)
			return "", err
		}
		return path, nil
	}
	return "", fmt.Errorf("同名成果过多，请另选输出目录")
}

// Published files are recorded at creation time, while their bytes are
// already flowing to disk. Never infer an older revision from filename globs.
type publishedFile struct {
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

func (j *Job) writePublished(want string, write func(io.Writer) error) (string, error) {
	h := sha256.New()
	var count int64
	name, err := writeResult(want, func(w io.Writer) error {
		return write(io.MultiWriter(w, h, byteTally{&count}))
	})
	if err != nil {
		return "", err
	}
	j.mu.Lock()
	if samePath(j.OutDir, filepath.Dir(name)) {
		stamp := publishedFile{filepath.Base(name), count, fmt.Sprintf("%x", h.Sum(nil))}
		// A user may have moved an earlier file away before regenerating.
		replaced := false
		for i, old := range j.Published {
			if old.Name == stamp.Name {
				j.Published[i] = stamp
				replaced = true
				break
			}
		}
		if !replaced {
			j.Published = append(j.Published, stamp)
		}
	}
	j.mu.Unlock()
	return name, nil
}

type byteTally struct{ n *int64 }

func (w byteTally) Write(b []byte) (int, error) { *w.n += int64(len(b)); return len(b), nil }

// Explicit "Save As" results, including a clean CAD copy after manual
// review, are personal documents and do not enter the automatic list.
func publishCopy(src, want string) (string, error) {
	return copyResult(src, want, writeResult)
}

func (j *Job) publishCopy(src, want string) (string, error) {
	return copyResult(src, want, j.writePublished)
}

func copyResult(src, want string, write func(string, func(io.Writer) error) (string, error)) (string, error) {
	f, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return write(want, func(w io.Writer) error {
		_, err := io.Copy(w, f)
		return err
	})
}
