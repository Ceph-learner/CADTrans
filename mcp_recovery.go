package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// A stopped assistant leaves its per-task lock file behind. The OS releases
// the handle even on a crash. Neither a disconnected client nor a long silence
// proves that a worker has stopped (a finalizer can outlive its stdio client).
func recoverOrphanedMCP(id string, revision int64) bool {
	if !safeJobID(id) || !assistantFile(filepath.Join(jobDir(id), "mcp.lock")) {
		return false
	}
	unlock, err := lockJobMutation(id)
	if err != nil {
		return false
	}
	defer unlock()
	return interruptOrphanedMCPLocked(id, revision) == nil
}

// Caller holds lockJobMutation. Keep ownership of both worker locks until the
// new revision is published, and never turn an unclaimed queued job into a
// failed one. The GUI can later retry using the translations already on disk.
func interruptOrphanedMCPLocked(id string, revision int64) error {
	busy := errors.New("无法确认外部任务已停止。请检查原窗口或助手，稍后再试")
	dir := safeJobPath(id)
	if dir == "" || revision <= 0 || isMarkedDeleted(id) || !assistantDir(filepath.Dir(dir)) || !assistantDir(dir) {
		return busy
	}
	activeMu.Lock()
	local := active[id] != nil || cancels[id] != nil
	activeMu.Unlock()
	if local || isFinalizing(id) {
		return busy
	}
	p := filepath.Join(dir, "mcp.lock")
	if !assistantFile(p) {
		return busy
	}
	release, err := exclusiveLock(p)
	if err != nil {
		return busy
	}
	defer release()

	// Read the authoritative version before claiming local.lock. A stale
	// summary might describe a job already re-queued in another window;
	// taking its worker lock could prevent the new worker from starting.
	path := filepath.Join(dir, "job.json")
	if !assistantFile(path) {
		return busy
	}
	j, err := readJobFile(path)
	if err != nil || j.ID != id || j.Revision != revision || j.Engine != "external" || j.Status != "running" {
		return errJobChanged
	}

	// A retry or user-confirmed write can transfer the same job to a local
	// worker. Its lock may legitimately be absent before the first such run.
	if st, err := os.Lstat(filepath.Join(dir, "local.lock")); err == nil {
		if !st.Mode().IsRegular() || isRedirectedFile(st) {
			return busy
		}
	} else if !os.IsNotExist(err) {
		return busy
	}
	releaseLocal, err := acquireLocalTask(id)
	if err != nil {
		return busy
	}
	defer releaseLocal()

	// save compares the revision again under write.lock before replacing it.
	j.Status, j.Stage, j.ETA = "interrupted", "外部任务已中断，校对记录已保留。请确认 AutoCAD 已停止处理这份图纸后再重试", ""
	if err := j.save(); err != nil {
		return fmt.Errorf("未能保存任务中断状态，请稍后重试：%w", err)
	}
	summaryMu.Lock()
	delete(summaryCache, id)
	summaryMu.Unlock()
	return nil
}
