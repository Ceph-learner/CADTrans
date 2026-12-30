package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// No GUI, real data directory or AutoCAD instance is used by these tests.
func recoveryFixture(t *testing.T) (string, func()) {
	t.Helper()
	url, stop := startReviewRecovery("http://127.0.0.1:18987/?token=mock#connect")
	t.Cleanup(stop)
	key, ok := strings.CutPrefix(url, "http://127.0.0.1:18987/?token=mock#connect&reviewRecovery=")
	if !ok || key == "" {
		t.Fatal("missing desktop capability")
	}
	return key, stop
}

func recoveryJobFile(t *testing.T, id string, revision int64, status string) ([]byte, string) {
	t.Helper()
	if err := os.MkdirAll(jobDir(id), 0700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]any{"id": id, "revision": revision, "status": status, "entries": []Entry{{ID: 0, Src: "端子排", Dst: "T"}, {ID: 7, Src: "接地", Dst: "Ground"}}})
	path := filepath.Join(jobDir(id), "job.json")
	if err := atomicFile(path, data); err != nil {
		t.Fatal(err)
	}
	return data, path
}

func recoveryPost(key string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/review-recovery", strings.NewReader(body))
	req.Header.Set(recoveryHeader, key)
	req.Header.Set("X-CadTrans-Token", authToken)
	w := httptest.NewRecorder()
	withAuth(newServerMux()).ServeHTTP(w, req)
	return w
}

func recoveryCheck(t *testing.T, key string, code int, body string) map[string]any {
	t.Helper()
	w := recoveryPost(key, body)
	var result map[string]any
	if w.Code != code || json.Unmarshal(w.Body.Bytes(), &result) != nil || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("recovery response %d (want %d): %s", w.Code, code, w.Body.String())
	}
	if code != 200 && result["edits"] != nil {
		t.Fatal("disclosed review text on error")
	}
	return result
}

func TestReviewRecoveryWindowLifecycle(t *testing.T) {
	isolateDirs(t)
	original, path := recoveryJobFile(t, "entry", 4, "waiting_finalize")
	const probe = `{"action":"probe","id":"entry","revision":4}`
	const write = `{"action":"write","id":"entry","revision":4,"edits":{"0":"Terminal ⟦0⟧","7":""}}`
	recoveryCheck(t, "", 403, probe)
	key, stop := recoveryFixture(t)
	recoveryCheck(t, "fake", 403, probe)
	if recoveryCheck(t, key, 200, probe)["count"] != nil {
		t.Fatal("unexpected initial journal")
	}
	first := recoveryCheck(t, key, 200, write)["stamp"].(string)
	recoveryCheck(t, key, 409, write)
	second := recoveryCheck(t, key, 200, strings.Replace(write, `"edits"`, `"stamp":"`+first+`","edits"`, 1))["stamp"].(string)
	if first == second {
		t.Fatal("missing compare-and-swap stamp")
	}
	recoveryCheck(t, key, 409, `{"action":"discard","id":"entry","revision":4,"stamp":"`+first+`"}`)
	journal := filepath.Join(jobDir("entry"), recoveryName)
	raw, err := os.ReadFile(journal)
	if err != nil || bytes.Contains(raw, []byte(key)) || allowedPath(journal) || allowedPath(filepath.Join(jobDir("entry"), ".REVIEW-RECOVERY-123.tmp")) {
		t.Fatal("draft exposed outside desktop API")
	}
	stop()
	recoveryCheck(t, key, 403, probe)
	next, _ := recoveryFixture(t)
	recoveryCheck(t, key, 403, probe)
	found := recoveryCheck(t, next, 200, probe)
	if found["count"] != float64(2) || found["stamp"] != second || found["edits"] != nil {
		t.Fatal(found)
	}
	result := recoveryCheck(t, next, 200, `{"action":"restore","id":"entry","revision":4,"stamp":"`+second+`"}`)
	restored := result["edits"].(map[string]any)
	if restored["0"] != "Terminal ⟦0⟧" || restored["7"] != "" {
		t.Fatal("empty edit or formatting token lost")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, original) {
		t.Fatal("official review changed")
	}
	saved, _ := recoveryJobFile(t, "entry", 5, "done")
	recoveryCheck(t, next, 409, `{"action":"restore","id":"entry","revision":4,"stamp":"`+second+`"}`)
	recoveryCheck(t, next, 409, `{"action":"restore","id":"entry","revision":5,"stamp":"`+second+`"}`)
	stale := recoveryCheck(t, next, 200, `{"action":"probe","id":"entry","revision":5}`)
	if stale["revision"] != float64(4) || stale["edits"] != nil || stale["previous"].(map[string]any)["0"] != "Terminal ⟦0⟧" {
		t.Fatal(stale)
	}
	// A stale preview must not survive removal of the underlying task.
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	missing := recoveryCheck(t, next, 400, `{"action":"probe","id":"entry","revision":5}`)
	if missing["previous"] != nil {
		t.Fatal("preview leaked without a task")
	}
	if err = atomicFile(path, saved); err != nil {
		t.Fatal(err)
	}
	recoveryCheck(t, next, 200, `{"action":"discard","id":"entry","revision":4,"stamp":"`+second+`"}`)
	if _, err = os.Stat(journal); !os.IsNotExist(err) {
		t.Fatal("discarded draft remains")
	}
	after, err = os.ReadFile(path)
	if err != nil || !bytes.Equal(after, saved) {
		t.Fatal("newer official version changed")
	}
}

func TestReviewRecoveryNoPathsOrForeignEdits(t *testing.T) {
	isolateDirs(t)
	key, _ := recoveryFixture(t)
	recoveryJobFile(t, "entry", 0, "done")
	const write = `{"action":"write","id":"entry","revision":0,"edits":{"7":"T"}}`
	for _, id := range []string{"", "../entry", "..", `..\entry`, `C:\entry`, "missing", "entry:stream"} {
		quoted, _ := json.Marshal(id)
		recoveryCheck(t, key, 400, strings.Replace(write, `"entry"`, string(quoted), 1))
	}
	for _, bad := range []string{
		strings.Replace(write, `"7"`, `"5"`, 1),
		strings.Replace(write, `"revision":0,`, "", 1),
		strings.Replace(write, `"edits":`, `"path":"job.json","edits":`, 1),
		write + write,
		strings.Replace(write, "T", strings.Repeat("a", recoveryLimit), 1),
	} {
		recoveryCheck(t, key, 400, bad)
	}
	if _, err := os.Stat(filepath.Join(jobDir("entry"), recoveryName)); !os.IsNotExist(err) {
		t.Fatal("bad input created a journal")
	}
	if _, err := os.Stat(jobDir("missing")); !os.IsNotExist(err) {
		t.Fatal("missing job created")
	}
	recoveryJobFile(t, "entry", 0, "running")
	recoveryCheck(t, key, 409, write)
	recoveryJobFile(t, "entry", 0, "done")
	req := httptest.NewRequest("GET", "/api/review-recovery", nil)
	req.Header.Set(recoveryHeader, key)
	w := httptest.NewRecorder()
	serveReviewRecovery(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatal("GET should be rejected")
	}
	req = httptest.NewRequest("POST", "/api/review-recovery", strings.NewReader(write))
	req.Header.Set(recoveryHeader, key)
	w = httptest.NewRecorder()
	withAuth(newServerMux()).ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatal("missing API token")
	}
	dest := filepath.Join(jobDir("entry"), recoveryName)
	if err := os.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	recoveryCheck(t, key, 400, write)
}

func TestReviewRecoveryRefusesRedirect(t *testing.T) {
	isolateDirs(t)
	key, _ := recoveryFixture(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, jobDir("link")); err != nil {
		t.Skip("directory symlinks unavailable:", err)
	}
	if err := os.WriteFile(filepath.Join(outside, "job.json"), []byte(`{"id":"link","revision":1,"status":"done","entries":[{"id":0}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	recoveryCheck(t, key, 400, `{"action":"write","id":"link","revision":1,"edits":{"0":"x"}}`)
	if _, err := os.Stat(filepath.Join(outside, recoveryName)); !os.IsNotExist(err) {
		t.Fatal("wrote outside job")
	}
}

func TestReviewRecoveryConcurrentWrites(t *testing.T) {
	isolateDirs(t)
	key, _ := recoveryFixture(t)
	recoveryJobFile(t, "test", 0, "waiting_finalize")
	const write = `{"action":"write","id":"test","revision":0,"edits":{"0":"test"}}`
	var wg sync.WaitGroup
	codes := make(chan int, 4)
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); codes <- recoveryPost(key, write).Code }()
	}
	wg.Wait()
	close(codes)
	accepted := 0
	for code := range codes {
		if code == 200 {
			accepted++
		} else if code != 409 {
			t.Fatal(code)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted %d writes without a revision stamp", accepted)
	}
}

// Realistic review volume. Keep the benchmark local: no GUI, CAD or network.
func BenchmarkReviewRecovery5000(b *testing.B) {
	prior := dataDir
	dataDir = b.TempDir()
	defer func() { dataDir = prior }()
	_, stop := startReviewRecovery("http://127.0.0.1/")
	defer stop()
	job := &Job{ID: "recovery5000", Revision: 12, Status: "waiting_finalize"}
	for i := range 5000 {
		job.Entries = append(job.Entries, &Entry{ID: i, Src: "逆变器交流侧接线说明 10 kV", DstCore: "Inverter AC connection notes 10 kV", Dst: "Inverter AC connection notes 10 kV", Count: 3, Origin: "人工", Flags: "参数待核"})
	}
	data, err := json.Marshal(job)
	if err != nil {
		b.Fatal(err)
	}
	if err = os.MkdirAll(jobDir(job.ID), 0700); err != nil {
		b.Fatal(err)
	}
	if err = atomicFile(filepath.Join(jobDir(job.ID), "job.json"), data); err != nil {
		b.Fatal(err)
	}
	req := recoveryRequest{ID: job.ID, Revision: &job.Revision, Action: "write", Edits: map[int]string{102: "Manual edit"}}
	b.ReportAllocs()
	for b.Loop() {
		root, err := recoveryDir(req.ID)
		if err != nil {
			b.Fatal(err)
		}
		err = validateRecovery(root, req, req.Edits)
		root.Close()
		if err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(len(data)), "job-B")
}

func TestReviewRecoveryCacheRejectsReplacedFile(t *testing.T) {
	isolateDirs(t)
	key, stop := recoveryFixture(t)
	original, path := recoveryJobFile(t, "cache", 4, "waiting_finalize")
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	const write = `{"action":"write","id":"cache","revision":4,"edits":{"7":"Manual"}}`
	stamp := recoveryCheck(t, key, 200, write)["stamp"].(string)
	next := strings.Replace(write, `"edits"`, `"stamp":"`+stamp+`","edits"`, 1)
	replace := func(text []byte) {
		t.Helper()
		if len(original) != len(text) || bytes.Equal(original, text) {
			t.Fatal("invalid fixture")
		}
		if err := atomicFile(path, text); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, st.ModTime(), st.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	replace(bytes.Replace(original, []byte(`"id":7`), []byte(`"id":9`), 1))
	recoveryCheck(t, key, 400, next)
	replace(bytes.Replace(original, []byte(`"revision":4`), []byte(`"revision":5`), 1))
	recoveryCheck(t, key, 409, next)
	stop()
	if reviewWindow.rows.file != nil || len(reviewWindow.rows.valid) != 0 {
		t.Fatal("window retained old job")
	}
}

func TestReviewRecoveryDiscardRemovedJob(t *testing.T) {
	isolateDirs(t)
	key, _ := recoveryFixture(t)
	_, path := recoveryJobFile(t, "gone", 4, "waiting_finalize")
	recoveryJobFile(t, "other", 4, "waiting_finalize")
	const write = `{"action":"write","id":"gone","revision":4,"edits":{"0":"old"}}`
	stamp := recoveryCheck(t, key, 200, write)["stamp"].(string)
	recoveryCheck(t, key, 200, strings.Replace(write, `"gone"`, `"other"`, 1))
	discard := `{"action":"discard","id":"gone","revision":4,"stamp":"` + stamp + `"}`
	journal := filepath.Join(jobDir("gone"), recoveryName)
	other := filepath.Join(jobDir("other"), recoveryName)
	before, err := os.ReadFile(other)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	recoveryCheck(t, key, 400, discard)
	if _, err = os.Stat(journal); err != nil {
		t.Fatal("existing journal was removed:", err)
	}
	if err = os.Remove(journal); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(jobDir("gone")); err != nil {
		t.Fatal(err)
	}
	recoveryCheck(t, key, 200, discard)
	recoveryCheck(t, key, 400, `{"action":"probe","id":"gone","revision":4}`)
	recoveryCheck(t, key, 400, write)
	recoveryCheck(t, key, 400, strings.Replace(discard, `"gone"`, `"../gone"`, 1))
	recoveryCheck(t, key, 409, strings.Replace(discard, `"gone"`, `"other"`, 1))
	if _, err = os.Stat(jobDir("gone")); !os.IsNotExist(err) {
		t.Fatal("discard recreated a removed job")
	}
	after, err := os.ReadFile(other)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("other journal changed")
	}
	// Do not treat an unavailable user data volume as an intentional delete.
	old := dataDir
	dataDir = t.TempDir()
	defer func() { dataDir = old }()
	recoveryCheck(t, key, 400, discard)
}
