package main

// 安装版由 Setup 维护。便携版兼容同目录旧程序，更新程序和修改助手配置始终分开。
// 助手配置只写用户选择的那一项，写前先验证、备份，写后需让助手重新加载。

import (
	"bytes"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// buildVersionMarker 写进 exe 的版本标记：扫描同目录时不用运行别的 exe 就能读出它的版本。
var buildVersionMarker = "CADTRANS_BUILD_VERSION=" + appVersion + ";"

const canonicalExeName = "CADTrans.exe"

type exeCopy struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Version string `json:"version"`
	ModTime string `json:"modTime"`
	Size    int64  `json:"size"`
	Self    bool   `json:"self"`
	InUse   bool   `json:"inUse"`
	Best    bool   `json:"best"`
	mod     time.Time
	sum     string
}

var (
	markerTailRe = regexp.MustCompile(`^[0-9][0-9A-Za-z.\-]{0,23};`)
	// 只自动识别正式名称及旧便携版常见的版本号、下载重名后缀。
	oldProgramName     = regexp.MustCompile(`(?i)^cadtrans(?:[._ -]+v?[0-9]+(?:\.[0-9]+){0,3}(?:[-_ ]windows[-_ ](?:x64|amd64))?)?(?: *\([0-9]+\))?\.exe$`)
	portableBackupName = regexp.MustCompile(`(?i)^.*cadtrans.*_v[0-9a-z.旧-]+_[0-9]{8}-[0-9]{6}\.exe\.old$`)
)

func selfBuildVersion() string {
	return strings.TrimSuffix(strings.TrimPrefix(buildVersionMarker, "CADTRANS_BUILD_VERSION="), ";")
}

// 读取嵌入的版本号。检查更新时绝不启动同目录的其他程序。
func readExeVersion(_ string, b []byte) string {
	pre := []byte("CADTRANS_BUILD_VERSION=")
	for off := 0; off < len(b); {
		i := bytes.Index(b[off:], pre)
		if i < 0 {
			break
		}
		s := off + i + len(pre)
		end := s + 25
		if end > len(b) {
			end = len(b)
		}
		if m := markerTailRe.Find(b[s:end]); m != nil {
			return string(m[:len(m)-1])
		}
		off = s
	}
	return ""
}

// 同时检查文件名、脚本标记和主模块。安装包可能携带整个 CADTrans.exe。
func portableName(name string) bool {
	n := strings.ToLower(name)
	if !strings.HasSuffix(n, ".exe") || !strings.Contains(n, "cadtrans") {
		return false
	}
	for _, skip := range []string{"setup", "install", "unins", "安装", "卸载", "updater"} {
		if strings.Contains(n, skip) {
			return false
		}
	}
	return true
}
func portableProgram(b []byte) bool {
	if !bytes.Contains(b, []byte(">>>CADTR LOADED<<<")) {
		return false
	}
	info, err := buildinfo.Read(bytes.NewReader(b))
	return err == nil && info.Path == "cadtrans"
}

// cmpVersion 比较 1.0.10 / 1.0.9 这类版本号：a>b 返回 1，a<b 返回 -1。
func cmpVersion(a, b string) int {
	num := regexp.MustCompile(`\d+`)
	x, y := num.FindAllString(a, -1), num.FindAllString(b, -1)
	for i := 0; i < len(x) || i < len(y); i++ {
		var p, q int
		if i < len(x) {
			p, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			q, _ = strconv.Atoi(y[i])
		}
		if p != q {
			if p > q {
				return 1
			}
			return -1
		}
	}
	return 0
}

// 老便携版可能没有版本标记。未知版本不能凭修改时间覆盖已知版本。
func newerThan(a, b *exeCopy) bool {
	if (a.Version == "") != (b.Version == "") {
		return a.Version != ""
	}
	if a.Version != "" && b.Version != "" {
		if c := cmpVersion(a.Version, b.Version); c != 0 {
			return c > 0
		}
	}
	return a.mod.After(b.mod)
}

func fileInUse(p string) bool {
	f, err := os.OpenFile(p, os.O_RDWR, 0)
	if err != nil {
		return !os.IsNotExist(err)
	}
	f.Close()
	return false
}

// scanCopies 列出程序所在文件夹（只看这一层）里所有的 CADTrans 程序，并标出最新的一个。
func scanCopies() ([]*exeCopy, *exeCopy, error) {
	if installedMode() {
		return nil, nil, errors.New("请双击新版安装程序升级")
	}
	self, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	self, _ = filepath.Abs(self)
	dir := filepath.Dir(self)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	var list []*exeCopy
	var me *exeCopy
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 || !portableName(n) {
			continue
		}
		p := filepath.Join(dir, n)
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() || st.Size() < 1<<20 || st.Size() > 128<<20 {
			continue
		}
		isSelf := strings.EqualFold(p, self)
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		// 内嵌的 AutoLISP 脚本里有这句，用它确认确实是本软件，而不是名字里碰巧带 cadtrans 的别的程序
		if !isSelf && !portableProgram(b) {
			continue
		}
		c := &exeCopy{Name: n, Path: p, Size: st.Size(), mod: st.ModTime(), ModTime: st.ModTime().Format("2006-01-02 15:04"), Self: isSelf}
		if isSelf {
			c.Version, c.InUse = selfBuildVersion(), true
		} else {
			c.Version, c.InUse = readExeVersion(p, b), fileInUse(p)
		}
		c.sum = fmt.Sprintf("%d-%x", len(b), quickHash(b))
		list = append(list, c)
		if isSelf {
			me = c
		}
	}
	if me == nil {
		return nil, nil, errors.New("没在程序文件夹里找到自己")
	}
	best := me
	for _, c := range list {
		if c == best {
			continue
		}
		if c.sum == best.sum {
			// 内容完全相同：优先保留已经叫 CADTrans.exe 的那个
			if strings.EqualFold(c.Name, canonicalExeName) {
				best = c
			}
			continue
		}
		if newerThan(c, best) {
			best = c
		}
	}
	best.Best = true
	sort.Slice(list, func(i, j int) bool { return newerThan(list[i], list[j]) })
	return list, me, nil
}

func quickHash(b []byte) uint64 {
	var h uint64 = 1469598103934665603
	for _, c := range b {
		h ^= uint64(c)
		h *= 1099511628211
	}
	return h
}

// ---------- MCP 配置文件（不依赖 AI 的「一键写入」） ----------

type mcpClientCfg struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Mode       string `json:"mode"`       // direct 仅针对可安全写入的指定配置，manual/files 不写
	DetectedBy string `json:"detectedBy"` // 只给出证据类别，不列出其他应用、PATH 或注册表内容
	Path       string `json:"path"`
	Found      bool   `json:"found"`   // 找到了本机软件或专用配置，不代表已连接
	Has        bool   `json:"has"`     // 配置中存在 cadtrans
	Command    string `json:"command"` // 可识别的 CADTrans 本地程序路径
	Disabled   bool   `json:"disabled,omitempty"`
	Current    bool   `json:"current"` // 已配置当前版本，是否在线只看 MCP 实际握手
	Err        string `json:"err,omitempty"`
}

// encoding/json 解码到 map 会静默丢弃重名键。遇到此类配置时保留原件，交给客户端处理。
func checkJSONKeys(dec *json.Decoder, depth int) error {
	return checkJSONFields(dec, depth, nil)
}

// Struct decoding accepts alternate case, so "id" and "ID" could silently
// select the wrong drawing label. AI protocols can require exact wire names,
// without changing how we preserve third-party configuration maps.
func checkJSONFields(dec *json.Decoder, depth int, allowed map[string]bool) error {
	if depth > 128 {
		return errors.New("配置层级过多")
	}
	t, err := dec.Token()
	if err != nil {
		return err
	}
	switch t {
	case json.Delim('{'):
		keys := map[string]bool{}
		for dec.More() {
			token, e := dec.Token()
			if e != nil {
				return e
			}
			key, ok := token.(string)
			if !ok || keys[key] || (allowed != nil && !allowed[key]) {
				return errors.New("配置有重复字段")
			}
			keys[key] = true
			if e = checkJSONFields(dec, depth+1, allowed); e != nil {
				return e
			}
		}
		_, err = dec.Token()
	case json.Delim('['):
		for dec.More() {
			if e := checkJSONFields(dec, depth+1, allowed); e != nil {
				return e
			}
		}
		_, err = dec.Token()
	}
	return err
}

func readMCPRoot(p string) (map[string]any, []byte, error) {
	root := map[string]any{}
	if err := validateAssistantConfig(p); err != nil {
		return nil, nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		if os.IsNotExist(err) {
			return root, nil, nil
		}
		return nil, nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxAssistantFile+1))
	if err != nil || int64(len(b)) > maxAssistantFile {
		return nil, nil, errors.New("无法安全读取助手配置，请在助手中手动连接")
	}
	t := bytes.TrimSpace(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")))
	if len(t) == 0 {
		return root, b, nil
	}
	if !utf8.Valid(t) {
		return nil, b, errors.New("配置不是 UTF-8，原文件已保留，请在助手中手动添加")
	}
	validator := json.NewDecoder(bytes.NewReader(t))
	validator.UseNumber()
	if err := checkJSONKeys(validator, 0); err != nil {
		return nil, b, errors.New("配置含注释、重复字段或格式有误，原文件已保留，请在助手中手动添加")
	}
	root, err = mcpBranch(t, "mcpServers", "cadtrans")
	return root, b, err
}

// Only materialize the managed branch. Keep unrelated preferences and other
// servers opaque, preserving their numbers and avoiding credential extraction.
func mcpBranch(data []byte, branch ...string) (map[string]any, error) {
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil || raw == nil {
		return nil, errors.New("配置格式不兼容，已保留原文件，请在助手中手动添加")
	}
	out := make(map[string]any, len(raw))
	for key, value := range raw {
		out[key] = value
		if len(branch) > 0 {
			if !strings.EqualFold(key, branch[0]) {
				continue
			}
			if key != branch[0] {
				return nil, errors.New("已有大小写不同的同名配置，请在助手中核对")
			}
			child, err := mcpBranch(value, branch[1:]...)
			if err != nil {
				return nil, err
			}
			out[key] = child
			continue
		}
		field := strings.ToLower(key)
		switch field {
		case "command", "args", "enabled", "disabled", "type", "transport":
			if key != field {
				return nil, errors.New("已有连接参数大小写不一致，请在助手中核对")
			}
			var v any
			dec := json.NewDecoder(bytes.NewReader(value))
			dec.UseNumber()
			if err := dec.Decode(&v); err != nil {
				return nil, errors.New("已有连接参数格式不兼容")
			}
			out[key] = v
		}
	}
	return out, nil
}

// 只识别本程序的本地 stdio 入口。名称相同但指向远程服务、脚本或自定义参数时不覆盖。
func inspectMCPEntry(c *mcpClientCfg, root map[string]any, want string) {
	raw, ok := root["mcpServers"]
	if !ok {
		return
	}
	servers, ok := raw.(map[string]any)
	if !ok {
		c.Err = "mcpServers 格式不兼容，请在助手中手动添加"
		return
	}
	item, ok := servers["cadtrans"]
	if !ok {
		return
	}
	c.Has = true
	entry, ok := item.(map[string]any)
	if !ok {
		c.Err = "已有同名配置，格式不兼容，请在助手中检查"
		return
	}
	command, _ := entry["command"].(string)
	c.Disabled = entry["disabled"] == true || entry["enabled"] == false
	for _, key := range []string{"disabled", "enabled"} {
		if v, present := entry[key]; present {
			if _, ok := v.(bool); !ok {
				c.Err = "已有启用状态无法识别，已保留原设置"
				return
			}
		}
	}
	for _, key := range []string{"type", "transport"} {
		if typ, present := entry[key]; present && typ != "stdio" {
			c.Err = "已有同名的其他连接类型，请在助手中检查"
			return
		}
	}
	for key := range entry {
		switch strings.ToLower(key) {
		case "url", "serverurl", "httpurl", "sseurl", "endpoint", "environment_id", "environmentid":
			c.Err = "已有同名的其他服务，请在助手中检查"
			return
		}
	}
	matches := command != "" && strings.EqualFold(filepath.Clean(command), filepath.Clean(want))
	if !matches {
		path := strings.ReplaceAll(command, `\`, "/")
		name := filepath.Base(path)
		// Only an executable name or a local absolute path, never a URL,
		// shell command, UNC share or an arbitrary argument string.
		drive := len(path) >= 3 && path[1:3] == ":/" && (path[0] >= 'A' && path[0] <= 'Z' || path[0] >= 'a' && path[0] <= 'z')
		if !oldProgramName.MatchString(name) || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "\r\n\t\"<>|?*") ||
			(strings.Contains(path, ":") && (!drive || strings.Contains(path[2:], ":"))) ||
			(path != name && !drive && !filepath.IsAbs(path)) {
			c.Err = "同名配置指向其他程序，已保留原设置"
			return
		}
	}
	rawArgs, hasArgs := entry["args"]
	args, ok := rawArgs.([]any)
	if (hasArgs && !ok) || len(args) > 1 || (len(args) == 1 && args[0] != "mcp") {
		c.Err = "已有自定义启动参数，已保留原设置，请在助手中检查"
		return
	}
	c.Command = command
	c.Current = matches && len(args) == 1 && !c.Disabled
}

func mcpClientStatus(want string) []mcpClientCfg {
	var out []mcpClientCfg
	if want == "" {
		// 旧版数据迁移只需要已配置的程序位置，无需扫描安装清单和 PATH。
		for _, a := range assistantRoots(false).catalog() {
			if a.mode == modeDirect {
				out = append(out, resolveAssistantConfig(a))
			}
		}
	} else {
		out = mcpClientDefs()
	}
	for i := range out {
		c := &out[i]
		if !c.Found || c.Mode != modeDirect || c.Err != "" {
			continue
		}
		root, _, err := readMCPRoot(c.Path)
		if err != nil {
			c.Mode, c.Err = modeManual, err.Error()
			continue
		}
		inspectMCPEntry(c, root, want)
		if c.Err != "" {
			c.Mode = modeManual
		}
	}
	return out
}

var mcpWriteMu sync.Mutex

// 备份不覆盖第一次留下的原件，也不在备份失败后继续改动助手的文件。
func backupClientFile(p string, raw []byte) error {
	path := p + ".cadtrans-bak"
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() || isRedirectedFile(st) {
			return errors.New("备份目标不是普通文件")
		}
		if st.Size() == int64(len(raw)) {
			if prev, err := os.ReadFile(path); err == nil && bytes.Equal(prev, raw) {
				return nil
			}
		}
		path += "." + time.Now().Format("20060102-150405.000000000")
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func writeSelectedMCPConfig(id, exe string, expected *string) error {
	if expected == nil || exe == "" {
		return errors.New("请先选择一个助手并核对当前连接")
	}
	mcpWriteMu.Lock()
	defer mcpWriteMu.Unlock()
	selected, err := selectedAssistant(id)
	if err != nil {
		return err
	}
	c := &selected
	if filepath.IsAbs(dataDir) {
		unlock, err := lockJobMutation("assistant-" + c.ID)
		if err != nil {
			return errors.New("另一个窗口正在更新连接，请刷新后重试")
		}
		defer unlock()
	}
	root, raw, err := readMCPRoot(c.Path)
	if err != nil {
		return fmt.Errorf("%s：%v，请用「让 AI 配置」或「手动添加」", c.Name, err)
	}
	if st, e := os.Lstat(c.Path); e == nil && !st.Mode().IsRegular() {
		return errors.New("请选择助手中的手动添加方式，原配置已保留")
	} else if e != nil && !os.IsNotExist(e) {
		return e
	}
	inspectMCPEntry(c, root, exe)
	if c.Err != "" {
		return errors.New(c.Err)
	}
	if c.Disabled {
		return fmt.Errorf("请先在 %s 中启用 cadtrans，再重新检查", c.Name)
	}
	if *expected != c.Command {
		return errors.New("配置刚刚发生变化，请重新检查后再写入")
	}
	if c.Current {
		return nil
	}
	var servers map[string]any
	switch v := root["mcpServers"].(type) {
	case nil:
		servers = map[string]any{}
	case map[string]any:
		servers = v
	default:
		return fmt.Errorf("%s 的配置里 mcpServers 格式不对，为免改坏没有动它", c.Name)
	}
	entry, _ := servers["cadtrans"].(map[string]any)
	if entry == nil {
		entry = map[string]any{}
		if c.ID == "vscode" {
			// Copilot requires a tool selection. Never broaden an existing allowlist.
			entry["tools"] = []string{"*"}
			entry["type"] = "stdio"
		}
	}
	// 只改程序路径和参数；其它字段（比如是否启用、信任）原样保留
	entry["command"] = exe
	entry["args"] = []any{"mcp"}
	if c.ID == "workbuddy" {
		if _, ok := entry["type"]; !ok {
			entry["type"] = "stdio"
		}
	}
	servers["cadtrans"] = entry
	root["mcpServers"] = servers
	// 不转义 < > &，别人配置里的这些字符原样写回
	var ob bytes.Buffer
	enc := json.NewEncoder(&ob)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(root); err != nil {
		return err
	}
	out := ob.Bytes()
	if err := validateAssistantConfig(c.Path); err != nil {
		return err
	}
	if raw != nil {
		if err := backupClientFile(c.Path, raw); err != nil {
			return fmt.Errorf("备份配置失败，未修改原文件。请检查文件夹权限或在助手中手动添加。%w", err)
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(c.Path), ".cadtrans-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err = tmp.Write(out); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	checked, e := selectedAssistant(c.ID)
	if e != nil || checked.Path != c.Path {
		return errors.New("配置位置已变化，请重新检查后再试")
	}
	current, e := os.ReadFile(c.Path)
	if (raw == nil && !os.IsNotExist(e)) || (raw != nil && (e != nil || !bytes.Equal(raw, current))) {
		return errors.New("助手刚刚修改了配置，请关闭助手后重新检查")
	}
	if err = os.Rename(tmpPath, c.Path); err != nil {
		return err
	}
	return nil
}

// ---------- 更新 ----------

func canonicalPath() string {
	self, _ := os.Executable()
	return filepath.Join(filepath.Dir(self), canonicalExeName)
}

// updateAction：""=没事；"update"=文件夹里有更新的版本；"tidy"=自己就是最新，但旁边还有旧版或名字不统一。
func updateAction(list []*exeCopy) string {
	if len(list) <= 1 {
		return ""
	}
	for _, c := range list {
		if c.Best && !c.Self {
			return "update"
		}
	}
	return "tidy"
}

func busyJob() string {
	return busyJobStatus(true)
}

// Shutdown and applying a portable update may recover an abandoned task.
// Querying the update status must not change a task or its revision.
func busyJobStatus(recoverMCP bool) string {
	if maintenance.Load() != 0 {
		return "图纸处理"
	}
	activeMu.Lock()
	for id := range cancels {
		activeMu.Unlock()
		return id
	}
	activeMu.Unlock()
	// The recent history UI is capped at 50. An older live task still
	// protects its output against shutdown.
	for _, s := range summariesWithLimit(0) {
		if recoverMCP && s.Engine == "external" && s.Status == "running" && recoverOrphanedMCP(s.ID, s.Revision) {
			continue
		}
		if s.Status == "running" || s.Status == "queued" || liveMCPTask(s.ID) {
			if s.Name == "" {
				return s.ID
			}
			return s.Name
		}
	}
	return ""
}

// applyUpdate 把最新的那份改名为 CADTrans.exe，其余挪进 CADTrans_data\旧版本。
// Windows 允许给正在运行的 exe 改名/移动（不允许删除），所以 AI 软件正开着旧版也没关系。
func applyUpdate() (target string, restart bool, err error) {
	if installedMode() {
		return "", false, errors.New("安装版请双击新版 Setup 升级，程序和数据会保留在原位置")
	}
	list, me, err := scanCopies()
	if err != nil {
		return "", false, err
	}
	if updateAction(list) == "" {
		return "", false, errors.New("文件夹里只有这一个 CADTrans，不用更新")
	}
	if n := busyJob(); n != "" {
		return "", false, fmt.Errorf("「%s」正在翻译或生成图纸，等它完成再更新", n)
	}
	var best *exeCopy
	for _, c := range list {
		if c.Best {
			best = c
		}
	}
	dir := filepath.Dir(me.Path)
	target = filepath.Join(dir, canonicalExeName)
	recognized := false
	for _, c := range list {
		if strings.EqualFold(c.Path, target) {
			recognized = true
		}
	}
	if !recognized {
		if _, e := os.Lstat(target); !os.IsNotExist(e) {
			return "", false, errors.New("目标文件已存在或无法确认身份，未移动任何文件")
		}
	}
	bak := filepath.Join(dataDir, "旧版本")
	_ = os.MkdirAll(bak, 0755)
	stamp := time.Now().Format("20060102-150405")
	// 记下挪走的文件，后面任何一步失败都按反序挪回原处，
	// 免得旧版已经挪走、新版又没改成名，文件夹里一个 CADTrans.exe 都没有。
	type move struct{ from, to string }
	var moved []move
	rollback := func() {
		for i := len(moved) - 1; i >= 0; i-- {
			_ = os.Rename(moved[i].to, moved[i].from)
		}
	}
	for _, c := range list {
		if c == best {
			continue
		}
		base := strings.TrimSuffix(c.Name, filepath.Ext(c.Name))
		ver := c.Version
		if ver == "" {
			ver = "旧"
		}
		dst := filepath.Join(bak, fmt.Sprintf("%s_v%s_%s.exe.old", base, ver, stamp))
		if e := os.Rename(c.Path, dst); e != nil {
			// 数据目录不在同一个盘时退回到原地改扩展名，扫描时就不会再算进来
			alt := c.Path + "." + stamp + ".old"
			if e2 := os.Rename(c.Path, alt); e2 != nil {
				rollback()
				return "", false, fmt.Errorf("没法挪走旧版「%s」：%v。关掉占用它的程序（或杀毒软件）后再试，文件都已还原", c.Name, e)
			}
			moved = append(moved, move{c.Path, alt})
		} else {
			moved = append(moved, move{c.Path, dst})
		}
	}
	if !strings.EqualFold(best.Path, target) {
		if e := os.Rename(best.Path, target); e != nil {
			rollback()
			return "", false, fmt.Errorf("没法把「%s」改名为 CADTrans.exe：%v。可能被杀毒软件或浏览器占用，稍后再试，旧版已还原", best.Name, e)
		}
	}
	pruneOldBackups(bak, 3)
	restart = !(best.Self && strings.EqualFold(me.Path, target))
	return target, restart, nil
}

// pruneOldBackups 旧版本文件夹只留最近几份，删不掉（还在运行）的跳过。
func pruneOldBackups(dir string, keep int) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type f struct {
		p string
		t time.Time
	}
	var fs []f
	for _, e := range ents {
		if e.IsDir() || !portableBackupName.MatchString(e.Name()) {
			continue
		}
		if st, err := e.Info(); err == nil {
			fs = append(fs, f{filepath.Join(dir, e.Name()), st.ModTime()})
		}
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].t.After(fs[j].t) })
	for i := keep; i < len(fs); i++ {
		_ = os.Remove(fs[i].p)
	}
}

// relaunchAndExit 等本进程退出、端口空出来后再打开新版，然后自己退出。
func relaunchAndExit(target string) {
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	ps := "Start-Sleep -Milliseconds 1500; Start-Process -FilePath " + q(target) + " -WorkingDirectory " + q(filepath.Dir(target))
	c := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", ps)
	hideWindow(c)
	if err := c.Start(); err != nil {
		n := exec.Command(target)
		n.Dir = filepath.Dir(target)
		_ = n.Start()
	}
	unregisterInstance()
	os.Exit(0)
}

func mcpExeInUse() string {
	_, exe := liveMCPClient()
	return exe
}

func registerUpdateRoutes(mux *http.ServeMux) {
	post := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "只支持 POST"})
			return false
		}
		return true
	}
	mux.HandleFunc("/api/update/check", func(w http.ResponseWriter, r *http.Request) {
		if installedMode() {
			self, _ := os.Executable()
			writeJSON(w, 200, map[string]any{"installed": true, "self": self, "target": self, "want": self, "action": "", "clients": mcpClientStatus(self), "busy": busyJobStatus(false)})
			return
		}
		list, me, err := scanCopies()
		if err != nil {
			writeErr(w, err)
			return
		}
		act := updateAction(list)
		want := me.Path
		if act != "" || strings.EqualFold(me.Name, canonicalExeName) {
			want = canonicalPath()
		}
		writeJSON(w, 200, map[string]any{
			"action": act, "copies": list, "self": me.Path, "target": canonicalPath(), "want": want,
			"clients": mcpClientStatus(want), "mcpExe": mcpExeInUse(), "busy": busyJobStatus(false),
		})
	})
	mux.HandleFunc("/api/update/apply", func(w http.ResponseWriter, r *http.Request) {
		if !post(w, r) {
			return
		}
		aiName, aiExe := liveMCPClient()
		target, restart, err := applyUpdate()
		if err != nil {
			writeErr(w, err)
			return
		}
		// 正连着的 AI 启动的是被改名挪走的那份（例如 CADTrans-新.exe），它的配置里还是旧名字。
		// 记下来，新版打开后提示「让 AI 改一下路径」，等它用新路径连上再自动消失。
		if aiExe != "" && !strings.EqualFold(filepath.Clean(aiExe), filepath.Clean(target)) {
			if b, e := json.Marshal(map[string]string{"name": aiName, "old": aiExe}); e == nil {
				_ = os.WriteFile(filepath.Join(dataDir, "ai_stale.json"), b, 0644)
			}
		}
		// 不批量修改所有助手。旧路径只在用户选中某一助手后单独修复。
		writeJSON(w, 200, map[string]any{"ok": true, "target": target, "restart": restart})
		if restart {
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			go func() {
				time.Sleep(600 * time.Millisecond)
				relaunchAndExit(target)
			}()
		}
	})
	mux.HandleFunc("/api/mcp/clients", func(w http.ResponseWriter, r *http.Request) {
		self, _ := os.Executable()
		writeJSON(w, 200, map[string]any{"exe": self, "clients": mcpClientStatus(self)})
	})
	mux.HandleFunc("/api/mcp/install", func(w http.ResponseWriter, r *http.Request) {
		if !post(w, r) {
			return
		}
		// json.Unmarshal 匹配结构字段时忽略大小写。只接收两个确切的键，
		// 避免 "id" 和 "ID" 同时出现，使已预览的目标被后一个键替换。
		var req map[string]*string
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<10))
		if err != nil || !utf8.Valid(raw) || checkJSONKeys(json.NewDecoder(bytes.NewReader(raw)), 0) != nil ||
			json.Unmarshal(raw, &req) != nil || len(req) != 2 || req["id"] == nil || *req["id"] == "" || req["expectedCommand"] == nil {
			writeErr(w, errors.New("请先重新检查并选择一个要连接的助手"))
			return
		}
		self, err := os.Executable()
		if err != nil {
			writeErr(w, err)
			return
		}
		if err := writeSelectedMCPConfig(*req["id"], self, req["expectedCommand"]); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "exe": self})
	})
}
