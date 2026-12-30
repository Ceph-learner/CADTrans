package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// A stored path authorizes cleanup only at this particular task and file
// index. Missing files and stale locations cannot confer ownership elsewhere.
func savedWorkBase(id string, index int, saved string) string {
	if saved == "" && installedCache == "" {
		return workRoot // Historical portable records had only one possible root.
	}
	if !filepath.IsAbs(saved) {
		return ""
	}
	slot := fmt.Sprintf("f%d", index+1)
	if samePath(saved, filepath.Join(workRoot, id, slot)) {
		return workRoot
	}
	former := filepath.Join(dataDir, "work")
	if installedCache != "" && samePath(saved, filepath.Join(former, id, slot)) {
		return former
	}
	return ""
}

// Reuse a legacy slot containing the working DWG. If the slot has vanished,
// a fresh job folder beside the program is fine unless another task already
// occupies that slot. In that case rebuild at the original account location.
func workBase(id string, index int, saved string) string {
	base := savedWorkBase(id, index, saved)
	if base != "" && base != workRoot {
		if _, err := os.Lstat(saved); !os.IsNotExist(err) {
			return base
		}
		newSlot := filepath.Join(workRoot, id, fmt.Sprintf("f%d", index+1))
		if _, err := os.Lstat(newSlot); !os.IsNotExist(err) {
			return base
		}
	}
	return workRoot
}

func prepareWorkFolder(base, id string, slot int) (string, error) {
	if !safeJobID(id) || !filepath.IsAbs(base) {
		return "", fmt.Errorf("工作目录无效")
	}
	if samePath(base, workRoot) {
		if err := checkInstalledCache(true); err != nil {
			return "", err
		}
	}
	p := filepath.Join(base, id)
	if slot > 0 {
		p = filepath.Join(p, fmt.Sprintf("f%d", slot))
	}
	if err := ensureFolder(p); err != nil {
		return "", fmt.Errorf("无法使用工作目录。%w", err)
	}
	if slot > 0 {
		// CAD writes several fixed filenames in this private folder. Refuse
		// pre-existing redirects before opening or clearing intermediates.
		names, err := os.ReadDir(p)
		if err != nil {
			return "", err
		}
		for _, name := range names {
			info, err := name.Info()
			if err != nil || isRedirectedFile(info) || (!info.Mode().IsRegular() && !info.IsDir()) {
				return "", fmt.Errorf("工作目录存在异常文件或链接，请检查后重试。%s", p)
			}
			if info.Mode().IsRegular() {
				f, err := os.Open(filepath.Join(p, name.Name()))
				if err != nil {
					return "", fmt.Errorf("无法确认工作文件，请先检查占用和权限。%w", err)
				}
				single := agentSingleLink(f)
				f.Close()
				if !single {
					return "", fmt.Errorf("工作文件与其他位置共用，已停止写入。%s", p)
				}
			}
		}
	}
	return p, nil
}

// A historical user-picked directory can predate today's output checks.
// Inspect the whole job before removing anything, including its job record.
func protectJobDocuments(j *Job, roots []string) error {
	refs := []string{j.OutDir, j.Report, j.Notes}
	refs = append(refs, j.Glossaries...)
	for _, file := range j.Files {
		if file != nil {
			refs = append(refs, file.Src, file.Out)
			refs = append(refs, file.OutFiles...)
			for _, check := range file.Checks {
				refs = append(refs, check.Path)
			}
		}
	}
	for _, p := range refs {
		if p == "" {
			continue
		}
		if referredPath(p, roots) {
			if _, err := os.Lstat(p); !os.IsNotExist(err) {
				return fmt.Errorf("任务目录内还有原图、术语表或成果，已停止删除。请先把文件移到其他目录。%s", p)
			}
		}
	}
	return nil
}

// Directory scans never import our own working copies or cached uploads.
// Picking an individual file explicitly is a separate operation.
func scanDrawings(path string, recursive bool, unreadable func(string)) ([]string, error) {
	dir, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	roots := managedTaskFolders()
	exe, _ := os.Executable()
	outputs := []string{defaultOutputDir(filepath.Dir(exe)), getSettings().OutputDir}
	if installedCache != "" {
		outputs = append(outputs, legacyDefaultOutput())
	}
	files := []string{}
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			if unreadable == nil || p == dir {
				return e
			}
			unreadable(filepath.Base(p))
			return nil
		}
		if d.IsDir() {
			if p != dir && !recursive {
				return filepath.SkipDir
			}
			for _, root := range roots {
				if samePath(p, root) || (p == dir && underPath(root, dir)) {
					return filepath.SkipDir
				}
			}
			if p != dir {
				for _, output := range outputs {
					if samePath(output, p) {
						return filepath.SkipDir
					}
				}
			}
			if strings.EqualFold(d.Name(), "CADTrans_data") && hasCacheMarker(p) {
				return filepath.SkipDir
			}
		} else if strings.EqualFold(filepath.Ext(d.Name()), ".dwg") && d.Type().IsRegular() && !isLangOutputName(d.Name()) {
			files = append(files, p)
		}
		return nil
	})
	return files, err
}
