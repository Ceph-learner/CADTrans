package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sync"
)

type historyFile struct {
	name string
	file os.FileInfo
}

// Windows file metadata and opens can dominate a large history. Up to four
// readers get disjoint ranges; small histories stay on the caller's thread.
func scanHistoryRanges(n int, scan func(lo, hi int)) {
	if n == 0 {
		return
	}
	workers := min(4, (n+63)/64)
	var wg sync.WaitGroup
	for i := 1; i < workers; i++ {
		wg.Go(func() { scan(i*n/workers, (i+1)*n/workers) })
	}
	scan(0, n/workers)
	wg.Wait()
}

// Retain directory order so equal timestamps sort as before.
func historyFiles(dir string) []historyFile {
	ds, _ := os.ReadDir(dir)
	entries := make([]historyFile, len(ds))
	scanHistoryRanges(len(ds), func(lo, hi int) {
		for i := lo; i < hi; i++ {
			d := ds[i]
			if !d.IsDir() {
				continue
			}
			st, err := os.Stat(filepath.Join(dir, d.Name(), "job.json"))
			if err == nil && st.Mode().IsRegular() {
				entries[i] = historyFile{d.Name(), st}
			}
		}
	})
	out := entries[:0]
	for _, e := range entries {
		if e.file != nil {
			out = append(out, e)
		}
	}
	return out
}

// job.json is published by atomic replacement. Compare the identity captured
// on the open file as well as its size and timestamp; another process can
// replace it within one tick of a coarse filesystem clock.
func sameHistoryVersion(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

// This buffer belongs to one scan, not the persistent summary cache. Close
// the Windows file handle before decoding so another process can publish.
type historySnapshot struct{ bytes.Buffer }

func (s *historySnapshot) read(path string) (os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	s.Reset()
	// Reserve enough for ReadFrom's EOF check without trusting an unlimited
	// file size for the initial allocation.
	s.Grow(int(min(st.Size(), 8<<20)) + bytes.MinRead)
	if _, err = s.ReadFrom(f); err != nil {
		return nil, err
	}
	if int64(s.Len()) != st.Size() {
		return nil, io.ErrUnexpectedEOF
	}
	return st, nil
}

func (s *historySnapshot) summary(path string) (summaryCacheEntry, error) {
	st, err := s.read(path)
	if err != nil {
		return summaryCacheEntry{}, err
	}
	// Decode the complete JSON, including trailing metadata and legacy field
	// orders. Zero-sized elements count objects and nulls without retaining
	// per-drawing checks, drawing text, translations or formatting details.
	var record struct {
		jobSummary
		Files   []struct{} `json:"files"`
		Entries []struct{} `json:"entries"`
	}
	if err = json.Unmarshal(s.Bytes(), &record); err != nil {
		return summaryCacheEntry{}, err
	}
	record.FileCount, record.EntryCount = len(record.Files), len(record.Entries)
	return summaryCacheEntry{file: st, summary: record.jobSummary}, nil
}

// This is a negative filter only. A complete "running" or "queued" string
// must either occur verbatim or use an escaped ASCII letter (\u006X/\u007X).
// Scan the entire file before ruling it out, including across block boundaries.
// False positives (drawing text, duplicate keys, etc.) are checked in full.
func possibleActiveHistory(path string, buf []byte) os.FileInfo {
	const running, queued = `"running"`, `"queued"`
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	carry := 0
	for {
		n, err := f.Read(buf[carry:])
		chunk := buf[:carry+n]
		if bytes.Contains(chunk, []byte(running)) || bytes.Contains(chunk, []byte(queued)) ||
			bytes.Contains(chunk, []byte(`\u006`)) || bytes.Contains(chunk, []byte(`\u007`)) {
			st, _ := f.Stat()
			return st
		}
		if err != nil || n == 0 {
			return nil
		}
		carry = copy(buf, chunk[max(0, len(chunk)-(len(running)-1)):])
	}
}

func interruptStaleHistory(id string, seen os.FileInfo) {
	path := filepath.Join(jobDir(id), "job.json")
	var snapshot historySnapshot
	st, err := snapshot.read(path)
	if err != nil || !sameHistoryVersion(seen, st) {
		return
	}
	var j Job
	if json.Unmarshal(snapshot.Bytes(), &j) != nil || j.ID != id || (j.Status != "running" && j.Status != "queued") {
		return
	}
	unlock, err := lockJobMutation(id)
	if err != nil {
		return
	}
	defer unlock()
	activeMu.Lock()
	local := active[id] != nil || cancels[id] != nil
	activeMu.Unlock()
	if local || isMarkedDeleted(id) || isFinalizing(id) {
		return
	}

	current, err := os.Stat(path)
	if err != nil || !sameHistoryVersion(st, current) || liveMCPTask(id) || localTaskActive(id) {
		return
	}
	j.savedFile = st
	j.Status, j.Stage = "interrupted", "已中断（程序重启）"
	// persist compares the revision again while holding write.lock.
	_ = j.save()
}
