package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type outputSnapshot struct {
	path  string
	dir   os.FileInfo
	files map[string]checkedOutput
}
type checkedOutput struct {
	info os.FileInfo
	hash string
}

func (s outputSnapshot) matches(current outputSnapshot) bool {
	if s.dir == nil || current.dir == nil || s.path != current.path || !os.SameFile(s.dir, current.dir) || len(s.files) != len(current.files) {
		return false
	}
	for name, file := range s.files {
		now, ok := current.files[name]
		if !ok || !sameHistoryVersion(file.info, now.info) || file.hash != now.hash {
			return false
		}
	}
	return true
}

// The first drawing may be saved in CAD while a later, larger drawing is
// being read. Do one final inexpensive sweep of every original identity
// immediately before passing the folder to the shell. The native sink then
// verifies the inventory again at the shell's pre-delete callback.
func (s outputSnapshot) current() bool {
	root, err := documentFolder(s.path)
	if err != nil {
		return false
	}
	defer root.Close()
	st, names, err := folderInventory(root)
	if err != nil || !os.SameFile(s.dir, st) || len(names) != len(s.files) {
		return false
	}
	for _, n := range names {
		item, ok := s.files[n]
		if !ok {
			return false
		}
		info, _, e := agentFile(root, n, 0)
		if e != nil || !sameHistoryVersion(info, item.info) || protectedOutput(info) {
			return false
		}
	}
	return true
}

type checkedReader struct {
	ctx context.Context
	io.Reader
}

func (r checkedReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(b)
}

func checkOutput(ctx context.Context, root *os.Root, name string) (checkedOutput, error) {
	var out checkedOutput
	st, err := root.Lstat(name)
	if err != nil || !st.Mode().IsRegular() || isRedirectedFile(st) {
		return out, errJobChanged
	}
	f, err := root.Open(name)
	if err != nil {
		return out, err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !sameHistoryVersion(before, st) || !agentSingleLink(f) {
		return out, errJobChanged
	}
	h := sha256.New()
	n, err := io.Copy(h, checkedReader{ctx, f})
	if err != nil {
		return out, err
	}
	after, err := root.Lstat(name)
	if err != nil || n != before.Size() || !sameHistoryVersion(before, after) || !agentSingleLink(f) {
		return out, errJobChanged
	}
	return checkedOutput{before, fmt.Sprintf("%x", h.Sum(nil))}, nil
}

// Only explicit paths in this job can be candidates. Neither a common
// suffix nor a familiar DWG name proves ownership. Saved-as clean copies
// are user documents and are intentionally absent from the manifest.
func recordedResults(j *Job) (map[string]publishedFile, []string, string) {
	known := make(map[string]publishedFile)
	var sources []string
	var reason string
	add := func(path, expected string) {
		if path == "" {
			return
		}
		if !documentPath(path) || !samePath(filepath.Dir(path), j.OutDir) || !strings.EqualFold(filepath.Ext(path), expected) {
			reason = "成果分布在不同位置，无法一次回收。"
			return
		}
		name := filepath.Base(path)
		known[name] = publishedFile{Name: name}
	}
	add(j.Report, ".xlsx")
	add(j.Notes, ".md")
	for _, f := range j.Files {
		if f == nil || f.Src == "" {
			reason = "无法核对原图位置。"
			continue
		}
		sources = append(sources, f.Src)
		add(f.Out, ".dwg")
		for _, out := range f.OutFiles {
			add(out, ".dwg")
		}
		for _, c := range f.Checks {
			add(c.Path, ".dwg")
		}
	}
	for _, stamp := range j.Published {
		ext := strings.ToLower(filepath.Ext(stamp.Name))
		if !filepath.IsLocal(stamp.Name) || filepath.Base(stamp.Name) != stamp.Name ||
			(ext != ".xlsx" && ext != ".md" && ext != ".dwg") || len(stamp.SHA256) != 64 || stamp.Bytes < 0 {
			reason = "成果清单不完整，请手动核对。"
			continue
		}
		known[stamp.Name] = stamp
	}
	return known, sources, reason
}

func (s *deleteService) inspectOutputs(ctx context.Context, j *Job, p *deletePreview, used bool) outputSnapshot {
	var result outputSnapshot
	p.Files = []string{}
	known, sources, reason := recordedResults(j)
	p.HasOutput = len(known) > 0 || reason != ""
	if j.OutDir == "" || !documentPath(j.OutDir) || !assistantLocalDrive(j.OutDir) {
		p.Reason = "只能回收本机上的独立成果文件夹。"
		return result
	}
	st, err := os.Lstat(j.OutDir)
	if os.IsNotExist(err) {
		if reason == "" {
			p.HasOutput = false
		}
		p.Reason = "成果文件夹尚未生成或已移走。"
		return result
	}
	p.HasOutput = true
	if err != nil || !st.IsDir() || isRedirectedFile(st) {
		p.Reason = "无法核对成果文件夹，请检查位置和权限。"
		return result
	}
	if _, err = resultFolder(j.OutDir); err != nil || !jobIDRe.MatchString(j.ID) || len(sources) == 0 || filepath.Base(j.OutDir) != jobFolderName(sources, j.ID) {
		p.Reason = "无法确认这是本次任务单独生成的文件夹。"
		return result
	}
	for _, path := range append(sources, j.Glossaries...) {
		if referredPath(path, []string{j.OutDir}) {
			p.Reason = "成果目录中还有原图或术语表，不能回收。"
			return result
		}
	}
	root, err := documentFolder(j.OutDir)
	if err != nil {
		p.Reason = "成果路径含链接或已移动，无法回收。"
		return result
	}
	info, names, err := folderInventory(root)
	if err != nil || !os.SameFile(st, info) {
		root.Close()
		p.Reason = "无法读取成果目录，请稍后重试。"
		return result
	}
	result = outputSnapshot{j.OutDir, info, make(map[string]checkedOutput)}
	sort.Strings(names)
	legacy := false
	if len(known) == 0 {
		reason = "没有可验证的成果清单，请手动核对。"
	}
	for _, name := range names {
		stamp, ok := known[name]
		if !ok {
			if strings.HasPrefix(name, "~$") || strings.EqualFold(filepath.Ext(name), ".dwl") || strings.EqualFold(filepath.Ext(name), ".dwl2") {
				reason = "成果可能正在使用，请先关闭 CAD 或 Excel 后重试。"
			} else {
				reason = "文件夹里还有未登记的文件或文件夹，不能一起回收。"
			}
			continue
		}
		item, e := checkOutput(ctx, root, name)
		if e != nil || !canRemoveFile(filepath.Join(j.OutDir, name)) {
			reason = "成果被占用、正在变化或含链接。请先关闭 CAD 或 Excel 后重试。"
			continue
		}
		if protectedOutput(item.info) {
			reason = "成果包含只读、隐藏、离线或系统文件，请手动核对。"
		}
		if stamp.SHA256 == "" {
			legacy = true
		} else if item.hash != stamp.SHA256 || item.info.Size() != stamp.Bytes {
			reason = "成果生成后有修改，已保护整个文件夹。请手动核对。"
		}
		result.files[name] = item
		p.Files = append(p.Files, name)
		p.Bytes += item.info.Size()
	}
	// Windows OpenRoot pins this directory against a delete-access probe.
	// Drop our own handle before asking the desktop shell about availability.
	root.Close()
	switch {
	case used:
		p.Reason = "其他任务、导入列表或设置仍在使用这里的文件，不能回收。"
	case reason != "":
		p.Reason = reason
	case len(names) == 0:
		p.Reason = "成果文件夹已空，没有文件需要回收。"
	case !s.available(j.OutDir):
		p.Reason = "这个位置无法安全移到回收站，成果会保留。"
	default:
		p.CanRecycle = true
		if legacy {
			p.Reason = "旧版任务无法判断是否手改过，回收前请先核对文件。"
		}
	}
	return result
}
