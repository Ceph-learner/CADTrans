package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Set once before GUI, CLI or MCP starts. An installed cache must never become
// a portable profile, even if the installation marker goes missing.
var installedCache string

const (
	cacheMarker    = ".cadtrans-cache"
	cacheSignature = "CADTrans cache v1"
)

func cacheDirectory() string {
	if installedCache != "" {
		return installedCache
	}
	return dataDir
}

func uploadDirectory() string { return filepath.Join(cacheDirectory(), "uploads") }

func hasCacheMarker(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, cacheMarker))
	return err == nil
}

func legacyDefaultOutput() string {
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		return filepath.Join(home, "Documents", "CADTrans", "翻译输出")
	}
	if dir := installedDataDir(); dir != "" {
		return filepath.Join(dir, "翻译输出")
	}
	return ""
}

// Only the exact old installed default changes. Completed jobs retain their
// original absolute paths. No settings, source files or results are moved.
func currentOutput(p, exeDir string) string {
	if strings.TrimSpace(p) == "" || (installedCache != "" && samePath(p, legacyDefaultOutput())) {
		return defaultOutputDir(exeDir)
	}
	return p
}

// Keep recursive imports, output selection and Save As in agreement.
// Do not reserve the whole account tree: it may contain migrated drawings.
func managedTaskFolders() []string {
	dirs := []string{workRoot, filepath.Join(dataDir, "uploads"), filepath.Join(dataDir, "jobs"), filepath.Join(dataDir, "agent-files")}
	if installedCache != "" {
		dirs = append(dirs, installedCache, filepath.Join(dataDir, "work"))
	}
	return dirs
}

func resultFolder(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("请先选择输出目录")
	}
	dir, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	// The pre-1.1.4 work and upload trees remain live for older jobs.
	// A user-selected output must never enter a disposable task directory.
	for _, reserved := range managedTaskFolders() {
		if filepath.IsAbs(reserved) && (samePath(dir, reserved) || underPath(reserved, dir)) {
			return "", errors.New("这里存放任务记录或临时文件。请选择程序旁的“翻译输出”或其他独立文件夹，以免清理任务时丢失成果")
		}
	}
	return dir, nil
}

// Both the setup preflight and runtime must reject redirected paths, even
// when the selected directory has not yet been created.
func nearestDocumentFolder(path string) (*os.Root, error) {
	if !documentPath(path) {
		return nil, fmt.Errorf("请使用有效的完整目录路径。%s", path)
	}
	existing := path
	for {
		_, err := os.Lstat(existing)
		if err == nil {
			break
		}
		if !os.IsNotExist(err) || existing == filepath.Dir(existing) {
			return nil, fmt.Errorf("无法访问目录，请检查路径和权限。%s（%w）", existing, err)
		}
		existing = filepath.Dir(existing)
	}
	dir, err := documentFolder(existing)
	if err != nil {
		return nil, fmt.Errorf("目录不是普通文件夹或已被重定向，请检查路径。%s", existing)
	}
	return dir, nil
}

func ensureFolder(path string) error {
	path = filepath.Clean(path)
	dir, err := nearestDocumentFolder(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	existing := dir.Name()
	if existing == path {
		return nil
	}
	rel, err := filepath.Rel(existing, path)
	if err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("无法确定要创建的目录。%s", path)
	}
	if err = dir.MkdirAll(rel, 0700); err != nil {
		return fmt.Errorf("无法创建目录，请检查权限和磁盘空间。%s（%w）", path, err)
	}
	out, err := documentFolder(path)
	if err != nil {
		return fmt.Errorf("目录已变化，请重新选择。%s", path)
	}
	return out.Close()
}

// Publish the directory together with its marker. Simultaneous GUI and MCP
// startup cannot observe a half-written marker or claim an existing folder.
func createCache(path string) error {
	parent, err := documentFolder(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("安装位置已变化，请检查程序所在目录。%s", filepath.Dir(path))
	}
	defer parent.Close()
	stage, err := os.MkdirTemp(parent.Name(), ".cadtrans-cache-")
	if err != nil {
		return fmt.Errorf("无法在程序旁创建缓存，请检查安装位置的写入权限。%s（%w）", path, err)
	}
	temp := filepath.Base(stage)
	defer parent.Remove(temp)
	marker := filepath.Join(temp, cacheMarker)
	f, err := parent.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer parent.Remove(marker)
	_, err = io.WriteString(f, cacheSignature)
	if c := f.Close(); err == nil {
		err = c
	}
	if err != nil {
		return err
	}
	if err = parent.Rename(temp, filepath.Base(path)); err != nil {
		if _, concurrent := parent.Lstat(filepath.Base(path)); concurrent != nil {
			return err
		}
	}
	return nil
}

// Setup and the runtime use exactly the same read-only ownership check.
// Windows may add shell metadata when the folder is viewed in Explorer.
func verifyCache(path string) error {
	root, err := documentFolder(path)
	if err != nil {
		return errors.New("缓存目录不可访问，或已指向其他位置")
	}
	defer root.Close()
	info, err := root.Lstat(cacheMarker)
	if err != nil || !info.Mode().IsRegular() || isRedirectedFile(info) || info.Size() != int64(len(cacheSignature)) {
		return errors.New("未找到有效缓存标记，可能是旧便携版资料")
	}
	f, err := root.Open(cacheMarker)
	if err != nil {
		return errors.New("无法读取缓存标记")
	}
	b, err := io.ReadAll(io.LimitReader(f, int64(len(cacheSignature)+1)))
	marked := err == nil && string(b) == cacheSignature && agentSingleLink(f)
	f.Close()
	if !marked {
		return errors.New("缓存标记不匹配或与其他文件共用")
	}

	// Five entries at most. Do not enumerate a large unrelated directory.
	d, err := root.Open(".")
	if err != nil {
		return errors.New("无法打开缓存文件夹")
	}
	defer d.Close()
	entries, err := d.ReadDir(6)
	if err != nil {
		return errors.New("缓存目录无法读取")
	}
	found := false
	for _, e := range entries {
		name := e.Name()
		info, err := root.Lstat(name)
		if err != nil || isRedirectedFile(info) {
			return fmt.Errorf("“%s”不可读取或已指向其他位置", name)
		}
		switch {
		case name == cacheMarker:
			found = true
		case name == "work", name == "uploads":
			if !info.IsDir() {
				return fmt.Errorf("“%s”应为文件夹", name)
			}
		case strings.EqualFold(name, "desktop.ini"), strings.EqualFold(name, "Thumbs.db"):
			if !info.Mode().IsRegular() {
				return fmt.Errorf("系统文件“%s”类型不符", name)
			}
		default:
			return fmt.Errorf("发现其他资料“%s”", name)
		}
	}
	if len(entries) > 5 {
		return errors.New("缓存目录含有重复的系统文件")
	}
	if !found {
		return errors.New("缓存标记缺失或已被更改")
	}
	return nil
}

func checkCacheFolder(path string, create bool) error {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		if !create {
			return nil
		}
		if err = createCache(path); err != nil {
			return fmt.Errorf("无法初始化程序旁的缓存文件夹。%w", err)
		}
	}
	if err := verifyCache(path); err != nil {
		return fmt.Errorf("程序旁的 CADTrans_data 无法使用。%w。请保留原文件，核对目录内容和权限，或另选安装位置。%s", err, path)
	}
	return nil
}

func checkInstalledCache(create bool) error {
	if installedCache == "" {
		return nil
	}
	return checkCacheFolder(installedCache, create)
}

func ensureCacheFolder(path string) error {
	if err := checkInstalledCache(true); err != nil {
		return err
	}
	return ensureFolder(path)
}

func openDirectoryHandler(open func(string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !requirePOST(w, r) {
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
		var req struct {
			Kind string `json:"kind"`
		}
		if err != nil || checkJSONFields(json.NewDecoder(bytes.NewReader(raw)), 0, map[string]bool{"kind": true}) != nil ||
			json.Unmarshal(raw, &req) != nil {
			writeErr(w, errors.New("请选择要打开的目录"))
			return
		}
		var path string
		switch req.Kind {
		case "output":
			path, err = resultFolder(getSettings().OutputDir)
			if err != nil {
				writeErr(w, err)
				return
			}
		case "data":
			path = dataDir
		case "cache", "uploads", "work":
			if err = checkInstalledCache(true); err != nil {
				writeErr(w, err)
				return
			}
			path = map[string]string{"cache": cacheDirectory(), "uploads": uploadDirectory(), "work": workRoot}[req.Kind]
		default:
			writeErr(w, errors.New("请选择本软件的目录"))
			return
		}
		if err = ensureFolder(path); err != nil {
			writeErr(w, err)
			return
		}
		if err = open(path); err != nil {
			writeErr(w, fmt.Errorf("无法打开文件夹。%s（%w）", path, err))
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "path": path})
	}
}

// Only the explicit global shortcut may create a directory. A stale history
// button must not resurrect a removed job folder or open a different location.
func outputFolderHandler(open func(string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var target string
		if q.Has("id") {
			id := q.Get("id")
			if len(q["id"]) != 1 || !safeJobID(id) || isMarkedDeleted(id) {
				writeErr(w, fmt.Errorf("找不到这个任务，请刷新历史记录"))
				return
			}
			j, err := readJobFile(filepath.Join(jobDir(id), "job.json"))
			if err != nil || j.ID != id {
				writeErr(w, fmt.Errorf("找不到这个任务，请刷新历史记录"))
				return
			}
			// Preserve selection of a known result in older migrated folders.
			var results []string
			for _, f := range j.Files {
				if f != nil {
					results = append(results, f.OutFiles...)
					results = append(results, f.Out)
				}
			}
			for _, p := range append(results, j.Report, j.Notes) {
				if !documentPath(p) || !userDocument(p) {
					continue
				}
				if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() && !isRedirectedFile(st) {
					target = p
					break
				}
			}
			if target == "" {
				dir, err := documentFolder(j.OutDir)
				if err != nil {
					writeErr(w, fmt.Errorf("还没有成果文件夹，或已被移动、删除。请检查输出位置"))
					return
				}
				dir.Close()
				target = j.OutDir
			}
		} else {
			target = getSettings().OutputDir
			if target == "" {
				exe, _ := os.Executable()
				target = defaultOutputDir(filepath.Dir(exe))
			}
			var err error
			target, err = resultFolder(target)
			if err == nil {
				err = ensureFolder(target)
			}
			if err != nil {
				writeErr(w, err)
				return
			}
		}
		if err := open(target); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "target": target})
	}
}
