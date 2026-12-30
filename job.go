package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

type FileTask struct {
	reportRows  int            // number of affected text objects for the current workbook
	ExtractHash string         `json:"extractHash,omitempty"`
	SourceHash  string         `json:"sourceHash,omitempty"`
	Checks      []SchemeCheck  `json:"checks,omitempty"`
	Verified    bool           `json:"verified"`
	ReviewCount int            `json:"reviewCount"`
	ReviewLayer string         `json:"reviewLayer,omitempty"`
	Src         string         `json:"src"`
	Name        string         `json:"name"`
	Work        string         `json:"work"`
	Ver         string         `json:"ver"`
	Status      string         `json:"status"`
	Progress    float64        `json:"progress"`
	Stage       string         `json:"stage"`
	Err         string         `json:"err,omitempty"`
	Out         string         `json:"out,omitempty"`
	OutFiles    []string       `json:"outFiles,omitempty"` // 多方案生成的 DWG 路径清单
	Enc         string         `json:"enc,omitempty"`
	AcadVer     string         `json:"acadVer,omitempty"`
	SaveFmt     string         `json:"saveFmt,omitempty"`
	Ents        int            `json:"ents"`
	ToTrans     int            `json:"toTrans"`
	Replaced    int            `json:"replaced"`
	Failed      int            `json:"failed"`
	Residual    int            `json:"residual"`
	Mismatch    int            `json:"mismatch"`
	Stats       map[string]int `json:"stats,omitempty"`
	Fonts       bool           `json:"fonts,omitempty"`
}

type Entry struct {
	SrcCore     string  `json:"srcCore,omitempty"`
	ID          int     `json:"id"`
	Src         string  `json:"src"`
	Dst         string  `json:"dst,omitempty"`
	DstCore     string  `json:"dstCore,omitempty"`
	Origin      string  `json:"origin,omitempty"` // 对照表/记忆库/规则/AI/AI复核/外部AI
	Conf        float64 `json:"conf"`
	Note        string  `json:"note,omitempty"`
	Count       int     `json:"count"`
	Width       float64 `json:"width"`
	AIWidth     float64 `json:"aiWidth,omitempty"`     // AI 建议的字宽比例
	WidthFactor float64 `json:"widthFactor,omitempty"` // 最终回写 CAD 的字宽缩放比例 (0.60~1.0)
	PHFail      bool    `json:"phFail,omitempty"`
	Flags       string  `json:"flags,omitempty"` // 不确定 / 超框 / 格式 / 未翻译
}

type Job struct {
	Example     bool            `json:"example,omitempty"`
	HandoffID   string          `json:"handoffId,omitempty"`
	RunRevision int64           `json:"runRevision,omitempty"` // 本次入队的版本。运行时进度保存会继续增加 Revision。
	Revision    int64           `json:"revision"`
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Created     string          `json:"created"`
	Direction   string          `json:"direction"`
	Target      string          `json:"target,omitempty"` // 中文图纸的目标语言（空/en=英语，vi=越南语…，见 lang.go）
	Engine      string          `json:"engine"`
	OutDir      string          `json:"outDir"`
	UseMemory   *bool           `json:"useMemory,omitempty"` // 本次翻译是否使用历史沉淀记忆库
	MemAdded    int             `json:"memAdded,omitempty"`  // 本次任务新增沉淀入库的专业词条数
	MemTotal    int             `json:"memTotal,omitempty"`  // 沉淀后本地记忆库总词条数
	Status      string          `json:"status"`              // queued running waiting_ai waiting_finalize done error interrupted canceled
	Stage       string          `json:"stage"`
	Progress    float64         `json:"progress"`
	ETA         string          `json:"eta,omitempty"`      // 预计剩余时间，例如 "约 4分12秒"
	SlowWarn    bool            `json:"slowWarn,omitempty"` // 本地 AI 耗时过长建议切换云端 AI
	Files       []*FileTask     `json:"files"`
	Glossaries  []string        `json:"glossaries"`
	Entries     []*Entry        `json:"entries"`
	Report      string          `json:"report,omitempty"`
	Notes       string          `json:"notes,omitempty"`
	Err         string          `json:"err,omitempty"`
	Published   []publishedFile `json:"published,omitempty"`
	AIErrors    int             `json:"aiErrors"`

	mu    sync.Mutex
	logMu sync.Mutex
	// saveMu 单独串行化 job.json 的落盘，避免并发写同一个 .tmp 文件。
	saveMu sync.Mutex
	// deleted 标记任务已被用户删除，save() 见到它就不再落盘/重建目录。
	deleted atomic.Bool
	glo     *Glossary
	// Snapshot of the exact job.json opened after publication. Two edits on a
	// coarse filesystem can have the same timestamp and byte length.
	savedFile os.FileInfo
}

func (j *Job) shouldUseMemory(s Settings) bool {
	if j.UseMemory != nil {
		return *j.UseMemory
	}
	return s.UseMemory
}

var (
	activeMu sync.Mutex
	active   = map[string]*Job{}
	cancels  = map[string]context.CancelFunc{}
)

func jobDir(id string) string { return filepath.Join(dataDir, "jobs", id) }

// safeJobPath 返回 jobs 目录下的安全路径，非法 id 返回空串。
// 供 os.RemoveAll 这类破坏性操作使用，作为 jobDir 的最后一道防线。
func safeJobPath(id string) string {
	if !safeJobID(id) {
		return ""
	}
	return jobDir(id)
}

// jobIDRe 是任务号的规范格式：20261209-101439-290（用于展示/校验提示）。
var jobIDRe = regexp.MustCompile(`^\d{8}-\d{6}-\d{3}$`)

// safeJobID 判断 id 是否能安全用于拼接路径。
//
// 安全动机：jobDir(id) 直接拼接 id，若不校验，POST /api/job/delete?id=..
// 会让 os.RemoveAll 删掉整个 CADTrans_data；id=..\..\..\victim 可删任意目录。
//
// 权衡：这里只拒绝「会造成路径逃逸」的字符，不强制任务号格式。
// 强制格式会误伤历史遗留 ID 和测试用例，防护该以「不能逃出 jobs 目录」为准。
func safeJobID(id string) bool {
	if id == "" || id == "." || id == ".." || !filepath.IsLocal(id) || strings.TrimRight(id, ". ") != id {
		return false
	}
	if len(id) > 128 {
		return false
	}
	// 拒绝路径分隔符、盘符、通配与控制字符
	if strings.ContainsAny(id, `/\:*?"<>|`) {
		return false
	}
	for _, r := range id {
		if r < 0x20 {
			return false
		}
	}
	// 兜底：拼接后必须仍位于 jobs 目录内
	base, err := filepath.Abs(filepath.Join(dataDir, "jobs"))
	if err != nil {
		return false
	}
	target, err := filepath.Abs(jobDir(id))
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// requireJobID 校验请求里的 id，非法时直接写错误响应并返回 false。
func requireJobID(w http.ResponseWriter, id string) bool {
	if id == "" {
		writeErr(w, fmt.Errorf("id 不能为空"))
		return false
	}
	if !safeJobID(id) {
		writeErr(w, fmt.Errorf("任务号不合法: %s", id))
		return false
	}
	return true
}

// jobFolderName 生成任务输出子文件夹名：「第一张图名[等N个]_日期-时间」。
// 去掉 Windows 文件名不允许的字符，名字过长时截短。
func jobFolderName(files []string, id string) string {
	name := ""
	if len(files) > 0 {
		b := filepath.Base(files[0])
		name = strings.TrimSuffix(b, filepath.Ext(b))
	}
	if len(files) > 1 {
		name += fmt.Sprintf("等%d个", len(files))
	}
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	rs := []rune(strings.TrimSpace(name))
	if len(rs) > 40 {
		rs = rs[:40]
	}
	name = strings.TrimRight(string(rs), ". ")
	if name == "" {
		name = "CADTrans"
	}
	return name + "_" + id
}

// Reserve atomically even if two helper processes start within a millisecond.
func reserveJobID() (string, error) {
	if err := os.MkdirAll(filepath.Join(dataDir, "jobs"), 0700); err != nil {
		return "", err
	}
	now := time.Now()
	for i := 0; i < 10000; i++ {
		stamp := now.Add(time.Duration(i) * time.Millisecond)
		id := stamp.Format("20060102-150405") + fmt.Sprintf("-%03d", stamp.Nanosecond()/1e6)
		if isMarkedDeleted(id) {
			continue
		}
		if err := os.Mkdir(jobDir(id), 0700); err == nil {
			return id, nil
		} else if !os.IsExist(err) {
			return "", err
		}
	}
	return "", fmt.Errorf("任务编号被占用，请稍后重试")
}

func newJob(files []string, outDir, dir, engine string, glos []string, useMem ...*bool) (*Job, error) {
	if len(files) == 0 {
		return nil, fmt.Errorf("没有要翻译的 DWG 文件")
	}
	s := getSettings()
	if dir == "" {
		dir = s.Direction
	}
	if !validDirection(dir) {
		return nil, fmt.Errorf("不认识的翻译方向「%s」（可用：auto / zh2en / en2zh / zh2vi 等）", dir)
	}
	dir, target := splitDirection(dir)
	if engine == "" {
		engine = s.Engine
	}
	if outDir == "" {
		outDir = s.OutputDir
	}
	if outDir == "" {
		exe, _ := os.Executable()
		outDir = defaultOutputDir(filepath.Dir(exe))
	}
	outDir, err := resultFolder(outDir)
	if err != nil {
		return nil, err
	}
	if glos == nil {
		glos = s.Glossaries
	}
	var um *bool
	if len(useMem) > 0 && useMem[0] != nil {
		b := *useMem[0]
		um = &b
	} else {
		b := s.UseMemory
		um = &b
	}
	if engine != "external" && engine != "api" && engine != "none" && engine != "paste" {
		return nil, fmt.Errorf("不支持的翻译方式")
	}
	// Do not publish a new dependency between another job's final reference
	// check and removal. Validate the DWGs inside the same critical section.
	unlockRefs, err := lockReferences()
	if err != nil {
		return nil, err
	}
	defer unlockRefs()
	for _, path := range files {
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(path), ".dwg") {
			return nil, fmt.Errorf("找不到可用的 DWG 图纸：%s", path)
		}
	}
	id, err := reserveJobID()
	if err != nil {
		return nil, err
	}
	// 每个任务的成果放进输出目录下自己的子文件夹（图名_日期-时间），
	// 好找，也不会和别的任务的同名文件混在一起。
	outDir = filepath.Join(outDir, jobFolderName(files, id))
	j := &Job{ID: id, Created: time.Now().Format("2006-01-02 15:04:05"), Direction: dir, Target: target, Engine: engine,
		OutDir: outDir, UseMemory: um, RunRevision: 1, Status: "queued", Stage: "排队中", Glossaries: glos}
	for i, f := range files {
		j.Files = append(j.Files, &FileTask{Src: f, Name: filepath.Base(f), Status: "等待",
			Work: filepath.Join(workRoot, id, fmt.Sprintf("f%d", i+1))})
	}
	j.Name = strings.TrimSuffix(j.Files[0].Name, filepath.Ext(j.Files[0].Name))
	if len(files) > 1 {
		j.Name += fmt.Sprintf(" 等%d个", len(files))
	}
	if err := j.save(); err != nil {
		return nil, err
	}
	activeMu.Lock()
	active[id] = j
	activeMu.Unlock()
	return j, nil
}

func (j *Job) save() error { return j.persist() }

func loadJob(id string) (*Job, error) {
	if !safeJobID(id) {
		return nil, fmt.Errorf("任务号无效")
	}
	// 已删除的任务不再从 active 返回，避免删除后仍被当作存活任务推进
	if isMarkedDeleted(id) {
		return nil, fmt.Errorf("任务不存在: %s", id)
	}
	activeMu.Lock()
	cached, ok := active[id]
	activeMu.Unlock()
	if ok {
		// GUI and connector processes cache different Job objects. Comparing
		// timestamps alone can leave the editor showing an old revision.
		diskPath := filepath.Join(jobDir(id), "job.json")
		if st, err := savedJobInfo(diskPath); err == nil {
			cached.mu.Lock()
			file := cached.savedFile
			cached.mu.Unlock()
			if !sameHistoryVersion(file, st) {
				return readJobFile(diskPath)
			}
			return cached, nil
		}
		return nil, fmt.Errorf("任务不存在或已被移除")
	}
	return readJobFile(filepath.Join(jobDir(id), "job.json"))
}

func readJobFile(p string) (*Job, error) {
	var snapshot historySnapshot
	st, err := snapshot.read(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("任务不存在: %s", filepath.Base(filepath.Dir(p)))
		}
		return nil, fmt.Errorf("无法读取任务 %s，请检查文件和访问权限", filepath.Base(filepath.Dir(p)))
	}
	j := &Job{}
	if err := json.Unmarshal(snapshot.Bytes(), j); err != nil {
		return nil, err
	}
	for _, e := range j.Entries {
		if e != nil && e.SrcCore == "" && strings.ContainsAny(e.Src, "\\{}%<>^\t") {
			if m := mask(e.Src); len(m.Toks) > 0 {
				e.SrcCore = m.Core
			}
		}
	}
	j.savedFile = st
	return j, nil
}

// The history menu is ordered by last save. A resumed older job may be
// newer than every freshly created job. Use the same order in all menus.
const recentJobLimit = 50

func orderedHistory(dir string) []historyFile {
	entries := historyFiles(dir)
	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].file.ModTime().After(entries[j].file.ModTime())
	})
	return entries
}

func recentHistory() []historyFile {
	entries := orderedHistory(filepath.Join(dataDir, "jobs"))
	return entries[:min(len(entries), recentJobLimit)]
}

func latestJob() *Job {
	for _, file := range recentHistory() {
		if j, err := loadJob(file.name); err == nil {
			return j
		}
	}
	return nil
}

// jobSummary 是任务列表接口需要的轻量字段集合。
type jobSummary struct {
	Engine     string  `json:"engine,omitempty"`
	Example    bool    `json:"example,omitempty"`
	HandoffID  string  `json:"handoffId,omitempty"`
	Revision   int64   `json:"revision"`
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Created    string  `json:"created"`
	Direction  string  `json:"direction"`
	Target     string  `json:"target,omitempty"`
	Status     string  `json:"status"`
	Stage      string  `json:"stage"`
	Progress   float64 `json:"progress"`
	ETA        string  `json:"eta"`
	OutDir     string  `json:"outDir"`
	FileCount  int     `json:"fileCount"`
	EntryCount int     `json:"entryCount"`
	MemAdded   int     `json:"memAdded"`
	MemTotal   int     `json:"memTotal"`
	Err        string  `json:"err"`
}

type summaryCacheEntry struct {
	file    os.FileInfo
	summary jobSummary
}

var (
	summaryMu    sync.Mutex
	summaryCache = map[string]summaryCacheEntry{}
)

// Recent history shows the 50 most recently modified records. Exit checks and
// MCP handoff lookup still need the entire history, including older jobs.
func listJobSummaries() []jobSummary { return summariesWithLimit(recentJobLimit) }

func summariesWithLimit(limit int) []jobSummary {
	dir := filepath.Join(dataDir, "jobs")
	summaryMu.Lock()
	defer summaryMu.Unlock()
	ents := orderedHistory(dir)
	live := make(map[string]bool, len(ents))
	for _, e := range ents {
		live[e.name] = true
	}
	if limit > 0 && len(ents) > limit {
		ents = ents[:limit]
	}

	out := make([]jobSummary, 0, len(ents))
	var snapshot historySnapshot
	for _, e := range ents {
		if c, ok := summaryCache[e.name]; ok && sameHistoryVersion(c.file, e.file) {
			out = append(out, c.summary)
			continue
		}
		record, err := snapshot.summary(filepath.Join(dir, e.name, "job.json"))
		if err != nil {
			delete(summaryCache, e.name)
			continue
		}
		summaryCache[e.name] = record
		out = append(out, record.summary)
	}
	// A 50-item poll must not evict older records needed by the next exit check.
	for k := range summaryCache {
		if !live[k] {
			delete(summaryCache, k)
		}
	}
	return out
}

func (j *Job) logf(f string, a ...any) {
	line := time.Now().Format("15:04:05 ") + fmt.Sprintf(f, a...)
	// 已删除的任务不再落盘日志：OpenFile 的 O_CREATE 会把刚被 RemoveAll 的
	// 任务目录重新建出来，导致「删了却还在磁盘上留残骸」。
	if !j.deleted.Load() && !isMarkedDeleted(j.ID) {
		j.logMu.Lock()
		if fh, err := os.OpenFile(filepath.Join(jobDir(j.ID), "job.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644); err == nil {
			fh.WriteString(line + "\n")
			fh.Close()
		}
		j.logMu.Unlock()
	}
	// A GUI launcher and many stdio clients do not drain child stderr.
	// Filling the pipe in a long batch would stop the job after a few KB.
	// The file and /api/job already carry these messages.
	if cmdMode == "run" {
		fmt.Println(line)
	}
}

func (j *Job) logTail(n int64) string {
	j.logMu.Lock()
	defer j.logMu.Unlock()
	f, err := os.Open(filepath.Join(jobDir(j.ID), "job.log"))
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	if st.Size() > n {
		f.Seek(st.Size()-n, 0)
	}
	b, _ := io.ReadAll(f)
	// The tail limit is in bytes. Never show the middle of a Chinese character.
	if st.Size() > n {
		for len(b) > 0 && !utf8.RuneStart(b[0]) {
			b = b[1:]
		}
	}
	return string(b)
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (j *Job) stage(st string, p float64) {
	j.mu.Lock()
	j.Stage, j.Progress = st, p
	j.mu.Unlock()
	j.logf("== %s", st)
	j.save()
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	os.MkdirAll(filepath.Dir(dst), 0755)
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// ---------------- 1. 提取 + 匹配 ----------------

func fmtDur(d time.Duration) string {
	sec := int(d.Seconds())
	if sec <= 0 {
		return "即将完成"
	}
	if sec < 60 {
		return fmt.Sprintf("约 %d 秒", sec)
	}
	return fmt.Sprintf("约 %d分%02d秒", sec/60, sec%60)
}

func (j *Job) Prepare(ctx context.Context) error {
	s := getSettings()
	all := map[string]int{}
	for i, f := range j.Files {
		var szMB float64 = 5.0
		if st, err := os.Stat(f.Src); err == nil {
			szMB = float64(st.Size()) / (1024 * 1024)
		}
		perFileSec := max(8, int(szMB*2.2+6))
		estSec := perFileSec * (len(j.Files) - i)
		j.mu.Lock()
		f.Status = "正在提取"
		j.ETA = fmtDur(time.Duration(estSec) * time.Second)
		f.Stage = fmt.Sprintf("AutoCAD 正在解析文字实体 (图纸大小 %.1fMB，预计 %d 秒)...", szMB, perFileSec)
		f.Progress = 0.35
		etaStr := j.ETA
		j.mu.Unlock()
		j.stage(fmt.Sprintf("提取文字 [%d/%d]：%s (AutoCAD 后台解析中，预计耗时 %s)", i+1, len(j.Files), f.Name, etaStr), 0.02+0.2*float64(i)/float64(len(j.Files)))
		t0 := time.Now()
		r, err := j.prepareFile(ctx, f, i, false)
		if err != nil {
			j.mu.Lock()
			f.Status, f.Err, f.Stage = "失败", err.Error(), "提取失败"
			j.mu.Unlock()
			return fmt.Errorf("%s：%w", f.Name, err)
		}
		j.mu.Lock()
		f.Status = "已提取"
		ver := f.Ver
		f.Stage = fmt.Sprintf("已提取 %d 处文字 (AutoCAD %s, 耗时 %.1fs)", len(r.Ents), r.AcadVer, time.Since(t0).Seconds())
		f.Progress = 1.0
		j.mu.Unlock()
		j.logf("📐 %s：DWG %s 格式，提取到 %d 个文字实体，用时 %.1fs（AutoCAD %s，%s）", f.Name, ver, len(r.Ents), time.Since(t0).Seconds(), r.AcadVer, r.Enc)
		for _, e := range r.Ents {
			all[e.Text]++
		}
	}
	// 自动判断方向
	if j.Direction != "zh2en" && j.Direction != "en2zh" {
		zh, en := 0, 0
		for t := range all {
			c := mask(t).Core
			if needsTrans(c, "zh2en") {
				zh++
			} else if needsTrans(c, "en2zh") {
				en++
			}
		}
		dir := "zh2en"
		if zh*3 < en {
			dir = "en2zh"
		}
		j.mu.Lock()
		j.Direction = dir
		j.mu.Unlock()
		j.logf("自动判断方向：%s（含中文 %d 条 / 英文 %d 条）", dirName(dir), zh, en)
	}
	j.stage("匹配对照表 / 记忆库", 0.25)
	useMem := j.shouldUseMemory(s)
	foreign := j.foreign()
	g, mem := buildGlossary(j.Glossaries, useMem && !foreign, j.logf)
	if useMem && foreign {
		// 外语任务用自己语言的记忆库（memory_vi.tsv 等），不能混用中英记忆库
		mem = getMemoryGlossaryFor(j.Target)
	}
	if foreign {
		j.logf("🌐 目标语言：%s。中英对照表只作为给 AI 的词义参考，不直接填进图纸；英文图签规则不使用", j.target().Name)
	}
	if useMem {
		j.logf("🧠 [历史知识库] 已启用历史沉淀记忆库（当前共 %d 条专业词参与匹配）", len(mem.ZhEn))
	} else {
		j.logf("🧠 [历史知识库] 本次任务已设为【不使用】历史沉淀记忆库，仅使用对照表与 AI 翻译")
	}
	j.mu.Lock()
	j.glo = g
	j.MemTotal = len(getMemoryGlossaryFor(j.memLang()).ZhEn)
	dir := j.Direction
	j.mu.Unlock()

	var keys []string
	for t := range all {
		keys = append(keys, t)
	}
	sort.Strings(keys)
	var entries []*Entry
	cnt := map[string]int{}
	for _, t := range keys {
		m := mask(t)
		if !needsTrans(m.Core, dir) {
			if dir == "zh2en" && hasFull(m.Core) && !hasCJK(m.Core) {
				e := &Entry{ID: len(entries), Src: t, Count: all[t]}
				j.setTransWithSettings(e, fullToHalf(m.Core), "规则", 1, "", s)
				entries = append(entries, e)
				cnt["规则"]++
			}
			continue
		}
		e := &Entry{ID: len(entries), Src: t, Count: all[t]}
		if len(m.Toks) > 0 {
			e.SrcCore = m.Core
		}
		if len(m.Toks) == 0 {
			if v, ok := j.gloLookup(g, m.Core, dir); ok {
				j.setTransWithSettings(e, v, "对照表", 1, "", s)
				cnt["对照表"]++
			} else if useMem {
				if v, ok := mem.lookup(m.Core, dir); ok {
					j.setTransWithSettings(e, v, "记忆库", 0.95, "", s)
					cnt["记忆库"]++
				}
			}
			if e.Dst == "" && !foreign {
				if v, ok := matchDrawingPattern(m.Core, dir); ok {
					j.setTransWithSettings(e, v, "规则", 0.99, "标准图签/页码卷册规则", s)
					cnt["规则"]++
				}
			}
		}
		entries = append(entries, e)
	}
	n := 0
	for _, e := range entries {
		if e.Dst == "" {
			n++
		}
	}
	j.mu.Lock()
	j.Entries = entries
	for _, f := range j.Files {
		f.ToTrans = 0
	}
	j.mu.Unlock()
	j.logf("唯一待译 %d 条：对照表命中 %d，记忆库命中 %d，规则 %d，剩余 %d 条交给 AI", len(entries), cnt["对照表"], cnt["记忆库"], cnt["规则"], n)
	return j.save()
}

func dirName(d string) string {
	if d == "en2zh" {
		return "英译中"
	}
	return "中译英"
}

// plain 去掉格式码，用于显示和算宽度
func plain(s string) string {
	return codeRe.ReplaceAllStringFunc(s, func(t string) string {
		switch {
		case t == "\t" || t == `\P` || t == `\N` || t == `\X` || t == `\~` || t == "^J":
			return " "
		case t == `\{`:
			return "{"
		case t == `\}`:
			return "}"
		case t == `\\`:
			return `\`
		case strings.EqualFold(t, "%%c"):
			return "Ø"
		case strings.EqualFold(t, "%%d"):
			return "°"
		case strings.EqualFold(t, "%%p"):
			return "±"
		case t == "<>":
			return t
		case strings.HasPrefix(t, `\S`):
			return strings.NewReplacer(`\S`, "", ";", "", "^", "/", "#", "/").Replace(t)
		}
		return ""
	})
}

func calcWidthFactor(widthRatio, aiSuggest float64, s Settings) float64 {
	mode := s.WidthMode
	if mode == "" {
		mode = "auto"
	}
	if mode == "off" || widthRatio <= 1.08 {
		return 1.0
	}
	preset := s.WidthPreset
	if preset <= 0.3 || preset > 1.0 {
		preset = 0.85
	}
	if mode == "lock" {
		if widthRatio >= 1.18 {
			return preset
		}
		return 1.0
	}
	// mode == "auto"：基于真实 CAD 几何宽度比的反比例自适应压缩曲线 (1.00 / widthRatio)，最低可压至 0.42
	curveWF := clampFloat(1.00/widthRatio, 0.42, 0.95)
	if aiSuggest >= 0.42 && aiSuggest < 0.98 {
		return minFloat(aiSuggest, curveWF)
	}
	return curveWF
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func updateEntryFlags(e *Entry, s Settings, direction ...string) {
	if e == nil {
		return
	}
	var fl []string
	if e.Dst == "" {
		fl = append(fl, "未翻译")
	} else {
		e.WidthFactor = calcWidthFactor(e.Width, e.AIWidth, s)
		if e.Conf < s.ReviewConf {
			fl = append(fl, "不确定")
		}
		if e.Width >= s.WidthWarn {
			fl = append(fl, "超框风险")
		}
		if hasFormatIssue(e) {
			fl = append(fl, "格式码")
		}
		if issue := parameterFlag(e.Src, e.Dst); issue != "" {
			fl = append(fl, issue)
		}
		if len(direction) > 0 {
			if issue := translationLanguageFlag(e, direction[0]); issue != "" {
				fl = append(fl, issue)
			}
		}
	}
	e.Flags = strings.Join(fl, ",")
}

func (j *Job) setTransWithSettings(e *Entry, core, origin string, conf float64, note string, s Settings) {
	m := mask(e.Src)
	core = translationCore(m, strings.TrimSpace(core))
	dst, ok := expandCore(m, core)
	if core == "" {
		dst, ok = "", true
	}
	e.PHFail = !ok
	e.Dst, e.DstCore, e.Origin, e.Conf, e.Note = dst, core, origin, conf, note
	e.Width = cadVisualWidth(plain(dst)) / maxFloat(2.0, cadVisualWidth(plain(e.Src)))
	updateEntryFlags(e, s, j.aiDir())
}

func (j *Job) setTrans(e *Entry, core, origin string, conf float64, note string) {
	j.setTransWithSettings(e, core, origin, conf, note, getSettings())
}

// isSemanticallyClose 判断译文是否已经包含术语表的核心词根/近义表达（避免因为单复数或近义词死板重审）
func isSemanticallyClose(dst, want string) bool {
	dl := strings.ToLower(strings.TrimSpace(dst))
	wl := strings.ToLower(strings.TrimSpace(want))
	if dl == "" || wl == "" {
		return true
	}
	if strings.Contains(dl, wl) || strings.Contains(wl, dl) {
		return true
	}
	// 常见工程同义词组（双向）
	synGroups := [][]string{
		{"earthing", "grounding", "ground", "earth"},
		{"disconnector", "isolator", "isolating switch", "disconnect switch"},
		{"switchgear", "switchboard", "cubicle", "panel", "cabinet"},
		{"surge arrester", "lightning arrester", "arrester"},
		{"busbar", "bus", "busway", "bus duct"},
		{"circuit breaker", "breaker", "mccb", "acb", "mcb"},
		{"current transformer", "ct"},
		{"voltage transformer", "potential transformer", "vt", "pt"},
		{"terminal", "terminal block", "tb"},
		{"auxiliary", "aux"},
		{"distribution", "dist"},
		{"transformer", "xfmr", "tr"},
		{"drawing", "dwg", "drg"},
		{"specification", "spec"},
		{"photovoltaic", "pv", "bipv"},
	}
	for _, grp := range synGroups {
		wIn, dIn := false, false
		for _, w := range grp {
			if strings.Contains(wl, w) {
				wIn = true
			}
			if strings.Contains(dl, w) {
				dIn = true
			}
		}
		if wIn && dIn {
			return true
		}
	}
	// 词干重叠检查：如果 want 中 >=50% 的实词（或前 4 字母词干）已在 dst 中出现，视为合理变体
	words := strings.FieldsFunc(wl, func(r rune) bool { return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) })
	if len(words) > 0 {
		hit := 0
		for _, w := range words {
			stem := w
			if len(stem) > 5 {
				stem = stem[:len(stem)-1] // 去复数 s 等
			}
			if len(stem) >= 3 && strings.Contains(dl, stem) {
				hit++
			}
		}
		if float64(hit)/float64(len(words)) >= 0.5 {
			return true
		}
	}
	return false
}

func (j *Job) issues(e *Entry, s Settings) []string {
	var is []string
	if e.Conf < s.ReviewConf {
		is = append(is, fmt.Sprintf("low confidence %.2f: %s", e.Conf, e.Note))
	}
	if hasFormatIssue(e) {
		is = append(is, "placeholders ⟦n⟧ missing or duplicated — keep every placeholder exactly once")
	}
	if strings.Contains(e.Flags, "参数") {
		is = append(is, "verify all numeric values, signs, units and device tags against the source")
	}
	if strings.Contains(e.Flags, "未翻译") || strings.Contains(e.Flags, "语种") {
		is = append(is, "check for untranslated source text or a wrong target language, preserving necessary international abbreviations")
	}
	if e.Width >= s.WidthWarn {
		is = append(is, fmt.Sprintf("too long (%.1fx the original width) — shorten with standard drawing abbreviations", e.Width))
	}
	// 只有当置信度偏低 (<0.88) 且与术语表连词根/同义词都不沾边时，才提示术语复核
	// 译成英语以外的语言时，中英对照表里的英文不能拿来和译文比对，跳过术语复核提示
	if j.glo != nil && e.Conf < 0.88 && !j.foreign() {
		core := mask(e.Src).Core
		for _, t := range j.glo.hints([]string{core}, j.Direction, 6) {
			want := t.En
			if j.Direction == "en2zh" {
				want = t.Zh
			}
			if !isSemanticallyClose(e.DstCore, want) {
				is = append(is, fmt.Sprintf("reference glossary suggestion: %s = %s (use if appropriate in context)", t.Zh, t.En))
			}
		}
	}
	return is
}

// ---------------- 2. AI 翻译 + 自检 ----------------

func (j *Job) TranslateAI(ctx context.Context) error {
	s := getSettings()
	j.mu.Lock()
	var pending []*Entry
	for _, e := range j.Entries {
		if strings.TrimSpace(e.Dst) == "" && e.Origin != "人工" {
			pending = append(pending, e)
		}
	}
	if len(pending) == 0 {
		j.mu.Unlock()
		return ctx.Err()
	}
	if strings.TrimSpace(s.BaseURL) == "" || strings.TrimSpace(s.Model) == "" {
		j.mu.Unlock()
		return fmt.Errorf("没有配置 AI 接口，请在设置中填写 Base URL 和模型名")
	}
	if j.glo == nil {
		j.glo, _ = buildGlossary(j.Glossaries, false, nil)
	}
	j.mu.Unlock()
	ai := newAI(s)
	if err := j.aiPass(ctx, ai, s, pending, false, 0.3, 0.55); err != nil {
		return err
	}

	j.mu.Lock()
	var review []*Entry
	for _, e := range pending {
		if e.Origin == "AI" && len(j.issues(e, s)) > 0 {
			review = append(review, e)
		}
	}
	j.mu.Unlock()
	if len(review) > 0 {
		j.logf("🔍 AI 自检：%d 条需要复核", len(review))
		if err := j.aiPass(ctx, ai, s, review, true, 0.55, 0.75); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// 复核可失败，已成功保存的第一轮译文仍然允许用户手动校对。
			j.logf("⚠️ AI 复核未完成，已保留原译文，请人工校对：%v", err)
		}
	}
	return j.save()
}

// 只重试缺失的条目或确实超限的批次。鉴权、网络、ID 错乱和格式错误
// 不能通过拆批解决。最多拆两层，避免一个失败请求扩散到整张图。
func (j *Job) runBatchRecursive(ctx context.Context, ai *aiClient, s Settings, b []*Entry, review bool, name, bLabel string, depth int) (map[*Entry]aiItem, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.AutoThrottle && getSystemStats().IsMemLow {
		if !sleepCtx(ctx, 2*time.Second) {
			return nil, ctx.Err()
		}
	}
	j.mu.Lock()
	glo, dir, aiDir := j.glo, j.Direction, j.aiDir()
	items := make([]aiItem, len(b))
	texts := make([]string, len(b))
	for i, e := range b {
		texts[i] = mask(e.Src).Core
		items[i] = aiItem{I: i, S: texts[i]}
		if review {
			items[i].T = e.DstCore
			items[i].X = strings.Join(j.issues(e, s), "; ")
		}
	}
	j.mu.Unlock()
	var hints []Term
	if glo != nil {
		hints = glo.hints(texts, dir, 60)
	}
	res, err := ai.run(ctx, aiDir, review, items, hints)
	if err != nil && err != errAITooLong {
		return nil, err
	}
	out := make(map[*Entry]aiItem, len(res))
	var missing []*Entry
	for i, e := range b {
		if it, ok := res[i]; ok && strings.TrimSpace(it.T) != "" {
			out[e] = it
		} else {
			missing = append(missing, e)
		}
	}
	if len(missing) == 0 {
		return out, nil
	}
	if len(b) <= 1 || depth >= 2 {
		if err == nil {
			err = fmt.Errorf("仍有 %d 条未返回有效译文", len(missing))
		}
		return out, err
	}
	j.logf("🔧 [%s] 第 %s 批仅补译缺失的 %d 条（第 %d 次拆分）", name, bLabel, len(missing), depth+1)
	size := (len(missing) + 1) / 2
	for i := 0; i < len(missing); i += size {
		next := missing[i:min(i+size, len(missing))]
		part, err := j.runBatchRecursive(ctx, ai, s, next, review, name, fmt.Sprintf("%s.%d", bLabel, i/size+1), depth+1)
		for e, r := range part {
			out[e] = r
		}
		if err != nil {
			return out, err
		}
	}
	if len(out) != len(b) {
		return out, fmt.Errorf("本批仍有 %d 条未翻译", len(b)-len(out))
	}
	return out, nil
}

func (j *Job) aiPass(ctx context.Context, ai *aiClient, s Settings, list []*Entry, review bool, p0, p1 float64) error {
	if len(list) == 0 {
		return nil
	}
	bs := max(5, s.BatchSize)
	local := isLocalURL(s.BaseURL)
	if local && bs > 20 {
		bs = 15
	}
	name := "AI 翻译"
	if review {
		name = "AI 复核"
		bs = max(5, bs/2)
	}
	conc := max(1, min(s.Concurrency, 16))
	if local || s.AutoThrottle && getSystemStats().IsMemLow {
		conc = 1
	}
	batches := (len(list)-1)/bs + 1
	j.mu.Lock()
	j.Stage, j.Progress = fmt.Sprintf("%s：%d 条，%d 批", name, len(list), batches), p0
	j.mu.Unlock()
	if err := j.save(); err != nil {
		return err
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	var stop atomic.Bool
	var firstErr error
	var totalDur time.Duration
	done, missed := 0, 0
	sem := make(chan struct{}, conc)
	for i := 0; i < len(list); i += bs {
		sem <- struct{}{}
		if stop.Load() || ctx.Err() != nil {
			<-sem
			break
		}
		wg.Add(1)
		go func(b []*Entry, num int) {
			defer func() { <-sem; wg.Done() }()
			started := time.Now()
			label := fmt.Sprintf("%d/%d", num, batches)
			j.logf("🚀 [%s] 正在处理第 %s 批（%d 条）", name, label, len(b))
			results, err := j.runBatchRecursive(ctx, ai, s, b, review, name, label, 0)
			if err == nil && len(results) != len(b) {
				err = fmt.Errorf("第 %s 批缺少译文", label)
			}
			if err != nil {
				stop.Store(true)
			}
			dur := time.Since(started).Round(100 * time.Millisecond)
			mu.Lock()
			defer mu.Unlock()
			done++
			totalDur += dur
			if err != nil {
				missed += len(b) - len(results)
				if firstErr == nil {
					firstErr = err
				}
				j.logf("⚠️ [%s] 第 %s 批只收到 %d/%d 条有效结果：%v", name, label, len(results), len(b), err)
			} else {
				j.logf("✅ [%s] 第 %s 批收到 %d 条译文，用时 %s", name, label, len(results), dur)
			}
			j.mu.Lock()
			if err != nil {
				j.AIErrors++
			}
			for e, r := range results {
				if e.Origin == "人工" || review && e.Origin != "AI" || !review && e.Dst != "" {
					continue
				}
				next := *e
				next.AIWidth = r.W
				origin := "AI"
				if review {
					origin = "AI复核"
				}
				j.setTransWithSettings(&next, r.T, origin, r.C, r.N, s)
				if review && translationBlock(&next, false) != "" && translationBlock(e, false) == "" {
					continue
				}
				*e = next
			}
			avg := totalDur / time.Duration(done)
			eta := avg * time.Duration(batches-done) / time.Duration(conc)
			j.ETA = fmtDur(eta)
			if local && (eta > 8*time.Minute || avg > 45*time.Second) && batches-done >= 3 {
				j.SlowWarn = true
			}
			j.Progress = p0 + (p1-p0)*float64(done)/float64(batches)
			j.Stage = fmt.Sprintf("%s：已处理 %d/%d 批，预计剩余 %s", name, done, batches, j.ETA)
			j.mu.Unlock()
			if saveErr := j.save(); saveErr != nil {
				stop.Store(true)
				firstErr = saveErr
			}
		}(list[i:min(i+bs, len(list))], i/bs+1)
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if firstErr != nil {
		missed += max(0, len(list)-done*bs)
		return fmt.Errorf("%s未完成，%d 条待处理：%w", name, missed, firstErr)
	}
	return nil
}

// fileExists 判断路径是否已存在（含目录）。
func fileExists(p string) bool {
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

// samePath 判断两个路径是否指向同一个文件（大小写与相对形式不敏感）。
func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return a == b
	}
	return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
}

// isDrawingCodeOrNoisy 判断词条是否属于图号、设备位号、坐标编号、纯型号、非专业词或长说明段落，防止污染通用中英术语记忆库
func isDrawingCodeOrNoisy(zh, en string) bool {
	return !isTerminology(zh, en)
}

func manualMemoryPairsLocked(j *Job) [][2]string {
	return j.memoryPairsLocked(true, 0)
}

func (j *Job) memoryPairsLocked(manual bool, minConf float64) [][2]string {
	var pairs [][2]string
	for _, e := range j.Entries {
		if e == nil || e.Dst == "" || (e.Origin == "人工") != manual {
			continue
		}
		if !manual && (e.Conf < minConf || (e.Origin != "AI" && e.Origin != "AI复核" && e.Origin != "外部AI")) {
			continue
		}
		if strings.Contains(e.Flags, "未翻译") || strings.Contains(e.Flags, "不确定") || strings.Contains(e.Flags, "格式") || strings.Contains(e.Flags, "参数") || strings.Contains(e.Flags, "语种") || hasFormatIssue(e) {
			continue
		}
		m := mask(e.Src)
		if len(m.Toks) > 0 {
			continue
		}
		zh, en := strings.TrimSpace(m.Core), strings.TrimSpace(e.DstCore)
		if j.Direction == "en2zh" {
			zh, en = en, zh
		}
		zh = cleanZhOCR(zh)
		en = strings.Join(strings.Fields(en), " ")
		if validMemoryTerm(zh, en, j.memLang()) {
			pairs = append(pairs, [2]string{zh, en})
		}
	}
	return pairs
}

// 只在用户确认且回写成功后调用。人工修订独立于自动学习开关，优先写入。
// 旧的同义词或自动译文不会覆盖新校对，磁盘写入失败也不虚增数量。
func (j *Job) updateMemory(s Settings) (int, int) {
	j.mu.Lock()
	lang := j.memLang()
	manual := manualMemoryPairsLocked(j)
	var automatic [][2]string
	if s.CloudAutoMem {
		automatic = j.memoryPairsLocked(false, maxFloat(0.80, s.ReviewConf))
	}
	j.mu.Unlock()
	added, err := storeMemoryPairs(lang, manual, automatic)
	if err != nil {
		j.logf("⚠️ 记忆库未完整写入，已保留校对结果：%v", err)
	}
	total := len(getMemoryGlossaryFor(lang).ZhEn)
	j.mu.Lock()
	j.MemAdded += added
	j.MemTotal = total
	j.mu.Unlock()
	if added > 0 {
		j.logf("🧠 [知识库沉淀] 本次新增或修订 %d 条专业术语，记忆库现有 %d 条。", added, total)
	}
	return added, total
}

// Run 完整流程
func (j *Job) Run(ctx context.Context) {
	j.mu.Lock()
	// 每次运行都必须把进度类字段清零。
	// 历史缺陷：这里只重置了 Status/Err，Progress 与 ETA 会沿用上一次运行的
	// 残留值——任务被中途取消（进度停在 0.62）后点重试，进度条会从 62% 继续跳，
	// 而不是从 0 重新开始；ETA 还显示着上一次的「约 3分20秒」。
	j.Status, j.Err = "running", ""
	j.Progress, j.ETA = 0, ""
	j.SlowWarn = false
	j.AIErrors = 0
	// 第一张图可能本来就是空图。已存在的词条和人工校对不能因重试而重建。
	needPrep := len(j.Entries) == 0
	j.mu.Unlock()
	err := func() error {
		if needPrep {
			if err := j.Prepare(ctx); err != nil {
				return err
			}
		}
		j.mu.Lock()
		pending := 0
		for _, e := range j.Entries {
			if strings.TrimSpace(e.Dst) == "" && e.Origin != "人工" {
				pending++
			}
		}
		engine := j.Engine
		name := j.Name
		j.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		if pending > 0 {
			switch engine {
			case "api":
				if err := j.TranslateAI(ctx); err != nil {
					return err
				}
			case "paste":
				j.mu.Lock()
				if ctx.Err() != nil {
					j.mu.Unlock()
					return ctx.Err()
				}
				fileTaskStageLocked(j)
				j.mu.Unlock()
				j.logf("已提取 %d 条待译文字。等待本机助手写入译文或手动填写，未联系外部服务。", pending)
				return j.save()
			case "external":
				j.mu.Lock()
				if ctx.Err() != nil {
					j.mu.Unlock()
					return ctx.Err()
				}
				j.Status, j.Stage, j.Progress = "waiting_ai", fmt.Sprintf("等待外部 AI 翻译（%d 条）", pending), 0.5
				j.mu.Unlock()
				j.logf("等待外部 AI（MCP / 命令行）提交译文：任务号 %s", j.ID)
				return j.save()
			case "none":
				// 只查词库，未命中的内容保留原文。
			default:
				return fmt.Errorf("未识别的翻译方式，请重新选择")
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		j.mu.Lock()
		if ctx.Err() != nil {
			j.mu.Unlock()
			return ctx.Err()
		}
		setReadyForReviewLocked(j)
		stage := j.Stage
		j.mu.Unlock()
		if err := j.save(); err != nil {
			return err
		}
		notifyWindows("CADTrans 任务待校对", fmt.Sprintf("图纸「%s」%s", name, stage))
		return nil
	}()
	if err != nil {
		j.mu.Lock()
		if ctx.Err() != nil {
			j.Status, j.Stage = "canceled", "已取消"
		} else {
			j.Status, j.Err, j.Stage = "error", err.Error(), "出错"
		}
		j.mu.Unlock()
		j.logf("❌ %v", err)
		j.save()
	}
}

// ---------------- 任务队列（AutoCAD 一次跑一个） ----------------

var queue = make(chan *Job, 100)

// pushQueue 是唯一允许向 queue 投递的入口。
// 它负责清掉该任务上一轮的「取消」标记——否则取消过的任务会永远进不了
// worker（历史缺陷 P0-2：标记只在 enqueue 里清，而 GUI 的「确认回写」与
// 「保存并重算」两条路径直接 queue <- j 绕过了清理，表现为用户点回写却被
// 静默改成「已取消」）。
func pushQueue(j *Job) {
	clearCanceled(j.ID)
	queue <- j
}

func enqueue(j *Job) error {
	j.mu.Lock()
	j.Status, j.Stage = "queued", "排队中"
	j.RunRevision = j.Revision + 1
	// 一进排队就清掉上一轮的进度与 ETA。
	// 历史缺陷：重置只发生在 worker 真正开跑之后，于是排在别人后面时
	// 界面仍显示着上一次的 `queued 排队中 progress 0.3 eta 约 8 秒`。
	j.Progress, j.ETA = 0, ""
	j.mu.Unlock()
	if err := j.save(); err != nil {
		return err
	}
	activeMu.Lock()
	active[j.ID] = j
	activeMu.Unlock()
	pushQueue(j)
	return nil
}

func worker() {
	for j := range queue {
		// 出队后必须重新判定是否该跳过，而且不能只看手里这个对象：
		// 「重试」入队的是从磁盘新读出的一份副本（不在 active 里），
		// cancelJob / markDeleted 改的是 active 里那份和全局标记，
		// 副本上的 Status/deleted 都还是入队时的旧值。
		// 因此这里同时查：全局删除标记 + 磁盘上的最新状态。
		if j.deleted.Load() || isMarkedDeleted(j.ID) {
			activeMu.Lock()
			if active[j.ID] == j {
				delete(active, j.ID)
			}
			activeMu.Unlock()
			continue
		}
		skip := isMarkedCanceled(j.ID)
		if !skip {
			if disk, err := readJobFile(filepath.Join(jobDir(j.ID), "job.json")); err == nil {
				disk.mu.Lock()
				j.mu.Lock()
				skip = disk.Status != "queued" || disk.Revision != j.Revision
				j.mu.Unlock()
				disk.mu.Unlock()
			} else {
				skip = true
			}
		}
		if !skip {
			j.mu.Lock()
			skip = j.Status == "canceled" || j.Status == "interrupted"
			j.mu.Unlock()
		}
		if skip {
			activeMu.Lock()
			if active[j.ID] == j {
				delete(active, j.ID)
			}
			activeMu.Unlock()
			// 这里绝对不能 save()。
			// 历史缺陷（P1-1）：曾经写过 j.Status="canceled" + save()，结果把
			// 「重试」刚刚写下的 queued 覆盖成 canceled ——队列里若已有重试项，
			// 它出队时又会读到 canceled 再次跳过，于是「取消 → 重试」这个最常见
			// 的操作组合永久失效。跳过只是丢弃本队列项，不应改变持久状态。
			continue
		}
		release, err := acquireLocalTask(j.ID)
		if err != nil {
			activeMu.Lock()
			if active[j.ID] == j {
				delete(active, j.ID)
			}
			activeMu.Unlock()
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		activeMu.Lock()
		active[j.ID] = j
		cancels[j.ID] = cancel
		activeMu.Unlock()
		// A cancel may occur between the first queue check and registration
		// of our cancellation function. Re-check with the callback visible.
		j.mu.Lock()
		if j.Status != "queued" || isMarkedCanceled(j.ID) || j.deleted.Load() || ctx.Err() != nil {
			j.mu.Unlock()
			cancel()
			release()
			activeMu.Lock()
			delete(cancels, j.ID)
			if active[j.ID] == j {
				delete(active, j.ID)
			}
			activeMu.Unlock()
			continue
		}
		isResume := j.Stage == "继续生成"
		if isResume {
			// 续跑同样要清掉上一轮的进度与 ETA，否则进度条会从旧值起跳或卡住
			j.Status = "running"
			j.Progress = 0.75
			j.ETA = ""
			j.Err = ""
		}
		j.mu.Unlock()
		if isResume {
			// 续跑分支直接进 Finalize，必须同样登记回写中状态，
			// 否则 MCP 的 submit_translations 在 GUI 回写期间拦不住（见 #6）。
			trackFinalize(j.ID, true)
			if err := j.Finalize(ctx); err != nil {
				j.mu.Lock()
				if ctx.Err() != nil {
					j.Status, j.Stage = "canceled", "已取消"
				} else {
					j.Status, j.Err, j.Stage = "error", err.Error(), "出错"
				}
				j.mu.Unlock()
				j.logf("❌ %v", err)
				j.save()
			}
			trackFinalize(j.ID, false)
		} else {
			j.Run(ctx)
		}
		cancel()
		release()
		activeMu.Lock()
		delete(cancels, j.ID)
		// 任务跑完后必须从 active 缓存移除：loadJob 命中 active 时会直接返回
		// 进程内的对象而不读 job.json，若不清除，本进程会永远返回任务结束瞬间
		// 的旧快照（典型症状：界面进度停在 48%，而后台其实已 100%）。
		if active[j.ID] == j {
			delete(active, j.ID)
		}
		activeMu.Unlock()
	}
}

// Check the exact live object under its own lock. A worker can finish while
// the user is reading the dialog, or while we wait for the mutation lock.
func cancelJob(id string, from ...int64) error {
	activeMu.Lock()
	j, stop := active[id], cancels[id]
	activeMu.Unlock()
	if j == nil {
		var err error
		if j, err = loadJob(id); err != nil {
			return err
		}
	}
	j.mu.Lock()
	running := j.Status == "queued" || j.Status == "running"
	if !running && j.Status != "waiting_ai" {
		j.mu.Unlock()
		return errJobChanged
	}
	if len(from) > 0 {
		rev := from[0]
		if rev != j.Revision && (!running || j.RunRevision <= 0 || rev < j.RunRevision || rev > j.Revision) {
			j.mu.Unlock()
			return errJobChanged
		}
	}
	// Queued work may not yet have a cancel callback. Preserve the mark for
	// the worker's second check after it has registered itself.
	canceledMu.Lock()
	canceledIDs[id] = true
	canceledMu.Unlock()
	if stop != nil {
		stop()
	}
	j.Status, j.Stage = "canceled", "已取消"
	j.Progress, j.ETA = 0, ""
	j.mu.Unlock()
	j.logf("用户取消了任务")
	return j.save()
}

// markDeleted 标记任务已被删除，并清掉内存中的缓存引用。
// 删除时在磁盘记录成功移出历史目录后、清除缓存前调用。持久化仍需检查磁盘版本。
func markDeleted(id string) {
	// 先全局记账，任何路径后续查询都能看到「已删除」
	markedMu.Lock()
	markedDeleted[id] = true
	markedMu.Unlock()

	activeMu.Lock()
	j := active[id]
	cancelFn := cancels[id]
	delete(active, id)
	delete(cancels, id)
	activeMu.Unlock()

	// 关键：必须先取消 ctx 再丢弃句柄。
	// 历史缺陷（P1-4）：原实现只 delete(cancels, id) 不调用 cancelFn，
	// 于是「删除正在回写的任务」时 ctx 永远不 done，worker 继续跑完 AutoCAD、
	// 继续写 DWG，甚至因为 Finalize 的工作副本恢复逻辑把已删目录重建回来。
	if cancelFn != nil {
		cancelFn()
	}
	if j != nil {
		j.deleted.Store(true)
	}
}

var (
	markedMu      sync.Mutex
	markedDeleted = map[string]bool{}

	canceledMu  sync.Mutex
	canceledIDs = map[string]bool{}
)

func isMarkedDeleted(id string) bool {
	markedMu.Lock()
	defer markedMu.Unlock()
	return markedDeleted[id]
}

// isMarkedCanceled 判断任务在本次会话中是否被取消过。
func isMarkedCanceled(id string) bool {
	canceledMu.Lock()
	defer canceledMu.Unlock()
	return canceledIDs[id]
}

// clearCanceled 在任务被重新入队排队时清除取消标记。
func clearCanceled(id string) {
	canceledMu.Lock()
	delete(canceledIDs, id)
	canceledMu.Unlock()
}
