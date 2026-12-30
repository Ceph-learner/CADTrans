package main

// 检测只使用软件自己的入口和专属目录。不能由 IDE 推断安装了插件，
// 也不能由浏览器、收藏夹或同名模型推断用户有某个桌面客户端。
import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

const (
	modeDirect = "direct"
	modeManual = "manual"
	modeFiles  = "files"

	assistantDirectoryEvidence = "配置目录"
)

// mcpFiles 是唯一允许写入的文件清单，其他线索只用于显示对应教程。
type assistantSpec struct {
	id, name, mode string
	mcpFiles       []string
	requireFile    bool     // 多用途目录 / 多客户端共享根目录，仅有目录不足以选中目标文件
	alternates     []string // 其他优先级或旧版本文件。存在时交给用户核对
	overrides      []string // 配置根目录可自定义，绝不跟随环境变量写到未知位置
	dirs, files    []string // 本机使用痕迹，只看存在性，不读取内容
	programs       []string // 仅限常规安装根下的精确相对路径
	commands       []string // 仅对当前 PATH 的本地绝对路径做定点文件检查，绝不运行
	names          []string // Windows 卸载清单的准确显示名
}

type assistantScope struct {
	home, roaming, local string
	install, bins        []string
	system               bool
}

func (s assistantScope) catalog() []assistantSpec {
	at := func(base string) func(...string) []string {
		return func(names ...string) []string {
			if base == "" {
				return nil
			}
			paths := make([]string, 0, len(names))
			for _, name := range names {
				paths = append(paths, filepath.Join(base, filepath.FromSlash(name)))
			}
			return paths
		}
	}
	home, roaming := at(s.home), at(s.roaming)
	return []assistantSpec{
		// 办公版 WorkBuddy 与 WorkBuddy AI 分用两个用户根。WorkBuddy Code 属于下方的 CodeBuddy。
		{id: "workbuddy", name: "WorkBuddy", mode: modeDirect,
			mcpFiles:   home(".workbuddy/mcp.json", ".workbuddy-ai/mcp.json"),
			alternates: home(".workbuddy/.mcp.json", ".workbuddy-ai/.mcp.json"),
			programs:   []string{"WorkBuddy/WorkBuddy.exe", "Tencent/WorkBuddy/WorkBuddy.exe"},
			names:      []string{"Tencent WorkBuddy", "腾讯 WorkBuddy", "WorkBuddy AI"}},
		// 豆包电脑版通过「操作电脑」处理文件，不写入本地 MCP 配置。
		{id: "doubao", name: "豆包", mode: modeFiles, dirs: roaming("Doubao"), programs: []string{"Doubao/Doubao.exe", "Doubao/Application/Doubao.exe"}, names: []string{"Doubao"}},
		{id: "codex", name: "Codex", mode: modeManual, dirs: append(home(".codex"), roaming("Codex")...),
			programs: []string{"Codex/Codex.exe"}, commands: []string{"codex"}, names: []string{"OpenAI Codex"}},
		// DeepSeek Harness 的连接器由插件管理，无可直接写入的通用 MCP 文件。
		{id: "deepseekharness", name: "DeepSeek Harness", mode: modeManual,
			programs: []string{"DeepSeek Harness/DeepSeek Harness.exe"}},
		{id: "kiro", name: "Kiro", mode: modeDirect, mcpFiles: home(".kiro/settings/mcp.json"),
			dirs: append(home(".kiro"), roaming("Kiro")...), programs: []string{"Kiro/Kiro.exe"}, commands: []string{"kiro", "kiro-cli"}},
		{id: "cursor", name: "Cursor", mode: modeDirect, mcpFiles: home(".cursor/mcp.json"),
			dirs: roaming("Cursor"), programs: []string{"Cursor/Cursor.exe"}, commands: []string{"cursor"}},
		{id: "windsurf", name: "Windsurf", mode: modeDirect, requireFile: true,
			mcpFiles: append(roaming("devin/mcp_config.json"), home(".codeium/windsurf/mcp_config.json")...),
			dirs:     append(roaming("Windsurf"), home(".codeium/windsurf")...), programs: []string{"Windsurf/Windsurf.exe"}, commands: []string{"windsurf"}},
		// .gemini 也被 Antigravity 使用。只看共享根目录会误报 Gemini CLI。
		{id: "gemini", name: "Gemini CLI", mode: modeDirect, mcpFiles: home(".gemini/settings.json"), requireFile: true,
			overrides: []string{"GEMINI_CLI_HOME"}, commands: []string{"gemini"}},
		// 此文件还存登录和项目状态。只检查存在性，不读取和备份用户资料。
		{id: "claudecode", name: "Claude Code", mode: modeManual, files: home(".claude.json"), dirs: home(".claude"),
			commands: []string{"claude"}, names: []string{"Claude Code for Windows"}},
		{id: "claude", name: "Claude Desktop", mode: modeDirect, mcpFiles: roaming("Claude/claude_desktop_config.json"),
			programs: []string{"Claude/Claude.exe"}, names: []string{"Claude"}},
		{id: "cline", name: "Cline", mode: modeDirect, requireFile: true, overrides: []string{"CLINE_MCP_SETTINGS_PATH"},
			mcpFiles: append(roaming("Code/User/globalStorage/saoudrizwan.claude-dev/settings/cline_mcp_settings.json"),
				home(".cline/data/settings/cline_mcp_settings.json")...),
			dirs:     append(roaming("Code/User/globalStorage/saoudrizwan.claude-dev"), home(".cline/data")...),
			commands: []string{"cline"}, programs: []string{"Cline/Cline.exe"}},
		{id: "trae", name: "TRAE", mode: modeManual, dirs: roaming("Trae/User"), programs: []string{"Trae/Trae.exe"}, commands: []string{"trae"}},
		{id: "traecn", name: "TRAE CN", mode: modeManual, dirs: roaming("Trae CN/User", "TraeCN/User"),
			programs: []string{"Trae CN/Trae CN.exe", "TraeCN/TraeCN.exe"}, commands: []string{"trae-cn"}, names: []string{"TraeCN", "Trae 国内版"}},
		{id: "codebuddy", name: "CodeBuddy", mode: modeDirect, mcpFiles: home(".codebuddy/mcp.json"),
			alternates: home(".codebuddy/.mcp.json"), overrides: []string{"CODEBUDDY_CONFIG_DIR"},
			dirs: roaming("CodeBuddy", "WorkBuddy Code"), programs: []string{"CodeBuddy/CodeBuddy.exe", "WorkBuddy Code/WorkBuddy Code.exe"},
			commands: []string{"codebuddy"}, names: []string{"CodeBuddy IDE", "CodeBuddy CN", "WorkBuddy Code", "WorkBuddy Code IDE", "WorkBuddy Code CN"}},
		{id: "lingma", name: "通义灵码 / Qoder CN", mode: modeDirect, requireFile: true,
			mcpFiles: home(".qoder-cn/mcp.json"),
			dirs:     append(home(".lingma", ".qoder-cn"), roaming("Lingma/User", "Qoder CN/User")...),
			programs: []string{"Lingma/Lingma.exe", "Qoder CN/Qoder CN.exe"}, names: []string{"Lingma", "Qoder CN", "通义灵码", "通义灵码 IDE"}},
		{id: "qoder", name: "Qoder", mode: modeManual, dirs: append(home(".qoder"), roaming("Qoder/User")...),
			programs: []string{"Qoder/Qoder.exe"}, commands: []string{"qoder", "qodercli"}},
		{id: "qwen", name: "Qwen Code", mode: modeDirect, requireFile: true, mcpFiles: home(".qwen/settings.json"),
			dirs: home(".qwen"), commands: []string{"qwen"}, overrides: []string{"QWEN_HOME"}},
		{id: "kimi", name: "Kimi Work", mode: modeFiles, dirs: roaming("Kimi"), programs: []string{"Kimi/Kimi.exe"}, names: []string{"Kimi", "Kimi 智能助手"}},
		{id: "kimicli", name: "Kimi Code CLI", mode: modeDirect, mcpFiles: home(".kimi-code/mcp.json"),
			overrides: []string{"KIMI_CODE_HOME", "KIMI_SHARE_DIR"}, dirs: home(".kimi"), commands: []string{"kimi", "kimi-code"}},
		{id: "tongyi", name: "千问电脑版", mode: modeFiles, dirs: roaming("Qianwen", "Tongyi"),
			programs: []string{"Qianwen/Qianwen.exe", "Tongyi/Tongyi.exe"}, names: []string{"千问", "通义千问", "Qianwen", "Qwen"}},
		{id: "cherry", name: "Cherry Studio", mode: modeManual, dirs: roaming("CherryStudio", "Cherry Studio"),
			programs: []string{"Cherry Studio/Cherry Studio.exe", "CherryStudio/Cherry Studio.exe"}, names: []string{"CherryStudio"}},
		{id: "chatbox", name: "Chatbox", mode: modeManual, dirs: roaming("Chatbox", "xyz.chatboxapp.app"),
			programs: []string{"Chatbox/Chatbox.exe"}, names: []string{"Chatbox AI"}},
		{id: "antigravity", name: "Antigravity", mode: modeDirect, requireFile: true,
			mcpFiles: home(".gemini/config/mcp_config.json"), alternates: home(".gemini/antigravity/mcp_config.json"),
			dirs:     append(home(".gemini/antigravity"), roaming("Antigravity")...),
			programs: []string{"Antigravity/Antigravity.exe"}, commands: []string{"agy", "antigravity"}, names: []string{"Google Antigravity"}},
		{id: "vscode", name: "VS Code / GitHub Copilot", mode: modeDirect, requireFile: true,
			mcpFiles: home(".copilot/mcp-config.json"), alternates: roaming("Code/User/mcp.json"), overrides: []string{"COPILOT_HOME"},
			dirs: roaming("Code/User"), programs: []string{"Microsoft VS Code/Code.exe"},
			commands: []string{"code"}, names: []string{"Microsoft Visual Studio Code", "Visual Studio Code"}},
		{id: "minimaxcode", name: "MiniMax Code", mode: modeFiles},
		{id: "mistral", name: "Mistral Vibe Code", mode: modeFiles, names: []string{"Mistral Vibe", "Mistral Vibe Desktop"}},
		{id: "lmstudio", name: "LM Studio", mode: modeManual, dirs: append(home(".lmstudio"), roaming("LM Studio")...),
			programs: []string{"LM Studio/LM Studio.exe", "LM-Studio/LM Studio.exe"}, commands: []string{"lms"}},
		{id: "openclaw", name: "OpenClaw", mode: modeManual, dirs: home(".openclaw"), commands: []string{"openclaw"}},
		{id: "opencode", name: "OpenCode", mode: modeManual, dirs: append(home(".config/opencode", ".opencode"), roaming("ai.opencode.desktop")...),
			programs: []string{"OpenCode/OpenCode.exe"}, commands: []string{"opencode"}, names: []string{"OpenCode Desktop"}},
	}
}

func cleanAssistantPath(p string) string {
	p = strings.Trim(strings.TrimSpace(p), "\"")
	if p == "" || !filepath.IsAbs(p) || strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return ""
	}
	p = filepath.Clean(p)
	if filepath.Dir(p) == p || !assistantLocalDrive(p) {
		return ""
	}
	return p
}

// A private profile used by a test, virtualized install or another account
// must not fall back to the signed-in user's real config or registry.
func assistantEnvironment() assistantScope {
	return assistantRoots(true)
}

func assistantRoots(includePrograms bool) assistantScope {
	home, _ := os.UserHomeDir()
	home = cleanAssistantPath(home)
	s := assistantScope{home: home, system: assistantSystemProfile(home)}
	inside := func(root, p string) bool {
		if root == "" || filepath.Dir(root) == root {
			return false
		}
		rel, e := filepath.Rel(root, p)
		return e == nil && filepath.IsLocal(rel)
	}
	allowed := func(v string) string {
		p := cleanAssistantPath(v)
		if p == "" {
			return ""
		}
		if s.system || inside(home, p) || inside(s.local, p) || inside(s.roaming, p) {
			return p
		}
		// The QA harness places USERPROFILE, APPDATA, LOCALAPPDATA and TEMP
		// as siblings below one temporary directory.
		base := filepath.Dir(home)
		if temp := cleanAssistantPath(os.Getenv("TEMP")); temp != "" && filepath.Dir(temp) == base &&
			filepath.Dir(p) == base && filepath.Dir(base) != base {
			return p
		}
		return ""
	}
	s.roaming = allowed(os.Getenv("APPDATA"))
	s.local = allowed(os.Getenv("LOCALAPPDATA"))
	if !includePrograms {
		return s
	}
	var seen = map[string]bool{}
	add := func(list *[]string, root string, sub ...string) {
		if root == "" {
			return
		}
		p := filepath.Join(append([]string{root}, sub...)...)
		key := strings.ToLower(p)
		if seen[key] {
			return
		}
		seen[key] = true
		*list = append(*list, p)
	}
	add(&s.install, s.local, "Programs")
	add(&s.install, s.local)
	for _, key := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432"} {
		add(&s.install, allowed(os.Getenv(key)))
	}
	seen = map[string]bool{}
	add(&s.bins, home, ".local", "bin")
	add(&s.bins, s.roaming, "npm")
	add(&s.bins, s.local, "Microsoft", "WindowsApps")
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if len(s.bins) >= 80 {
			break
		}
		add(&s.bins, allowed(p))
	}
	// Skip missing and redirected PATH entries once, before probing individual commands.
	s.bins = slices.DeleteFunc(s.bins, func(p string) bool { return !assistantDir(p) })
	return s
}

func assistantFile(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Lstat(p)
	return err == nil && st.Mode().IsRegular() && !isRedirectedFile(st)
}

func assistantDir(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Lstat(p)
	return err == nil && st.IsDir() && !isRedirectedFile(st)
}

// Configuration files can contain other servers' secrets. Reject directories,
// non-regular files and redirected paths before opening, backing up or replacing.
func validateAssistantConfig(p string) error {
	if cleanAssistantPath(p) == "" {
		return errors.New("没有可安全更新的本地配置路径")
	}
	for dir := filepath.Dir(p); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if !assistantDir(dir) {
			return errors.New("配置目录不可用或已重定向，请在助手中手动连接")
		}
	}
	st, err := os.Lstat(p)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !st.Mode().IsRegular() || isRedirectedFile(st) {
		return errors.New("配置不是本地普通文件，请在助手中手动连接")
	}
	if st.Size() > maxAssistantFile {
		return errors.New("配置过大，已保留原文件，请在助手中手动连接")
	}
	return nil
}

const maxAssistantFile int64 = 8 << 20

// Only an unambiguous existing configuration or its dedicated folder can be
// selected. An installation record and a CLI name alone are never write targets.
func resolveAssistantConfig(a assistantSpec) mcpClientCfg {
	c := mcpClientCfg{ID: a.id, Name: a.name, Mode: a.mode}
	if a.mode != modeDirect {
		return c
	}
	var exists, folders []string
	var conflict bool
	for _, p := range a.mcpFiles {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			exists = append(exists, p)
		} else if !a.requireFile && assistantDir(filepath.Dir(p)) {
			folders = append(folders, p)
		}
	}
	for _, p := range a.alternates {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			conflict = true
		}
	}
	// 卸载后可能留下空目录、设备标识或日志。第一次创建 WorkBuddy 配置时，
	// 必须能在候选根下找到启动记录。扫描、提交和原子替换前都走这里复核。
	// 安装记录只供展示，不能据此推断当前用户使用的配置根。
	if a.id == "workbuddy" && !conflict && len(exists) == 0 {
		launched := slices.ContainsFunc(folders, func(target string) bool {
			return assistantFile(filepath.Join(filepath.Dir(target), "last-launch.json"))
		})
		if !launched {
			c.Mode = modeManual
			return c
		}
	}
	switch {
	case conflict || len(exists)+len(folders) > 1:
		c.Found, c.Mode, c.DetectedBy = true, modeManual, "配置文件"
		c.Err = "发现多套或其他版本的配置，请在助手中核对实际使用的位置"
		if a.id == "workbuddy" {
			if !conflict && len(exists) == 0 {
				c.DetectedBy = assistantDirectoryEvidence
			}
			c.Err = "发现多套目录或其他格式的配置。请从 WorkBuddy 的「插件 → MCP 服务器」打开正在使用的配置。"
		}
		return c
	case len(exists) == 1:
		c.Path, c.DetectedBy = exists[0], "用户配置"
	case len(folders) == 1:
		if a.id == "workbuddy" {
			// 没有专用文件时，部分版本沿用共享配置。新建 mcp.json 可能遮住原有工具。
			// 只看共享文件是否存在，既不解析它，也不跟随环境变量访问自定义目录。
			home := filepath.Dir(filepath.Dir(folders[0]))
			_, err := os.Lstat(filepath.Join(home, ".codebuddy.json"))
			if !os.IsNotExist(err) || strings.TrimSpace(os.Getenv("CODEBUDDY_CONFIG_DIR")) != "" {
				c.Found, c.Mode, c.DetectedBy = true, modeManual, assistantDirectoryEvidence
				c.Err = "WorkBuddy 可能沿用共享配置。请在「插件 → MCP 服务器」中手动添加，保留已有工具。"
				return c
			}
		}
		c.Path, c.DetectedBy = folders[0], assistantDirectoryEvidence
	default:
		return c
	}
	c.Found = true
	for _, key := range a.overrides {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			c.Mode, c.Path, c.Err = modeManual, "", "检测到自定义配置位置，请在助手中手动连接"
			return c
		}
	}
	if err := validateAssistantConfig(c.Path); err != nil {
		c.Mode, c.Path, c.Err = modeManual, "", err.Error()
	}
	return c
}

var appSuffix = regexp.MustCompile(`(?i)(?:\s+\((?:user|machine|system|x64|x86|64-bit|32-bit|用户|系统)\)|\s+(?:v|version\s*)?[0-9]+(?:\.[0-9]+){1,4})+$`)

func assistantNameKey(name string) string {
	return strings.ToLower(appSuffix.ReplaceAllString(strings.TrimSpace(name), ""))
}

type assistantRegistration struct {
	displayNames map[string]bool
	appPaths     map[string]string
	packages     map[string]bool // exact current-user MSIX package families, keyed by assistant ID
}

// DeepSeek Harness 的桌面安装证据优先。单独的 dsh 命令或空目录不具备唯一性。
// 只检查启动器和产品文件是否存在，不读取脚本、配置、会话、凭据或环境变量中的自定义目录。
func (s assistantScope) deepSeekHarnessEvidence() string {
	root := filepath.Join(s.home, ".dsh")
	hasRoot := s.home != "" && assistantDir(root)
	for _, bin := range s.bins {
		if !hasRoot && !assistantFile(filepath.Join(bin, "node_modules", "@deepseek-ai", "dsh", "package.json")) {
			continue
		}
		if runtime.GOOS == "windows" {
			if assistantFile(filepath.Join(bin, "dsh.ps1")) || assistantFile(filepath.Join(bin, "dsh.cmd")) || assistantFile(filepath.Join(bin, "dsh.exe")) {
				return "命令行"
			}
		} else if st, err := os.Lstat(filepath.Join(bin, "dsh")); err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0 {
			return "命令行"
		}
	}
	if s.roaming != "" && assistantDir(filepath.Join(s.roaming, "@deepseek-ai", "dsh-desktop")) {
		return assistantDirectoryEvidence
	}
	if hasRoot && (assistantDir(filepath.Join(root, "profiles")) || assistantFile(filepath.Join(root, "cordis.patch.yml"))) {
		return assistantDirectoryEvidence
	}
	return ""
}

func (s assistantScope) evidence(a assistantSpec, registry assistantRegistration) string {
	if registry.packages[a.id] {
		return "应用包"
	}
	for _, prog := range a.programs {
		exe := strings.ToLower(filepath.Base(prog))
		if p := registry.appPaths[exe]; p != "" && strings.EqualFold(filepath.Base(p), exe) && assistantFile(p) {
			return "应用注册"
		}
		for _, dir := range s.install {
			if assistantFile(filepath.Join(dir, filepath.FromSlash(prog))) {
				return "安装目录"
			}
		}
	}
	for _, name := range append([]string{a.name}, a.names...) {
		if registry.displayNames[assistantNameKey(name)] {
			return "安装清单"
		}
	}
	if a.id == "deepseekharness" {
		return s.deepSeekHarnessEvidence()
	}
	for _, cmd := range a.commands {
		for _, bin := range s.bins {
			if runtime.GOOS == "windows" {
				for _, ext := range []string{".exe", ".cmd", ".bat", ".ps1"} {
					if assistantFile(filepath.Join(bin, cmd+ext)) {
						return "命令行"
					}
				}
			} else if p := filepath.Join(bin, cmd); assistantFile(p) {
				if st, err := os.Stat(p); err == nil && st.Mode().Perm()&0111 != 0 {
					return "命令行"
				}
			}
		}
	}
	for _, p := range a.files {
		if assistantFile(p) {
			return "用户配置"
		}
	}
	for _, p := range a.dirs {
		if assistantDir(p) {
			return assistantDirectoryEvidence
		}
	}
	return ""
}

func (s assistantScope) clients(registry assistantRegistration) []mcpClientCfg {
	defs := s.catalog()
	out := make([]mcpClientCfg, 0, len(defs))
	for _, a := range defs {
		c := resolveAssistantConfig(a)
		// Installation evidence wins over a leftover config. This is a display
		// hint only. Never upgrade a write mode or derive a target from it.
		source := s.evidence(a, registry)
		if c.Found {
			if source != "" && source != assistantDirectoryEvidence && source != "用户配置" {
				c.DetectedBy = source
			}
		} else {
			c.DetectedBy = source
			c.Found = source != ""
			if c.Found && c.Mode == modeDirect {
				c.Mode = modeManual
			}
		}
		out = append(out, c)
	}
	return out
}

func mcpClientDefs() []mcpClientCfg {
	s := assistantEnvironment()
	var reg assistantRegistration
	if s.system {
		reg = assistantRegistrations(s.catalog())
	}
	return s.clients(reg)
}

// Rebuild the selected target at write time. Never accept paths from the client.
func selectedAssistant(id string) (mcpClientCfg, error) {
	for _, a := range assistantRoots(false).catalog() {
		if a.id != id {
			continue
		}
		c := resolveAssistantConfig(a)
		switch {
		case c.Err != "":
			return c, errors.New(c.Err)
		case id == "workbuddy" && !c.Found:
			return c, errors.New("无法确认 WorkBuddy 使用的配置目录。请先启动 WorkBuddy，在「插件 → MCP 服务器」打开用户配置，再重新检查")
		case c.Mode != modeDirect:
			return c, errors.New("此助手请按教程手动连接或使用提示词，未修改配置")
		case !c.Found || c.Path == "":
			return c, errors.New("未找到可更新的专用配置目录，请先启动助手或按教程手动连接")
		}
		return c, nil
	}
	return mcpClientCfg{}, errors.New("请先选择一个已识别的助手")
}
