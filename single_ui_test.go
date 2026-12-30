package main

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSingleWorkspaceAndOldBookmark(t *testing.T) {
	pages, err := fs.Glob(webFS, "web/*.html")
	if err != nil || !slices.Equal(pages, []string{"web/index.html"}) {
		t.Fatalf("unexpected embedded pages %q, %v", pages, err)
	}
	mux := newServerMux()
	for _, path := range []string{"/", "/classic.html?token=a%2Bb&job=test", "/classic-flow.js"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		switch path {
		case "/":
			if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "classic.html") || strings.Contains(w.Body.String(), "cadtrans_ui") {
				t.Fatal("workspace page unavailable or still switches UI")
			}
		case "/classic-flow.js":
			if w.Code != http.StatusNotFound {
				t.Fatal("removed script is still served")
			}
		default:
			if w.Code != http.StatusFound || w.Header().Get("Location") != "/?job=test&token=a%2Bb" {
				t.Fatalf("old bookmark got %d, %s", w.Code, w.Header().Get("Location"))
			}
		}
	}
}

func TestTaskPanelBriefWithLogs(t *testing.T) {
	reviewRaceEnv(t)
	j := reviewTempJob(t, "progress-logs", "running")
	log := strings.Repeat("abc1", 8888)
	putFixture(t, filepath.Join(jobDir(j.ID), "job.log"), log)
	for param, limit := range map[string]int{"": 4096, "&logs=1": 32000} {
		w := httptest.NewRecorder()
		serveJobView(w, httptest.NewRequest(http.MethodGet, "/api/job?brief=1"+param, nil), j)
		var result struct {
			Job map[string]any `json:"job"`
			Log string         `json:"log"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Job["status"] != "running" || result.Log != log[len(log)-limit:] {
			t.Fatalf("bad brief response for %s, status %d, log length %d", param, w.Code, len(result.Log))
		}
		if _, found := result.Job["entries"]; found {
			t.Error("poll should omit translation entries")
		}
	}
}

func TestTaskPanelUTF8Tail(t *testing.T) {
	reviewRaceEnv(t)
	j := reviewTempJob(t, "log-tail", "running")
	putFixture(t, filepath.Join(jobDir(j.ID), "job.log"), "旧行\n绘图完成")
	for _, n := range []int64{9, 10, 11} {
		if got := j.logTail(n); got != "图完成" {
			t.Fatalf("%d bytes cut the first character: %q", n, got)
		}
	}
}

func TestTaskPanelCanLocateCheckedDrawing(t *testing.T) {
	j, _ := copyFixture(t)
	f := j.Files[1]
	for _, path := range []string{f.Src, f.OutFiles[1], f.Checks[0].Path, j.Report, j.Notes} {
		if !withinJobFiles(path) {
			t.Errorf("cannot locate %s", path)
		}
	}
	if withinJobFiles(filepath.Join(j.OutDir, "unrelated.dwg")) {
		t.Error("unrelated path recognized as a task file")
	}
}

func TestExplicitEmptyBatchGlossary(t *testing.T) {
	reviewRaceEnv(t)
	setMu.Lock()
	settings.Glossaries = []string{"default.csv"}
	setMu.Unlock()
	src := filepath.Join(t.TempDir(), "保护.dwg")
	putFixture(t, src, "test drawing")
	for _, test := range []struct{ given, want []string }{
		{nil, []string{"default.csv"}}, {[]string{}, []string{}}, {[]string{"custom.csv"}, []string{"custom.csv"}},
	} {
		j, err := newJob([]string{src}, t.TempDir(), "zh2en", "none", test.given)
		if err != nil {
			t.Fatal(err)
		}
		activeMu.Lock()
		delete(active, j.ID)
		activeMu.Unlock()
		saved := readReviewTempJob(t, j.ID)
		if !slices.Equal(saved.Glossaries, test.want) || saved.Glossaries == nil {
			t.Fatalf("saved glossaries %v, want %v", saved.Glossaries, test.want)
		}
	}
	if !slices.Equal(getSettings().Glossaries, []string{"default.csv"}) {
		t.Error("batch changed user defaults")
	}
}
