package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Settings 全部可在界面「设置」里改，存在 数据目录/settings.json
type Settings struct {
	AcadPath          string   `json:"acadPath"`   // accoreconsole.exe，空=自动找最新
	OutVersion        string   `json:"outVersion"` // same/2004/2007/2010/2013/2018
	Codepage          int      `json:"codepage"`   // 老版本 AutoCAD ANSI 导出的代码页
	Direction         string   `json:"direction"`  // auto/zh2en/en2zh，也可写 zh2vi 等多语言值（见 lang.go）
	Engine            string   `json:"engine"`     // api/external/none
	BaseURL           string   `json:"baseUrl"`
	APIKey            string   `json:"apiKey"`
	Model             string   `json:"model"`
	JSONMode          bool     `json:"jsonMode"`
	Temperature       float64  `json:"temperature"`
	BatchSize         int      `json:"batchSize"`
	Concurrency       int      `json:"concurrency"`
	ReviewConf        float64  `json:"reviewConf"` // 置信度低于此值进入 AI 复核 / 标黄
	WidthWarn         float64  `json:"widthWarn"`  // 宽度比 >= 此值标红
	ExtraPrompt       string   `json:"extraPrompt"`
	Glossaries        []string `json:"glossaries"`
	UseMemory         bool     `json:"useMemory"`
	FixFonts          bool     `json:"fixFonts"`
	EnFont            string   `json:"enFont"` // 中译英英文字体："keep"=保持原样式；其余（含空）=把宋体/仿宋/黑体/天正等样式换成国标工程字 gbenor
	OutputDir         string   `json:"outputDir"`
	TimeoutMin        int      `json:"timeoutMin"`
	MemWarnPercent    int      `json:"memWarnPercent"`    // 默认 85，超过 85% 告警并自动降低并发
	AutoThrottle      bool     `json:"autoThrottle"`      // 默认 true，自动降频
	WidthMode         string   `json:"widthMode"`         // "auto" (程序+AI智能判断) / "lock" (锁定预设值) / "off" (不微调)
	WidthPreset       float64  `json:"widthPreset"`       // 默认 0.85
	MarkReview        bool     `json:"markReview"`        // 自动校对标记，只建在独立的不打印层
	BackupLayer       bool     `json:"backupLayer"`       // 默认 false，是否克隆原文到隐藏图层 CADTR_ORIGINAL
	CloudAutoMem      bool     `json:"cloudAutoMem"`      // 默认 true，云端AI高置信度自动沉淀纯术语进记忆库
	FontFamily        string   `json:"fontFamily"`        // 自定义界面字体
	GlassOpacity      float64  `json:"glassOpacity"`      // 毛玻璃卡片透明度 (0.60 ~ 1.00)
	DesktopNotify     *bool    `json:"desktopNotify"`     // Windows 桌面弹窗通知（nil/true=开启，false=静默）
	LayoutSchemes     []string `json:"layoutSchemes"`     // 中译英排版方案: ["smart", "wrap", "width", "mask", "rayfit"]
	LayoutSchemesEnZh []string `json:"layoutSchemesEnZh"` // 英译中排版方案: ["smart", "unbreak", "center", "expand", "asis"]
}

var (
	dataDir  string
	workRoot string
	setMu    sync.Mutex
	settings = initialSettings()
)

func initialSettings() Settings {
	return Settings{
		OutVersion: "same", Codepage: 936, Direction: "auto", Engine: "external", MarkReview: true,
		BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-flash", JSONMode: true,
		Temperature: 0.2, BatchSize: 60, Concurrency: 3, ReviewConf: 0.75, WidthWarn: 2.0,
		UseMemory: true, FixFonts: true, TimeoutMin: 30, MemWarnPercent: 85, AutoThrottle: true,
		WidthMode: "auto", WidthPreset: 0.85, BackupLayer: false, CloudAutoMem: true,
		FontFamily: "system", GlassOpacity: 0.74,
		LayoutSchemes:     []string{"smart"},
		LayoutSchemesEnZh: []string{"smart"},
	}
}

func writable(d string) bool {
	if os.MkdirAll(d, 0755) != nil {
		return false
	}
	f, err := os.CreateTemp(d, ".w")
	if err != nil {
		return false
	}
	f.Close()
	os.Remove(f.Name())
	return true
}

func initDirs() {
	exe, _ := os.Executable()
	exeDir := filepath.Dir(exe)

	// 安装版只把工作文件和上传副本放在程序旁。个人账户和旧历史保持原路径。
	localData := filepath.Join(exeDir, "CADTrans_data")
	installedCache = ""
	if installedMode() {
		installedCache = localData
		dataDir = installedDataDir()
		if !writable(dataDir) {
			initFailure = fmt.Errorf("个人数据目录不可写，请检查磁盘或文件夹权限。%s", dataDir)
			return
		}
	} else if hasCacheMarker(localData) {
		initFailure = fmt.Errorf("程序旁是安装版缓存，不能当作便携版资料。请使用安装包修复程序")
		return
	} else if writable(localData) {
		dataDir = localData
	}

	// 2. 检查是否有前台已启动实例注册信息
	var globalInstDir string
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		globalInstDir = filepath.Join(v, "CADTrans")
	} else if home, _ := os.UserHomeDir(); home != "" {
		globalInstDir = filepath.Join(home, ".cadtrans")
	}
	if dataDir == "" && globalInstDir != "" {
		if b, err := os.ReadFile(filepath.Join(globalInstDir, "instance.json")); err == nil {
			var inst struct {
				DataDir string `json:"dataDir"`
			}
			if json.Unmarshal(b, &inst) == nil && inst.DataDir != "" && !hasCacheMarker(inst.DataDir) && writable(inst.DataDir) {
				dataDir = inst.DataDir
			}
		}
	}

	// 3. 极少数情况软件所在目录只读时（如受限目录），回退至用户应用目录
	if dataDir == "" {
		var cands []string
		cands = append(cands, localData)
		if v := os.Getenv("LOCALAPPDATA"); v != "" {
			cands = append(cands, filepath.Join(v, "CADTrans"))
		}
		if home, _ := os.UserHomeDir(); home != "" {
			cands = append(cands, filepath.Join(home, ".cadtrans"))
		}
		for _, c := range cands {
			if writable(c) {
				dataDir = c
				break
			}
		}
	}

	if !filepath.IsAbs(dataDir) {
		initFailure = fmt.Errorf("没有可写的个人数据目录，请检查程序位置或当前账户的目录权限")
		return
	}
	// 4. 同步注册 instance.json 到 dataDir 与 globalInstDir，让外部 MCP 启动时能百分百定位到前台实例
	//
	// 关键顺序：必须在「覆盖 instance.json」之前先读出旧记录并探活。
	// 历史缺陷：这里直接把自己的 PID 写进去，之后 liveInstance() 读到的
	// 必然是自己，于是永远认为「没有别的实例在跑」，第二次启动 serve/gui
	// 就会把第一个实例正在跑的任务误标成「已中断」。
	prevPID, prevAlive := readInstancePID()
	otherInstanceAlive = prevAlive && prevPID != os.Getpid()

	// 只有常驻的服务型子命令（gui / serve）才写 instance.json。
	// 历史缺陷（P0-1）：initDirs 对所有子命令都写，于是 `--version`、
	// `CADTrans.exe mcp`（AI 客户端会频繁自动拉起）都会把 GUI 的存活记录
	// 覆盖成自己的短命 PID；GUI 的 PID 丢失后，下一个实例就会认为
	// 「没有别的实例」，把 GUI 正在跑的任务误标成「已中断」。
	// 这里只让真正的服务实例登记，其余子命令只读不写。
	if cmdMode == "gui" || cmdMode == "serve" || cmdMode == "" {
		instBytes, _ := json.Marshal(map[string]any{
			"dataDir": dataDir,
			"exeDir":  exeDir,
			"pid":     os.Getpid(),
			"mode":    cmdMode,
		})
		_ = atomicFile(filepath.Join(dataDir, "instance.json"), instBytes)
		if globalInstDir != "" {
			_ = os.MkdirAll(globalInstDir, 0755)
			_ = atomicFile(filepath.Join(globalInstDir, "instance.json"), instBytes)
		}
	}

	// Core Console receives absolute paths as Unicode command arguments. In
	// scripts, use DWGPREFIX and constant ASCII filenames under each job.
	workRoot = filepath.Join(cacheDirectory(), "work")
	if err := os.MkdirAll(filepath.Join(dataDir, "jobs"), 0700); err != nil {
		initFailure = fmt.Errorf("无法创建个人任务目录，请检查权限。%w", err)
		return
	}
	initFailure = reloadSettings()
	// 注意：cleanStaleJobs 不在这里调用。
	// 历史缺陷：initDirs 对所有子命令都执行它，于是运行 `CADTrans.exe --version`、
	// 或 AI 客户端自动拉起 `CADTrans.exe mcp`，都会把 GUI 进程正在跑的任务
	// 改写成「已中断（程序重启）」。用户随后点重试，同一任务被完整跑第二遍，
	// AI 费用翻倍。现在改由 main.go 只在 gui/serve 模式下、且确认没有别的
	// 存活实例时才调用。
}

// ---------------- 暂存文件与运行实例状态 ----------------

type StagedState struct {
	ExpectedHandoffID *string  `json:"expectedHandoffId,omitempty"`
	HandoffID         string   `json:"handoffId,omitempty"`
	Files             []string `json:"files"`
	Glossaries        []string `json:"glossaries"`
	Direction         string   `json:"direction,omitempty"`
	OutDir            string   `json:"outDir,omitempty"`
	UseMemory         *bool    `json:"useMemory,omitempty"`
	UpdatedAt         string   `json:"updatedAt,omitempty"`
}

var stagedMu sync.Mutex

func getStaged() StagedState {
	stagedMu.Lock()
	defer stagedMu.Unlock()
	b, err := os.ReadFile(filepath.Join(dataDir, "staged.json"))
	if err != nil {
		return StagedState{}
	}
	var s StagedState
	json.Unmarshal(b, &s)
	if s.OutDir != "" {
		exe, _ := os.Executable()
		s.OutDir = currentOutput(s.OutDir, filepath.Dir(exe))
	}
	var validFiles []string
	for _, f := range s.Files {
		if _, err := os.Stat(f); err == nil {
			validFiles = append(validFiles, f)
		}
	}
	s.Files = validFiles
	var validGlos []string
	for _, g := range s.Glossaries {
		if _, err := os.Stat(g); err == nil {
			validGlos = append(validGlos, g)
		}
	}
	s.Glossaries = validGlos
	return s
}

func saveStaged(s StagedState) error {
	stagedMu.Lock()
	defer stagedMu.Unlock()
	unlock, err := lockJobMutation("staged-selection")
	if err != nil {
		return fmt.Errorf("另一个窗口正在切换图纸，请刷新后再操作")
	}
	defer unlock()
	if s.ExpectedHandoffID != nil {
		var old StagedState
		b, err := os.ReadFile(filepath.Join(dataDir, "staged.json"))
		if err == nil {
			if e := json.Unmarshal(b, &old); e != nil {
				return e
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		if old.HandoffID != *s.ExpectedHandoffID {
			return fmt.Errorf("另一个窗口已更新待翻译图纸，本次未清空")
		}
		s.ExpectedHandoffID = nil
	}
	s.UpdatedAt = time.Now().Format("2006-01-02 15:04:05")
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return atomicFile(filepath.Join(dataDir, "staged.json"), b)
}

type InstanceInfo struct {
	PID       int    `json:"pid"`
	Port      int    `json:"port"`
	URL       string `json:"url"`
	DataDir   string `json:"dataDir"`
	Exe       string `json:"exe"`
	Version   string `json:"version"`
	Mode      string `json:"mode,omitempty"` // gui / serve；非服务型子命令不登记
	UpdatedAt string `json:"updatedAt"`
}

func registerInstance(port int, url string) {
	exe, _ := os.Executable()
	info := InstanceInfo{
		PID:       os.Getpid(),
		Port:      port,
		URL:       url,
		DataDir:   dataDir,
		Exe:       exe,
		Version:   appVersion,
		Mode:      cmdMode,
		UpdatedAt: time.Now().Format(time.RFC3339),
	}
	b, _ := json.MarshalIndent(info, "", "  ")
	_ = atomicFile(filepath.Join(dataDir, "instance.json"), b)

	// 同时在全局目录下备份一份 instance.json，方便其他位置启动的 MCP 快速找到
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		gDir := filepath.Join(v, "CADTrans")
		_ = os.MkdirAll(gDir, 0755)
		_ = atomicFile(filepath.Join(gDir, "instance.json"), b)
	} else if home, _ := os.UserHomeDir(); home != "" {
		gDir := filepath.Join(home, ".cadtrans")
		_ = os.MkdirAll(gDir, 0755)
		_ = atomicFile(filepath.Join(gDir, "instance.json"), b)
	}
}

func unregisterInstance() {
	removeOwned := func(p string) {
		b, e := os.ReadFile(p)
		var i InstanceInfo
		if e == nil && json.Unmarshal(b, &i) == nil && i.PID == os.Getpid() {
			_ = os.Remove(p)
		}
	}
	removeOwned(filepath.Join(dataDir, "instance.json"))
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		removeOwned(filepath.Join(v, "CADTrans", "instance.json"))
	} else if home, _ := os.UserHomeDir(); home != "" {
		removeOwned(filepath.Join(home, ".cadtrans", "instance.json"))
	}
}

// cleanStaleJobs 把「程序重启后残留的 running/queued」改写为 interrupted。
//
// 调用前提（很重要）：必须确认当前没有别的存活实例在跑同一批任务。
// 否则会把另一个进程正在进行的任务误标为已中断，用户重试就会重复执行、
// AI 费用翻倍。调用方负责判断，见 main.go。
func cleanStaleJobs() {
	if otherInstanceAlive {
		return
	}
	dir := filepath.Join(dataDir, "jobs")
	ds, _ := os.ReadDir(dir)
	seen := make([]os.FileInfo, len(ds))
	scanHistoryRanges(len(ds), func(lo, hi int) {
		buffer := make([]byte, 64<<10)
		for i := lo; i < hi; i++ {
			d := ds[i]
			if d.IsDir() && safeJobID(d.Name()) {
				seen[i] = possibleActiveHistory(filepath.Join(dir, d.Name(), "job.json"), buffer)
			}
		}
	})
	// 只并发读取。逐份重新确认快照、状态和持锁者后，才允许保存中断状态。
	for i, file := range seen {
		if file != nil {
			interruptStaleHistory(ds[i].Name(), file)
		}
	}
}

// liveInstance 重新检测是否还有别的存活实例（当前状态，非启动时快照）。
func liveInstance() (int, bool) {
	return readInstancePID()
}

// otherInstanceAlive 记录「启动时检测到已有别的实例存活」，
// 由 initDirs 在覆盖 instance.json 之前算好。供 prepareFreshStart 使用。
var otherInstanceAlive bool

// cmdMode 记录当前子命令（gui / serve / mcp / run / version / help），
// 由 main 在 initDirs 之前设置。用于决定是否登记 instance.json。
var cmdMode string

// readInstancePID 读出 instance.json 里记录的 PID 并探活。
// 必须在覆盖该文件之前调用。
func readInstancePID() (int, bool) {
	cands := []string{filepath.Join(dataDir, "instance.json")}
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		cands = append(cands, filepath.Join(v, "CADTrans", "instance.json"))
	} else if home, _ := os.UserHomeDir(); home != "" {
		cands = append(cands, filepath.Join(home, ".cadtrans", "instance.json"))
	}
	for _, p := range cands {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var inst InstanceInfo
		if json.Unmarshal(b, &inst) != nil || inst.PID <= 0 {
			continue
		}
		if inst.PID == os.Getpid() {
			continue
		}
		if processAlive(inst.PID) {
			return inst.PID, true
		}
	}
	return 0, false
}

// isCADTransImage 判断进程映像名是否属于 CADTrans：
// 与当前 exe 同名（用户可能改过文件名），或名字里含 cadtrans（不分大小写）。
func isCADTransImage(image string) bool {
	image = strings.TrimSpace(image)
	if image == "" {
		return false
	}
	if exe, err := os.Executable(); err == nil && strings.EqualFold(filepath.Base(exe), image) {
		return true
	}
	return strings.Contains(strings.ToLower(image), "cadtrans")
}

func normalizeSettings(s *Settings, exeDir string) {
	if s.OutVersion == "" {
		s.OutVersion = "same"
	}
	if s.Codepage == 0 {
		s.Codepage = 936
	}
	if s.Direction == "" {
		s.Direction = "auto"
	}
	if s.Engine == "" {
		s.Engine = "api"
	}
	if s.Temperature < 0 || s.Temperature > 2.0 {
		s.Temperature = 0.2
	}
	if s.BatchSize < 5 {
		s.BatchSize = 60
	} else if s.BatchSize > 200 {
		s.BatchSize = 200
	}
	if s.Concurrency < 1 {
		s.Concurrency = 3
	} else if s.Concurrency > 16 {
		s.Concurrency = 16
	}
	if s.ReviewConf <= 0.1 || s.ReviewConf >= 1.0 {
		s.ReviewConf = 0.75
	}
	if s.WidthWarn < 1.1 || s.WidthWarn > 10.0 {
		s.WidthWarn = 2.0
	}
	if s.TimeoutMin < 1 || s.TimeoutMin > 180 {
		s.TimeoutMin = 30
	}
	if s.MemWarnPercent < 50 || s.MemWarnPercent > 99 {
		s.MemWarnPercent = 85
	}
	if s.WidthMode == "" {
		s.WidthMode = "auto"
	}
	if s.WidthPreset < 0.45 || s.WidthPreset > 1.0 {
		s.WidthPreset = 0.85
	}
	if s.FontFamily == "" {
		s.FontFamily = "system"
	}
	if s.GlassOpacity < 0.55 || s.GlassOpacity > 1.0 {
		s.GlassOpacity = 0.74
	}
	if len(s.LayoutSchemes) == 0 {
		s.LayoutSchemes = []string{"smart"}
	}
	if len(s.LayoutSchemesEnZh) == 0 {
		s.LayoutSchemesEnZh = []string{"smart"}
	}
	s.OutputDir = currentOutput(s.OutputDir, exeDir)
}

// Settings can be saved by the GUI after the user has started an assistant.
// Decode into a new struct (including its slices) before publishing a change.
func reloadSettings() error {
	exe, _ := os.Executable()
	setMu.Lock()
	defer setMu.Unlock()
	path := filepath.Join(dataDir, "settings.json")
	next := initialSettings()
	b, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(b, &next); err != nil {
			return fmt.Errorf("设置文件读取失败，原文件已保留。%s: %w", path, err)
		}
		var flags map[string]json.RawMessage
		if json.Unmarshal(b, &flags) != nil || flags == nil {
			return fmt.Errorf("设置文件格式不正确，原文件已保留")
		}
		if _, ok := flags["markReview"]; !ok {
			migrateLayoutDefaults(&next)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("无法读取设置: %w", err)
	}
	normalizeSettings(&next, filepath.Dir(exe))
	settings = next
	return nil
}

func saveSettings(s Settings) error {
	exe, _ := os.Executable()
	exeDir := filepath.Dir(exe)
	normalizeSettings(&s, exeDir)
	b, _ := json.MarshalIndent(s, "", "  ")
	p := filepath.Join(dataDir, "settings.json")

	// 锁必须同时覆盖「内存赋值」与「落盘」两步。
	// 历史缺陷：原实现只在 setMu 保护下写了 settings 变量，文件写入与 Rename
	// 都在锁外，并发保存时会争抢同一个 settings.json.tmp ——在 Windows 上
	// 表现为共享冲突（rename 失败、甚至把配置写成半截），是真实的并发缺陷。
	setMu.Lock()
	defer setMu.Unlock()
	unlockRefs, err := lockReferences()
	if err != nil {
		return err
	}
	defer unlockRefs()
	// Old settings can refer to a disconnected or now-reserved path. Let the
	// user save unrelated changes until they choose a new output directory.
	if s.OutputDir != settings.OutputDir {
		if _, err := resultFolder(s.OutputDir); err != nil {
			return err
		}
	}
	if err := atomicFile(p, b); err != nil {
		return err
	}
	settings = s
	return nil
}

func getSettings() Settings {
	exe, _ := os.Executable()
	exeDir := filepath.Dir(exe)
	setMu.Lock()
	defer setMu.Unlock()
	s := settings
	s.Glossaries = append([]string(nil), settings.Glossaries...)
	s.LayoutSchemes = append([]string(nil), settings.LayoutSchemes...)
	s.LayoutSchemesEnZh = append([]string(nil), settings.LayoutSchemesEnZh...)
	normalizeSettings(&s, exeDir)
	return s
}

// ---------------- AutoCAD 探测 ----------------

var yearRe = regexp.MustCompile(`20\d\d`)

func acadYear(p string) int {
	m := yearRe.FindAllString(p, -1)
	if len(m) == 0 {
		return 0
	}
	y, _ := strconv.Atoi(m[len(m)-1])
	return y
}

// findAcad 列出本机所有 accoreconsole.exe，新版本在前
func findAcad() []string {
	if runtime.GOOS != "windows" {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, d := range "CDEFG" {
		for _, pf := range []string{`Program Files`, `Program Files (x86)`} {
			ms, _ := filepath.Glob(string(d) + `:\` + pf + `\Autodesk\*\accoreconsole.exe`)
			for _, m := range ms {
				k := strings.ToLower(m)
				if !seen[k] {
					seen[k] = true
					out = append(out, m)
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return acadYear(out[i]) > acadYear(out[j]) })
	return out
}

func acadPath() string {
	s := getSettings()
	if s.AcadPath != "" {
		if _, err := os.Stat(s.AcadPath); err == nil {
			return s.AcadPath
		}
	}
	if l := findAcad(); len(l) > 0 {
		return l[0]
	}
	return ""
}
