package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func agentPost(h http.Handler, id, action, batch string) (int, agentFilesView, string) {
	b, _ := json.Marshal(agentFilesRequest{ID: id, Action: action, Batch: batch})
	r := httptest.NewRequest("POST", "/api/agent-files", bytes.NewReader(b))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var v agentFilesView
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	return w.Code, v, w.Body.String()
}

func agentPrepare(t *testing.T, h http.Handler, id string) agentFilesView {
	t.Helper()
	code, v, raw := agentPost(h, id, "prepare", "")
	if code != 200 || !agentTag.MatchString(v.Batch) || v.Folder == "" {
		t.Fatalf("prepare HTTP %d: %s", code, raw)
	}
	key := jobDir(id)
	t.Cleanup(func() { forgetAgentWatch(key) })
	return v
}

func agentGoodReply(v agentFilesView) string {
	return fmt.Sprintf(`{"batch":"%s","items":[{"id":3,"t":"Start⟦0⟧Stop"},{"id":0,"t":"Panel"},{"id":2,"t":"DC 220 V"}]}`, v.Batch)
}

func TestAgentFilesRoundTrip(t *testing.T) {
	j := legacyAgentFixture(t)
	j.Files = []*FileTask{{Name: "PRIVATE-FILE.dwg", Src: "PRIVATE-ORIGINAL.dwg", Out: "CUSTOMER-OUTPUT.dwg"}}
	j.Glossaries = []string{"CONFIDENTIAL.tsv"}
	j.Notes = "PRIVATE-REVIEW"
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	mux := newServerMux()
	v := agentPrepare(t, mux, j.ID)
	if v.Pending != 3 || v.Total != 4 || v.Ready || v.Updated != 0 || v.Revision != j.Revision || v.Direction != "中译英" {
		t.Fatalf("wrong view: %+v", v)
	}
	if !underPath(dataDir, v.Folder) || underPath(jobDir(j.ID), v.Folder) {
		t.Fatal("not isolated", v.Folder)
	}
	files, err := os.ReadDir(v.Folder)
	if err != nil || len(files) != 1 || files[0].Name() != agentSource {
		t.Fatal("unexpected files", files, err)
	}
	input, output := filepath.Join(v.Folder, agentSource), filepath.Join(v.Folder, agentReply)
	raw := readFixture(t, input)
	for _, want := range []string{v.Batch, "保护柜", "启动⟦0⟧停止", "直流 220 V", v.Direction} {
		if !strings.Contains(raw, want) {
			t.Error("missing", want)
		}
	}
	for _, want := range []string{v.Folder, agentSource, agentReply, v.Batch, "只访问", "不能执行", "可用本机文件工具或文本编辑器完成，不要读写 DWG、其他文件或改动设置", "不要生成图纸", "⟦0⟧"} {
		if !strings.Contains(v.Prompt, want) {
			t.Error("missing prompt", want)
		}
	}
	for _, private := range []string{j.ID, j.Name, j.OutDir, j.HandoffID, j.Notes, "不可覆盖", "Already reviewed", "PrivateFont", "PRIVATE-", "CUSTOMER-OUTPUT", "CONFIDENTIAL"} {
		if strings.Contains(v.Prompt+raw, private) {
			t.Errorf("private value exported: %q", private)
		}
	}
	c, p, _ := agentPost(mux, j.ID, "check", v.Batch)
	if c != 200 || p.Ready || p.Folder != v.Folder || p.Pending != 3 {
		t.Fatal("not waiting", p)
	}
	putFixture(t, output, "\ufeff"+agentGoodReply(v))
	left, _ := os.Stat(output)
	v2 := agentPrepare(t, mux, j.ID)
	right, _ := os.Stat(output)
	if !v2.Ready || v2.Batch != v.Batch || v2.Folder != v.Folder || !sameAgentFile(left, right) || readFixture(t, input) != raw {
		t.Fatal("prepare clobbered reply")
	}
	forgetAgentWatch(jobDir(j.ID)) // simulate a restart
	if c, ready, msg := agentPost(mux, j.ID, "check", v.Batch); c != 200 || !ready.Ready || ready.Revision != v.Revision {
		t.Fatal(msg)
	}
	opened := ""
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveAgentFilesWith(w, r, func(p string) error { opened = p; return nil })
	})
	if c, ready, msg := agentPost(fake, j.ID, "open", v.Batch); c != 200 || !ready.Ready || opened != v.Folder {
		t.Fatal("open", msg, opened)
	}
	before := readReviewTempJob(t, j.ID)
	if before.Entries[0].Dst != "" || before.Revision != j.Revision {
		t.Fatal("automatic import")
	}
	c, done, msg := agentPost(mux, j.ID, "import", v.Batch)
	if c != 200 || done.Updated != 3 || done.Pending != 0 || done.Total != 4 || done.Revision != j.Revision+1 || done.Ready {
		t.Fatal(msg)
	}
	saved := readReviewTempJob(t, j.ID)
	if saved.Status != "waiting_finalize" || saved.Entries[0].Dst != "Panel" || saved.Entries[1].Dst != "DC 220 V" || saved.Entries[2].Dst != `{\FPrivateFont;Start\PStop}` || saved.Entries[3].Dst != "Already reviewed" || saved.Entries[3].Origin != "人工" || saved.Entries[0].Origin == "人工" || saved.Files[0].Out != j.Files[0].Out || len(saved.memoryPairsLocked(false, .8)) > 0 {
		t.Fatal("wrong imported draft", saved)
	}
	if _, e := os.Stat(v.Folder); !os.IsNotExist(e) {
		t.Fatal("exchange files remain", e)
	}
	if c, _, _ := agentPost(mux, j.ID, "import", v.Batch); c != 409 {
		t.Fatal("duplicate import", c)
	}
	if c, next, _ := agentPost(mux, j.ID, "prepare", ""); c != 200 || next.Folder != "" || next.Pending != 0 || next.Prompt != "" {
		t.Fatal("re-exported completed task", next)
	}
}

func TestAgentFilesImportOnce(t *testing.T) {
	j := legacyAgentFixture(t)
	h := newServerMux()
	v := agentPrepare(t, h, j.ID)
	putFixture(t, filepath.Join(v.Folder, agentReply), agentGoodReply(v))
	var wg sync.WaitGroup
	results := make(chan int, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, _, _ := agentPost(h, j.ID, "import", v.Batch)
			results <- code
		}()
	}
	wg.Wait()
	close(results)
	n := 0
	for code := range results {
		if code == 200 {
			n++
		}
	}
	if n != 1 || readReviewTempJob(t, j.ID).Revision != v.Revision+1 {
		t.Fatalf("accepted %d replies", n)
	}
	if _, ok := agentWatches.Load(jobDir(j.ID)); ok {
		t.Fatal("watch retained after import")
	}
}

func TestAgentFilesRejectIncompleteOrDamagedReply(t *testing.T) {
	j := legacyAgentFixture(t)
	h := newServerMux()
	v := agentPrepare(t, h, j.ID)
	job := filepath.Join(jobDir(j.ID), "job.json")
	input, output := filepath.Join(v.Folder, agentSource), filepath.Join(v.Folder, agentReply)
	saved, raw, good := readFixture(t, job), readFixture(t, input), agentGoodReply(v)
	repl := func(a, b string) string { return strings.Replace(good, a, b, 1) }
	for name, text := range map[string]string{
		"empty":              "",
		"in-progress":        "{",
		"trailing":           good + "{}",
		"markdown":           "```json\n" + good + "\n```",
		"ill-formed UTF8":    repl("Panel", "P\xffnel"),
		"broken surrogate":   repl("Panel", `P\ud800nel`),
		"control":            repl("Panel", `Panel\n`),
		"blank translation":  repl("Panel", " "),
		"duplicate id":       repl(`"id":2`, `"id":0`),
		"unknown id":         repl(`"id":2`, `"id":1234`),
		"manual id":          repl(`"id":2`, `"id":4`),
		"null id":            repl(`"id":0`, `"id":null`),
		"missing id":         repl(`"id":0,`, ""),
		"duplicate key":      repl(`"id":0`, `"id":0,"id":0`),
		"case alias":         repl(`"id":0`, `"ID":0`),
		"additional command": repl(`"items":`, `"finalize":true,"items":`),
		"partial draft":      repl(`,{"id":2,"t":"DC 220 V"}`, ""),
		"wrong supply":       repl("DC 220 V", "AC 220 V"),
		"wrong voltage":      repl("DC 220 V", "DC 110 V"),
		"wrong unit":         repl("DC 220 V", "DC 220 kV"),
		"missing CAD mark":   repl("⟦0⟧", ""),
		"added CAD mark":     repl("⟦0⟧", "⟦0⟧⟦0⟧"),
	} {
		t.Run(name, func(t *testing.T) {
			putFixture(t, output, text)
			if c, p, msg := agentPost(h, j.ID, "check", v.Batch); c != 200 || p.Ready != (text != "") {
				t.Fatalf("poll must check presence only %d %s", c, msg)
			}
			if c, _, msg := agentPost(h, j.ID, "import", v.Batch); c < 400 {
				t.Fatalf("accepted invalid file %d %s", c, msg)
			}
			if readFixture(t, job) != saved || readFixture(t, input) != raw || readFixture(t, output) != text {
				t.Fatal("rejected reply changed files")
			}
		})
	}
	putFixture(t, output, good)
	if err := os.Truncate(output, maxAgentReply+1); err != nil {
		t.Fatal(err)
	}
	if c, _, _ := agentPost(h, j.ID, "import", v.Batch); c < 400 {
		t.Fatal("oversized reply accepted")
	}
	putFixture(t, output, good)
	modified := strings.Replace(raw, "保护柜", "控制柜", 1)
	putFixture(t, input, modified)
	for _, action := range []string{"import", "prepare"} {
		if c, _, _ := agentPost(h, j.ID, action, v.Batch); c < 400 {
			t.Fatal("silently accepted modified source", action)
		}
	}
	if readFixture(t, job) != saved || readFixture(t, input) != modified || readFixture(t, output) != good {
		t.Fatal("modified source clobbered")
	}
}

func TestAgentFilesRevisionIsolationAndDelete(t *testing.T) {
	j := legacyAgentFixture(t)
	h := newServerMux()
	v := agentPrepare(t, h, j.ID)
	k := reviewTempJob(t, "other-job", "waiting_finalize")
	k.Engine, k.Entries = "paste", j.Entries
	if err := k.save(); err != nil {
		t.Fatal(err)
	}
	other := agentPrepare(t, h, k.ID)
	if other.Folder == v.Folder || other.Batch == v.Batch || other.Revision != v.Revision {
		t.Fatal("different job with identical source and revision is not isolated")
	}
	putFixture(t, filepath.Join(other.Folder, agentReply), agentGoodReply(v))
	if c, _, msg := agentPost(h, k.ID, "import", other.Batch); c != 400 || !strings.Contains(msg, "译文与本次任务不匹配") {
		t.Fatal("wrong file should allow a corrected retry", c, msg)
	}
	if c, _, _ := agentPost(h, k.ID, "check", v.Batch); c != 409 {
		t.Fatal("cross-job check accepted", c)
	}

	putFixture(t, filepath.Join(v.Folder, agentReply), agentGoodReply(v))
	note := filepath.Join(v.Folder, "个人备注.txt")
	putFixture(t, note, "unrelated")
	foreign := filepath.Join(filepath.Dir(v.Folder), "CTF-"+strings.Repeat("A", 32))
	putFixture(t, filepath.Join(foreign, agentSource), "unrelated")
	putFixture(t, filepath.Join(foreign, agentReply), "unrelated")
	human := fmt.Sprintf(`{"id":%q,"revision":%d,"edits":{"0":"Human panel"}}`, j.ID, v.Revision)
	if c := reviewPost(h, "/api/job/update", human); c != 200 {
		t.Fatal("manual edit failed", c)
	}
	for _, action := range []string{"check", "import", "prepare"} {
		if c, _, _ := agentPost(h, j.ID, action, v.Batch); c != 409 {
			t.Fatal("stale operation accepted", action, c)
		}
	}
	next := agentPrepare(t, h, j.ID)
	if next.Revision != v.Revision+1 || next.Folder == v.Folder || next.Batch == v.Batch || next.Pending != 2 || next.Ready || strings.Contains(readFixture(t, filepath.Join(next.Folder, agentSource)), "保护柜") || readReviewTempJob(t, j.ID).Entries[0].Dst != "Human panel" {
		t.Fatal("manual edit lost or stale handoff reused", next)
	}
	for _, name := range []string{agentSource, agentReply} {
		if _, err := os.Stat(filepath.Join(v.Folder, name)); !os.IsNotExist(err) {
			t.Fatal("stale exchange retained", name, err)
		}
	}
	putFixture(t, filepath.Join(next.Folder, agentReply), agentGoodReply(v))
	if c := reviewPost(h, fmt.Sprintf("/api/job/delete?id=%s&revision=%d", j.ID, next.Revision), ""); c != 409 {
		t.Fatal("legacy delete did not protect pending reply", c)
	}
	confirmDiscardReply(t, h, j.ID, next.Revision)
	if _, ok := agentWatches.Load(jobDir(j.ID)); ok {
		t.Fatal("watch retained after delete")
	}
	if c, _, _ := agentPost(h, j.ID, "check", next.Batch); c != 409 {
		t.Fatal("deleted job recognized", c)
	}
	if _, err := os.Stat(next.Folder); !os.IsNotExist(err) {
		t.Fatal("deleted exchange retained", err)
	}
	for _, file := range []string{note, filepath.Join(foreign, agentSource), filepath.Join(foreign, agentReply)} {
		if readFixture(t, file) != "unrelated" {
			t.Fatal("unrelated file changed", file)
		}
	}
	if readFixture(t, filepath.Join(other.Folder, agentReply)) != agentGoodReply(v) {
		t.Fatal("different job changed")
	}
}

func TestAgentFilesWriteFailureAndRetry(t *testing.T) {
	j := legacyAgentFixture(t)
	h := newServerMux()
	v := agentPrepare(t, h, j.ID)
	path := filepath.Join(jobDir(j.ID), "job.json")
	saved := readFixture(t, path)
	output := filepath.Join(v.Folder, agentReply)
	reply := agentGoodReply(v)
	putFixture(t, output, reply)
	activeMu.Lock()
	active[j.ID] = j
	activeMu.Unlock()
	for name, acquire := range map[string]func() (func(), error){
		"already running":   func() (func(), error) { return acquireLocalTask(j.ID) },
		"second window":     func() (func(), error) { return lockJobMutation(j.ID) },
		"write unavailable": func() (func(), error) { return exclusiveLock(filepath.Join(jobDir(j.ID), "write.lock")) },
	} {
		t.Run(name, func(t *testing.T) {
			release, err := acquire()
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			if c, _, msg := agentPost(h, j.ID, "import", v.Batch); c < 400 {
				t.Fatal("accepted despite conflict", msg)
			}
			if readFixture(t, path) != saved || readFixture(t, output) != reply || j.Revision != v.Revision || j.Entries[0].Dst != "" {
				t.Fatal("disk or cached job changed before successful write")
			}
		})
	}
	// A bad response file is a recoverable user error, not a stale job.
	putFixture(t, output, strings.Replace(reply, v.Batch, "old-id", 1))
	if c, _, _ := agentPost(h, j.ID, "import", v.Batch); c != 400 {
		t.Fatal("mismatched reply", c)
	}
	putFixture(t, output, reply)
	if c, done, msg := agentPost(h, j.ID, "import", v.Batch); c != 200 || done.Updated != 3 {
		t.Fatal("retry failed", c, msg)
	}
	got, err := loadJob(j.ID)
	if err != nil || got.Revision != v.Revision+1 || got.Entries[0].Dst != "Panel" {
		t.Fatal("stale after successful publication", err)
	}
}

func TestAgentFilesOnlyFixedPaths(t *testing.T) {
	j := legacyAgentFixture(t)
	h := newServerMux()
	v := agentPrepare(t, h, j.ID)
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveAgentFilesWith(w, r, func(string) error { t.Fatal("attempted to open rejected path"); return nil })
	})
	ok := fmt.Sprintf(`{"id":%q,"batch":%q,"action":"open"}`, j.ID, v.Batch)
	for _, body := range []string{
		strings.Replace(ok, `"action"`, `"path":"../","action"`, 1),
		strings.Replace(ok, `"action"`, `"action":"prepare","action"`, 1),
		strings.Replace(ok, v.Batch, "../job.json", 1),
		strings.Replace(ok, j.ID, "..", 1),
		strings.Replace(ok, j.ID, "other/job", 1),
		strings.Replace(ok, v.Batch, "", 1),
		strings.Replace(ok, "open", "finalize", 1),
		ok + strings.Repeat(" ", 4096),
	} {
		if c := reviewPost(fake, "/api/agent-files", body); c < 400 {
			t.Fatal("accepted invalid request", body)
		}
	}
	if c := reviewPost(fake, "/api/agent-files?path=../", ok); c < 400 {
		t.Fatal("accepted custom query")
	}
	rec := httptest.NewRecorder()
	fake.ServeHTTP(rec, httptest.NewRequest("GET", "/api/agent-files", strings.NewReader(ok)))
	if rec.Code != 405 {
		t.Fatal("GET allowed", rec.Code)
	}
	if r, e := agentRoot(false, ".."); e == nil {
		r.Close()
		t.Fatal("parent path")
	}
	// Exercise an ordinary directory where a file should be, without making
	// any real link or junction or opening the system file manager.
	path := filepath.Join(v.Folder, agentReply, "private.txt")
	putFixture(t, path, "keep")
	for _, action := range []string{"prepare", "open", "check", "import"} {
		if c, _, _ := agentPost(fake, j.ID, action, v.Batch); c < 400 {
			t.Fatal("directory taken as reply", action, c)
		}
	}
	cleanupAgentFiles(j.ID)
	if readFixture(t, path) != "keep" {
		t.Fatal("recursive cleanup touched unrelated file")
	}
}

func TestAgentFilesFullVietnameseList(t *testing.T) {
	j := legacyAgentFixture(t)
	j.Target = "vi"
	j.Entries = nil
	for i := 0; i < 501; i++ {
		j.Entries = append(j.Entries, &Entry{ID: i * 2, Src: fmt.Sprintf("保护柜 %d", i)})
	}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	h := newServerMux()
	v := agentPrepare(t, h, j.ID)
	var in agentBatch
	if err := json.Unmarshal([]byte(readFixture(t, filepath.Join(v.Folder, agentSource))), &in); err != nil {
		t.Fatal(err)
	}
	if v.Pending != 501 || len(in.Items) != v.Pending || in.Items[500].ID != 1000 || in.Items[500].Text != "保护柜 500" || v.Direction != "中译越南语" || !strings.Contains(v.Prompt, v.Direction) {
		t.Fatal("truncated export", v)
	}
	var items []map[string]any
	for i, x := range in.Items {
		items = append(items, map[string]any{"id": x.ID, "t": fmt.Sprintf("Tủ bảo vệ %d", i)})
	}
	reply, _ := json.Marshal(map[string]any{"items": items, "batch": v.Batch})
	putFixture(t, filepath.Join(v.Folder, agentReply), string(reply))
	if c, done, msg := agentPost(h, j.ID, "import", v.Batch); c != 200 || done.Updated != 501 || readReviewTempJob(t, j.ID).Entries[500].Dst != "Tủ bảo vệ 500" {
		t.Fatal("failed full translation", c, msg)
	}
}

func TestAgentFilesCheckDuringImport(t *testing.T) {
	j := legacyAgentFixture(t)
	h := newServerMux()
	v := agentPrepare(t, h, j.ID)
	path := filepath.Join(v.Folder, agentReply)
	putFixture(t, path, agentGoodReply(v))
	if runtime.GOOS == "windows" {
		// Simulate an assistant saving with no sharing, without launching it.
		release, err := exclusiveLock(path)
		if err != nil {
			t.Fatal(err)
		}
		code, p, msg := agentPost(h, j.ID, "check", v.Batch)
		reopened, same, _ := agentPost(h, j.ID, "prepare", "")
		blocked, _, _ := agentPost(h, j.ID, "import", v.Batch)
		release()
		if code != 200 || p.Ready || reopened != 200 || same.Batch != v.Batch || same.Ready || blocked != 400 {
			t.Fatal("poll cannot recover from a writer", code, msg, reopened, blocked)
		}
	}
	if c, p, msg := agentPost(h, j.ID, "check", v.Batch); c != 200 || !p.Ready {
		t.Fatal("completed write not detected", c, msg)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for range 10 {
				agentPost(h, j.ID, "check", v.Batch)
			}
		}()
	}
	close(start)
	c, done, msg := agentPost(h, j.ID, "import", v.Batch)
	wg.Wait()
	if c != 200 || done.Updated != 3 {
		t.Fatal("poll interfered with import", c, msg)
	}
	if _, ok := agentWatches.Load(jobDir(j.ID)); ok {
		t.Fatal("poll restored stale watch")
	}
	if _, e := os.Stat(v.Folder); !os.IsNotExist(e) {
		t.Fatal("poll left stale exchange", e)
	}
}
