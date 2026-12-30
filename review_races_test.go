package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// All jobs here are synthesized in t.TempDir. There is no CAD or AI call.
func reviewRaceEnv(t *testing.T) {
	t.Helper()
	isolateDirs(t)
	isolateSettings(t)
	setMu.Lock()
	settings.DesktopNotify = new(bool)
	setMu.Unlock()
}

func reviewTempJob(t *testing.T, id, status string) *Job {
	t.Helper()
	j := &Job{ID: id, Status: status, Engine: "external", Direction: "zh2en", HandoffID: "test-" + id, Entries: []*Entry{{ID: 0, Src: "断路器"}}}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		activeMu.Lock()
		delete(active, id)
		delete(cancels, id)
		activeMu.Unlock()
		markedMu.Lock()
		delete(markedDeleted, id)
		markedMu.Unlock()
		clearCanceled(id)
	})
	return j
}

func readReviewTempJob(t *testing.T, id string) *Job {
	t.Helper()
	j, err := readJobFile(filepath.Join(jobDir(id), "job.json"))
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func reviewPost(mux http.Handler, url, body string) int {
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, url, strings.NewReader(body)))
	return w.Code
}

func TestReviewRaceSnapshot(t *testing.T) {
	reviewRaceEnv(t)
	id := "legacy-no-revision"
	if err := os.MkdirAll(jobDir(id), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(jobDir(id), "job.json")
	if err := atomicFile(path, []byte(`{"id":"legacy-no-revision","status":"waiting_ai"}`)); err != nil {
		t.Fatal(err)
	}
	a, b := readReviewTempJob(t, id), readReviewTempJob(t, id)
	a.Status = "waiting_finalize"
	if err := a.save(); err != nil {
		t.Fatal(err)
	}
	if err := b.save(); err == nil {
		t.Fatal("旧版无 revision 的过期副本覆盖了校对")
	}
	if got := readReviewTempJob(t, id); got.Revision != 1 || got.Status != a.Status {
		t.Fatalf("保存版本错误，revision=%d status=%q", got.Revision, got.Status)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := a.save(); err == nil {
		t.Fatal("已删除记录被过期副本重新保存")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("已删除记录被恢复：%v", err)
	}
}

func TestReviewRaceParallelJobs(t *testing.T) {
	reviewRaceEnv(t)
	src := filepath.Join(dataDir, "一次图.dwg")
	if err := os.WriteFile(src, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	const count = 16
	var jobs [count]*Job
	var errs [count]error
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range jobs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			jobs[i], errs[i] = newJob([]string{src}, dataDir, "zh2en", "external", nil)
		}(i)
	}
	close(start)
	wg.Wait()
	t.Cleanup(func() {
		activeMu.Lock()
		defer activeMu.Unlock()
		for _, j := range jobs {
			if j != nil {
				delete(active, j.ID)
			}
		}
	})
	ids := map[string]bool{}
	dirs := map[string]bool{}
	for i, j := range jobs {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if ids[j.ID] {
			t.Fatalf("并发创建重复任务号：%s", j.ID)
		}
		ids[j.ID] = true
		dirs[j.OutDir] = true
		if got := readReviewTempJob(t, j.ID); got.ID != j.ID || got.Revision != 1 {
			t.Fatal("任务未独立保存")
		}
	}
	if len(dirs) != len(ids) {
		t.Fatalf("同一个源文件并发创建了 %d 个任务，但只有 %d 个独立成果目录", len(ids), len(dirs))
	}
}

func TestReviewRaceInFlight(t *testing.T) {
	reviewRaceEnv(t)
	prev := queue
	queue = make(chan *Job, 8)
	defer func() { queue = prev }()
	mux := newServerMux()
	for _, op := range []string{"cancel", "delete", "retry", "update"} {
		for _, owner := range []string{"mcp", "desktop", "window", "mutation"} {
			t.Run(op+"-"+owner, func(t *testing.T) {
				// 已呈现“已取消”，但上一轮的退出清理仍在进行。
				status := "canceled"
				if owner == "window" {
					status = "running"
				}
				j := reviewTempJob(t, "owned-"+op+"-"+owner, status)
				var release func()
				var err error
				switch owner {
				case "mcp":
					release, err = exclusiveLock(filepath.Join(jobDir(j.ID), "mcp.lock"))
				case "desktop":
					release, err = acquireLocalTask(j.ID)
				case "mutation":
					release, err = lockJobMutation(j.ID)
				}
				if err != nil {
					t.Fatal(err)
				}
				if release != nil {
					defer release()
				}
				body := fmt.Sprintf(`{"id":%q,"revision":%d,"edits":{"0":"BREAKER"}}`, j.ID, j.Revision)
				if code := reviewPost(mux, "/api/job/"+op+"?id="+j.ID, body); code < 400 {
					t.Errorf("占用中任务 %s 被放行，HTTP %d", op, code)
				}
				if got := readReviewTempJob(t, j.ID); got.Status != j.Status || got.Revision != j.Revision {
					t.Fatal("占用中的任务已被更改")
				}
			})
		}
	}
}

func TestReviewRaceEdits(t *testing.T) {
	reviewRaceEnv(t)
	mux := newServerMux()
	for _, other := range []string{"GUI", "MCP"} {
		t.Run(other, func(t *testing.T) {
			j := reviewTempJob(t, "race-"+other, "waiting_ai")
			human := fmt.Sprintf(`{"id":%q,"revision":%d,"edits":{"0":"CIRCUIT BREAKER"}}`, j.ID, j.Revision)
			second := fmt.Sprintf(`{"id":%q,"revision":%d,"edits":{"0":"BREAKER"}}`, j.ID, j.Revision)
			ai := fmt.Sprintf(`{"jobId":%q,"items":[{"id":0,"s":"断路器","t":"BREAKER"}]}`, j.ID)
			start := make(chan struct{})
			var wg sync.WaitGroup
			var firstOK, secondOK bool
			wg.Add(2)
			go func() { defer wg.Done(); <-start; firstOK = reviewPost(mux, "/api/job/update", human) == http.StatusOK }()
			go func() {
				defer wg.Done()
				<-start
				if other == "GUI" {
					secondOK = reviewPost(mux, "/api/job/update", second) == http.StatusOK
					return
				}
				_, err := mcpCall("submit_translations", []byte(ai))
				secondOK = err == nil
			}()
			close(start)
			wg.Wait()
			if firstOK == secondOK {
				t.Fatalf("并发提交必须只接受一份，GUI=%t %s=%t", firstOK, other, secondOK)
			}
			want, origin := "CIRCUIT BREAKER", "人工"
			if secondOK {
				want = "BREAKER"
				if other == "MCP" {
					origin = "外部AI"
				}
			}
			got := readReviewTempJob(t, j.ID)
			if got.Revision != j.Revision+1 || got.Entries[0].Dst != want || got.Entries[0].Origin != origin {
				t.Fatalf("保存版本或译文不一致，revision=%d entry=%+v", got.Revision, got.Entries[0])
			}
			if code := reviewPost(mux, "/api/job/update", human); code != http.StatusConflict {
				t.Fatalf("旧页面再次提交应返回 409，实际 %d", code)
			}
		})
	}
}

func TestReviewRaceWorkerDiscardsStaleQueue(t *testing.T) {
	reviewRaceEnv(t)
	prev := queue
	queue = make(chan *Job, 3)
	defer func() { queue = prev }()
	gone := reviewTempJob(t, "queue-gone", "queued")
	old := reviewTempJob(t, "queue-old", "queued")
	newest := readReviewTempJob(t, old.ID)
	newest.Entries[0].Src = "隔离开关"
	if err := newest.save(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(jobDir(gone.ID), "job.json")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	pushQueue(gone)
	pushQueue(old)
	pushQueue(newest)
	close(queue)
	worker()
	if _, err := os.Stat(p); !os.IsNotExist(err) || gone.Status != "queued" {
		t.Fatal("已移除的任务不应启动")
	}
	if old.Status != "queued" {
		t.Fatal("旧版本队列项不应启动")
	}
	if got := readReviewTempJob(t, old.ID); got.Status != "waiting_ai" || got.Entries[0].Src != "隔离开关" || got.Revision != 3 {
		t.Fatalf("最新版本排队项未得到执行，status=%s revision=%d", got.Status, got.Revision)
	}
}

func TestReviewRaceExit(t *testing.T) {
	reviewRaceEnv(t)
	old := serverExit
	called := false
	serverExit = func() { called = true }
	defer func() { serverExit = old }()
	mux := newServerMux()
	j := reviewTempJob(t, "hidden-older-job", "running")
	p := filepath.Join(jobDir(j.ID), "job.json")
	oldTime := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(p, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 51; i++ {
		reviewTempJob(t, fmt.Sprintf("recent-%03d", i), "done")
	}
	for _, item := range listJobSummaries() {
		if item.ID == j.ID {
			t.Fatal("构造历史任务失败")
		}
	}
	if code := reviewPost(mux, "/api/exit", ""); code < 400 || called {
		t.Fatal("历史列表以外的无名运行任务仍应阻止退出")
	}
	// The same history limit must not cause a second import of an older handoff.
	if err := saveStaged(StagedState{HandoffID: j.HandoffID}); err != nil {
		t.Fatal(err)
	}
	if got := mcpInvoke(t, "create_job", map[string]string{"handoffId": j.HandoffID}); got["jobId"] != j.ID {
		t.Fatal("已接手的历史任务未被复用")
	}
	j.Status = "done"
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	release, err := exclusiveLock(filepath.Join(jobDir(j.ID), "mcp.lock"))
	if err != nil {
		t.Fatal(err)
	}
	code := reviewPost(mux, "/api/exit", "")
	release()
	if code < 400 || called {
		t.Fatal("助手写回锁未释放时不应退出")
	}
	if code := reviewPost(mux, "/api/exit", ""); code != 200 || !called {
		t.Fatal("空闲后无法退出")
	}
}

func TestReviewRaceOrphanRecovery(t *testing.T) {
	reviewRaceEnv(t)
	prev := otherInstanceAlive
	otherInstanceAlive = false
	defer func() { otherInstanceAlive = prev }()
	orphan := reviewTempJob(t, "dead-legacy-worker", "running")
	assistant := reviewTempJob(t, "live-assistant", "running")
	desktop := reviewTempJob(t, "live-worker", "running")
	release, err := exclusiveLock(filepath.Join(jobDir(assistant.ID), "mcp.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	releaseDesktop, err := acquireLocalTask(desktop.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseDesktop()
	if err := atomicFile(filepath.Join(dataDir, "mcp_alive.json"), []byte(`{"pid":0}`)); err != nil {
		t.Fatal(err)
	}
	healOrphanedFinalize()
	if got := readReviewTempJob(t, orphan.ID); got.Status != "interrupted" || got.Revision != orphan.Revision+1 {
		t.Fatal("恢复异常退出任务未安全递增版本号")
	}
	if err := orphan.save(); err == nil {
		t.Fatal("过期的旧助手副本覆盖了中断状态")
	}
	cleanStaleJobs()
	for _, j := range []*Job{assistant, desktop} {
		if got := readReviewTempJob(t, j.ID); got.Status != "running" || got.Revision != j.Revision {
			t.Fatalf("误改其他进程的运行任务 %s", j.ID)
		}
	}
}

func TestReviewRaceExitKeepsOtherInstance(t *testing.T) {
	reviewRaceEnv(t)
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	registerInstance(1, "test")
	global := filepath.Join(local, "CADTrans", "instance.json")
	other := []byte(`{"pid":-100,"mode":"serve"}`)
	if err := atomicFile(global, other); err != nil {
		t.Fatal(err)
	}
	unregisterInstance()
	if _, err := os.Stat(filepath.Join(dataDir, "instance.json")); !os.IsNotExist(err) {
		t.Fatalf("本进程登记未移除：%v", err)
	}
	if b, err := os.ReadFile(global); err != nil || string(b) != string(other) {
		t.Fatalf("其他进程登记被清除：%v", err)
	}
}

func TestReviewStatusHiddenUntilPublishCompletes(t *testing.T) {
	reviewRaceEnv(t)
	j := reviewTempJob(t, "saving-task", "waiting_finalize")
	j.Entries = []*Entry{{ID: 0, Src: "电流互感器"}}
	check := func(busy bool) {
		t.Helper()
		for _, prefix := range []string{"/api/job", "/api/job?brief=1"} {
			w := httptest.NewRecorder()
			serveJobView(w, httptest.NewRequest("GET", prefix, nil), j)
			var out struct {
				Job Job `json:"job"`
			}
			if e := json.Unmarshal(w.Body.Bytes(), &out); e != nil {
				t.Fatal(e)
			}
			if (out.Job.Status == "running") != busy || !busy && out.Job.Status != "waiting_finalize" || out.Job.Revision != j.Revision {
				t.Fatal("wrong readiness", out.Job.Status)
			}
			if (len(out.Job.Entries) > 0) != (prefix == "/api/job") {
				t.Fatal("wrong brief response")
			}
		}
	}
	activeMu.Lock()
	cancels[j.ID] = func() {}
	activeMu.Unlock()
	t.Cleanup(func() { activeMu.Lock(); delete(cancels, j.ID); activeMu.Unlock() })
	check(true)
	activeMu.Lock()
	delete(cancels, j.ID)
	activeMu.Unlock()
	check(false)
}
