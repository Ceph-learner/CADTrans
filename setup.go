package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Installation helpers run before initDirs. In particular, an upgrade must
// never impersonate the GUI, reset a job or register a connection.
func setupCommand(cmd string, args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("安装参数不完整")
	}
	var msg string
	var e error
	switch cmd {
	case "find-portable":
		candidates := args[1:]
		status := "0"
		if occupiedUserData(installedDataDir()) {
			status = "1"
		}
		cad := "0"
		if len(findAcad()) > 0 {
			cad = "1"
		}
		path := ""
		if status == "0" {
			path = findLegacyFolder(candidates)
		}
		msg = status + "\r\n" + cad + "\r\n" + path
	case "setup-destination":
		if len(args) != 2 {
			return fmt.Errorf("请指定安装目录")
		}
		e = validateInstallTarget(args[1])
		if e != nil {
			msg = e.Error()
		} else {
			msg = "安装目录已验证"
		}
	case "setup-check", "import-portable":
		if len(args) < 2 {
			return fmt.Errorf("请选择旧版程序目录或 CADTrans_data")
		}
		old, err := portableSource(args[1])
		if err == nil && old.active() {
			err = fmt.Errorf("旧版图纸翻译仍在运行。请保存校对结果，退出旧版后重试")
		}
		if err == nil && cmd == "import-portable" {
			err = migratePortable(old, installedDataDir())
		}
		e = err
		if err == nil {
			msg = "已验证旧版数据，原文件保持不变。"
		} else {
			msg = err.Error()
		}
	default:
		return fmt.Errorf("未知安装操作")
	}
	// Inno's LoadStringsFromFile detects a UTF-8 BOM. Do not put credentials
	// or a full settings document in the installer log.
	if args[0] == "-" {
		return e
	}
	report := []byte("\ufeff" + msg + "\r\n")
	if cmd == "setup-destination" {
		// Inno removes its own temporary report before retrying. Never
		// overwrite a pre-existing file or write into the selected folder.
		if !documentPath(args[0]) || samePath(args[1], args[0]) || underPath(args[1], args[0]) {
			return errors.New("安装检查结果必须写入独立的临时文件")
		}
		f, err := os.OpenFile(args[0], os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = f.Write(report)
		if c := f.Close(); err == nil {
			err = c
		}
		if err != nil {
			return err
		}
	} else if err := os.WriteFile(args[0], report, 0600); err != nil {
		return err
	}
	return e
}

// Read only the files at the selected install location. Setup owns the
// marker and the six payload files. Output and cache contents are never
// installation files, even when reusing a directory after uninstall.
func validateInstallTarget(target string) error {
	root, err := nearestDocumentFolder(target)
	if err != nil {
		return fmt.Errorf("无法核对安装位置。%w", err)
	}
	defer root.Close()
	if root.Name() != target {
		return nil // A fresh installation. Do not create anything yet.
	}
	if err := checkCacheFolder(filepath.Join(target, "CADTrans_data"), false); err != nil {
		return err
	}
	// A loose file merely named CADTrans.install must not grant ownership
	// of someone else's application components. Only known releases used
	// this marker format. Version and downgrade checks also run in Inno.
	installed, native := false, false
	const marker = "CADTrans.install"
	info, err := root.Lstat(marker)
	if !os.IsNotExist(err) {
		invalid := errors.New("无法确认 CADTrans.install 安装标记，未覆盖任何文件。请核对原安装目录或另选位置")
		if err != nil || isRedirectedFile(info) || !info.Mode().IsRegular() || info.Size() > 64 {
			return invalid
		}
		f, err := root.Open(marker)
		if err != nil {
			return invalid
		}
		b, err := io.ReadAll(io.LimitReader(f, 65))
		unshared := agentSingleLink(f)
		f.Close()
		if err != nil || !unshared || len(b) > 64 {
			return invalid
		}
		label := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
		switch label {
		case "CADTrans 1.1.0":
			installed = true
		case "CADTrans 1.1.1", "CADTrans 1.1.2", "CADTrans 1.1.3", "CADTrans 1.1.4", "CADTrans 1.1.5", "CADTrans 1.1.6", "CADTrans 1.1.7", "CADTrans 1.1.8":
			installed, native = true, true
		default:
			if label != "CADTrans "+appVersion {
				return invalid
			}
			installed, native = true, true
		}
	}
	for _, name := range []string{"CADTrans.exe", "CADTrans.Tables.dll", "快速上手.html",
		"CADTrans.Desktop.dll", "WebView2Loader.dll", "WebView2-LICENSE.txt"} {
		info, err := root.Lstat(name)
		if os.IsNotExist(err) {
			continue
		}
		if !installed {
			return fmt.Errorf("目标目录有其他版本或同名文件“%s”。请另选新目录，旧版数据可在安装向导中导入", name)
		}
		if err != nil || isRedirectedFile(info) || !info.Mode().IsRegular() {
			return fmt.Errorf("无法确认“%s”是原安装文件。请检查目录和权限，已停止覆盖", name)
		}
		if !native && (name == "CADTrans.Desktop.dll" || name == "WebView2Loader.dll" || name == "WebView2-LICENSE.txt") {
			return fmt.Errorf("安装目录里有其他来源的同名桌面组件“%s”。请核对原安装目录，已停止覆盖", name)
		}
	}
	return nil
}

type portableFolder struct{ root, data string }

func (p portableFolder) active() bool {
	b, _ := os.ReadFile(filepath.Join(p.data, "instance.json"))
	var i InstanceInfo
	return json.Unmarshal(b, &i) == nil && i.PID > 0 && processAlive(i.PID)
}

func portableSource(input string) (portableFolder, error) {
	dir, err := filepath.Abs(strings.TrimSpace(input))
	if err != nil || strings.TrimSpace(input) == "" {
		return portableFolder{}, fmt.Errorf("请指定旧版图纸翻译所在目录")
	}
	if strings.EqualFold(filepath.Base(dir), "CADTrans_data") {
		dir = filepath.Dir(dir)
	}
	src := portableFolder{dir, filepath.Join(dir, "CADTrans_data")}
	// The portable edition on read-only drives had two known fallback
	// directories. Do not treat arbitrary user folders as data stores.
	if isLegacyFallback(dir) {
		src = portableFolder{dir, dir}
	}
	info, err := os.Lstat(src.data)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return src, fmt.Errorf("未找到旧版的 CADTrans_data，请选择含有它的旧程序目录，或直接选择该数据目录")
	}
	if hasCacheMarker(src.data) || fileExists(filepath.Join(src.root, "CADTrans.install")) {
		return src, fmt.Errorf("这是安装版的工作缓存，个人资料已保存在当前账户，无需导入")
	}
	files, err := os.ReadDir(src.data)
	if err != nil {
		return src, err
	}
	for _, f := range files {
		if userDataName(f.Name()) {
			return src, nil
		}
	}
	return src, fmt.Errorf("该目录没有可识别的设置、词库或历史任务")
}

func isLegacyFallback(dir string) bool {
	if target := installedDataDir(); target != "" && samePath(dir, filepath.Dir(target)) {
		return true
	}
	home, err := os.UserHomeDir()
	return err == nil && home != "" && samePath(dir, filepath.Join(home, ".cadtrans"))
}

func findLegacyFolder(candidates []string) string {
	var old InstanceInfo
	parent := filepath.Dir(installedDataDir())
	if b, err := os.ReadFile(filepath.Join(parent, "instance.json")); err == nil && json.Unmarshal(b, &old) == nil && old.DataDir != "" {
		candidates = append(candidates, old.DataDir)
	}
	for _, c := range mcpClientStatus("") {
		if c.Has && filepath.IsAbs(c.Command) {
			candidates = append(candidates, filepath.Dir(c.Command))
		}
	}
	if parent != "" && parent != "." {
		candidates = append(candidates, parent)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".cadtrans"))
	}
	for _, p := range candidates {
		if src, e := portableSource(p); e == nil {
			return src.root
		}
	}
	return ""
}

func occupiedUserData(dir string) bool {
	if dir == "" {
		return true
	}
	d, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return false
	}
	return err != nil || len(d) > 0
}

var memoryName = regexp.MustCompile(`^memory(_[a-zA-Z0-9-]+)?\.tsv$`)

func userDataName(n string) bool {
	switch n {
	case "jobs", "uploads", "settings.json", "staged.json", "wallpaper.img", assistantChoiceFile:
		return true
	}
	return memoryName.MatchString(n)
}

type migration struct {
	old         portableFolder
	dest, stage string
	files       int
	bytes       int64
	copied      map[string]string
	targets     map[string]string // staged file -> source, never match unrelated files by name
	priorRoots  []string
}

func migratePortable(old portableFolder, dest string) error {
	if dest == "" || !filepath.IsAbs(dest) {
		return errors.New("找不到当前用户的数据目录")
	}
	// Only the known read-only fallback can contain the destination.
	// Its UserData, lock and staging folders are never input trees.
	fallback := isLegacyFallback(old.data) && samePath(old.root, old.data) && samePath(dest, installedDataDir()) && samePath(filepath.Dir(dest), old.data)
	if samePath(dest, old.data) || underPath(old.data, dest) && !fallback || underPath(dest, old.data) {
		return fmt.Errorf("新旧数据目录不能嵌套")
	}
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	unlock, err := exclusiveLock(filepath.Join(parent, "import.lock"))
	if err != nil {
		return fmt.Errorf("已有安装程序正在导入，请稍后重试")
	}
	defer unlock()
	if occupiedUserData(dest) {
		return fmt.Errorf("安装版已有数据，为保护现有校对和设置，本次不合并旧目录。请取消勾选旧版导入")
	}
	stage, err := os.MkdirTemp(parent, ".import-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	m := migration{old: old, dest: dest, stage: stage, copied: make(map[string]string), targets: make(map[string]string)}
	if err = m.importFiles(); err != nil {
		return fmt.Errorf("导入未完成，旧版原件已保留。%w", err)
	}
	if old.active() {
		return fmt.Errorf("检测到旧版已启动，请退出旧版并重试")
	}
	// Recheck every source after copying so a background assistant modifying
	// its data mid-import cannot silently produce mixed snapshots.
	for src, before := range m.copied {
		if !sameFileDigest(src, before) {
			return fmt.Errorf("导入期间旧版文件有变化，请关闭旧版再试。%s", filepath.Base(src))
		}
	}
	receipt, _ := json.MarshalIndent(map[string]any{"importedAt": time.Now().Format(time.RFC3339), "version": appVersion, "files": m.files, "bytes": m.bytes}, "", "  ")
	if err = os.WriteFile(filepath.Join(stage, "portable-import.json"), receipt, 0600); err != nil {
		return err
	}
	if occupiedUserData(dest) {
		return fmt.Errorf("安装版数据已在使用，请退出程序重试")
	}
	if err = os.Remove(dest); err != nil && !os.IsNotExist(err) {
		return err
	} // only an empty directory
	return os.Rename(stage, dest)
}

func underPath(parent, path string) bool {
	if parent == "" || path == "" || !filepath.IsAbs(path) {
		return false
	}
	rel, err := filepath.Rel(parent, path)
	return err == nil && filepath.IsLocal(rel) && rel != "."
}

func (m *migration) copyOne(src, rel string, data []byte) error {
	if !filepath.IsLocal(rel) || underPath(m.stage, src) || underPath(m.dest, src) {
		return fmt.Errorf("旧版文件路径异常")
	}
	// Do not follow a junction inside jobs/work to an unrelated project.
	actual, resolveErr := filepath.EvalSymlinks(src)
	root, rootErr := filepath.EvalSymlinks(m.old.root)
	if resolveErr != nil || rootErr != nil || !underPath(root, actual) {
		return fmt.Errorf("旧版文件不在原目录中或已不可用，请检查 %s", rel)
	}
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("旧目录含有链接或非常规文件，请检查 %s", rel)
	}
	dst := filepath.Join(m.stage, rel)
	// The old settings and the directory listing can spell a file with
	// different case. Deduplicate only after the OS confirms identity.
	// Two different sources competing for one destination must still fail.
	targetKey := strings.ToUpper(filepath.Clean(dst))
	if first, ok := m.targets[targetKey]; ok && fileExists(dst) {
		prev, e := os.Stat(first)
		if e == nil && os.SameFile(prev, info) {
			return nil
		}
		return fmt.Errorf("两份不同的旧版文件将占用同一位置，请先检查 %s", rel)
	}
	if err = os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	h := sha256.New()
	var reader io.Reader = io.TeeReader(in, h)
	if data != nil {
		if _, err := io.Copy(io.Discard, reader); err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, reader)
	if err == nil {
		err = out.Sync()
	}
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	orig := fmt.Sprintf("%x", h.Sum(nil))
	if prior, ok := m.copied[src]; ok && prior != orig {
		return fmt.Errorf("导入时文件发生变化：%s", rel)
	}
	expected := orig
	if data != nil {
		expected = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	if !sameFileDigest(dst, expected) {
		return fmt.Errorf("核验文件失败：%s", rel)
	}
	m.copied[src] = orig
	m.targets[targetKey] = src
	m.files++
	m.bytes += n
	return nil
}

func (m *migration) copyTree(base, prefix string) error {
	if _, e := os.Lstat(base); os.IsNotExist(e) {
		return nil
	}
	return filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("不能自动导入目录链接：%s", d.Name())
		}
		if d.IsDir() {
			return nil
		}
		r, err := filepath.Rel(base, path)
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), "~$") {
			return nil
		}
		switch strings.ToLower(filepath.Ext(d.Name())) {
		case ".dwg", ".xlsx", ".xlsm", ".xls", ".csv", ".tsv", ".txt", ".md", ".markdown", ".json", ".pdf", ".dxf", ".docx", ".png", ".jpg", ".jpeg", ".webp", ".bak", ".zip":
			return m.copyOne(path, filepath.Join(prefix, r), nil)
		}
		return nil
	})
}

// An entire portable tree may have been moved before Setup was run. Recover
// former roots from app-owned paths. Never enumerate the recorded locations
// or look for drawings by basename elsewhere on the machine.
func (m *migration) rememberData(data string) {
	if !filepath.IsAbs(data) || !strings.EqualFold(filepath.Base(data), "CADTrans_data") ||
		!strings.EqualFold(filepath.Base(m.old.data), "CADTrans_data") {
		return
	}
	root := filepath.Dir(data)
	if samePath(root, m.old.root) {
		return
	}
	for _, known := range m.priorRoots {
		if samePath(root, known) {
			return
		}
	}
	m.priorRoots = append(m.priorRoots, root)
}

var portableUploadDir = regexp.MustCompile("^up-[0-9]{1,20}$")

// v1.0.6 removed instance.json on exit and could keep work outside the
// portable tree. Its per-upload directory provides an independent anchor.
func (m *migration) rememberUpload(p string) {
	if !filepath.IsAbs(p) || underPath(m.old.data, p) {
		return
	}
	batch := filepath.Dir(p)
	uploads := filepath.Dir(batch)
	if !portableUploadDir.MatchString(filepath.Base(batch)) || !strings.EqualFold(filepath.Base(uploads), "uploads") {
		return
	}
	rel := filepath.Join("uploads", filepath.Base(batch), filepath.Base(p))
	if filepath.IsLocal(rel) && fileExists(filepath.Join(m.old.data, rel)) {
		m.rememberData(filepath.Dir(uploads))
	}
}

func (m *migration) rememberJob(j *Job) {
	for i, f := range j.Files {
		if f == nil {
			continue
		}
		work := filepath.Dir(filepath.Dir(f.Work))
		if filepath.IsAbs(work) && strings.EqualFold(filepath.Base(work), "work") &&
			samePath(f.Work, filepath.Join(work, j.ID, fmt.Sprintf("f%d", i+1))) {
			m.rememberData(filepath.Dir(work))
		}
		m.rememberUpload(f.Src)
	}
	for _, p := range j.Glossaries {
		m.rememberUpload(p)
	}
	// A task whose source was external may have only a default output
	// folder. Require the matching job id and a file at the exact subpath.
	outBase := filepath.Dir(j.OutDir)
	if !filepath.IsAbs(outBase) || !strings.EqualFold(filepath.Base(outBase), "翻译输出") ||
		!strings.HasSuffix(filepath.Base(j.OutDir), "_"+j.ID) {
		return
	}
	for _, f := range j.Files {
		if f == nil || !underPath(j.OutDir, f.Out) {
			continue
		}
		r, err := filepath.Rel(outBase, f.Out)
		if err == nil && filepath.IsLocal(r) && fileExists(filepath.Join(m.old.root, "翻译输出", r)) {
			m.rememberData(filepath.Join(filepath.Dir(outBase), "CADTrans_data"))
			break
		}
	}
}

// Map only app data, its standard output tree, and a referenced file
// directly beside the old executable. Other project directories keep
// their full original paths even if this copy has similarly named files.
func (m *migration) selectedPath(p string) string {
	if !filepath.IsAbs(p) || underPath(m.old.data, p) || underPath(filepath.Join(m.old.root, "翻译输出"), p) {
		return p
	}
	for _, root := range m.priorRoots {
		if !underPath(root, p) {
			continue
		}
		rel, _ := filepath.Rel(root, p)
		if !filepath.IsLocal(rel) {
			continue
		}
		target := filepath.Join(m.old.root, rel)
		if underPath(m.old.data, target) || samePath(target, m.old.data) ||
			underPath(filepath.Join(m.old.root, "翻译输出"), target) || samePath(target, filepath.Join(m.old.root, "翻译输出")) {
			return target
		}
		if filepath.Dir(root) != root && filepath.Dir(rel) == "." && fileExists(target) {
			return target
		}
	}
	return p
}

func (m *migration) remap(p string) string {
	p = m.selectedPath(p)
	if p == "" || !filepath.IsAbs(p) {
		return p
	}
	for _, pair := range [][2]string{{filepath.Join(m.old.root, "翻译输出"), filepath.Join(m.dest, "旧版成果")}, {m.old.data, m.dest}} {
		if samePath(pair[0], p) {
			return pair[1]
		}
		if underPath(pair[0], p) {
			rel, _ := filepath.Rel(pair[0], p)
			return filepath.Join(pair[1], rel)
		}
	}
	return p
}

// Copy referenced drawings and glossary files stored alongside the former
// exe. External project folders remain in place and are never traversed.
func (m *migration) ref(p string) (string, error) {
	p = m.selectedPath(p)
	np := m.remap(p)
	if !underPath(m.old.root, p) || !fileExists(p) {
		return np, nil
	}
	rel, _ := filepath.Rel(m.old.root, p)
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".dwg", ".csv", ".tsv", ".xlsx", ".xlsm", ".md", ".markdown", ".txt":
		dest := filepath.Join("旧版文件", rel)
		// A manually selected file can live directly in CADTrans_data
		// (outside uploads), or in a previous output directory. Remapping
		// its name alone would leave a dangling path after retiring the USB drive.
		if underPath(m.dest, np) {
			dest, _ = filepath.Rel(m.dest, np)
		}
		if err := m.copyOne(p, dest, nil); err != nil {
			return "", err
		}
		return filepath.Join(m.dest, dest), nil
	}
	return p, nil
}
func (m *migration) adjustRefs(ps []string) error {
	for i, p := range ps {
		v, err := m.ref(p)
		if err != nil {
			return err
		}
		ps[i] = v
	}
	return nil
}

func (m *migration) config(name string) error {
	src := filepath.Join(m.old.data, name)
	raw, err := os.ReadFile(src)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	m.copied[src] = fmt.Sprintf("%x", sha256.Sum256(raw))
	var obj map[string]json.RawMessage
	if json.Unmarshal(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}), &obj) != nil || obj == nil {
		return fmt.Errorf("旧版 %s 格式损坏，请先检查，仍可不导入直接安装", name)
	}
	for _, field := range []string{"files", "glossaries"} {
		if b, ok := obj[field]; ok {
			var list []string
			if err = json.Unmarshal(b, &list); err != nil {
				return fmt.Errorf("%s 内的 %s 格式有误", name, field)
			}
			if err = m.adjustRefs(list); err != nil {
				return err
			}
			obj[field], _ = json.Marshal(list)
		}
	}
	for _, field := range []string{"outputDir", "outDir"} {
		if b, ok := obj[field]; ok {
			var p string
			if err = json.Unmarshal(b, &p); err != nil {
				return err
			}
			if samePath(m.selectedPath(p), filepath.Join(m.old.root, "翻译输出")) {
				p = ""
			} else {
				p = m.remap(p)
			}
			obj[field], _ = json.Marshal(p)
		}
	}
	delete(obj, "expectedHandoffId")
	delete(obj, "handoffId")
	out, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return err
	}
	if name == "settings.json" {
		var s Settings
		if err = json.Unmarshal(out, &s); err != nil {
			return fmt.Errorf("旧版设置内容不完整，请先检查设置")
		}
	}
	return m.copyOne(src, name, out)
}

// Copy only the individual deliverables named by jobs in custom data
// folders. A project directory outside the portable tree stays in place.
func (m *migration) outputRef(p *string) error {
	if p == nil || *p == "" {
		return nil
	}
	src := m.selectedPath(*p)
	dst := m.remap(src)
	if !underPath(m.dest, dst) || samePath(src, dst) {
		return nil
	}
	if fileExists(src) {
		switch strings.ToLower(filepath.Ext(src)) {
		case ".dwg", ".xlsx", ".xlsm", ".tsv", ".txt", ".md", ".markdown", ".csv", ".pdf", ".docx", ".dxf":
			rel, err := filepath.Rel(m.dest, dst)
			if err != nil {
				return err
			}
			if err = m.copyOne(src, rel, nil); err != nil {
				return err
			}
		default:
			return nil
		}
	}
	*p = dst
	return nil
}

func (m *migration) importJobs() error {
	base := filepath.Join(m.old.data, "jobs")
	list, err := os.ReadDir(base)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, d := range list {
		id := d.Name()
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("任务目录含有链接")
		}
		if !d.IsDir() {
			continue
		}
		if !safeJobID(id) {
			return fmt.Errorf("任务编号异常，请检查旧目录")
		}
		folder := filepath.Join(base, id)
		src := filepath.Join(folder, "job.json")
		b, err := os.ReadFile(src)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		m.copied[src] = fmt.Sprintf("%x", sha256.Sum256(b))
		var j Job
		if err = json.Unmarshal(b, &j); err != nil || j.ID != id {
			return fmt.Errorf("任务 %s 无法读取，请核对旧任务文件", id)
		}
		m.rememberJob(&j)
		if err = m.adjustRefs(j.Glossaries); err != nil {
			return err
		}
		j.HandoffID = ""
		j.OutDir = m.remap(j.OutDir)
		for _, p := range []*string{&j.Report, &j.Notes} {
			if err = m.outputRef(p); err != nil {
				return err
			}
		}
		if j.Status == "running" || j.Status == "queued" {
			j.Status, j.Stage, j.ETA = "interrupted", "旧版任务已暂停，请核对后继续", ""
		}
		for _, e := range j.Entries {
			if e == nil {
				return fmt.Errorf("任务 %s 有空校对记录，请检查旧任务文件", id)
			}
		}
		for i, f := range j.Files {
			if f == nil {
				return fmt.Errorf("任务 %s 有空图纸记录", id)
			}
			if f.Src, err = m.ref(f.Src); err != nil {
				return err
			}
			if err = m.outputRef(&f.Out); err != nil {
				return err
			}
			for k := range f.OutFiles {
				if err = m.outputRef(&f.OutFiles[k]); err != nil {
					return err
				}
			}
			for k := range f.Checks {
				check := &f.Checks[k]
				oldPath := check.Path
				if err = m.outputRef(&check.Path); err != nil {
					return err
				}
				if oldPath != "" && check.ReviewLayer != "" {
					// Markers are indexed by the full output path. A remapped
					// DWG needs a new list name, not just a directory copy.
					list := filepath.Join(folder, markerListName(oldPath))
					if fileExists(list) {
						dest := filepath.Join("jobs", id, markerListName(check.Path))
						if err = m.copyOne(list, dest, nil); err != nil {
							return err
						}
					}
				}
			}
			rel := filepath.Join("work", id, fmt.Sprintf("f%d", i+1))
			current := f.Src
			if underPath(m.dest, current) {
				staged, _ := filepath.Rel(m.dest, current)
				current = filepath.Join(m.stage, staged)
			}
			backup := filepath.Join(m.old.data, rel, "src.dwg")
			if fileExists(backup) {
				// v1.0.6 kept the work copy until successful output. Prefer
				// that exact revision if the source disappeared or was edited.
				expected, e := hashFile(backup)
				if e != nil {
					return e
				}
				if f.SourceHash != "" && f.SourceHash != expected {
					return fmt.Errorf("任务 %s 的工作副本与原图记录不符，请检查旧版数据", id)
				}
				if !sameFileDigest(current, expected) {
					name := filepath.Base(f.Name)
					if !filepath.IsLocal(name) || !strings.EqualFold(filepath.Ext(name), ".dwg") {
						name = "source.dwg"
					}
					ref := filepath.Join("uploads", "recovered-"+id, fmt.Sprintf("f%d", i+1), name)
					if err = m.copyOne(backup, ref, nil); err != nil {
						return err
					}
					f.Src = filepath.Join(m.dest, ref)
				}
				f.SourceHash = expected
			}
			f.Work = filepath.Join(m.dest, rel)
			f.ExtractHash = ""
		}
		out, err := json.Marshal(&j)
		if err != nil {
			return err
		}
		if err = m.copyOne(src, filepath.Join("jobs", id, "job.json"), out); err != nil {
			return err
		}
		if log := filepath.Join(folder, "job.log"); fileExists(log) {
			if err = m.copyOne(log, filepath.Join("jobs", id, "job.log"), nil); err != nil {
				return err
			}
		}
	}
	return nil
}
func (m *migration) importFiles() error {
	// Discover app-owned paths before processing settings. The staged
	// selection can be the only evidence when no job has been created yet.
	var instance InstanceInfo
	if b, err := os.ReadFile(filepath.Join(m.old.data, "instance.json")); err == nil && json.Unmarshal(b, &instance) == nil {
		m.rememberData(instance.DataDir)
	}
	for _, name := range []string{"staged.json", "settings.json"} {
		var refs StagedState
		if b, err := os.ReadFile(filepath.Join(m.old.data, name)); err == nil && json.Unmarshal(bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf}), &refs) == nil {
			for _, p := range append(refs.Files, refs.Glossaries...) {
				m.rememberUpload(p)
			}
		}
	}
	list, err := os.ReadDir(m.old.data)
	if err != nil {
		return err
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name() < list[j].Name() })
	for _, d := range list {
		n := d.Name()
		if !userDataName(n) {
			continue
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("旧版数据含有链接 %s", n)
		}
		switch n {
		case "settings.json", "staged.json":
			err = m.config(n)
		case "jobs":
			err = m.importJobs()
		case "uploads":
			err = m.copyTree(filepath.Join(m.old.data, n), n)
		default:
			err = m.copyOne(filepath.Join(m.old.data, n), n, nil)
		}
		if err != nil {
			return err
		}
	}
	out := filepath.Join(m.old.root, "翻译输出")
	if underPath(out, m.stage) {
		return fmt.Errorf("安装位置不能位于旧版输出目录内")
	}
	return m.copyTree(out, "旧版成果")
}
