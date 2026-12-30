package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUploadAllOrNothing(t *testing.T) {
	isolateDirs(t)
	mux := newServerMux()
	send := func(truncated bool, pairs ...string) *httptest.ResponseRecorder {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		for i := 0; i < len(pairs); i += 2 {
			p, e := mw.CreateFormFile("files", pairs[i])
			if e != nil {
				t.Fatal(e)
			}
			if _, e = io.WriteString(p, pairs[i+1]); e != nil {
				t.Fatal(e)
			}
		}
		if !truncated {
			if e := mw.Close(); e != nil {
				t.Fatal(e)
			}
		}
		req := httptest.NewRequest(http.MethodPost, "/api/upload", &b)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		return res
	}
	up := filepath.Join(dataDir, "uploads")
	ok := send(false, "接线图.dwg", "line1", "接线图.dwg", "line2", "二次手册.MARKDOWN", "terms")
	var got struct {
		Paths []string `json:"paths"`
	}
	if ok.Code != 200 || json.Unmarshal(ok.Body.Bytes(), &got) != nil || len(got.Paths) != 3 || got.Paths[0] == got.Paths[1] {
		t.Fatalf("bad upload: %d %q", ok.Code, ok.Body.String())
	}
	for _, r := range []*httptest.ResponseRecorder{
		send(false, "有效.dwg", "ok", "无效.dwg", ""),
		send(false, "有效.dwg", "ok", "不支持.exe", "not a program"),
		send(true, "有效.dwg", "ok", "中断.dwg", "only part"),
		send(false),
	} {
		if r.Code != 400 || !strings.Contains(r.Body.String(), "本次文件均未导入") {
			t.Errorf("partial import: %d %s", r.Code, r.Body.String())
		}
		dirs, err := os.ReadDir(up)
		if err != nil || len(dirs) != 3 {
			t.Fatalf("rollback affected other batches or left files: %v %v", dirs, err)
		}
	}
	for i, v := range []string{"line1", "line2", "terms"} {
		if !underPath(up, got.Paths[i]) || readFixture(t, got.Paths[i]) != v {
			t.Fatal("mixed up files", got.Paths)
		}
	}
}

func TestRepeatedUploadReuse(t *testing.T) {
	root := t.TempDir()
	upload := func(pairs ...string) []string {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		for i := 0; i < len(pairs); i += 2 {
			f, err := mw.CreateFormFile("files", pairs[i])
			if err != nil {
				t.Fatal(err)
			}
			if _, err = io.WriteString(f, pairs[i+1]); err != nil {
				t.Fatal(err)
			}
		}
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}
		paths, err := saveUploads(multipart.NewReader(&b, mw.Boundary()), root)
		if err != nil || len(paths) != len(pairs)/2 {
			t.Fatal("upload", paths, err)
		}
		return paths
	}
	first := upload("原理.dwg", "AB", "原理.dwg", "AB", "术语表.txt", "word")
	again := upload("术语表.txt", "word", "原理.dwg", "AB", "原理.dwg", "AB")
	if first[0] == first[1] || first[0] != again[1] || first[1] != again[2] || first[2] != again[0] {
		t.Fatal("same-batch or repeated upload mix-up", first, again)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 3 {
		t.Fatal("unexpected retained copies", entries, err)
	}
	other := upload("原理.dwg", "XY", "副本.dwg", "AB")
	if other[0] == first[0] || other[1] == first[0] || readFixture(t, first[0]) != "AB" {
		t.Fatal("mismatched filename or bytes were reused")
	}
	putFixture(t, first[0], "CD")
	copy := upload("原理.dwg", "AB")[0]
	if copy == first[0] || readFixture(t, first[0]) != "CD" || readFixture(t, copy) != "AB" {
		t.Fatal("changed prior upload overwritten or reused")
	}
	// No reuse when a folder also contains another file (e.g. references).
	putFixture(t, filepath.Join(filepath.Dir(first[2]), "其他.txt"), "keep")
	if got := upload("术语表.txt", "word")[0]; got == first[2] {
		t.Fatal("reused a changed folder", got)
	}
}
