package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Order when several locks are needed: job mutation, staged selection, then
// references. Never take setMu or stagedMu while holding the references lock.
func lockReferences() (func(), error) {
	for n := 0; n < 40; n++ {
		if unlock, err := lockJobMutation("input-refs"); err == nil {
			return unlock, nil
		}
		time.Sleep(15 * time.Millisecond)
	}
	return nil, errors.New("正在检查图纸或清理其他任务，请稍后重试")
}

func inFolder(dir, p string) bool {
	return dir != "" && p != "" && (samePath(dir, p) || underPath(dir, p))
}

// Resolve local aliases too, without waking disconnected file servers.
func referenceAlias(path string) string {
	if filepath.IsAbs(path) && assistantLocalDrive(path) {
		if p := finalReferencePath(path); p != "" && !samePath(path, p) {
			return p
		}
	}
	return ""
}

func pathInRoots(path, alias string, roots []string) bool {
	for _, base := range roots {
		if inFolder(base, path) || inFolder(base, alias) {
			return true
		}
	}
	return false
}
func referredPath(path string, roots []string) bool {
	return pathInRoots(path, referenceAlias(path), roots)
}

type referenceScan struct {
	private []string
	output  string
	used    bool
	seen    map[string]bool
}

func (s *referenceScan) check(paths ...string) error {
	if s.seen == nil {
		s.seen = make(map[string]bool)
	}
	for _, p := range paths {
		if p == "" || s.seen[p] {
			continue
		}
		s.seen[p] = true
		alias := referenceAlias(p)
		if pathInRoots(p, alias, s.private) {
			return errors.New("其他任务、导入列表或设置还在使用本次任务的临时文件。请先另存并切换文件，再删除历史")
		}
		if !s.used && (inFolder(s.output, p) || inFolder(s.output, alias)) {
			s.used = true
		}
	}
	return nil
}

var errCheckRefs = errors.New("无法核对其他任务或导入列表是否仍在使用这些文件。请检查历史记录和目录权限后重试")

func (s *referenceScan) users(ctx context.Context, id string, defaults Settings) error {
	// Read the actual profile under the publication locks. Limit decoding
	// to the fields we need; do not materialize translations or secrets.
	var pref struct {
		OutputDir  string
		Glossaries []string
	}
	var staged StagedState
	for _, item := range []struct {
		name string
		dest any
	}{
		{"settings.json", &pref}, {"staged.json", &staged},
	} {
		b, e := os.ReadFile(filepath.Join(dataDir, item.name))
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || json.Unmarshal(b, item.dest) != nil {
			return errCheckRefs
		}
	}
	if err := s.check(defaults.OutputDir, pref.OutputDir, staged.OutDir); err != nil {
		return err
	}
	for _, paths := range [][]string{defaults.Glossaries, pref.Glossaries, staged.Files, staged.Glossaries} {
		if err := s.check(paths...); err != nil {
			return err
		}
	}

	// Do not use the most recent 50, the summary cache, or active[] here.
	dir := filepath.Join(dataDir, "jobs")
	all, err := os.ReadDir(dir)
	if err != nil {
		return errCheckRefs
	}
	var snap historySnapshot
	for _, d := range all {
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.Name() == id {
			continue
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errCheckRefs
		}
		if !d.IsDir() {
			continue
		}
		st, e := d.Info()
		if e != nil || isRedirectedFile(st) {
			return errCheckRefs
		}
		path := filepath.Join(dir, d.Name(), "job.json")
		info, e := os.Lstat(path)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || !info.Mode().IsRegular() || isRedirectedFile(info) {
			return errCheckRefs
		}
		var other struct {
			ID, OutDir, Report, Notes string
			Glossaries                []string
			Files                     []struct {
				Src, Work, Out string
				OutFiles       []string
				Checks         []struct{ Path string }
			}
		}
		if _, e = snap.read(path); e != nil || json.Unmarshal(snap.Bytes(), &other) != nil || other.ID != d.Name() {
			return errCheckRefs
		}
		if err := s.check(other.OutDir, other.Report, other.Notes); err != nil {
			return err
		}
		if err := s.check(other.Glossaries...); err != nil {
			return err
		}
		for _, f := range other.Files {
			if err := s.check(f.Src, f.Work, f.Out); err != nil {
				return err
			}
			if err := s.check(f.OutFiles...); err != nil {
				return err
			}
			for _, c := range f.Checks {
				if err := s.check(c.Path); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
