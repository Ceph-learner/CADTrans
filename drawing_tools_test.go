package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecentDrawingTools(t *testing.T) {
	isolateDirs(t)
	now := time.Unix(1717000000, 0)
	folder := filepath.Join(t.TempDir(), "中文 临时")
	res := func(name string) string { return filepath.Join(folder, name) }
	save := func(j *Job, age int) {
		t.Helper()
		b, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		file := historyFixture(t, j.ID, string(b))
		stamp := now.Add(-time.Duration(age) * time.Minute)
		if err = os.Chtimes(file, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	for k := 1; k <= recentJobLimit; k++ {
		save(&Job{ID: fmt.Sprintf("recent-%03d", k), Files: []*FileTask{{Src: res(fmt.Sprintf("old-%03d.dwg", k))}}}, k)
	}
	// An older job has just been edited again. The modified order, not the
	// creation number, is what the history menu actually shows.
	j := &Job{ID: "early-drawing", Name: "低压二次", Entries: []*Entry{
		nil, {Src: "图号", DstCore: "Drawing No."}, {Src: "断路器", DstCore: "Circuit breaker", Count: 6, Flags: "待复核"},
		{Src: "断路器", DstCore: "Duplicate"}, {Src: "隔离开关", DstCore: "Disconnector", Count: 3},
		{Src: "2026年8月2日", DstCore: "2026-08-02"}, {Src: "1:100"},
	}, Files: []*FileTask{nil, {Src: res("原图.dwg"), Out: res("成果.dwg"), OutFiles: []string{res("备用.dwg")}, Checks: []SchemeCheck{{Path: res("复核.dwg")}}}}, Report: res("报表.xlsx"), Notes: res("说明.md"), OutDir: res("自选")}
	save(j, 0)
	if h := listJobSummaries(); len(h) != recentJobLimit || h[0].ID != j.ID {
		t.Fatal("history order")
	}
	mux := newServerMux()
	for _, q := range []string{"", "?id=" + j.ID} {
		r := httptest.NewRecorder()
		mux.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/api/drawing-keywords"+q, nil))
		var page struct {
			JobID string
			Total int
			Items []struct {
				Index, Count    int
				Src, Dst, Flags string
			}
		}
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &page) != nil || page.JobID != j.ID || page.Total != 2 || len(page.Items) != 2 {
			t.Fatalf("bad snapshot %s", r.Body.String())
		}
		a, b := page.Items[0], page.Items[1]
		if a.Index != 1 || a.Count != 6 || a.Src != "断路器" || a.Dst != "Circuit breaker" || a.Flags != "待复核" || b.Index != 2 || b.Src != "隔离开关" {
			t.Fatalf("changed menu: %+v", page.Items)
		}
	}
	for _, p := range []string{"原图.dwg", "成果.dwg", "备用.dwg", "复核.dwg", "报表.xlsx", "说明.md", "自选", "old-049.dwg"} {
		if !withinJobFiles(res(p)) {
			t.Errorf("missing reference %q", p)
		}
	}
	for _, p := range []string{folder, res("另一个.dwg"), res("old-050.dwg"), res("自选/新文件.dwg")} {
		if withinJobFiles(p) {
			t.Errorf("unreferenced %s", p)
		}
	}
}

func TestActiveDrawingReloadAfterAtomicSave(t *testing.T) {
	isolateDirs(t)
	j := &Job{ID: "active-atomic-save", Name: "一号", Status: "waiting_finalize", Entries: []*Entry{{ID: 0, Src: "开关", Dst: "Switch A"}}}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	activeMu.Lock()
	active[j.ID] = j
	activeMu.Unlock()
	t.Cleanup(func() { activeMu.Lock(); delete(active, j.ID); activeMu.Unlock() })
	p := filepath.Join(jobDir(j.ID), "job.json")
	first, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if same, err := loadJob(j.ID); err != nil || same != j {
		t.Fatal("should keep live task during normal polling")
	}
	next, err := readJobFile(p)
	if err != nil {
		t.Fatal(err)
	}
	next.Name = "二号"
	next.Entries[0].Dst = "Switch B"
	if err = next.save(); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(p, first.ModTime(), first.ModTime()); err != nil {
		t.Fatal(err)
	}
	second, err := os.Stat(p)
	if err != nil || first.Size() != second.Size() || !first.ModTime().Equal(second.ModTime()) {
		t.Fatal("expected same timestamp and size")
	}
	got, err := loadJob(j.ID)
	if err != nil || got.Revision != next.Revision || got.Name != "二号" || got.Entries[0].Dst != "Switch B" {
		t.Fatal("old cached text was returned after the other process saved")
	}
}

func TestPanelSurface(t *testing.T) {
	mux := newServerMux()
	const path = "/_panel?id=0123456789abcdef"
	r := httptest.NewRecorder()
	mux.ServeHTTP(r, httptest.NewRequest(http.MethodGet, path, nil))
	html := strings.ToLower(r.Body.String())
	if r.Code != 200 || r.Header().Get("Referrer-Policy") != "no-referrer" || r.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(r.Header().Get("Content-Security-Policy"), "default-src 'none'") ||
		!strings.Contains(html, "<body></body>") || strings.Contains(html, "<script") || strings.Contains(html, "token") {
		t.Fatal("child should be an empty, script-free, uncached document")
	}
	post := httptest.NewRecorder()
	mux.ServeHTTP(post, httptest.NewRequest(http.MethodPost, path, nil))
	if post.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status %d", post.Code)
	}
}
