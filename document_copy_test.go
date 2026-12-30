package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func copyFixture(t *testing.T) (*Job, string) {
	t.Helper()
	reviewRaceEnv(t)
	j := reviewTempJob(t, "copy-fixture", "done")
	src := filepath.Join(t.TempDir(), "原图 01.DWG")
	j.OutDir = t.TempDir()
	out := filepath.Join(j.OutDir, "图 1.dwg")
	alt := filepath.Join(j.OutDir, "图 1_备用.dwg")
	checked := filepath.Join(j.OutDir, "图 1_复核方案.dwg")
	j.Report = filepath.Join(j.OutDir, "对照表.xlsx")
	j.Notes = filepath.Join(j.OutDir, "校对说明.md")
	for _, p := range []string{src, out, alt, checked, j.Report, j.Notes} {
		putFixture(t, p, "fixture\x00"+filepath.Base(p))
	}
	sum, err := hashFile(src)
	if err != nil {
		t.Fatal(err)
	}
	j.Files = []*FileTask{nil, {Src: src, SourceHash: sum, Out: out, OutFiles: []string{out, alt}}}
	j.Files[1].Checks = []SchemeCheck{{Path: checked}}
	if err = j.save(); err != nil {
		t.Fatal(err)
	}
	return j, t.TempDir()
}

func postCopy(t *testing.T, h http.Handler, id, path string, want int) map[string]any {
	t.Helper()
	b, _ := json.Marshal(copyRequest{ID: id, Path: path})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/api/save-document", bytes.NewReader(b)))
	var result map[string]any
	if w.Code != want || json.Unmarshal(w.Body.Bytes(), &result) != nil {
		t.Fatalf("got HTTP %d, want %d: %s", w.Code, want, w.Body)
	}
	return result
}

func copyFolderPicker(dir string) documentPicker {
	return func(_ context.Context, kind string) ([]string, error) {
		if kind != "folder" {
			return nil, errors.New("expected only the native folder picker")
		}
		return []string{dir}, nil
	}
}

func TestDocumentCopyAllowedAndNumbered(t *testing.T) {
	j, dir := copyFixture(t)
	f := j.Files[1]
	before := readFixture(t, filepath.Join(jobDir(j.ID), "job.json"))
	picker := new(sync.Mutex)
	h := documentCopyHandler(picker, copyFolderPicker(dir))
	paths := []string{f.Src, f.Out, f.OutFiles[1], f.Checks[0].Path, j.Report, j.Notes}
	for _, src := range paths {
		before := readFixture(t, src)
		result := postCopy(t, h, j.ID, src, 200)
		saved := filepath.Join(dir, filepath.Base(src))
		if result["path"] != saved || len(result) != 1 || readFixture(t, saved) != before || readFixture(t, src) != before {
			t.Fatal("not an exact copy", src, result)
		}
	}
	original := filepath.Join(dir, "图 1.dwg")
	putFixture(t, original, "another drawing")
	putFixture(t, filepath.Join(dir, "图 1 (2).dwg"), "previous export")
	got := postCopy(t, h, j.ID, f.Out, 200)
	if got["path"] != filepath.Join(dir, "图 1 (3).dwg") || readFixture(t, original) != "another drawing" || readFixture(t, filepath.Join(dir, "图 1 (2).dwg")) != "previous export" {
		t.Fatal("overwrote existing files", got)
	}
	got = postCopy(t, documentCopyHandler(picker, copyFolderPicker(j.OutDir)), j.ID, f.Out, 200)
	if got["path"] != filepath.Join(j.OutDir, "图 1 (2).dwg") || readFixture(t, f.Out) != "fixture\x00图 1.dwg" {
		t.Fatal("overwrote source", got)
	}
	if readFixture(t, filepath.Join(jobDir(j.ID), "job.json")) != before {
		t.Fatal("copy changed job or its revision")
	}
}

func TestDocumentCopyScopeAndBody(t *testing.T) {
	j, _ := copyFixture(t)
	f := j.Files[1]
	h := documentCopyHandler(new(sync.Mutex), func(context.Context, string) ([]string, error) {
		t.Fatal("invalid request reached picker")
		return nil, nil
	})
	other := reviewTempJob(t, "other-document", "done")
	other.Report = filepath.Join(j.OutDir, "other.xlsx")
	putFixture(t, other.Report, "sensitive")
	if err := other.save(); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dataDir, "settings.json")
	putFixture(t, cfg, "private")
	unlisted := filepath.Join(j.OutDir, "neighbor.dwg")
	putFixture(t, unlisted, "private")
	disguisedDir := filepath.Join(j.OutDir, "folder.dwg")
	if err := os.Mkdir(disguisedDir, 0700); err != nil {
		t.Fatal(err)
	}
	f.OutFiles = append(f.OutFiles, cfg, j.Notes, disguisedDir)
	for _, path := range []string{j.OutDir, unlisted, cfg, other.Report, filepath.Join(jobDir(j.ID), "job.json"), filepath.Join(j.OutDir, "report.csv")} {
		postCopy(t, h, j.ID, path, 403)
	}
	j.Notes = cfg
	j.Report = f.Src
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{cfg, disguisedDir, f.OutFiles[3]} {
		postCopy(t, h, j.ID, path, 403)
	}
	sep := string(filepath.Separator)
	for _, path := range []string{"", "relative.dwg", j.OutDir + sep + ".." + sep + filepath.Base(f.Src), f.Out + ":stream.dwg", f.Out + ".", f.Out + sep, f.Out + "\x00"} {
		postCopy(t, h, j.ID, path, 400)
	}
	postCopy(t, h, "..", f.Out, 400)
	raw, _ := json.Marshal(copyRequest{ID: j.ID, Path: f.Out})
	for _, bad := range []string{
		string(raw) + `{}`, string(raw[:len(raw)-1]) + `,"dir":"elsewhere"}`,
		string(raw[:len(raw)-1]) + `,"path":"second.dwg"}`,
		strings.Replace(string(raw), `"path"`, `"Path"`, 1),
		string(raw) + strings.Repeat(" ", 128<<10),
	} {
		if c := reviewPost(h, "/api/save-document", bad); c != 400 {
			t.Fatal("accepted extra or ambiguous input", c)
		}
	}
	if c := reviewPost(h, "/api/save-document?target=elsewhere", string(raw)); c != 400 {
		t.Fatal(c)
	}
	// Exercise the actual production registration without ever opening a picker.
	mux := newServerMux()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/save-document", nil))
	if w.Code != 405 {
		t.Fatal("write via GET", w.Code)
	}
}

func TestDocumentCopyCancelBusyAndUnavailable(t *testing.T) {
	j, dir := copyFixture(t)
	f := j.Files[1]
	picker := new(sync.Mutex)
	called := 0
	h := documentCopyHandler(picker, func(context.Context, string) ([]string, error) { called++; return nil, nil })
	picker.Lock()
	postCopy(t, h, j.ID, f.Out, 409)
	picker.Unlock()
	release, err := acquireLocalTask(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	postCopy(t, h, j.ID, f.Out, 409)
	release()
	got := postCopy(t, h, j.ID, f.Out, 200)
	if called != 1 || got["cancelled"] != true || len(got) != 1 {
		t.Fatal("cancel not respected", got, called)
	}
	for _, pick := range []documentPicker{
		copyFolderPicker(f.Out), copyFolderPicker(filepath.Join(dir, "missing")), copyFolderPicker("."),
		func(context.Context, string) ([]string, error) { return []string{dir, j.OutDir}, nil },
		func(context.Context, string) ([]string, error) { return nil, os.ErrPermission },
	} {
		postCopy(t, documentCopyHandler(picker, pick), j.ID, f.Out, 400)
	}
	// Simulate a destination that becomes unwritable. No platform ACL changes.
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = root.Close(); err != nil {
		t.Fatal(err)
	}
	src, info, err := openDocument(f.Out)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if path, err := copyIntoFolder(context.Background(), root, src, info, f.Out, ""); err == nil || path != "" {
		t.Fatal("write failure ignored")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("unexpected side effect", entries, err)
	}
}

func TestDocumentCopyChangedWhilePicking(t *testing.T) {
	for _, change := range []string{"replaced", "resaved", "new revision", "wrong source hash"} {
		t.Run(change, func(t *testing.T) {
			j, dir := copyFixture(t)
			f := j.Files[1]
			if change == "wrong source hash" {
				putFixture(t, f.Src, "unrelated replacement")
			}
			h := documentCopyHandler(new(sync.Mutex), func(context.Context, string) ([]string, error) {
				switch change {
				case "wrong source hash":
					t.Fatal("replaced original reached folder picker")
				case "replaced":
					old, err := os.Stat(f.Src)
					if err != nil {
						t.Fatal(err)
					}
					if err := atomicFile(f.Src, []byte(readFixture(t, f.Src))); err != nil {
						t.Fatal(err)
					}
					if err := os.Chtimes(f.Src, old.ModTime(), old.ModTime()); err != nil {
						t.Fatal(err)
					}
				case "resaved":
					putFixture(t, f.Src, "changed during folder selection")
				case "new revision":
					release, err := lockJobMutation(j.ID)
					if err != nil {
						t.Fatal("job remained locked while picking a folder")
					}
					defer release()
					if err = j.save(); err != nil {
						t.Fatal(err)
					}
				}
				return []string{dir}, nil
			})
			postCopy(t, h, j.ID, f.Src, 409)
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Fatal("replacement or partial copy leaked", entries, err)
			}
		})
	}
}

func TestDocumentCopyConcurrentNamesAndReadFailure(t *testing.T) {
	j, dir := copyFixture(t)
	source := j.Files[1].Out
	dst, err := documentFolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	// Simulate a stream shorter than the initial size and verify rollback.
	f, st, err := openDocument(source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Seek(1, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = copyIntoFolder(context.Background(), dst, f, st, source, ""); err == nil {
		t.Fatal("short copy reported success")
	}
	f.Close()
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatal("incomplete file retained")
	}
	// Independent services may be saving the same name to the same folder.
	// Their picker mutexes and job IDs need not be shared.
	results := make(chan string, 8)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			src, stamp, err := openDocument(source)
			if err != nil {
				t.Error(err)
				return
			}
			defer src.Close()
			file, err := copyIntoFolder(context.Background(), dst, src, stamp, source, "")
			if err != nil {
				t.Error(err)
				return
			}
			results <- file
		}()
	}
	wg.Wait()
	close(results)
	seen := map[string]bool{}
	for path := range results {
		if seen[path] || readFixture(t, path) != readFixture(t, source) {
			t.Fatal("duplicate or corrupt export", path)
		}
		seen[path] = true
	}
	if len(seen) != 8 {
		t.Fatalf("expected 8 separate copies, got %d", len(seen))
	}
}
