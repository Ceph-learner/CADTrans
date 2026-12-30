package main

// 离线覆盖回写失败的退出码和状态，以及使用本地服务模拟的重试和回复解析。
// AutoCAD 实际回写由独立的 Windows 测试验证，见 docs/REQUIREMENTS.md。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// isolateSettings 在 isolateDirs 的基础上再把 settings 换成一套不依赖宿主机的值。
func isolateSettings(t *testing.T) {
	t.Helper()
	old := getSettings()
	t.Cleanup(func() {
		setMu.Lock()
		settings = old
		setMu.Unlock()
	})
	s := Settings{}
	normalizeSettings(&s, t.TempDir())
	setMu.Lock()
	settings = s
	setMu.Unlock()
}

// TestRunCLIFinalizeFailurePropagates 校验 finalizeForCLI 在回写失败时：
//   - 把 err 向上抛（runCLI 据此返回非 nil，进程退出码才为 1）
//   - 把 job 落盘为 status=error（界面/后续 AI 能看到失败，而不是"完成"）
//
// 失败注入方式：job 里的源 DWG 指向不存在的文件，
// 命中 Finalize 最开始的文件校验分支，避免真的去调 AutoCAD。
func TestRunCLIFinalizeFailurePropagates(t *testing.T) {
	isolateDirs(t)
	isolateSettings(t)

	missing := filepath.Join(t.TempDir(), "不存在的图纸.dwg")
	j := &Job{
		ID:        "cli-finalize-fail",
		Name:      "fail_case",
		Direction: "zh2en",
		Status:    "waiting_finalize",
		Stage:     "等待确认写入",
		OutDir:    t.TempDir(),
		Entries: []*Entry{
			{ID: 0, Src: "断路器", Dst: "CIRCUIT BREAKER", DstCore: "CIRCUIT BREAKER", Origin: "AI", Conf: 0.95},
		},
		Files: []*FileTask{
			{Src: missing, Name: filepath.Base(missing), Work: filepath.Join(workRoot, "cli-finalize-fail", "f1"), Status: "已提取"},
		},
	}
	if err := os.MkdirAll(jobDir(j.ID), 0755); err != nil {
		t.Fatal(err)
	}
	activeMu.Lock()
	active[j.ID] = j
	activeMu.Unlock()
	t.Cleanup(func() {
		activeMu.Lock()
		delete(active, j.ID)
		activeMu.Unlock()
	})
	if err := j.save(); err != nil {
		t.Fatal(err)
	}

	err := finalizeForCLI(t.Context(), j)
	if err == nil {
		// 核心断言：回写失败绝不能被当成成功（旧缺陷正是不检查返回值）
		t.Fatalf("finalizeForCLI 应返回错误，实际返回 nil（回写失败会被当成成功、退出码仍为 0）")
	}
	if !strings.Contains(err.Error(), "命令行回写失败") {
		t.Fatalf("错误信息应带「命令行回写失败」前缀，实际: %v", err)
	}

	j.mu.Lock()
	status, errText := j.Status, j.Err
	j.mu.Unlock()
	if status != "error" {
		t.Fatalf("job 状态应为 error，实际 %q", status)
	}
	if strings.TrimSpace(errText) == "" {
		t.Fatalf("job.Err 应记录失败原因，实际为空")
	}

	// 落盘的 job.json 也必须是 error，这样界面刷新后仍显示失败态
	onDisk, loadErr := loadJob(j.ID)
	if loadErr != nil {
		t.Fatalf("重新载入 job 失败: %v", loadErr)
	}
	if onDisk.Status != "error" || strings.TrimSpace(onDisk.Err) == "" {
		t.Fatalf("落盘的 job.json 应为 error 并带原因，实际 status=%q err=%q", onDisk.Status, onDisk.Err)
	}
}

// A batch with no drawings must not be announced as a successful delivery.
func TestRunCLIFinalizeRefusesEmptyBatch(t *testing.T) {
	isolateDirs(t)
	isolateSettings(t)
	j := &Job{
		ID:        "cli-finalize-nofile",
		Name:      "no_file_case",
		Direction: "zh2en",
		Status:    "waiting_finalize",
		Stage:     "等待确认写入",
		OutDir:    t.TempDir(),
		Entries: []*Entry{
			{ID: 0, Src: "隔离开关", Dst: "DISCONNECTOR", DstCore: "DISCONNECTOR", Origin: "AI", Conf: 0.95},
		},
	}
	if err := os.MkdirAll(jobDir(j.ID), 0755); err != nil {
		t.Fatal(err)
	}
	activeMu.Lock()
	active[j.ID] = j
	activeMu.Unlock()
	t.Cleanup(func() {
		activeMu.Lock()
		delete(active, j.ID)
		activeMu.Unlock()
	})
	if err := j.save(); err != nil {
		t.Fatal(err)
	}

	if err := finalizeForCLI(t.Context(), j); err == nil || !strings.Contains(err.Error(), "没有可生成的图纸") {
		t.Fatalf("无文件任务应明确报错: %v", err)
	}
	j.mu.Lock()
	status := j.Status
	j.mu.Unlock()
	if status != "error" || j.Report != "" {
		t.Fatalf("空任务不能产生成功报告")
	}
}

// TestAIChatMockRetryAndRescue 覆盖内置 AI 引擎的 HTTP 链路：
//   - 首次返回 429（应被重试而不是直接失败）
//   - 第二次返回带 <think> 与截断 JSON 的响应（应由 parseItems 抢救出完整条目）
//
// 这对应手工实图回归里 run 命令行 20 批全部成功的链路；真实模型质量不在单测范围内。
func TestAIChatMockRetryAndRescue(t *testing.T) {
	var calls int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			// 触发一次重试：aiClient.chat 对 429/5xx 会退避后重试
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"error":{"message":"rate limited"}}`)
			return
		}
		// 第二次：带 think 标签 + 被截断的 JSON 数组
		content := "<think>\nreasoning...\n</think>\n" +
			`[{"i":0,"t":"CIRCUIT BREAKER","c":0.95},{"i":1,"t":"DISCONNECTOR","c":0.93},{"i":2,"t":"TRUNCAT`
		body, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": content}},
			},
		})
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	}))
	defer ts.Close()

	a := newAI(Settings{BaseURL: ts.URL, Model: "mock-model", Temperature: 0.2, TimeoutMin: 1})
	items, err := a.run(t.Context(), "zh2en", false,
		[]aiItem{{I: 0, S: "断路器"}, {I: 1, S: "隔离开关"}}, nil)
	if err != nil {
		t.Fatalf("a.run 失败（重试链路未生效）: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got < 2 {
		t.Fatalf("429 应触发重试，实际只请求了 %d 次", got)
	}
	if len(items) != 2 {
		t.Fatalf("应从截断 JSON 中抢救出 2 条，实际 %d 条: %+v", len(items), items)
	}
	if items[0].T != "CIRCUIT BREAKER" || items[1].T != "DISCONNECTOR" {
		t.Fatalf("抢救结果不符: %+v", items)
	}
}
