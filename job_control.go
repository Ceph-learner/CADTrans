package main

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
)

var errJobChanged = errors.New("任务状态或校对稿已更新，本次操作未执行。请刷新并核对后再试")

// Control buttons carry the version shown at the time of user confirmation.
// The same cross-process lock protects the compare and the operation against
// concurrent edits, assistant submissions, a retry, and a second dialog.
func serveJobControl(w http.ResponseWriter, r *http.Request, action string) {
	if !requirePOST(w, r) {
		return
	}
	q := r.URL.Query()
	id := q.Get("id")
	if !requireJobID(w, id) {
		return
	}
	rev, err := strconv.ParseInt(q.Get("revision"), 10, 64)
	if err != nil || rev < 0 || len(q["revision"]) != 1 || len(q["id"]) != 1 {
		writeErr(w, fmt.Errorf("没有有效的任务版本，请刷新后再操作"))
		return
	}
	release, err := lockJobMutation(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	defer release()
	err = controlJob(id, action, rev)
	if errors.Is(err, errJobChanged) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	} else if err != nil {
		writeErr(w, err)
	} else {
		writeJSON(w, 200, map[string]any{"ok": true})
	}
}

func controlJob(id, action string, rev int64) error {
	if liveMCPTask(id) {
		return fmt.Errorf("外部助手正在处理这份图纸。请等它完成或在该助手中停止操作，再重试")
	}
	// Don't trust the UI's list cache or a cached mtime after another
	// process has just published a newer review.
	p := safeJobPath(id)
	if p == "" || workRoot == "" {
		return fmt.Errorf("任务路径不正确")
	}
	j, err := readJobFile(filepath.Join(p, "job.json"))
	if err != nil {
		return err
	}
	if j.ID != id {
		return fmt.Errorf("任务记录与目录不匹配，操作已取消")
	}
	activeMu.Lock()
	local := active[id] != nil
	processing := cancels[id] != nil
	activeMu.Unlock()
	busy := j.Status == "running" || j.Status == "queued" || processing || localTaskActive(id)
	if action == "cancel" {
		if !local && busy {
			if !processing && j.Engine == "external" && j.Status == "running" {
				// serveJobControl holds the mutation lock. An assistant that died
				// while extracting or generating cannot receive a cancel request.
				return interruptOrphanedMCPLocked(id, rev)
			}
			return fmt.Errorf("任务由另一个窗口处理，请在原窗口取消")
		}
		return cancelJob(id, rev)
	}
	if rev != j.Revision {
		return errJobChanged
	}
	if busy {
		return fmt.Errorf("任务正在处理，请等处理结束后再操作")
	}
	switch action {
	case "retry":
		switch j.Status {
		case "interrupted", "error", "canceled":
			return enqueue(j)
		default:
			return errJobChanged
		}

	}
	return fmt.Errorf("无法识别的任务操作")
}
