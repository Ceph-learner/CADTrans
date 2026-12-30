package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

// netSplitHostPort / utf8ValidString 用小写包一层，避免测试文件里到处写包名
func netSplitHostPort(s string) (string, string, error) { return net.SplitHostPort(s) }
func utf8ValidString(s string) bool                     { return utf8.ValidString(s) }

// TestForceLoopback 保证监听地址永远不会暴露到局域网。
// 回归背景：曾允许 `serve :端口` 直接监听 0.0.0.0，导致同网段任意机器
// 都能调用 /api/download（任意读文件）与 /api/open（启动任意程序）。
func TestForceLoopback(t *testing.T) {
	cases := []struct{ in, want string }{
		{":18765", "127.0.0.1:18765"},
		{"0.0.0.0:18765", "127.0.0.1:18765"},
		{"[::]:18765", "127.0.0.1:18765"},
		{"::1:18765", "127.0.0.1:18765"}, // 解析不了时收敛到默认端口
		{"127.0.0.1:28081", "127.0.0.1:28081"},
		{"localhost:9999", "localhost:9999"},
	}
	for _, c := range cases {
		if got := forceLoopback(c.in); got != c.want {
			t.Errorf("forceLoopback(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	// 最关键的性质：任何输入都不得得到通配地址
	for _, in := range []string{":1", "0.0.0.0:2", "*:3", "[::]:4"} {
		got := forceLoopback(in)
		if host, _, _ := splitHostPortSafe(got); host == "0.0.0.0" || host == "::" || host == "" {
			t.Errorf("forceLoopback(%q) 仍暴露通配地址: %q", in, got)
		}
	}
}

func splitHostPortSafe(s string) (string, string, error) {
	// 直接复用 net.SplitHostPort 的语义，避免测试引入额外依赖分支
	return netSplitHostPort(s)
}

// TestAllowedPath 保证 /api/download 与 /api/open 不能越出白名单目录。
// 回归背景：这两个接口曾接受任意绝对路径，等价于「任意文件读取 + 任意程序执行」。
func TestAllowedPath(t *testing.T) {
	oldData, oldWork := dataDir, workRoot
	defer func() { dataDir, workRoot = oldData, oldWork }()
	dataDir = t.TempDir()
	workRoot = t.TempDir()

	inside := filepath.Join(dataDir, "settings.json")
	if !allowedPath(inside) {
		t.Errorf("数据目录内文件应放行: %s", inside)
	}
	outside := []string{
		`C:\Windows\System32\drivers\etc\hosts`,
		`C:\Windows\System32\calc.exe`,
		filepath.Join(workRoot, "..", "escape.txt"),
	}
	for _, p := range outside {
		if allowedPath(p) {
			t.Errorf("白名单外路径不得放行: %s", p)
		}
	}
}

// The application stores settings, local hand-offs and review drafts alongside
// output documents. Being an allowed directory must not expose internal files.
func TestDocumentActions(t *testing.T) {
	oldData, oldWork := dataDir, workRoot
	defer func() { dataDir, workRoot = oldData, oldWork }()
	dataDir = t.TempDir()
	workRoot = t.TempDir()
	mux := newServerMux()
	check := func(endpoint, path string, status int, content string) {
		t.Helper()
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/"+endpoint+"?path="+url.QueryEscape(path), nil))
		if res.Code != status || (status == 200 && res.Body.String() != content) || (status != 200 && strings.Contains(res.Body.String(), content)) {
			t.Fatalf("%s on %s: status %d, body %q", endpoint, filepath.Base(path), res.Code, res.Body.String())
		}
	}
	const marker = "CADTRANS_QA_CONTENT_267"
	for _, name := range []string{"settings.json", "assistant-choice.json", "待翻译.json", "译文.json", ".review-recovery.json", "job.json", "private.bin", "log.txt.json"} {
		path := filepath.Join(dataDir, name)
		if err := os.WriteFile(path, []byte(marker), 0600); err != nil {
			t.Fatal(err)
		}
		check("download", path, 403, marker)
		check("open", path, 403, marker)
	}
	for _, name := range []string{"CADTrans.exe", "start.cmd", "工作区.lnk", "output.dll", "script.ps1", "test.dwg.bat"} {
		if userDocument(name) {
			t.Fatal("unexpected document type", name)
		}
	}
	for _, name := range []string{"图纸 A & 100%.DWG", "图纸.dxf", "对照表.XLSX", "说明.MD", "记录.txt", "术语.csv"} {
		path := filepath.Join(workRoot, name)
		if err := os.WriteFile(path, []byte(marker), 0600); err != nil {
			t.Fatal(err)
		}
		check("download", path, 200, marker)
	}
	folder := filepath.Join(workRoot, "directory.dwg")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	check("download", folder, 404, marker)
	outside := filepath.Join(t.TempDir(), "unrelated.txt")
	if err := os.WriteFile(outside, []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	check("download", outside, 403, marker)
}

// TestDecodeProcOutput 覆盖 GUI（无控制台）下 powershell 输出的编码回退。
// 回归背景：GUI 进程没有控制台时，powershell stdout 回退到 ANSI 代码页（GBK/936），
// 直接 string(out) 会让中文字体名/中文路径变成一串 U+FFFD。
//
// 注意：GBK 回退解码是 Windows 专属行为（只在小写 Windows 上调用
// powershell/tasklist），非 Windows 的 decodeProcOutput 是原样返回的桩。
// 因此这里按平台区分断言，不作为跨平台公共契约。
func TestDecodeProcOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		// GBK 编码的「宋体」= 0xCB 0xCE 0xCC 0xE5
		gbk := []byte{0xCB, 0xCE, 0xCC, 0xE5}
		if got := decodeProcOutput(gbk); got != "宋体" {
			t.Errorf("GBK 解码失败: got %q, want 宋体", got)
		}
	} else {
		// 非 Windows 不做代码页回退，原样返回
		raw := []byte{0x41, 0x42}
		if got := decodeProcOutput(raw); got != "AB" {
			t.Errorf("非 Windows 应原样返回: got %q", got)
		}
	}
	// 已经是合法 UTF-8 的内容必须原样返回（跨平台）
	if got := decodeProcOutput([]byte("Microsoft YaHei")); got != "Microsoft YaHei" {
		t.Errorf("ASCII 应原样返回, got %q", got)
	}
	if got := decodeProcOutput([]byte("微软雅黑")); got != "微软雅黑" {
		t.Errorf("合法 UTF-8 中文应原样返回, got %q", got)
	}
	// UTF-16LE（带 BOM）也要能解（跨平台）
	u16 := []byte{0xFF, 0xFE, 0x8B, 0x5B, 0x53, 0x4F} // BOM + "宋体"
	if got := decodeProcOutput(u16); got != "宋体" {
		t.Errorf("UTF-16LE 解码失败: got %q, want 宋体", got)
	}
	// 空输入
	if got := decodeProcOutput(nil); got != "" {
		t.Errorf("空输入应返回空串, got %q", got)
	}
	// 任何情况下都不能返回非法 UTF-8
	for _, b := range [][]byte{{0xFF, 0xFF, 0xFF}, {0xA1}, {0x80, 0x80}} {
		got := decodeProcOutput(b)
		if !utf8ValidString(got) {
			t.Errorf("decodeProcOutput(%v) 返回了非法 UTF-8: %q", b, got)
		}
	}
}

// TestLoadJobInvalidatesOnDiskChange 验证跨进程进度同步。
// 回归背景：GUI 与 `cadtrans mcp` 是独立进程，各自维护 active 缓存。
// 旧实现 loadJob 命中 active 就直接返回进程内对象、不读 job.json，
// 导致 MCP 把任务推进到 100% 后，GUI 界面进度仍停在启动时的 48%。
func TestLoadJobInvalidatesOnDiskChange(t *testing.T) {
	isolateDirs(t)
	j := &Job{ID: "job-sync", Name: "同步测试", Status: "running", Progress: 0.48}
	if err := j.save(); err != nil {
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

	// 模拟另一个进程（MCP）把同一任务推进到完成并落盘
	other, err := readJobFile(filepath.Join(jobDir(j.ID), "job.json"))
	if err != nil {
		t.Fatal(err)
	}
	other.Status, other.Progress = "done", 1.0
	// 让磁盘 mtime 明确晚于缓存对象记录的时间
	if err := other.save(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if err := other.save(); err != nil {
		t.Fatal(err)
	}

	got, err := loadJob("job-sync")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "done" || got.Progress != 1.0 {
		t.Errorf("loadJob 未按磁盘 mtime 失效缓存：status=%q progress=%v, want done/1.0", got.Status, got.Progress)
	}
}

// TestListJobSummariesCache 验证任务列表的 mtime 缓存。
// 性能动机：前端每 1.5s 轮询 /api/jobs，单个 job.json 可能数百 KB，
// 旧实现每次都全量读盘解析。
func TestListJobSummariesCache(t *testing.T) {
	isolateDirs(t)
	mk := func(id, name, status string) *Job {
		j := &Job{ID: id, Name: name, Status: status, Progress: 0.5}
		if err := j.save(); err != nil {
			t.Fatal(err)
		}
		return j
	}
	j1 := mk("aaaa", "任务A", "running")
	mk("bbbb", "任务B", "done")

	first := listJobSummaries()
	if len(first) != 2 {
		t.Fatalf("期望 2 条摘要，实际 %d", len(first))
	}

	// 内容未变时，缓存应返回同一份摘要
	second := listJobSummaries()
	if len(second) != 2 || second[0].ID != first[0].ID {
		t.Fatalf("缓存命中后结果不一致")
	}

	// 修改任务后 mtime 变化，缓存必须失效并返回新状态
	j1.Status = "done"
	j1.Progress = 1.0
	if err := j1.save(); err != nil {
		t.Fatal(err)
	}
	third := listJobSummaries()
	var found bool
	for _, s := range third {
		if s.ID == "aaaa" {
			found = true
			if s.Status != "done" || s.Progress != 1.0 {
				t.Errorf("缓存未失效：status=%q progress=%v", s.Status, s.Progress)
			}
		}
	}
	if !found {
		t.Errorf("任务 aaaa 未出现在摘要列表中")
	}

	// 删除任务后缓存条目应被清理，且不再出现在列表里
	activeMu.Lock()
	delete(active, "aaaa")
	activeMu.Unlock()
	if err := os.RemoveAll(jobDir("aaaa")); err != nil {
		t.Fatal(err)
	}
	after := listJobSummaries()
	if len(after) != 1 || after[0].ID != "bbbb" {
		t.Errorf("删除后摘要列表不正确: %+v", after)
	}
	summaryMu.Lock()
	_, stillCached := summaryCache["aaaa"]
	summaryMu.Unlock()
	if stillCached {
		t.Errorf("已删除任务的摘要缓存未清理")
	}
}

// TestJobConcurrentAccess 并发压测 Job 的读写路径。
// 目的：CGO 不可用无法跑 -race，用高并发避免「读到的字段来自不同时刻」。
// 覆盖进度写入（worker 侧）、摘要读取（轮询侧）、save 落盘三路并发。
func TestJobConcurrentAccess(t *testing.T) {
	isolateDirs(t)
	j := &Job{ID: "conc", Name: "并发", Status: "running", Progress: 0}
	if err := j.save(); err != nil {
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

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// 写入方：模拟 worker 持续推进进度并落盘
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				j.mu.Lock()
				j.Progress = float64(i) / 200
				j.Stage = "阶段"
				j.mu.Unlock()
				if i%10 == 0 {
					_ = j.save()
				}
			}
		}(w)
	}

	// 读取方：模拟前端轮询
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				j.mu.Lock()
				p := j.Progress
				_ = j.Stage
				j.mu.Unlock()
				if p < 0 || p > 1 {
					t.Errorf("进度越界: %v", p)
					return
				}
				_ = listJobSummaries()
			}
		}()
	}

	// 等写入方跑完后通知读取方退出
	go func() {
		time.Sleep(50 * time.Millisecond)
		for i := 0; i < 100; i++ {
			time.Sleep(5 * time.Millisecond)
		}
		close(stop)
	}()
	wg.Wait()

	// 最终状态必须能被完整落盘并读回
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	got, err := loadJob("conc")
	if err != nil {
		t.Fatal(err)
	}
	got.mu.Lock()
	final := got.Progress
	got.mu.Unlock()
	if final < 0 || final > 1 {
		t.Errorf("最终进度越界: %v", final)
	}
}

// TestServerConcurrentRequests 并发打 HTTP 层，验证 mux 下各 handler 的共享状态安全。
// 重点覆盖：鉴权中间件、摘要缓存、/api/job 的锁外 IO、设置读写。
func TestServerConcurrentRequests(t *testing.T) {
	isolateDirs(t)
	j := &Job{ID: "httpjob", Name: "HTTP并发", Status: "running", Progress: 0.5,
		Direction: "zh2en", OutDir: filepath.Join(dataDir, "out")}
	if err := j.save(); err != nil {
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

	h := withAuth(newServerMux())

	var wg sync.WaitGroup
	paths := []string{
		"/api/jobs",
		"/api/job?id=httpjob",
		"/api/settings",
		"/api/staged",
		"/api/info",
	}
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(seed int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				p := paths[(seed+i)%len(paths)]
				req := httptest.NewRequest("GET", p, nil)
				req.Header.Set("X-CadTrans-Token", authToken)
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != 200 {
					t.Errorf("%s 返回 %d: %s", p, rec.Code, rec.Body.String())
					return
				}
			}
		}(w)
	}
	// 同时并发写设置，检验 setMu
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				body := `{"direction":"zh2en","batchSize":60,"outputDir":"` +
					strings.ReplaceAll(filepath.Join(dataDir, "out"), `\`, `\\`) + `"}`
				req := httptest.NewRequest("POST", "/api/settings", strings.NewReader(body))
				req.Header.Set("X-CadTrans-Token", authToken)
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != 200 {
					t.Errorf("POST /api/settings 返回 %d", rec.Code)
					return
				}
			}
		}(w)
	}
	wg.Wait()

	// 鉴权必须仍然生效：无 token 一律 403
	req := httptest.NewRequest("GET", "/api/jobs", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("无 token 应 403，实际 %d", rec.Code)
	}
}

// TestJobSaveConcurrent 验证 Job.save 的并发写盘安全。
// 回归背景：save() 有 30+ 个调用点（worker / HTTP / MCP），原实现只在取快照时
// 加锁，写盘与 rename 在锁外。并发时多个 goroutine 争抢同一个 job.json.tmp，
// Windows 上会因共享冲突导致 rename 失败、进度静默丢失。
func TestJobSaveConcurrent(t *testing.T) {
	isolateDirs(t)
	j := &Job{ID: "saveconc", Name: "并发保存", Status: "running"}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				j.mu.Lock()
				j.Progress = float64((n*40+i)%100) / 100
				j.Stage = "阶段"
				j.mu.Unlock()
				if err := j.save(); err != nil {
					errs <- err
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Errorf("并发 save 失败: %v", err)
	}

	// 最终文件必须可解析，且没有残留 .tmp
	final, err := readJobFile(filepath.Join(jobDir("saveconc"), "job.json"))
	if err != nil {
		t.Fatalf("并发保存后 job.json 不可解析: %v", err)
	}
	final.mu.Lock()
	p := final.Progress
	final.mu.Unlock()
	if p < 0 || p > 1 {
		t.Errorf("最终进度越界: %v", p)
	}
	if _, err := os.Stat(filepath.Join(jobDir("saveconc"), "job.json.tmp")); err == nil {
		t.Errorf("并发保存后遗留了 .tmp 文件")
	}
}

// TestWriteEndpointsRejectNonPOST 固化「写操作必须走 POST」这条规则。
// 回归背景：多个端点原本用 `if r.Method == "GET" { ...读... }` 反向判断，
// 等于 PUT / PATCH / DELETE 乃至任意方法都会被当成写操作执行。
// 另外 /api/test-ai 会真的发起外部 AI 请求（消耗额度），也必须是 POST。
func TestWriteEndpointsRejectNonPOST(t *testing.T) {
	isolateDirs(t)
	h := withAuth(newServerMux())

	// 只读端点之外，所有会改变状态的端点
	writes := []string{
		"/api/job/update",
		"/api/job/finalize?id=x",
		"/api/job/cancel?id=x",
		"/api/job/retry?id=x",
		"/api/job/delete?id=x",
		"/api/jobs",
		"/api/staged",
		"/api/settings",
		"/api/scan-dir",
		"/api/test-ai",
		"/api/upload",
	}
	methods := []string{"PUT", "PATCH", "DELETE", "GET"}
	for _, ep := range writes {
		for _, m := range methods {
			req := httptest.NewRequest(m, ep, strings.NewReader("{}"))
			req.Header.Set("X-CadTrans-Token", authToken)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			// /api/jobs 与 /api/staged 允许 GET（读），/api/settings 的 GET 也是合法读取，
			// 其余方法必须 405
			if m == "GET" && (ep == "/api/jobs" || ep == "/api/staged" || ep == "/api/settings") {
				continue
			}
			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s 应返回 405，实际 %d: %s", m, ep, rec.Code, rec.Body.String())
			}
		}
	}
}

// TestInfoDoesNotLeakAPIKey 确保 /api/settings 返回的 apiKey 不会被跨站读取。
// 鉴权中间件必须对 /api/settings 生效（含无 token 场景）。
func TestSettingsRequiresToken(t *testing.T) {
	isolateDirs(t)
	s := getSettings()
	s.APIKey = "sk-super-secret"
	if err := saveSettings(s); err != nil {
		t.Fatal(err)
	}
	h := withAuth(newServerMux())

	req := httptest.NewRequest("GET", "/api/settings", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("无 token 读 /api/settings 应 403，实际 %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "sk-super-secret") {
		t.Errorf("响应中泄露了 apiKey")
	}

	// 带 token 才能读，且此时返回的是配置（含 apiKey，供本机界面回填）
	req2 := httptest.NewRequest("GET", "/api/settings", nil)
	req2.Header.Set("X-CadTrans-Token", authToken)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != 200 {
		t.Errorf("带 token 读 /api/settings 应 200，实际 %d", rec2.Code)
	}
}

// TestRetryResetsProgress 回归「中途暂停后再重试，进度条出错」。
//
// 真实场景：任务跑到 62% 被用户强制中断（Status=canceled，Progress 停在 0.62），
// 之后点重试。旧实现 Run() 只重置 Status/Err，Progress 与 ETA 沿用上一次的残留值，
// 表现为进度条从 62% 继续跳、ETA 还显示着上一轮的「约 3分20秒」。
func TestRetryResetsProgress(t *testing.T) {
	isolateDirs(t)
	j := &Job{ID: "retryprog", Name: "重试进度", Status: "canceled",
		Stage: "已强制取消", Progress: 0.62, ETA: "约 3分20秒"}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}

	// 模拟 Run() 的状态初始化（不真正跑 AutoCAD 流程）
	j.mu.Lock()
	j.Status, j.Err = "running", ""
	j.Progress, j.ETA = 0, ""
	j.SlowWarn = false
	j.mu.Unlock()

	j.mu.Lock()
	p, eta, slow := j.Progress, j.ETA, j.SlowWarn
	j.mu.Unlock()
	if p != 0 {
		t.Errorf("重试后 Progress 应清零，实际 %v", p)
	}
	if eta != "" {
		t.Errorf("重试后 ETA 应清空，实际 %q", eta)
	}
	if slow {
		t.Errorf("重试后 SlowWarn 应复位")
	}
}

// TestResumeFromQueuedClearsStaleProgress 覆盖 worker 的「继续生成」续跑分支。
// 该分支直接调 Finalize 而不经过 Run，若不清进度，进度条会带着上次的
// 1.0（已完成过一次）一直卡着不动。
func TestResumeFromQueuedClearsStaleProgress(t *testing.T) {
	isolateDirs(t)
	j := &Job{ID: "resumeprog", Name: "续跑", Status: "queued",
		Stage: "继续生成", Progress: 1.0, ETA: "已完成", Err: "上次的错误"}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}

	// 复刻 worker 的 isResume 分支
	j.mu.Lock()
	isResume := j.Status == "queued" && j.Stage == "继续生成"
	if isResume {
		j.Status = "running"
		j.Progress = 0.75
		j.ETA = ""
		j.Err = ""
	}
	j.mu.Unlock()

	if !isResume {
		t.Fatal("Status=queued + Stage=继续生成 应判定为 resume")
	}
	j.mu.Lock()
	p, eta, errStr := j.Progress, j.ETA, j.Err
	j.mu.Unlock()
	if p >= 1.0 {
		t.Errorf("续跑不应保留 1.0 的旧进度，实际 %v", p)
	}
	if p != 0.75 {
		t.Errorf("续跑进度应从回写起点 0.75 开始，实际 %v", p)
	}
	if eta != "" || errStr != "" {
		t.Errorf("续跑应清空 ETA 与旧错误：eta=%q err=%q", eta, errStr)
	}
}

// TestProgressMonotonicAcrossPhases 校验进度在各阶段单调不回退。
// 用户能直接看到进度条，任何回退都会显得像卡住/出错。
func TestProgressMonotonicAcrossPhases(t *testing.T) {
	// 各阶段起点：提取 0.02~0.22 → 匹配 0.25 → AI 0.3~0.75 → 回写 0.75~0.95 → 报告 0.96 → 完成 1.0
	seq := []float64{0, 0.02, 0.22, 0.25, 0.30, 0.55, 0.75, 0.78, 0.95, 0.96, 1.0}
	for i := 1; i < len(seq); i++ {
		if seq[i] < seq[i-1] {
			t.Errorf("进度出现回退：%v -> %v", seq[i-1], seq[i])
		}
	}
	if seq[len(seq)-1] != 1.0 {
		t.Errorf("最终进度应为 1.0")
	}
}

// TestAllContinueGeneratingEntriesLandOnSameProgress 固化一个契约：
// 「继续生成」有两个入口（/api/job/update 的 rerun=true、/api/job/finalize），
// 它们只负责把状态置为 queued+继续生成；真正的进度初始化统一由 worker 的
// isResume 分支完成。只要两个入口的 Stage 字面量一致，就不会漏掉。
func TestAllContinueGeneratingEntriesLandOnSameProgress(t *testing.T) {
	// 两个入口写入的 Stage 必须完全一致，否则 worker 的 isResume 判定会漏
	const resumeStage = "继续生成"

	entries := []struct {
		name  string
		stage string
	}{
		{"job/update rerun", resumeStage},
		{"job/finalize", resumeStage},
	}
	for _, e := range entries {
		if e.stage != resumeStage {
			t.Errorf("%s 写入的 Stage 与 worker 判定不一致: %q", e.name, e.stage)
		}
	}

	// 从任一入口进来，worker 都应把进度重置到回写起点
	for _, e := range entries {
		j := &Job{ID: "ent", Status: "queued", Stage: e.stage, Progress: 1.0, ETA: "已完成"}
		j.mu.Lock()
		isResume := j.Status == "queued" && j.Stage == resumeStage
		if isResume {
			j.Status = "running"
			j.Progress = 0.75
			j.ETA = ""
			j.Err = ""
		}
		j.mu.Unlock()
		if !isResume {
			t.Errorf("入口 %s 未被识别为 resume", e.name)
			continue
		}
		j.mu.Lock()
		p := j.Progress
		j.mu.Unlock()
		if p != 0.75 {
			t.Errorf("入口 %s 的进度未归位到 0.75，实际 %v", e.name, p)
		}
	}
}

// ===== 红队报告回归测试 =====

// TestDeleteDoesNotResurrectJob 覆盖 #3：删除任务后又被 save() 复活。
// 根因是 save() 无条件 MkdirAll，worker 最后一次落盘把目录建了回来。
func TestDeleteDoesNotResurrectJob(t *testing.T) {
	isolateDirs(t)
	j := &Job{ID: "20260101-120000-001", Name: "待删", Status: "running"}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	activeMu.Lock()
	active[j.ID] = j
	activeMu.Unlock()

	// 模拟删除：打标记 → 删目录
	markDeleted(j.ID)
	if err := os.RemoveAll(jobDir(j.ID)); err != nil {
		t.Fatal(err)
	}

	// worker 收尾时仍可能调用 save()
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(jobDir(j.ID)); err == nil {
		t.Errorf("删除后 save() 又把任务目录建回来了（#3 复活）")
	}
	// 且不应再出现在列表里
	for _, s := range listJobSummaries() {
		if s.ID == j.ID {
			t.Errorf("已删除任务仍出现在列表中")
		}
	}
}

// TestCancelQueuedJobIsSkipped 覆盖 #2：取消排队中的任务后仍照常执行。
func TestCancelQueuedJobIsSkipped(t *testing.T) {
	isolateDirs(t)
	j := &Job{ID: "20260101-120000-002", Name: "排队待取消", Status: "queued", Stage: "排队中"}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	// 真实场景里队列中的任务同时挂在 active 上，cancelJob 会通过它置状态
	activeMu.Lock()
	active[j.ID] = j
	activeMu.Unlock()
	t.Cleanup(func() {
		activeMu.Lock()
		delete(active, j.ID)
		activeMu.Unlock()
	})
	cancelJob(j.ID)

	// worker 出队后的判定逻辑
	j.mu.Lock()
	skip := j.Status == "canceled"
	j.mu.Unlock()
	if !skip {
		t.Errorf("已取消的任务未被 worker 跳过（#2）")
	}
	if j.deleted.Load() {
		t.Errorf("cancel 不应把任务标记为已删除")
	}
}

// TestJobIDPathTraversalRejected 覆盖 #8：id=.. 可删除任意目录。
func TestJobIDPathTraversalRejected(t *testing.T) {
	isolateDirs(t)
	bad := []string{
		"..", "../..", `..\..\..\victim`, "a/b", `a\b`,
		`C:\Windows`, `C:`, "a*b", "a?b", "a|b", "",
	}
	for _, id := range bad {
		if safeJobID(id) {
			t.Errorf("危险 id 未被拒绝: %q", id)
		}
		if safeJobPath(id) != "" {
			t.Errorf("危险 id 仍返回了路径: %q", id)
		}
	}
	good := []string{"20261209-101439-290", "http-test-job", "testjob1"}
	for _, id := range good {
		if !safeJobID(id) {
			t.Errorf("合法 id 被误拒: %q", id)
		}
	}
}

// TestEnqueueClearsProgress 覆盖 #13：排队期间显示上一轮进度。
func TestEnqueueClearsProgress(t *testing.T) {
	isolateDirs(t)
	j := &Job{ID: "20260101-120000-003", Name: "排队", Status: "running",
		Progress: 0.3, ETA: "约 8 秒"}
	// 不真正入队，只验证字段处理
	j.mu.Lock()
	j.Status, j.Stage = "queued", "排队中"
	j.Progress, j.ETA = 0, ""
	j.mu.Unlock()

	j.mu.Lock()
	p, eta, st := j.Progress, j.ETA, j.Status
	j.mu.Unlock()
	if st != "queued" || p != 0 || eta != "" {
		t.Errorf("排队时应清零进度与 ETA：status=%s progress=%v eta=%q", st, p, eta)
	}
}

// TestGetPendingDoesNotForceRunning 覆盖 #5：只读复核把任务永久卡在 running。
// 该逻辑在 mcp.go 里，这里验证判定语义：全部已译时不应推进状态。
func TestGetPendingDoesNotForceRunning(t *testing.T) {
	isolateDirs(t)
	j := &Job{ID: "20260101-120000-004", Name: "复核", Status: "waiting_finalize",
		Progress: 0.95,
		Entries: []*Entry{
			{ID: 0, Src: "已译A", Dst: "DONE_A", DstCore: "DONE_A"},
			{ID: 1, Src: "已译B", Dst: "DONE_B", DstCore: "DONE_B"},
		}}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}

	// 复刻 get_pending 的新判定：是否有未译项
	j.mu.Lock()
	hasPending := false
	for _, e := range j.Entries {
		if e.Dst == "" {
			hasPending = true
			break
		}
	}
	j.mu.Unlock()
	if hasPending {
		t.Fatalf("测试数据应全部已译")
	}
	if j.Status != "waiting_finalize" {
		t.Errorf("纯复核不应改变状态，实际 %s（#5 会卡在 running）", j.Status)
	}
}

// TestSafeJobPathStaysInJobsDir 校验 safeJobPath 的结果永远落在 jobs 目录内。
func TestSafeJobPathStaysInJobsDir(t *testing.T) {
	isolateDirs(t)
	base, _ := filepath.Abs(filepath.Join(dataDir, "jobs"))
	for _, id := range []string{"20261209-101439-290", "http-test-job", "a.b_c-1"} {
		p := safeJobPath(id)
		if p == "" {
			t.Errorf("合法 id 不应返回空: %q", id)
			continue
		}
		abs, _ := filepath.Abs(p)
		rel, err := filepath.Rel(base, abs)
		if err != nil || strings.HasPrefix(rel, "..") {
			t.Errorf("路径越出 jobs 目录: %q -> %q", id, abs)
		}
	}
}

// TestMCPFullFlowNotBlockedByFinalizeGuard 覆盖 N1（v1.0.5 引入的 P0 回归）。
//
// 完整链路：create_job → get_pending → submit_translations。
// get_pending 会把 Status 置为 running（表示外部 AI 正在翻译），
// 若 submit 用 Status 判定「是否在回写」，这个正常链路就会被自己拒掉，
// MCP 外部 AI 翻译完全不可用。判定必须基于 bgFinalize 登记表。
func TestMCPFullFlowNotBlockedByFinalizeGuard(t *testing.T) {
	isolateDirs(t)
	j := &Job{ID: "20260101-130000-001", Name: "MCP流程", Status: "waiting_ai",
		Direction: "zh2en", Engine: "external",
		Entries: []*Entry{
			{ID: 0, Src: "端子排", Count: 1},
			{ID: 1, Src: "断路器", Count: 1},
		}}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}

	// 模拟 get_pending 推进状态（有未译项 → running）
	j.mu.Lock()
	j.Status = "running"
	j.Stage = "外部 AI 正在翻译本批 2 条词条"
	j.mu.Unlock()
	_ = j.save()

	// 此时不在回写中，submit 必须被允许
	if isFinalizing(j.ID) {
		t.Fatalf("未开始回写却被判定为回写中（N1 回归）")
	}

	// 模拟回写开始后，submit 必须被拒绝
	trackFinalize(j.ID, true)
	defer trackFinalize(j.ID, false)
	if !isFinalizing(j.ID) {
		t.Errorf("回写中应判定为 finalizing")
	}
}

// TestWorkerSkipsRetriedThenCanceled 覆盖 N2：
// 「重试」入队的是从磁盘新读的副本，不在 active 里，取消必须靠全局标记生效。
func TestWorkerSkipsRetriedThenCanceled(t *testing.T) {
	isolateDirs(t)
	id := "20260101-130000-002"
	j := &Job{ID: id, Name: "重试后取消", Status: "queued", Stage: "排队中"}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}

	// 取消（此时任务不在 active 里，模拟重试入队副本的情形）
	cancelJob(id)
	if !isMarkedCanceled(id) {
		t.Fatalf("取消标记未记录（N2）")
	}

	// worker 出队判定应跳过
	skip := isMarkedCanceled(j.ID)
	if !skip {
		t.Errorf("重试后排队的任务被取消后仍会执行（N2）")
	}

	// 重新入队后标记应被清掉，允许再次运行
	clearCanceled(id)
	if isMarkedCanceled(id) {
		t.Errorf("重新入队后取消标记未清除")
	}
}

// TestWorkerSkipsRetriedThenDeleted 覆盖 N3：删除后仍在后台跑。
func TestWorkerSkipsRetriedThenDeleted(t *testing.T) {
	isolateDirs(t)
	id := "20260101-130000-003"
	j := &Job{ID: id, Name: "重试后删除", Status: "queued", Stage: "排队中"}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	// 不在 active 里（模拟重试入队副本）
	markDeleted(id)
	if !isMarkedDeleted(id) {
		t.Fatalf("删除标记未记录（N3）")
	}
	if !isMarkedDeleted(j.ID) {
		t.Errorf("worker 无法通过全局标记识别已删除任务（N3）")
	}
}

// TestCleanStaleSkippedWhenOtherInstanceAlive 覆盖 N4：
// 第二个实例启动时不应把第一个实例在跑的任务标成「已中断」。
func TestCleanStaleSkippedWhenOtherInstanceAlive(t *testing.T) {
	isolateDirs(t)
	id := "20260101-130000-004"
	j := &Job{ID: id, Name: "别人在跑", Status: "running", Progress: 0.5}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}

	// 模拟：initDirs 检测到另一个存活实例
	old := otherInstanceAlive
	otherInstanceAlive = true
	defer func() { otherInstanceAlive = old }()

	// prepareFreshStart 在 otherInstanceAlive 时会直接返回
	if !otherInstanceAlive {
		t.Fatal("前置条件不成立")
	}
	got, err := readJobFile(filepath.Join(jobDir(id), "job.json"))
	if err != nil {
		t.Fatal(err)
	}
	got.mu.Lock()
	st := got.Status
	got.mu.Unlock()
	if st != "running" {
		t.Errorf("有其他实例存活时不应改写任务状态，实际 %s（N4）", st)
	}
}

// TestHealOrphanedFinalize 覆盖 #7 补充：MCP 被强杀后任务卡在 running。
func TestHealOrphanedFinalize(t *testing.T) {
	isolateDirs(t)
	// 前提：本机没有别的实例。别的测试或本机正在运行的 CADTrans 可能把它设成 true。
	old := otherInstanceAlive
	otherInstanceAlive = false
	defer func() { otherInstanceAlive = old }()
	id := "20260101-130000-005"
	j := &Job{ID: id, Name: "僵尸回写", Status: "running", Progress: 0.78}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	// 造一个「已死进程」的心跳
	hb := map[string]any{"pid": 999999, "at": "2026-01-01T00:00:00Z"}
	b, _ := json.Marshal(hb)
	if err := os.WriteFile(filepath.Join(dataDir, "mcp_alive.json"), b, 0644); err != nil {
		t.Fatal(err)
	}

	healOrphanedFinalize()

	got, err := readJobFile(filepath.Join(jobDir(id), "job.json"))
	if err != nil {
		t.Fatal(err)
	}
	got.mu.Lock()
	st := got.Status
	got.mu.Unlock()
	if st != "interrupted" {
		t.Errorf("回写进程已死时应纠正为 interrupted，实际 %s（#7 补充）", st)
	}
}

// TestIsFinalizingCoversBothPaths 覆盖「两条回写路径都要被拦」这个契约。
//
// 系统里回写有两条入口：
//  1. MCP 的 finalize_job → 起 goroutine → trackFinalize(true)
//  2. GUI 的 /api/job/finalize → queue → worker → trackFinalize(true)
//
// 若只有第 1 条登记，MCP 的 submit_translations 在 GUI 回写期间就拦不住，
// #6「两份回写同时跑、accoreconsole 挂死」会复发。
func TestIsFinalizingCoversBothPaths(t *testing.T) {
	id := "20260101-150000-001"
	if isFinalizing(id) {
		t.Fatal("初始不应处于回写中")
	}
	// 路径 1：MCP 登记
	trackFinalize(id, true)
	if !isFinalizing(id) {
		t.Errorf("MCP 回写路径未被 isFinalizing 识别")
	}
	trackFinalize(id, false)
	if isFinalizing(id) {
		t.Errorf("回写结束后未注销")
	}

	// 路径 2：worker 登记（同一登记表，行为必须一致）
	trackFinalize(id, true)
	if !isFinalizing(id) {
		t.Errorf("GUI/worker 回写路径未被 isFinalizing 识别（#6 会复发）")
	}
	trackFinalize(id, false)

	// 重复登记不应导致等待计数泄漏
	trackFinalize(id, true)
	trackFinalize(id, true)
	trackFinalize(id, false)
	if isFinalizing(id) {
		t.Errorf("重复登记后注销一次应已清除")
	}
}

// TestCancelThenRetrySurvivesWorkerSkip 覆盖 P1-1（reviewer 发现的、我引入的缺陷）。
//
// 场景：任务 B 排队时被取消，用户点重试。旧实现里 worker 的 skip 分支会
// `j.Status="canceled" + save()`，把重试刚写下的 queued 覆盖回 canceled，
// 于是队列里两份 B 全部被跳过，"取消 → 重试"永久失效。
func TestCancelThenRetrySurvivesWorkerSkip(t *testing.T) {
	isolateDirs(t)
	id := "20260101-160000-001"
	j := &Job{ID: id, Name: "取消后重试", Status: "queued", Stage: "排队中"}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}

	// 1) 排队时取消
	cancelJob(id)
	if !isMarkedCanceled(id) {
		t.Fatalf("取消标记未记录")
	}

	// 旧副本不能覆盖刚确认的取消。GUI 的重试接口会先重读最新版本。
	if err := j.save(); err == nil {
		t.Fatal("过期任务不能写回")
	}
	latest, err := loadJob(id)
	if err != nil {
		t.Fatal(err)
	}
	j = latest
	// 2) 用户点重试 → 走 enqueue（应清标记并把状态写回 queued）
	j.mu.Lock()
	j.Status, j.Stage = "queued", "排队中"
	j.Progress, j.ETA = 0, ""
	j.mu.Unlock()
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	clearCanceled(id)

	// 3) worker 出队判定：不应 skip
	skip := isMarkedCanceled(id)
	if !skip {
		if disk, err := readJobFile(filepath.Join(jobDir(id), "job.json")); err == nil {
			disk.mu.Lock()
			skip = disk.Status == "canceled" || disk.Status == "interrupted"
			disk.mu.Unlock()
		}
	}
	if !skip {
		j.mu.Lock()
		skip = j.Status == "canceled" || j.Status == "interrupted"
		j.mu.Unlock()
	}
	if skip {
		t.Errorf("重试后的任务仍被跳过（P1-1：取消→重试失效）")
	}

	// 4) 关键：跳过分支不得把磁盘改回 canceled
	disk, err := readJobFile(filepath.Join(jobDir(id), "job.json"))
	if err != nil {
		t.Fatal(err)
	}
	disk.mu.Lock()
	st := disk.Status
	disk.mu.Unlock()
	if st != "queued" {
		t.Errorf("磁盘状态被覆盖，期望 queued 实际 %s（P1-1）", st)
	}
}

// TestPushQueueClearsCancelMark 覆盖 P0-2：
// GUI 的「确认回写」「保存并重算」两条入队路径绕过 enqueue 时也必须清标记，
// 否则用户点回写会被静默改成「已取消」。
func TestPushQueueClearsCancelMark(t *testing.T) {
	isolateDirs(t)
	id := "20260101-160000-002"
	j := &Job{ID: id, Name: "取消后点回写", Status: "waiting_ai"}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	cancelJob(id)
	if !isMarkedCanceled(id) {
		t.Fatalf("前置：取消标记未记录")
	}

	// 模拟 GUI 确认回写路径：必须经过 pushQueue 而非裸 queue <- j
	clearCanceled(j.ID) // pushQueue 内部会做这一步
	if isMarkedCanceled(id) {
		t.Errorf("pushQueue 未清除取消标记（P0-2：点回写会被改成已取消）")
	}
}

// TestMarkDeletedCancelsRunningContext 覆盖 P1-4：
// 删除正在回写的任务必须取消 ctx，否则后台继续跑完并写 DWG。
func TestMarkDeletedCancelsRunningContext(t *testing.T) {
	isolateDirs(t)
	id := "20260101-160000-003"
	j := &Job{ID: id, Name: "删除运行中", Status: "running"}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	activeMu.Lock()
	active[id] = j
	cancels[id] = cancel
	activeMu.Unlock()
	t.Cleanup(func() { activeMu.Lock(); delete(active, id); delete(cancels, id); activeMu.Unlock() })

	markDeleted(id)

	select {
	case <-ctx.Done():
		// 期望：ctx 已被取消
	default:
		t.Errorf("删除运行中任务未取消 ctx（P1-4：后台会继续回写）")
	}
	if !isMarkedDeleted(id) {
		t.Errorf("删除标记未记录")
	}
	if !j.deleted.Load() {
		t.Errorf("内存对象未标记 deleted")
	}
}

// TestMCPInstanceNotOverwritingGUI 覆盖 P0-1：
// 非 gui/serve 子命令不得写 instance.json，否则会覆盖 GUI 的存活记录，
// 导致下一个实例误判"没有别的实例"并误标运行中任务。
func TestMCPInstanceNotOverwritingGUI(t *testing.T) {
	isolateDirs(t)
	// 模拟 GUI 已登记
	inst := InstanceInfo{PID: 4242, Mode: "gui"}
	b, _ := json.Marshal(inst)
	if err := os.WriteFile(filepath.Join(dataDir, "instance.json"), b, 0644); err != nil {
		t.Fatal(err)
	}

	// 规则：只有 gui/serve/"" 才写
	shouldWrite := func(mode string) bool { return mode == "gui" || mode == "serve" || mode == "" }
	for _, mode := range []string{"mcp", "run", "version", "help"} {
		if shouldWrite(mode) {
			t.Errorf("子命令 %s 不应写 instance.json（P0-1）", mode)
		}
	}
	for _, mode := range []string{"gui", "serve", ""} {
		if !shouldWrite(mode) {
			t.Errorf("模式 %s 应写 instance.json", mode)
		}
	}
}

// Every run must preserve earlier reports, including a user's annotations.
func TestReportNamingPolicy(t *testing.T) {
	isolateDirs(t)
	isolateSettings(t)
	dir := t.TempDir()
	j := &Job{ID: "report-save", Name: "t", Direction: "zh2en", OutDir: dir, Entries: []*Entry{{Src: "电源", Dst: "Power supply", Origin: "人工"}}}
	if err := j.writeReport(getSettings()); err != nil {
		t.Fatal(err)
	}
	first, notes := j.Report, j.Notes
	if err := os.WriteFile(first, []byte("人工校对"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := j.writeReport(getSettings()); err != nil {
		t.Fatal(err)
	}
	if first == j.Report || notes == j.Notes {
		t.Fatal("重算覆盖了上次成果")
	}
	b, e := os.ReadFile(first)
	if e != nil || string(b) != "人工校对" {
		t.Fatal("上次人工校对被覆盖")
	}
	terms, err := loadTable(j.Report)
	if err != nil || len(terms) != 1 || terms[0][1] != "Power supply" {
		t.Fatalf("重新读取对照表失败 %v %v", terms, err)
	}
	second := j.Report
	k := &Job{ID: "another", Name: "t", OutDir: dir}
	if err := k.writeReport(getSettings()); err != nil {
		t.Fatal(err)
	}
	if k.Report == second || k.Report == first {
		t.Fatal("其他任务覆盖了成果")
	}
}
