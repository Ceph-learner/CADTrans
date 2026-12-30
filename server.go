package main

import (
	"context"
	crand "crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Embed only audited assets. Browser test profiles must never ship.
//
//go:embed web/assistants.js web/assistant-config.js web/assistant-search.js web/paste.js
//go:embed web/index.html web/flow.js web/review-shelf.js web/review-navigation.js
//go:embed web/history.js web/history.css
//go:embed web/task-tools.js web/task-tools.css web/appearance.js web/appearance.css
//go:embed web/desktop.js web/desktop.css web/assistant-picker.css web/review-recovery.js
//go:embed web/panels.css web/panels.js web/floating.js web/floating.css web/responsive.css
//go:embed web/workflow.js web/guide.js web/refine.css web/slots.css
//go:embed web/favicon.ico web/icon.png web/fonts/OpenMono-Bold.woff web/fonts/OpenMono-Medium.woff
//go:embed web/fonts/OpenMono-Regular.woff web/fonts/OpenMono-OFL.txt web/third-party-notices.txt
var webFS embed.FS

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	writeJSON(w, 400, map[string]string{"error": err.Error()})
}

// 状态写接口统一强制 POST，避免链接预取/浏览器直开 GET 误触发任务状态变更
func requirePOST(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "该接口仅支持 POST 请求"})
		return false
	}
	return true
}

func newServerMux() *http.ServeMux {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(webFS, "web")
	fsHandler := http.FileServer(http.FS(sub))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
		// An old bookmark can follow the new UI without carrying another
		// embedded page or forwarding the access token to a different host.
		if r.URL.Path == "/classic.html" {
			location := "/"
			if q := r.URL.Query().Encode(); q != "" {
				location += "?" + q
			}
			http.Redirect(w, r, location, http.StatusFound)
			return
		}
		fsHandler.ServeHTTP(w, r)
	})

	// A script-free, same-origin surface for the *existing* panel subtree.
	// It receives neither credentials nor a second application boot.
	mux.HandleFunc("/_panel", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self' 'unsafe-inline'; font-src 'self'; img-src 'self' data: blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		_, _ = io.WriteString(w, `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>CADTrans</title></head><body></body></html>`)
	})

	mux.HandleFunc("/api/assistant-choice", serveAssistantChoice)
	mux.HandleFunc("/api/open-directory", openDirectoryHandler(openPath))
	mux.HandleFunc("/api/info", func(w http.ResponseWriter, r *http.Request) {
		exe, _ := os.Executable()
		mem := getMemoryGlossaryCached()
		_, errWp := os.Stat(filepath.Join(dataDir, "wallpaper.img"))
		// 外部 AI (MCP) 接入状态：由 MCP 进程 initialize 时写入，进程退出自动清除
		mcpClient, mcpExe := liveMCPClient()
		var aiStale map[string]string
		if b, err := os.ReadFile(filepath.Join(dataDir, "ai_stale.json")); err == nil {
			if mcpExe != "" && strings.EqualFold(filepath.Clean(mcpExe), filepath.Clean(exe)) {
				_ = os.Remove(filepath.Join(dataDir, "ai_stale.json"))
			} else {
				_ = json.Unmarshal(b, &aiStale)
			}
		}
		visible := publicSettings()
		writeJSON(w, 200, map[string]any{
			"installed": installedMode(), "hasExample": hasExample(), "mcpClients": liveMCPClients(), "settings": visible, "acads": findAcad(), "activeAcad": acadPath(),
			"cacheRoot": cacheDirectory(), "uploadRoot": uploadDirectory(),
			"outputDir": visible.OutputDir, "defaultOutputDir": defaultOutputDir(filepath.Dir(exe)),
			"dataDir": dataDir, "workRoot": workRoot, "exe": exe, "memCount": len(mem.ZhEn),
			"hasWallpaper": errWp == nil, "version": appVersion, "mcpClient": mcpClient, "mcpExe": mcpExe,
			"aiStale": aiStale, "assistantChoice": readAssistantChoice(),
		})
	})

	// 系统字体清单（用于界面字体选择下拉，扫描结果进程内缓存）
	var fontsOnce sync.Once
	var fontsList []string
	mux.HandleFunc("/api/fonts", func(w http.ResponseWriter, r *http.Request) {
		fontsOnce.Do(func() {
			// Read just the registered family names in process. No shell or font loading.
			if names := systemFontNames(); len(names) > 0 {
				seen := map[string]bool{}
				for _, line := range names {
					n := strings.TrimSpace(line)
					if n == "" {
						continue
					}
					// 去掉 " (TrueType)"/" (OpenType)"/" (All res)" 等后缀
					if i := strings.LastIndex(n, " ("); i > 0 {
						n = strings.TrimSpace(n[:i])
					}
					// 注册表里常见 "A & B" 组合族名（如 "SimSun & NSimSun"），取首段
					if i := strings.Index(n, " & "); i > 0 {
						n = strings.TrimSpace(n[:i])
					}
					// 去掉常见字重/风格后缀，归并到族名
					for _, suf := range []string{
						" Bold Italic", " Bold Oblique", " Bold", " Italic", " Oblique",
						" Light Italic", " Light", " Semibold Italic", " Semibold",
						" Medium Italic", " Medium", " Black Italic", " Black",
						" Heavy Italic", " Heavy", " Thin Italic", " Thin",
						" Regular", " Condensed", " Narrow",
					} {
						if strings.HasSuffix(n, suf) {
							n = strings.TrimSpace(strings.TrimSuffix(n, suf))
						}
					}
					if n == "" || seen[strings.ToLower(n)] {
						continue
					}
					seen[strings.ToLower(n)] = true
					fontsList = append(fontsList, n)
				}
			}
			// 兜底：注册表读取失败时，扫描系统字体目录的文件名作为族名
			if len(fontsList) == 0 {
				seen := map[string]bool{}
				if dir := os.Getenv("WINDIR"); dir != "" {
					entries, _ := os.ReadDir(filepath.Join(dir, "Fonts"))
					for _, e := range entries {
						name := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
						if name == "" || seen[strings.ToLower(name)] {
							continue
						}
						seen[strings.ToLower(name)] = true
						fontsList = append(fontsList, name)
					}
				}
			}
			sort.Strings(fontsList)
		})
		writeJSON(w, 200, map[string]any{"fonts": fontsList})
	})

	mux.HandleFunc("/api/settings", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			writeJSON(w, 200, publicSettings())
			return
		}
		// 写设置必须走 POST；旧代码用 if r.Method=="GET" 反向判断，
		// 等于 PUT/PATCH/DELETE 乃至任意方法都会被当成写操作执行。
		if !requirePOST(w, r) {
			return
		}
		s := publicSettings()
		if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
			writeErr(w, err)
			return
		}
		if err := resolveSavedKey(&s); err != nil {
			writeErr(w, err)
			return
		}
		if err := saveSettings(s); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, publicSettings())
	})

	mux.HandleFunc("/api/test-ai", func(w http.ResponseWriter, r *http.Request) {
		// 该接口会真的向外发起一次 AI 请求（消耗额度），必须只允许 POST，
		// 避免被链接预取/直接 GET 触发。
		if !requirePOST(w, r) {
			return
		}
		var s Settings
		if json.NewDecoder(r.Body).Decode(&s) != nil || strings.TrimSpace(s.BaseURL) == "" || strings.TrimSpace(s.Model) == "" {
			writeErr(w, fmt.Errorf("请先填写要测试的服务地址和模型名称"))
			return
		}
		if err := resolveSavedKey(&s); err != nil {
			writeErr(w, err)
			return
		}
		s.ExtraPrompt = ""
		ai := newAI(s)
		res, err := ai.run(r.Context(), "zh2en", false, []aiItem{{I: 0, S: "端子排接线图"}}, nil)
		if err != nil {
			writeErr(w, err)
			return
		}
		// run 返回的是 map[int]aiItem，key 由模型回填、不保证含 0；
		// 直接 res[0] 在模型漏回该条时会得到零值，原代码用 .T 取值尚可，
		// 但若未来改成切片会越界。这里显式判空更稳妥。
		item, ok := res[0]
		if !ok {
			writeErr(w, fmt.Errorf("AI 未返回该条测试文本的翻译结果，请检查模型是否按 JSON 格式输出"))
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "sample": item.T})
	})

	var picker sync.Mutex
	registerDocumentCopy(mux, &picker)
	mux.HandleFunc("/api/pick", func(w http.ResponseWriter, r *http.Request) {
		kind := r.URL.Query().Get("kind")
		if kind != "" && kind != "folder" && kind != "glossary" && kind != "dwg" {
			writeErr(w, fmt.Errorf("无法识别文件类型"))
			return
		}
		if !picker.TryLock() {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "请先关闭之前的文件选择窗口"})
			return
		}
		defer picker.Unlock()
		paths, err := pickDialog(r.Context(), kind)
		if err != nil {
			writeErr(w, err)
			return
		}
		if paths == nil {
			paths = []string{}
		}
		writeJSON(w, 200, map[string]any{"paths": paths})
	})

	mux.HandleFunc("/api/scan-dir", func(w http.ResponseWriter, r *http.Request) {
		// 会遍历文件系统，统一走 POST，避免被 GET 链接触发
		if !requirePOST(w, r) {
			return
		}
		var req struct {
			Dir       string `json:"dir"`
			Recursive bool   `json:"recursive"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		req.Dir = strings.TrimSpace(req.Dir)
		if req.Dir == "" {
			writeErr(w, fmt.Errorf("文件夹路径不能为空"))
			return
		}
		if st, err := os.Stat(req.Dir); err != nil || !st.IsDir() {
			writeErr(w, fmt.Errorf("文件夹不存在: %s", req.Dir))
			return
		}
		unreadable := 0
		var example string
		out, err := scanDrawings(req.Dir, req.Recursive, func(name string) {
			unreadable++
			if example == "" {
				example = name
			}
		})
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"files": out, "unreadable": unreadable, "firstUnreadable": example})
	})

	// 浏览器直接拖文件上传时暂存到 uploads/
	mux.HandleFunc("/api/upload", serveUploads)
	mux.HandleFunc("/api/example", serveExample)
	mux.HandleFunc("/api/agent-files", serveAgentFiles)
	mux.HandleFunc("/api/review-recovery", serveReviewRecovery)
	mux.HandleFunc("/api/jobs", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			// 走带 mtime 缓存的摘要，避免每 1.5 秒把全部 job.json 重新解析一遍
			writeJSON(w, 200, listJobSummaries())
			return
		}
		// 创建任务属于写操作，只允许 POST
		if !requirePOST(w, r) {
			return
		}
		var req struct {
			Files      []string `json:"files"`
			OutDir     string   `json:"outDir"`
			Direction  string   `json:"direction"`
			Engine     string   `json:"engine"`
			Glossaries []string `json:"glossaries"`
			UseMemory  *bool    `json:"useMemory"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, err)
			return
		}
		j, err := newJob(req.Files, req.OutDir, req.Direction, req.Engine, req.Glossaries, req.UseMemory)
		if err != nil {
			writeErr(w, err)
			return
		}
		// Snapshot before the worker starts modifying the same object.
		j.mu.Lock()
		data, err := json.Marshal(j)
		j.mu.Unlock()
		if err != nil {
			writeErr(w, err)
			return
		}
		pushQueue(j)
		writeJSON(w, 200, json.RawMessage(data))
	})

	mux.HandleFunc("/api/job", func(w http.ResponseWriter, r *http.Request) {
		j, err := loadJob(r.URL.Query().Get("id"))
		if err != nil {
			writeErr(w, err)
			return
		}
		serveJobView(w, r, j)
	})
	mux.HandleFunc("/api/job/update", func(w http.ResponseWriter, r *http.Request) {
		if requirePOST(w, r) {
			submitReview(w, r, false)
		}
	})
	mux.HandleFunc("/api/job/finalize", func(w http.ResponseWriter, r *http.Request) {
		if requirePOST(w, r) {
			submitReview(w, r, true)
		}
	})
	mux.HandleFunc("/api/clear-review", func(w http.ResponseWriter, r *http.Request) {
		if requirePOST(w, r) {
			serveCleanDrawing(w, r)
		}
	})
	mux.HandleFunc("/api/exit", func(w http.ResponseWriter, r *http.Request) {
		if !requirePOST(w, r) {
			return
		}
		if busyJob() != "" || maintenance.Load() != 0 {
			writeErr(w, fmt.Errorf("正在处理图纸，请等任务结束再退出"))
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		if serverExit != nil {
			serverExit()
		}
	})

	mux.HandleFunc("/api/drawing-keywords", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		var j *Job
		var err error
		if id != "" {
			j, err = loadJob(id)
		} else {
			j = latestJob()
		}
		if j == nil || err != nil {
			writeJSON(w, 200, map[string]any{"items": []any{}, "total": 0})
			return
		}

		type kwItem struct {
			Index int    `json:"index"`
			Src   string `json:"src"`
			Dst   string `json:"dst"`
			Count int    `json:"count"`
			Flags string `json:"flags"`
		}

		// Snapshot only the menu fields. Never hold the task lock while
		// filtering thousands of rows or writing to a slow window.
		j.mu.Lock()
		jobID, name := j.ID, j.Name
		items := make([]kwItem, 0, len(j.Entries))
		for _, e := range j.Entries {
			if e != nil {
				items = append(items, kwItem{Src: e.Src, Dst: e.DstCore, Count: e.Count, Flags: e.Flags})
			}
		}
		j.mu.Unlock()
		list := items[:0]
		seen := map[string]bool{}
		for _, item := range items {
			core := keywordSource(item.Src)
			if !engineeringKeywordCore(core, item.Dst) {
				continue
			}
			item.Src = cleanZhOCR(core)
			if item.Src == "" || seen[item.Src] {
				continue
			}
			seen[item.Src] = true
			item.Index = len(list) + 1
			item.Dst = strings.TrimSpace(plain(item.Dst))
			list = append(list, item)
		}
		writeJSON(w, 200, map[string]any{
			"jobId": jobID, "jobName": name, "total": len(list), "items": list,
		})
	})

	registerDeletion(mux, canRecycleFolder, recycleFolder)
	for _, action := range []string{"cancel", "retry"} {
		mux.HandleFunc("/api/job/"+action, func(w http.ResponseWriter, r *http.Request) {
			serveJobControl(w, r, action)
		})
	}

	mux.HandleFunc("/api/system-stats", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, getSystemStats())
	})

	mux.HandleFunc("/api/detect-local-models", func(w http.ResponseWriter, r *http.Request) {
		models := detectLocalModels()
		if models == nil {
			models = []LocalModelInfo{}
		}
		writeJSON(w, 200, map[string]any{"models": models})
	})

	// 工程术语速查与检索器 API（搜索已添加的 Markdown/Excel 术语表与本地翻译记忆库）
	mux.HandleFunc("/api/glossary-search", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Query      string   `json:"q"`
			Source     string   `json:"source"`
			Glossaries []string `json:"glossaries"`
		}
		if r.Method == "POST" {
			_ = json.NewDecoder(r.Body).Decode(&body)
		} else {
			body.Query = r.URL.Query().Get("q")
			body.Source = r.URL.Query().Get("source")
		}
		q := strings.ToLower(strings.TrimSpace(body.Query))
		srcFilter := strings.ToLower(strings.TrimSpace(body.Source))
		glos := body.Glossaries
		if glos == nil {
			glos = getSettings().Glossaries
		}
		g, mem := buildGlossary(glos, true, nil)

		type hitItem struct {
			Zh     string `json:"zh"`
			En     string `json:"en"`
			Source string `json:"source"`
			score  int
		}
		hits := []hitItem{}
		seen := map[string]bool{}
		addHit := func(zh, en, src string) {
			if !isTerminology(zh, en) {
				return
			}
			k := strings.ToLower(zh + "|" + en)
			if seen[k] {
				return
			}
			sc := 0
			if q != "" {
				lzh, lenS := strings.ToLower(zh), strings.ToLower(en)
				switch {
				case lzh == q || lenS == q:
					sc = 3
				case strings.HasPrefix(lzh, q) || strings.HasPrefix(lenS, q):
					sc = 2
				case strings.Contains(lzh, q) || strings.Contains(lenS, q):
					sc = 1
				default:
					return
				}
			}
			seen[k] = true
			hits = append(hits, hitItem{Zh: zh, En: en, Source: src, score: sc})
		}
		if (srcFilter == "" || srcFilter == "all" || srcFilter == "glo") && g != nil {
			for _, t := range g.Terms {
				addHit(t.Zh, t.En, "术语表")
			}
		}
		if (srcFilter == "" || srcFilter == "all" || srcFilter == "mem") && mem != nil {
			for _, t := range mem.Terms {
				addHit(t.Zh, t.En, "记忆库")
			}
		}
		matchedCount := len(hits)
		if q != "" && len(hits) > 1 {
			sort.SliceStable(hits, func(i, j int) bool {
				if hits[i].score != hits[j].score {
					return hits[i].score > hits[j].score
				}
				return len(hits[i].Zh) < len(hits[j].Zh)
			})
		}
		if len(hits) > 120 {
			hits = hits[:120]
		}
		totalGlo := 0
		if g != nil {
			totalGlo = len(g.ZhEn)
		}
		totalMem := 0
		if mem != nil {
			totalMem = len(mem.ZhEn)
		}
		writeJSON(w, 200, map[string]any{
			"items":        hits,
			"hits":         hits,
			"matchedCount": matchedCount,
			"total":        totalGlo + totalMem,
			"totalGlo":     totalGlo,
			"totalMem":     totalMem,
		})
	})

	// 自定义壁纸上传、读取与清除 API
	mux.HandleFunc("/api/wallpaper", func(w http.ResponseWriter, r *http.Request) {
		wpPath := filepath.Join(dataDir, "wallpaper.img")
		switch r.Method {
		case "GET":
			if _, err := os.Stat(wpPath); err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			http.ServeFile(w, r, wpPath)
		case "POST":
			if err := r.ParseMultipartForm(32 << 20); err != nil {
				writeErr(w, err)
				return
			}
			f, _, err := r.FormFile("file")
			if err != nil {
				writeErr(w, err)
				return
			}
			defer f.Close()
			out, err := os.Create(wpPath)
			if err != nil {
				writeErr(w, err)
				return
			}
			_, cpErr := io.Copy(out, f)
			out.Close()
			if cpErr != nil {
				writeErr(w, cpErr)
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true})
		case "DELETE":
			_ = os.Remove(wpPath)
			writeJSON(w, 200, map[string]any{"ok": true})
		}
	})

	// 工程词汇趣味速记 / 翻牌答题卡 API
	mux.HandleFunc("/api/quiz-question", func(w http.ResponseWriter, r *http.Request) {
		pool := append([]quizItem{}, builtInQuizTerms...)
		// 结合用户已载入的术语手册与翻译记忆库
		g, mem := buildGlossary(getSettings().Glossaries, true, nil)
		seen := map[string]bool{}
		for _, item := range pool {
			seen[strings.ToLower(item.En)] = true
		}
		if g != nil {
			for _, t := range g.Terms {
				if isTerminology(t.Zh, t.En) && !seen[strings.ToLower(t.En)] {
					seen[strings.ToLower(t.En)] = true
					pool = append(pool, quizItem{En: strings.ToUpper(t.En), Zh: t.Zh, Category: "项目术语手册", Source: "已导入术语表"})
				}
			}
		}
		if mem != nil {
			for _, t := range mem.Terms {
				if isTerminology(t.Zh, t.En) && !seen[strings.ToLower(t.En)] {
					seen[strings.ToLower(t.En)] = true
					pool = append(pool, quizItem{En: strings.ToUpper(t.En), Zh: t.Zh, Category: "历史翻译沉淀", Source: "项目记忆库"})
				}
			}
		}
		if len(pool) < 4 {
			writeErr(w, fmt.Errorf("词汇库不足4条"))
			return
		}
		// 随机选出1条题目
		targetIdx := rand.Intn(len(pool))
		target := pool[targetIdx]

		// 挑选3个互不相同的干扰项
		distractors := make([]string, 0, 3)
		usedZh := map[string]bool{target.Zh: true}
		perm := rand.Perm(len(pool))
		for _, idx := range perm {
			candidate := pool[idx].Zh
			if !usedZh[candidate] {
				usedZh[candidate] = true
				distractors = append(distractors, candidate)
				if len(distractors) == 3 {
					break
				}
			}
		}

		// 组装4个选项并打乱
		opts := append([]string{target.Zh}, distractors...)
		rand.Shuffle(len(opts), func(i, j int) { opts[i], opts[j] = opts[j], opts[i] })
		ansIdx := 0
		for i, o := range opts {
			if o == target.Zh {
				ansIdx = i
				break
			}
		}

		writeJSON(w, 200, map[string]any{
			"question":    target.En,
			"options":     opts,
			"answerIndex": ansIdx,
			"category":    target.Category,
			"source":      target.Source,
			"poolSize":    len(pool),
		})
	})

	mux.HandleFunc("/api/open", func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimSpace(r.URL.Query().Get("path"))
		if p == "" {
			writeErr(w, fmt.Errorf("路径不能为空"))
			return
		}
		clean := resolveWinPath(p)
		// 安全：只允许打开本程序数据区/输出区/任务引用的文件，
		// 防止被诱导执行 calc.exe 这类任意程序。
		if !(r.URL.Query().Get("select") == "1" && knownCleanLocation(clean)) && !allowedPath(clean) {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "出于安全限制，只能打开本软件的数据目录、输出目录或当前任务引用的文件：" + clean,
			})
			return
		}
		var err error
		if r.URL.Query().Get("select") == "1" {
			err = openFolderSelect(clean)
		} else {
			if !userDocument(clean) {
				if st, stErr := os.Stat(clean); stErr != nil || !st.IsDir() {
					writeJSON(w, http.StatusForbidden, map[string]any{"error": "请在文件夹中查看这种类型的文件"})
					return
				}
			}
			err = openPath(clean)
		}
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})

	mux.HandleFunc("/api/job/open-folder", outputFolderHandler(openFolderSelect))

	mux.HandleFunc("/api/download", func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimSpace(r.URL.Query().Get("path"))
		if p == "" {
			writeErr(w, fmt.Errorf("文件路径不能为空"))
			return
		}
		clean := resolveWinPath(p)
		// 安全：只允许下载本程序数据区/输出区/任务引用范围内产生的文件，
		// 杜绝「任意文件读取」（如 C:\Windows\System32\config\SAM）。
		if !allowedPath(clean) || !userDocument(clean) {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "只能下载任务范围内的图纸、对照表或文字说明",
			})
			return
		}
		st, err := os.Stat(clean)
		if err != nil || st.IsDir() {
			writeJSON(w, 404, map[string]string{"error": "文件不存在或已被移除"})
			return
		}
		bn := filepath.Base(clean)
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", bn, url.PathEscape(bn)))
		http.ServeFile(w, r, clean)
	})

	mux.HandleFunc("/api/staged", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			writeJSON(w, 200, getStaged())
			return
		}
		if !requirePOST(w, r) {
			return
		}
		var s StagedState
		if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
			writeErr(w, err)
			return
		}
		if err := saveStaged(s); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, getStaged())
	})

	registerUpdateRoutes(mux)
	return mux
}

// forceLoopback 把监听地址收敛到回环地址。
// 安全动机：本服务没有任何身份校验，若监听 0.0.0.0/::，同一网段的任意机器
// 以及浏览器里的任意网页都能调用 /api/download（任意读文件）、/api/open
// （启动任意程序）。因此无论命令行传入什么（":端口" / "0.0.0.0:端口"），
// 一律改写成 127.0.0.1:端口，只允许本机访问。
func forceLoopback(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		// 1. 形如 ":18765"：只有端口
		if p := strings.TrimPrefix(addr, ":"); p != "" && !strings.Contains(p, ":") {
			return net.JoinHostPort("127.0.0.1", p)
		}
		// 2. 形如 "::1:18765" 这类未加方括号的 IPv6，SplitHostPort 会失败；
		//    取最后一个冒号之后作为端口，主机部分整体丢弃并收敛到回环。
		if i := strings.LastIndex(addr, ":"); i > 0 {
			if p := addr[i+1:]; p != "" {
				return net.JoinHostPort("127.0.0.1", p)
			}
		}
		return "127.0.0.1:18765"
	}
	if host == "" || host == "0.0.0.0" || host == "::" || host == "[::]" || host == "*" {
		host = "127.0.0.1"
	}
	// 任何非回环地址一律改写为回环。
	// 历史缺陷：只拦了通配地址，指定非回环地址时仍会监听在
	// 局域网上（虽然 token+Origin 挡住了写操作，但这与「只允许本机」的
	// 设计目标不符，也让打印出来的地址无法正常使用）。
	if !isLocalHost(host) {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

// ---------- 本地服务鉴权 ----------
//
// 威胁模型：服务虽然已强制绑定回环地址，但本机任何进程、以及用户浏览器里
// 任何网页（CSRF：简单请求不需要预检）仍可能调用 /api/*。因此：
//  1. 启动时生成一次性随机 token，只放在启动浏览器时打开的 URL 里；
//  2. 所有 /api/* 必须携带 token（Cookie 或 X-CadTrans-Token 头）；
//  3. 校验 Origin/Referer，拒绝跨站页面发起的写操作（纵深防御）。
var authToken = mustRandToken()

// authCookieName 由端口派生。
// 历史缺陷：cookie 名固定为 "cadtrans_token"，而 cookie 不按端口隔离
// （RFC 6265 §8.5，cookie 的 key 只有 domain+path）。于是开两个实例、
// 或程序重启换端口后，后启动的实例会把 cookie 覆盖掉，旧页面所有请求变 403。
// 现在每个端口独立一个 cookie 名，多实例互不干扰。
var authCookieName = "cadtrans_token"

// setAuthCookieName 在监听端口确定后调用，生成与端口绑定的 cookie 名。
func setAuthCookieName(port int) {
	authCookieName = fmt.Sprintf("cadtrans_token_%d", port)
}

func mustRandToken() string {
	b := make([]byte, 24)
	if _, err := crand.Read(b); err != nil {
		// 极端情况下退回时间戳派生，仍保证每次启动不同
		return fmt.Sprintf("t%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// withAuth 包裹 mux，对 /api/ 前缀做 token 校验。
func withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		// 静态页与图标不需要 token；API 一律需要
		got := r.Header.Get("X-CadTrans-Token")
		if got == "" {
			if c, err := r.Cookie(authCookieName); err == nil {
				got = c.Value
			}
		}
		if got == "" {
			got = r.URL.Query().Get("token")
		}
		if got != authToken {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "未授权的本地请求：缺少或错误的访问令牌。请从 CADTrans 启动的窗口打开界面。",
			})
			return
		}
		// 纵深防御：跨站来源的请求直接拒绝（正常前端与本程序同源）
		if o := r.Header.Get("Origin"); o != "" {
			if u, err := url.Parse(o); err != nil || !isLocalHost(u.Hostname()) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "拒绝跨站来源的请求"})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isLocalHost(h string) bool {
	switch h {
	case "127.0.0.1", "localhost", "::1", "[::1]":
		return true
	}
	return false
}

// allowedRoots 返回文件类接口（下载/打开）允许触及的根目录。
// 安全动机：/api/download 与 /api/open 曾经接受任意绝对路径，等价于
// 「任意文件读取 + 任意程序执行」。这里收敛到程序自己的数据区与任务产生的
// 文件，其余一律拒绝。
func allowedRoots() []string {
	roots := []string{dataDir, workRoot, uploadDirectory()}
	if s := getSettings(); s.OutputDir != "" {
		roots = append(roots, s.OutputDir)
	}
	if exe, err := os.Executable(); err == nil {
		roots = append(roots, defaultOutputDir(filepath.Dir(exe)))
	}
	return roots
}

// withinAnyRoot 判断 clean 是否位于某个允许根目录内。
func withinAnyRoot(clean string) bool {
	abs, err := filepath.Abs(clean)
	if err != nil {
		return false
	}
	eval := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return p
	}
	abs = eval(abs)
	for _, root := range allowedRoots() {
		if root == "" {
			continue
		}
		ra, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if !samePath(ra, eval(ra)) {
			continue
		}
		rel, err := filepath.Rel(ra, abs)
		if err != nil {
			continue
		}
		// rel 不以 ".." 开头 ⇒ 位于根目录内部（含根本身）
		if rel == "." || (!strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && rel != "..") {
			return true
		}
	}
	return false
}

// A source or previous result may be outside the current output directory.
// Allow exact references only, never the parent of a referenced drawing.
func withinJobFiles(clean string) bool {
	abs, err := filepath.Abs(clean)
	if err != nil {
		return false
	}
	matches := func(p string) bool {
		if p == "" {
			return false
		}
		path, err := filepath.Abs(p)
		return err == nil && path == abs
	}
	references := func(files []*FileTask, report, notes, output string) bool {
		if matches(report) || matches(notes) || matches(output) {
			return true
		}
		for _, f := range files {
			if f == nil {
				continue
			}
			if matches(f.Src) || matches(f.Out) {
				return true
			}
			for _, p := range f.OutFiles {
				if matches(p) {
					return true
				}
			}
			for _, check := range f.Checks {
				if matches(check.Path) {
					return true
				}
			}
		}
		return false
	}
	activeMu.Lock()
	jobs := make([]*Job, 0, len(active))
	for _, j := range active {
		jobs = append(jobs, j)
	}
	activeMu.Unlock()
	for _, j := range jobs {
		j.mu.Lock()
		found := !j.deleted.Load() && references(j.Files, j.Report, j.Notes, j.OutDir)
		j.mu.Unlock()
		if found {
			return true
		}
	}
	// Discard the translations during decoding. A single buffer suffices,
	// even if we need to check all 50 records to find an old drawing.
	var snapshot historySnapshot
	for _, file := range recentHistory() {
		if !safeJobID(file.name) || isMarkedDeleted(file.name) {
			continue
		}
		if _, err := snapshot.read(filepath.Join(jobDir(file.name), "job.json")); err != nil {
			continue
		}
		var ref struct {
			Files  []*FileTask `json:"files"`
			Report string      `json:"report"`
			Notes  string      `json:"notes"`
			OutDir string      `json:"outDir"`
		}
		if json.Unmarshal(snapshot.Bytes(), &ref) == nil && references(ref.Files, ref.Report, ref.Notes, ref.OutDir) {
			return true
		}
	}
	return false
}

func userDocument(clean string) bool {
	// Direct opening/downloading is for drawings and review documents. The
	// application directory also contains executables and private JSON state.
	switch strings.ToLower(filepath.Ext(clean)) {
	case ".dwg", ".dxf", ".xlsx", ".xlsm", ".csv", ".md", ".markdown", ".tsv", ".txt", ".log":
		return true
	}
	return false
}

func allowedPath(clean string) bool {
	return !isReviewRecoveryFile(clean) && (withinAnyRoot(clean) || withinJobFiles(clean))
}

func startServer(addr string, openWin bool) error {
	go worker()
	mux := newServerMux()
	addr = forceLoopback(addr)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
	}
	defer unregisterInstance()
	port := ln.Addr().(*net.TCPAddr).Port
	// 先确定 cookie 名（与端口绑定），再进入服务循环，避免多实例互相覆盖 cookie
	setAuthCookieName(port)
	u := "http://" + ln.Addr().String()
	registerInstance(port, u)
	// 首次打开时通过入口 URL 写入按端口区分的 HttpOnly、SameSite=Strict Cookie。
	openU := u + "/?token=" + authToken
	fmt.Println("CADTrans 已启动:", u)
	if !openWin {
		fmt.Println("请在浏览器打开（含本次启动的访问令牌）:", openU)
	}
	wrapped := withAuth(mux)
	// 入口页负责把 token 种成 Cookie（见下方 "/" 与 "/auth" 处理）
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second}
	stopped := make(chan struct{})
	var once sync.Once
	var writes sync.RWMutex
	var closing atomic.Bool
	serverExit = func() {
		once.Do(func() {
			closing.Store(true)
			go func() {
				defer close(stopped)
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				_ = server.Shutdown(ctx)
			}()
		})
	}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastUIHit.Store(time.Now().UnixNano())
		if t := r.URL.Query().Get("token"); t == authToken {
			http.SetCookie(w, &http.Cookie{
				Name:     authCookieName,
				Value:    authToken,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteStrictMode,
			})
		}
		if r.Method == http.MethodPost {
			if r.URL.Path == "/api/exit" {
				if !writes.TryLock() {
					writeErr(w, fmt.Errorf("正在保存或处理请求，请稍后再退出"))
					return
				}
				defer writes.Unlock()
			} else {
				writes.RLock()
				defer writes.RUnlock()
			}
			if closing.Load() {
				writeErr(w, fmt.Errorf("软件正在退出，请重新打开后再试"))
				return
			}
		}
		wrapped.ServeHTTP(w, r)
	})
	if openWin {
		// A tray window can remain hidden indefinitely. Only the browser fallback
		// uses the old inactivity timer, because it has no native exit callback.
		shutdown := startDesktop(openU, func() {
			go idleExitWatch(&writes)
			go openURL(openU)
		}, func() bool {
			if !writes.TryLock() {
				return false
			}
			defer writes.Unlock()
			if busyJob() != "" || maintenance.Load() != 0 {
				return false
			}
			serverExit()
			return true
		})
		defer shutdown()
	}
	err = server.Serve(ln)
	if err == http.ErrServerClosed {
		<-stopped
		return nil
	}
	return err
}

// lastUIHit 记录界面最后一次访问本地服务的时间（界面每隔几秒就会轮询一次）。
var lastUIHit atomic.Int64

// idleExitWatch 没有黑窗口后，用户关掉界面窗口就该退出程序：
// 界面 5 分钟没有任何请求、并且没有任务正在翻译/生成图纸时自动退出。
// 留 5 分钟是因为窗口最小化后浏览器会把轮询放慢到约每分钟一次。
func idleExitWatch(writes *sync.RWMutex) {
	lastUIHit.Store(time.Now().UnixNano())
	for range time.Tick(20 * time.Second) {
		if time.Since(time.Unix(0, lastUIHit.Load())) < 5*time.Minute {
			continue
		}
		if busyJob() != "" || maintenance.Load() != 0 {
			continue
		}
		if writes.TryLock() {
			if time.Since(time.Unix(0, lastUIHit.Load())) >= 5*time.Minute && busyJob() == "" {
				serverExit()
				writes.Unlock()
				return
			}
			writes.Unlock()
		}
	}
}

// finalizeForCLI 命令行模式无界面，自动确认并执行回写。
// 关键：Finalize 失败时只 `return err`，并不写 Status=error（见 job.go 各失败分支），
// 因此必须把返回值向上抛；只看 j.Status 会把回写失败当成成功，退出码仍是 0。
func finalizeForCLI(ctx context.Context, j *Job) error {
	fmt.Println("翻译已全部完成，命令行模式自动确认回写并生成 DWG...")
	j.mu.Lock()
	j.Status, j.Stage = "running", "命令行自动确认回写"
	j.mu.Unlock()
	if err := j.Finalize(ctx); err != nil {
		j.mu.Lock()
		if ctx.Err() != nil {
			j.Status, j.Stage = "canceled", "已取消"
		} else {
			j.Status, j.Err, j.Stage = "error", err.Error(), "出错"
		}
		j.mu.Unlock()
		_ = j.save()
		return fmt.Errorf("命令行回写失败: %w", err)
	}
	return nil
}

func runCLI(args []string) error {
	// cadtrans run <file_or_dir>... [-o outdir] [-d zh2en|en2zh|auto] [-g glossary]...
	var files, glos []string
	var outDir, dir string
	for i := 0; i < len(args); i++ {
		if (args[i] == "-d" || args[i] == "--dir" || args[i] == "-o" || args[i] == "--out" || args[i] == "-g" || args[i] == "--glossary") && (i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" || strings.HasPrefix(args[i+1], "-")) {
			return fmt.Errorf("参数 %s 缺少值", args[i])
		}
		switch args[i] {
		case "-o", "--out":
			i++
			if i < len(args) {
				outDir = args[i]
			}
		case "-d", "--dir":
			i++
			if i < len(args) {
				dir = args[i]
			}
		case "-g", "--glossary":
			i++
			if i < len(args) {
				glos = append(glos, args[i])
			}
		default:
			st, err := os.Stat(args[i])
			if err != nil {
				return err
			}
			if st.IsDir() {
				paths, err := scanDrawings(args[i], true, nil)
				if err != nil {
					return err
				}
				files = append(files, paths...)
			} else {
				if !strings.EqualFold(filepath.Ext(args[i]), ".dwg") {
					return fmt.Errorf("只支持 DWG 文件：%s", args[i])
				}
				files = append(files, args[i])
			}
		}
	}
	engine := getSettings().Engine
	if engine == "external" {
		return fmt.Errorf("当前选择了外部助手，请在图形界面交给助手。使用 run 前请先明确选择直连服务或只用词库")
	}
	j, err := newJob(files, outDir, dir, engine, glos)
	if err != nil {
		return err
	}
	release, err := acquireLocalTask(j.ID)
	if err != nil {
		return err
	}
	defer release()
	j.Run(context.Background())
	if j.Status == "error" {
		return fmt.Errorf("%s", j.Err)
	}
	// 内置 AI 译完后默认停在 waiting_finalize 等待界面确认；命令行模式无界面，自动确认并执行回写
	if j.Status == "waiting_finalize" {
		if err := finalizeForCLI(context.Background(), j); err != nil {
			return err
		}
	}
	if j.Status != "done" {
		return fmt.Errorf("任务未完成（状态 %s）：%s", j.Status, j.Err)
	}
	fmt.Printf("完成！对照表: %s\n须知: %s\n", j.Report, j.Notes)
	return nil
}

type quizItem struct {
	Zh       string `json:"zh"`
	En       string `json:"en"`
	Category string `json:"category"`
	Source   string `json:"source"`
}

var builtInQuizTerms = []quizItem{
	{En: "CIRCUIT BREAKER", Zh: "断路器", Category: "电气工程", Source: "内置高频词汇"},
	{En: "DISCONNECTOR", Zh: "隔离开关", Category: "电气工程", Source: "内置高频词汇"},
	{En: "CURRENT TRANSFORMER", Zh: "电流互感器", Category: "变电工程", Source: "内置高频词汇"},
	{En: "POTENTIAL TRANSFORMER", Zh: "电压互感器", Category: "变电工程", Source: "内置高频词汇"},
	{En: "SURGE ARRESTER", Zh: "避雷器", Category: "过电压保护", Source: "内置高频词汇"},
	{En: "EARTHING SWITCH", Zh: "接地开关", Category: "电气工程", Source: "内置高频词汇"},
	{En: "BUSBAR", Zh: "母线", Category: "配电系统", Source: "内置高频词汇"},
	{En: "FEEDER CABLE", Zh: "馈电电缆", Category: "电力电缆", Source: "内置高频词汇"},
	{En: "DISTRIBUTION BOARD", Zh: "配电盘 / 配电箱", Category: "电气装置", Source: "内置高频词汇"},
	{En: "MAIN CONTROL ROOM", Zh: "主控制室", Category: "电厂建筑", Source: "内置高频词汇"},
	{En: "RELAY PROTECTION", Zh: "继电保护", Category: "自动化系统", Source: "内置高频词汇"},
	{En: "CONTROL CABINET", Zh: "控制柜", Category: "电气装置", Source: "内置高频词汇"},
	{En: "TERMINAL BLOCK", Zh: "接线端子排", Category: "二次回路", Source: "内置高频词汇"},
	{En: "INTERLOCKING DEVICE", Zh: "联锁装置", Category: "安全防护", Source: "内置高频词汇"},
	{En: "AUXILIARY CONTACT", Zh: "辅助触点", Category: "开关元件", Source: "内置高频词汇"},
	{En: "EMERGENCY STOP", Zh: "紧急停机 / 急停", Category: "安全控制", Source: "内置高频词汇"},
	{En: "PUSH BUTTON", Zh: "控制按钮", Category: "控制面板", Source: "内置高频词汇"},
	{En: "SELECTOR SWITCH", Zh: "转换开关", Category: "控制面板", Source: "内置高频词汇"},
	{En: "INDICATOR LAMP", Zh: "指示灯", Category: "信号系统", Source: "内置高频词汇"},
	{En: "STEP-UP TRANSFORMER", Zh: "升压变压器", Category: "电厂变电", Source: "内置高频词汇"},
	{En: "STEP-DOWN TRANSFORMER", Zh: "降压变压器", Category: "受电变电", Source: "内置高频词汇"},
	{En: "AIR COMPRESSOR", Zh: "空气压缩机", Category: "动力机械", Source: "内置高频词汇"},
	{En: "COOLING WATER PUMP", Zh: "冷却水泵", Category: "流体机械", Source: "内置高频词汇"},
	{En: "PRESSURE TRANSMITTER", Zh: "压力变送器", Category: "热工仪表", Source: "内置高频词汇"},
	{En: "TEMPERATURE SENSOR", Zh: "温度传感器", Category: "测量仪表", Source: "内置高频词汇"},
	{En: "FLOW METER", Zh: "流量计", Category: "过程监控", Source: "内置高频词汇"},
	{En: "LEVEL GAUGE", Zh: "液位计", Category: "储罐测量", Source: "内置高频词汇"},
	{En: "CONTROL VALVE", Zh: "调节阀", Category: "管路阀门", Source: "内置高频词汇"},
	{En: "CHECK VALVE", Zh: "止回阀 / 单向阀", Category: "流体管道", Source: "内置高频词汇"},
	{En: "SAFETY VALVE", Zh: "安全阀", Category: "压力容器", Source: "内置高频词汇"},
	{En: "FLANGE CONNECTION", Zh: "法兰连接", Category: "机械管道", Source: "内置高频词汇"},
	{En: "EXPANSION JOINT", Zh: "膨胀节 / 伸缩节", Category: "管道补偿", Source: "内置高频词汇"},
	{En: "CABLE TRAY", Zh: "电缆桥架", Category: "电气布线", Source: "内置高频词汇"},
	{En: "GROUNDING GRID", Zh: "接地网", Category: "防雷接地", Source: "内置高频词汇"},
	{En: "LIGHTNING ROD", Zh: "避雷针", Category: "直击雷防护", Source: "内置高频词汇"},
	{En: "NOMINAL VOLTAGE", Zh: "额定电压", Category: "电气参数", Source: "内置高频词汇"},
	{En: "RATED CURRENT", Zh: "额定电流", Category: "电气参数", Source: "内置高频词汇"},
	{En: "SHORT CIRCUIT CAPACITY", Zh: "短路容量", Category: "电网参数", Source: "内置高频词汇"},
	{En: "POWER FACTOR", Zh: "功率因数", Category: "交流系统", Source: "内置高频词汇"},
	{En: "CROSS SECTION AREA", Zh: "截面面积", Category: "导线规格", Source: "内置高频词汇"},
	{En: "TIGHTENING TORQUE", Zh: "拧紧力矩", Category: "机械安装", Source: "内置高频词汇"},
	{En: "GENERAL ARRANGEMENT", Zh: "总平面布置图", Category: "CAD工程图纸", Source: "内置高频词汇"},
	{En: "SCHEMATIC DIAGRAM", Zh: "原理图 / 系统图", Category: "图纸类型", Source: "内置高频词汇"},
	{En: "WIRING DIAGRAM", Zh: "接线图", Category: "图纸类型", Source: "内置高频词汇"},
	{En: "BILL OF MATERIALS", Zh: "材料清单 (BOM)", Category: "工程表格", Source: "内置高频词汇"},
	{En: "TITLE BLOCK", Zh: "图框标题栏", Category: "图面规范", Source: "内置高频词汇"},
	{En: "SECTION VIEW", Zh: "剖视图", Category: "制图表达", Source: "内置高频词汇"},
	{En: "DETAIL VIEW", Zh: "局部放大详图", Category: "制图表达", Source: "内置高频词汇"},
	{En: "CENTER LINE", Zh: "中心线", Category: "线型标准", Source: "内置高频词汇"},
	{En: "DIMENSION STYLE", Zh: "标注样式", Category: "CAD规范", Source: "内置高频词汇"},
}

// liveMCPClient 读 mcp_client.json，返回正在连着的外部 AI 名字和它启动的程序路径。
// MCP 进程被强杀时来不及删这个文件，所以要按 PID 确认它还活着；
// 已经退出就删掉记录，免得界面一直显示「已连接」。探活结果缓存 10 秒，避免每次轮询都跑 tasklist。
var mcpLive struct {
	sync.Mutex
	pid int
	at  time.Time
	ok  bool
}

func liveMCPClient() (name, exe string) {
	if clients := liveMCPClients(); len(clients) > 0 {
		return clients[0].Name, clients[0].Exe
	}
	p := filepath.Join(dataDir, "mcp_client.json")
	b, err := os.ReadFile(p)
	if err != nil {
		return "", ""
	}
	var st struct {
		Name string `json:"name"`
		Exe  string `json:"exe"`
		PID  int    `json:"pid"`
	}
	if json.Unmarshal(b, &st) != nil || st.Name == "" {
		return "", ""
	}
	if st.PID > 0 {
		mcpLive.Lock()
		if mcpLive.pid != st.PID || time.Since(mcpLive.at) > 10*time.Second {
			mcpLive.pid, mcpLive.at, mcpLive.ok = st.PID, time.Now(), processAlive(st.PID)
		}
		ok := mcpLive.ok
		mcpLive.Unlock()
		if !ok {
			_ = os.Remove(p)
			return "", ""
		}
	}
	return st.Name, st.Exe
}
