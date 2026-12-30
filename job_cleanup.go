package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Deletion plans never own a tree. Only known direct children captured
// before the first change can be unlinked. Never follow a replacement link.
type cleanupFolder struct {
	path  string
	dir   os.FileInfo
	files map[string]os.FileInfo
}

var workProduct = regexp.MustCompile(`^(?:repl_[a-z]+\.(?:txt|log)|review_[a-z]+\.txt|table_[a-z]+\.tsv(?:\.done)?|out_[a-z]+\.dwg|after_[a-z]+\.txt(?:\.cells)?|(?:replace|verify)_[a-z]+(?:\.scr|_acad\.log))$`)
var markFileName = regexp.MustCompile(`^marks-[0-9a-f]{32}\.txt$`)

func knownJobFile(name string) bool {
	switch name {
	case "job.json", "job.log", "local.lock", "mcp.lock", "write.lock", recoveryName:
		return true
	}
	return markFileName.MatchString(name)
}
func knownWorkFile(name string) bool {
	switch name {
	case "cache", "src.dwg", "ext.txt", "ext.txt.cells", "extract.scr", "extract_acad.log", "cadtr.lsp", "CADTrans.Tables.dll":
		return true
	}
	if !workProduct.MatchString(name) {
		return false
	}
	_, tail, _ := strings.Cut(name, "_")
	id, _, _ := strings.Cut(tail, ".")
	id, _, _ = strings.Cut(id, "_")
	for _, variants := range [][]SchemeInfo{AvailableSchemes, AvailableSchemesEnZh} {
		for _, sc := range variants {
			if sc.ID == id {
				return true
			}
		}
	}
	return false
}

// Capture identities from open handles. On Windows a path-based Stat alone
// can resolve to a new file by the time os.SameFile is called.
func folderInventory(dir *os.Root) (os.FileInfo, []string, error) {
	f, err := dir.Open(".")
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	names, err := f.Readdirnames(-1)
	return st, names, err
}

func inspectCleanup(path string, known func(string) bool) (cleanupFolder, error) {
	plan := cleanupFolder{path: path, files: map[string]os.FileInfo{}}
	root, err := documentFolder(path)
	if err != nil {
		return plan, fmt.Errorf("无法确认任务目录，已停止删除。%s", path)
	}
	defer root.Close()
	info, names, err := folderInventory(root)
	if err != nil {
		return plan, fmt.Errorf("无法读取任务目录，已停止删除。%s", path)
	}
	plan.dir = info
	for _, name := range names {
		if !known(name) {
			return plan, fmt.Errorf("任务目录有其他文件或文件夹，请移出后再删除。%s", filepath.Join(path, name))
		}
		st, _, err := agentFile(root, name, 0)
		if err != nil || st == nil || st.Mode().Perm()&0200 == 0 || !canRemoveFile(filepath.Join(path, name)) {
			return plan, fmt.Errorf("任务文件被占用、只读或存在链接。请关闭相关程序并检查文件后重试。%s", filepath.Join(path, name))
		}
		plan.files[name] = st
	}
	return plan, nil
}

func (p cleanupFolder) open() (*os.Root, error) {
	root, err := documentFolder(p.path)
	if err != nil {
		return nil, errJobChanged
	}
	st, err := root.Stat(".")
	if err != nil || !os.SameFile(st, p.dir) {
		root.Close()
		return nil, errJobChanged
	}
	return root, nil
}

func (p cleanupFolder) remove() error {
	dir, err := p.open()
	if err != nil {
		return err
	}
	for name, info := range p.files {
		st, _, e := agentFile(dir, name, 0)
		if e != nil || !sameHistoryVersion(st, info) {
			dir.Close()
			return errJobChanged
		}
		if e = dir.Remove(name); e != nil {
			dir.Close()
			return e
		}
	}
	dir.Close()
	// Only remove the directory if still empty and still the original one.
	st, err := os.Lstat(p.path)
	if err != nil || !st.IsDir() || isRedirectedFile(st) || !os.SameFile(st, p.dir) {
		return errJobChanged
	}
	return os.Remove(p.path)
}

type workCleanup struct {
	slots []cleanupFolder
	roots []string
}

// A partially retried job can span two work roots. Inspect every registered
// slot first. A problem in f2 must leave f1 and the job record untouched.
func inspectJobWork(j *Job) (workCleanup, error) {
	var plan workCleanup
	if !safeJobID(j.ID) {
		return plan, fmt.Errorf("任务编号无效")
	}
	plan.roots = []string{jobDir(j.ID), filepath.Join(dataDir, "agent-files", agentOwner(j.ID))}
	parents := map[string]bool{}
	for i, file := range j.Files {
		if file == nil {
			continue
		}
		base := savedWorkBase(j.ID, i, file.Work)
		if base == "" {
			continue
		}
		parent := filepath.Join(base, j.ID)
		if !parents[base] {
			plan.roots = append(plan.roots, parent)
			parents[base] = true
		}
		slot := filepath.Join(parent, fmt.Sprintf("f%d", i+1))
		if _, err := os.Lstat(slot); os.IsNotExist(err) {
			continue
		}
		if samePath(base, workRoot) {
			if err := checkInstalledCache(false); err != nil {
				return plan, err
			}
		}
		p, err := inspectCleanup(slot, knownWorkFile)
		if err != nil {
			return plan, err
		}
		if p.files["src.dwg"] != nil && file.SourceHash != "" {
			hash, err := hashFile(filepath.Join(slot, "src.dwg"))
			if err != nil || !strings.EqualFold(hash, file.SourceHash) {
				return plan, fmt.Errorf("工作图纸已被修改，请先另存并移出工作目录。%s", slot)
			}
		}
		plan.slots = append(plan.slots, p)
	}
	return plan, protectJobDocuments(j, plan.roots)
}

func (p workCleanup) remove() error {
	for _, slot := range p.slots {
		if err := slot.remove(); err != nil {
			return err
		}
		parent := filepath.Dir(slot.path)
		// Unrelated parent files and unregistered slots must survive.
		if st, e := os.Lstat(parent); e == nil && st.IsDir() && !isRedirectedFile(st) {
			_ = os.Remove(parent)
		}
	}
	return nil
}

func removeJobWork(j *Job) error {
	plan, err := inspectJobWork(j)
	if err != nil {
		return err
	}
	return plan.remove()
}
