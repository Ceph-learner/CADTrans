package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// No actual installation, registry, file picker, CAD process or shell startup.
func isolateInstalledFolders(t *testing.T) string {
	t.Helper()
	isolateDirs(t)
	old := installedCache
	setMu.Lock()
	prior := settings
	settings = initialSettings()
	setMu.Unlock()
	t.Cleanup(func() {
		installedCache = old
		setMu.Lock()
		settings = prior
		setMu.Unlock()
	})
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "Profile"))
	t.Setenv("USERPROFILE", filepath.Join(root, "Profile"))
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "Local"))
	dataDir = installedDataDir()
	program := filepath.Join(root, "安装 目录")
	for _, d := range []string{program, filepath.Join(dataDir, "jobs")} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	installedCache = filepath.Join(program, "CADTrans_data")
	workRoot = filepath.Join(installedCache, "work")
	return program
}

func TestInstalledOutputUpgradeAndReset(t *testing.T) {
	program := isolateInstalledFolders(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	expected := filepath.Join(filepath.Dir(exe), "翻译输出")
	previous := filepath.Join(os.Getenv("USERPROFILE"), "Documents", "CADTrans", "翻译输出")
	custom := filepath.Join(previous, "项目 A")
	if currentOutput(previous, program) != filepath.Join(program, "翻译输出") {
		t.Fatal("exact former default was not mapped")
	}
	src := filepath.Join(dataDir, "uploads", "old", "接线图.dwg")
	putFixture(t, src, "previous upload")
	result := filepath.Join(previous, "已完成", "接线图_EN.dwg")
	putFixture(t, result, "prior reviewed drawing")
	jobPath := filepath.Join(dataDir, "jobs", "previous", "job.json")
	putJSONFixture(t, jobPath, &Job{ID: "previous", OutDir: filepath.Dir(result), Status: "done", Files: []*FileTask{{Src: src, Out: result}}})
	oldJob := readFixture(t, jobPath)
	for _, tc := range []struct{ path, want string }{{custom, custom}, {previous, expected}} {
		p := filepath.Join(dataDir, "settings.json")
		q := filepath.Join(dataDir, "staged.json")
		putJSONFixture(t, p, map[string]any{"apiKey": "SYNTHETIC-ONLY", "outputDir": tc.path})
		putJSONFixture(t, q, StagedState{OutDir: tc.path, Files: []string{src}, HandoffID: "original"})
		before, staged := readFixture(t, p), readFixture(t, q)
		if err := reloadSettings(); err != nil {
			t.Fatal(err)
		}
		got := getStaged()
		if getSettings().OutputDir != tc.want || got.OutDir != tc.want || got.HandoffID != "original" || !slices.Equal(got.Files, []string{src}) {
			t.Fatal("stored output or handoff changed", got)
		}
		if readFixture(t, p) != before || readFixture(t, q) != staged || fileExists(installedCache) {
			t.Fatal("a read created cache or rewrote user data")
		}
	}
	mux := newServerMux()
	for _, path := range []string{custom, "", "    "} {
		raw, _ := json.Marshal(map[string]string{"outputDir": path})
		out := httptest.NewRecorder()
		mux.ServeHTTP(out, httptest.NewRequest(http.MethodPost, "/api/settings", bytes.NewReader(raw)))
		var got Settings
		want := path
		if strings.TrimSpace(want) == "" {
			want = expected
		}
		if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &got) != nil || got.OutputDir != want || got.APIKey != keyPlaceholder ||
			getSettings().APIKey != "SYNTHETIC-ONLY" || strings.Contains(out.Body.String(), "SYNTHETIC-ONLY") {
			t.Fatal("settings did not return the effective, redacted directory")
		}
	}
	history, err := readJobFile(jobPath)
	if err != nil || history.Files[0].Out != result || history.Files[0].Src != src || readFixture(t, jobPath) != oldJob ||
		readFixture(t, result) != "prior reviewed drawing" || !withinJobFiles(result) {
		t.Fatal("previous drawing or history changed", err)
	}
}

func TestInstalledUploadUsesSiblingCache(t *testing.T) {
	program := isolateInstalledFolders(t)
	var content bytes.Buffer
	writer := multipart.NewWriter(&content)
	part, e := writer.CreateFormFile("files", "端子接线.dwg")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = io.WriteString(part, "sample"); e != nil {
		t.Fatal(e)
	}
	if e = writer.Close(); e != nil {
		t.Fatal(e)
	}
	req := httptest.NewRequest("POST", "/api/upload", &content)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	newServerMux().ServeHTTP(rec, req)
	var resp struct{ Paths []string }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || len(resp.Paths) != 1 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if !underPath(filepath.Join(program, "CADTrans_data", "uploads"), resp.Paths[0]) || readFixture(t, resp.Paths[0]) != "sample" ||
		fileExists(filepath.Join(dataDir, "uploads")) || !allowedPath(resp.Paths[0]) || verifyCache(installedCache) != nil {
		t.Fatal("uploaded to the wrong location", resp.Paths)
	}
	if _, err := portableSource(program); err == nil {
		t.Fatal("recognized an installation cache as a portable profile")
	}
	if _, err := portableSource(installedCache); err == nil {
		t.Fatal("direct cache path may not be imported")
	}
	for _, p := range []string{installedCache, uploadDirectory(), filepath.Join(workRoot, "future")} {
		if _, err := resultFolder(p); err == nil {
			t.Fatal("accepted an output path in the cache", p)
		}
	}
}

func TestInstalledCacheCreatedConcurrently(t *testing.T) {
	program := isolateInstalledFolders(t)
	var wg sync.WaitGroup
	for i := range 12 {
		target := []string{workRoot, uploadDirectory()}[i%2]
		wg.Go(func() {
			if e := ensureCacheFolder(target); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	if verifyCache(installedCache) != nil {
		t.Fatal("invalid cache marker or layout")
	}
	if folders, err := os.ReadDir(program); err != nil || len(folders) != 1 {
		t.Fatal("orphan cache directories", folders, err)
	}
	for _, name := range []string{"jobs", "settings.json", "assistant-choice.json", "instance.json", "memory.tsv"} {
		if fileExists(filepath.Join(installedCache, name)) {
			t.Fatal("account data moved to cache", name)
		}
	}
}

func TestInstalledCacheRefusesForeignData(t *testing.T) {
	for _, name := range []string{"settings.json", "uploads", "bad-marker", "mixed-profile", "work-file", "cache-file"} {
		t.Run(name, func(t *testing.T) {
			isolateInstalledFolders(t)
			p := filepath.Join(installedCache, name)
			switch name {
			case "bad-marker":
				p = filepath.Join(installedCache, cacheMarker)
			case "mixed-profile", "work-file":
				putFixture(t, filepath.Join(installedCache, cacheMarker), cacheSignature)
				if name == "mixed-profile" {
					p = filepath.Join(installedCache, "settings.json")
				} else {
					p = workRoot
				}
			case "cache-file":
				p = installedCache
			case "uploads":
				p = filepath.Join(installedCache, "uploads", "prior.dwg")
			}
			putFixture(t, p, "unrelated")
			if err := ensureCacheFolder(uploadDirectory()); err == nil {
				t.Fatal("foreign cache accepted")
			}
			if readFixture(t, p) != "unrelated" {
				t.Fatal("foreign data changed")
			}
		})
	}
}

func TestInstalledWorkHistoryAndSafeDelete(t *testing.T) {
	isolateInstalledFolders(t)
	const id = "historical"
	oldRoot := filepath.Join(dataDir, "work")
	saved := filepath.Join(oldRoot, id, "f1")
	original := filepath.Join(saved, "src.dwg")
	putFixture(t, original, "only surviving working copy")
	if root := workBase(id, 0, saved); root != oldRoot {
		t.Fatal("old working copy ignored")
	}
	if root := workBase(id, 1, saved); root != workRoot {
		t.Fatal("accepted a mismatched file slot")
	}
	actual, e := prepareWorkFolder(workBase(id, 0, saved), id, 1)
	if e != nil || actual != saved || readFixture(t, original) != "only surviving working copy" || fileExists(installedCache) {
		t.Fatal("did not retain account working copy", actual, e)
	}
	target, err := prepareWorkFolder(workRoot, id, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(target, "src.dwg")
	putFixture(t, want, "a different task with the same id")
	if err = removeJobWork(&Job{ID: id, Files: []*FileTask{{Work: saved}}}); err != nil || fileExists(saved) || readFixture(t, want) != "a different task with the same id" {
		t.Fatal("old job cleanup crossed into new work area", err)
	}
	putFixture(t, filepath.Join(installedCache, "settings.json"), "unexpected user file")
	if err = removeJobWork(&Job{ID: id, Files: []*FileTask{{Work: target}}}); err == nil || readFixture(t, want) != "a different task with the same id" {
		t.Fatal("cleanup ignored an ownership mismatch")
	}
}

func TestDirectoryOpenUsesOnlyKnownPaths(t *testing.T) {
	base := isolateInstalledFolders(t)
	settings.OutputDir = filepath.Join(base, "成果 目录")
	var opened []string
	handler := openDirectoryHandler(func(p string) error { opened = append(opened, p); return nil })
	post := func(method, body string) *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		handler(res, httptest.NewRequest(method, "/api/open-directory", strings.NewReader(body)))
		return res
	}
	if got := post("GET", ""); got.Code != 405 {
		t.Fatal(got.Code)
	}
	for _, body := range []string{`{}`, `{"kind":"unknown"}`, `{"kind":"work","path":"other"}`, `{"kind":"work","kind":"data"}`, `{"kind":"uploads"}{}`, `{"KIND":"cache"}`} {
		if got := post("POST", body); got.Code != 400 || len(opened) != 0 {
			t.Fatal("accepted invalid directory input", body)
		}
	}
	for kind, want := range map[string]string{"work": workRoot, "uploads": uploadDirectory(), "output": settings.OutputDir, "cache": installedCache, "data": dataDir} {
		res := post("POST", fmt.Sprintf(`{"kind":%q}`, kind))
		var got struct {
			OK   bool
			Path string
		}
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &got) != nil || !got.OK || got.Path != want || opened[len(opened)-1] != want || !fileExists(want) {
			t.Fatal(kind, res.Code, res.Body.String())
		}
	}
	settings.OutputDir = filepath.Join(base, "file")
	putFixture(t, settings.OutputDir, "do not open")
	if got := post("POST", `{"kind":"output"}`); got.Code != 400 || len(opened) != 5 {
		t.Fatal("opened a file as a directory")
	}
}

func TestScanAvoidsOwnCopies(t *testing.T) {
	program := isolateInstalledFolders(t)
	root := filepath.Dir(program)
	settings.OutputDir = filepath.Join(program, "翻译输出")
	original := filepath.Join(program, "项目图纸", "接线图.dwg")
	other := filepath.Join(root, "普通目录", "备用.DWG")
	for _, file := range []string{original, other, filepath.Join(workRoot, "abc", "f1", "src.dwg"), filepath.Join(uploadDirectory(), "obj-1", "copy.dwg"),
		filepath.Join(dataDir, "uploads", "from-previous.dwg"), filepath.Join(dataDir, "work", "old", "src.dwg"),
		filepath.Join(dataDir, "jobs", "prior", "copy.dwg"), filepath.Join(settings.OutputDir, "prior.dwg"), filepath.Join(legacyDefaultOutput(), "reviewed.dwg"),
		filepath.Join(program, "项目图纸", "接线图_EN.dwg")} {
		putFixture(t, file, "fixture")
	}
	files, e := scanDrawings(root, true, nil)
	if e != nil || len(files) != 2 || !slices.Contains(files, original) || !slices.Contains(files, other) {
		t.Fatal("recursive scan included a copy", files, e)
	}
	if files, e = scanDrawings(uploadDirectory(), true, nil); e != nil || len(files) != 0 {
		t.Fatal(files, e)
	}
	if files, e = scanDrawings(program, false, nil); e != nil || len(files) != 0 {
		t.Fatal(files, e)
	}
}

// A missing account slot is eligible for recreation, never for deleting or
// modifying an existing slot that happens to share a job ID in another root.
func TestMissingLegacyWorkCannotClaimExistingSlot(t *testing.T) {
	isolateInstalledFolders(t)
	const id = "previous-task"
	former := filepath.Join(dataDir, "work")
	saved := filepath.Join(former, id, "f1")
	if base := workBase(id, 0, saved); base != workRoot {
		t.Fatal("missing slot should normally be rebuilt beside the program")
	}
	current, err := prepareWorkFolder(workRoot, id, 1)
	if err != nil {
		t.Fatal(err)
	}
	copy := filepath.Join(current, "src.dwg")
	putFixture(t, copy, "another task")
	if base := workBase(id, 0, saved); base != former {
		t.Fatal("retry would overwrite a different slot")
	}
	for _, work := range []string{saved, "", filepath.Join(current, "unknown"), filepath.Join(former, id, "f2")} {
		if err := removeJobWork(&Job{ID: id, Files: []*FileTask{{Work: work}}}); err != nil {
			t.Fatal(err)
		}
		if readFixture(t, copy) != "another task" {
			t.Fatal("cleanup crossed roots or slots")
		}
	}
}

func TestMixedWorkCleanupRetainsOtherSlots(t *testing.T) {
	isolateInstalledFolders(t)
	const id = "partly-retried"
	old := filepath.Join(dataDir, "work", id)
	newDir, err := prepareWorkFolder(workRoot, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{old, newDir} {
		for _, name := range []string{"f1", "f2"} {
			putFixture(t, filepath.Join(d, name, "src.dwg"), "work")
		}
		putFixture(t, filepath.Join(d, "个人文件.txt"), "keep")
	}
	j := &Job{ID: id, Files: []*FileTask{{Work: filepath.Join(old, "f1")}, {Work: filepath.Join(newDir, "f2")}}}
	if err = removeJobWork(j); err != nil {
		t.Fatal(err)
	}
	for _, f := range j.Files {
		if fileExists(f.Work) {
			t.Fatal("recorded work remains", f.Work)
		}
	}
	for _, p := range []string{filepath.Join(old, "f2", "src.dwg"), filepath.Join(newDir, "f1", "src.dwg"),
		filepath.Join(old, "个人文件.txt"), filepath.Join(newDir, "个人文件.txt")} {
		if !fileExists(p) {
			t.Fatal("removed unrelated content", p)
		}
	}
}

func TestDeleteRefusesJobDocumentsInsideDisposableFolder(t *testing.T) {
	isolateInstalledFolders(t)
	const id = "legacy"
	saved := filepath.Join(dataDir, "work", id, "f1")
	result := filepath.Join(saved, "人工校对", "成果.dwg")
	original := filepath.Join(jobDir(id), "旧图.dwg")
	j := &Job{ID: id, Files: []*FileTask{{Work: saved, Src: original, Checks: []SchemeCheck{{Path: result}}}}}
	putFixture(t, result, "corrected")
	if err := removeJobWork(j); err == nil || readFixture(t, result) != "corrected" {
		t.Fatal("legacy output not protected")
	}
	j.Files[0].Checks = nil
	putFixture(t, original, "source")
	if err := removeJobWork(j); err == nil || readFixture(t, original) != "source" || readFixture(t, result) != "corrected" {
		t.Fatal("original not protected or work removed before checking")
	}
}

func TestSettingsGuardOnlyWhenChangingOutput(t *testing.T) {
	program := isolateInstalledFolders(t)
	stale := filepath.Join(dataDir, "work", "legacy")
	settingsPath := filepath.Join(dataDir, "settings.json")
	putJSONFixture(t, settingsPath, Settings{OutputDir: stale, APIKey: "SYNTHETIC-ONLY"})
	if err := reloadSettings(); err != nil {
		t.Fatal(err)
	}
	mux := newServerMux()
	if got := reviewPost(mux, "/api/settings", `{"memWarnPercent":87}`); got != 200 || getSettings().MemWarnPercent != 87 {
		t.Fatal("unrelated preference blocked by old output", got)
	}
	before := readFixture(t, settingsPath)
	for _, p := range []string{filepath.Join(dataDir, "work"), filepath.Join(dataDir, "uploads"),
		filepath.Join(dataDir, "jobs"), filepath.Join(dataDir, "agent-files"), workRoot, uploadDirectory(), installedCache} {
		dst := filepath.Join(p, "校对版")
		body, _ := json.Marshal(map[string]string{"outputDir": dst})
		if got := reviewPost(mux, "/api/settings", string(body)); got != 400 ||
			readFixture(t, settingsPath) != before || getSettings().OutputDir != stale || fileExists(dst) {
			t.Fatal("accepted managed folder or modified settings", dst, got)
		}
	}
	s := getSettings()
	for _, custom := range []string{filepath.Join(program, "自选成果"), filepath.Join(dataDir, "旧版成果")} {
		s.OutputDir = custom
		if err := saveSettings(s); err != nil || getSettings().OutputDir != custom || getSettings().APIKey != "SYNTHETIC-ONLY" {
			t.Fatal("valid location rejected or key changed", err)
		}
	}
}

func TestSaveDocumentRefusesOtherTasksWork(t *testing.T) {
	j, _ := copyFixture(t)
	folder := filepath.Join(workRoot, "another-task", "f1")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	h := documentCopyHandler(new(sync.Mutex), copyFolderPicker(folder))
	postCopy(t, h, j.ID, j.Files[1].Out, 400)
	if entries, err := os.ReadDir(folder); err != nil || len(entries) != 0 {
		t.Fatal("Save As wrote into a disposable folder", err)
	}
}
