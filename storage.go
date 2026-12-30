package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var initFailure error

// An installation marker is owned by Setup. Changing the program folder never
// silently switches the data folder of another entry point (MCP, CLI, GUI).
func installedMode() bool {
	p, e := os.Executable()
	if e != nil {
		return false
	}
	_, e = os.Stat(filepath.Join(filepath.Dir(p), "CADTrans.install"))
	return e == nil
}

func installedDataDir() string {
	root := os.Getenv("LOCALAPPDATA")
	if root == "" {
		if home, err := os.UserHomeDir(); err == nil {
			root = filepath.Join(home, "AppData", "Local")
		}
	}
	if !filepath.IsAbs(root) {
		return ""
	}
	return filepath.Join(root, "CADTrans", "UserData")
}

func defaultOutputDir(exeDir string) string {
	return filepath.Join(exeDir, "翻译输出")
}

func migrateLayoutDefaults(s *Settings) {
	s.MarkReview = true
	if strings.Join(s.LayoutSchemes, ",") == "wrap,width" {
		s.LayoutSchemes = []string{"smart"}
	}
	if strings.Join(s.LayoutSchemesEnZh, ",") == "unbreak,center" {
		s.LayoutSchemesEnZh = []string{"smart"}
	}
}

// Temporary files are private to this write, even across processes. Publish
// only a completed file. Transient Windows sharing violations get short retries.
func atomicFile(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".cadtr-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	for n := 0; n < 5; n++ {
		if err = os.Rename(tmp, path); err == nil {
			return nil
		}
		if !os.IsPermission(err) && !strings.Contains(err.Error(), "used by another process") {
			return err
		}
		time.Sleep(time.Duration(10*(n+1)) * time.Millisecond)
	}
	return err
}

func lockJobMutation(id string) (func(), error) {
	if !safeJobID(id) {
		return nil, fmt.Errorf("任务号不正确")
	}
	lockdir := filepath.Join(dataDir, "locks")
	if err := os.MkdirAll(lockdir, 0700); err != nil {
		return nil, err
	}
	unlock, err := exclusiveLock(filepath.Join(lockdir, id+".lock"))
	if err != nil {
		return nil, fmt.Errorf("任务正在被另一个窗口或助手修改，请刷新后重试")
	}
	return unlock, nil
}

func readRevision(path string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var a struct{ Revision int64 }
	// Read just the header of a large job whenever possible. Older files can
	// have a different order, and are read once in full.
	dec := json.NewDecoder(f)
	if _, err = dec.Token(); err != nil {
		return 0, err
	}
	for dec.More() {
		t, er := dec.Token()
		if er != nil {
			return 0, er
		}
		if t == "revision" {
			er = dec.Decode(&a.Revision)
			return a.Revision, er
		}
		if t != "handoffId" && t != "example" {
			break
		}
		var skip any
		if er = dec.Decode(&skip); er != nil {
			return 0, er
		}
	}
	if _, err = f.Seek(0, 0); err != nil {
		return 0, err
	}
	err = json.NewDecoder(f).Decode(&a)
	return a.Revision, err
}

// On Windows a path-only Stat can resolve its file ID lazily. Capture
// metadata through the open handle while it still refers to this revision.
func savedJobInfo(path string) (os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Stat()
}

func (j *Job) persist() error {
	j.saveMu.Lock()
	defer j.saveMu.Unlock()
	if j.deleted.Load() || isMarkedDeleted(j.ID) {
		return nil
	}
	if !safeJobID(j.ID) {
		return errors.New("任务编号无效，未保存")
	}
	d := jobDir(j.ID)
	j.mu.Lock()
	loaded := j.savedFile != nil || j.Revision != 0
	j.mu.Unlock()
	if !loaded {
		if err := os.MkdirAll(d, 0700); err != nil {
			return err
		}
	}
	path := filepath.Join(d, "job.json")
	var un func()
	var err error
	for i := 0; i < 10; i++ {
		un, err = exclusiveLock(filepath.Join(d, "write.lock"))
		if err == nil {
			break
		}
		time.Sleep(12 * time.Millisecond)
	}
	if err != nil {
		return fmt.Errorf("暂时无法锁定任务文件：%w", err)
	}
	defer un()
	old, err := readRevision(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("无法确认历史任务版本，已保留原文件：%w", err)
	}
	j.mu.Lock()
	if loaded && (os.IsNotExist(err) || j.Revision != old) || !loaded && old > 0 {
		j.mu.Unlock()
		return errors.New("已有更新的校对结果，请刷新后重试")
	}
	next := max(old, j.Revision) + 1
	previous := j.Revision
	j.Revision = next
	b, err := json.Marshal(j)
	j.Revision = previous
	j.mu.Unlock()
	if err != nil {
		return err
	}
	if j.deleted.Load() || isMarkedDeleted(j.ID) {
		return nil
	}
	if err = atomicFile(path, b); err != nil {
		return err
	}
	st, _ := savedJobInfo(path)
	j.mu.Lock()
	j.Revision = next
	// If metadata could not be read, fall back to a fresh load next time.
	j.savedFile = st
	j.mu.Unlock()
	return nil
}

func localTaskActive(id string) bool {
	return safeJobID(id) && mcpLockHeld(filepath.Join(jobDir(id), "local.lock"))
}
func acquireLocalTask(id string) (func(), error) {
	if !safeJobID(id) {
		return nil, fmt.Errorf("任务编号无效")
	}
	release, err := exclusiveLock(filepath.Join(jobDir(id), "local.lock"))
	if err != nil {
		return nil, fmt.Errorf("任务被占用或已移除，请刷新后重试")
	}
	return release, nil
}
