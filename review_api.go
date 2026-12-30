package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
)

var maintenance atomic.Int64
var serverExit func()

const keyPlaceholder = "********"

func publicSettings() Settings {
	s := getSettings()
	if s.APIKey != "" {
		s.APIKey = keyPlaceholder
	}
	return s
}
func resolveSavedKey(s *Settings) error {
	if s.APIKey != keyPlaceholder {
		return nil
	}
	old := getSettings()
	if strings.TrimSuffix(old.BaseURL, "/") != strings.TrimSuffix(s.BaseURL, "/") {
		return fmt.Errorf("已更换翻译服务，请重新输入新服务的密钥，或清空密钥使用本地服务")
	}
	s.APIKey = old.APIKey
	return nil
}

// Snapshot under the job lock, but never wait for the browser or read the
// filesystem while holding it. Progress polls do not serialize all the text.
func serveJobView(w http.ResponseWriter, r *http.Request, j *Job) {
	brief := r.URL.Query().Get("brief") == "1"
	// The worker sets waiting_finalize/done just before publishing the
	// revision to disk. A fast client must not receive an editable revision
	// until the worker has released its task lock. This also covers a disk
	// snapshot returned instead of the active Job during the atomic rename.
	activeMu.Lock()
	finishing := cancels[j.ID] != nil
	activeMu.Unlock()
	j.mu.Lock()
	p := j.Notes
	lang := j.memLang()
	var payload []byte
	var err error
	type view Job
	type snapshot struct {
		*view
		Status string `json:"status"`
		Stage  string `json:"stage"`
	}
	v := snapshot{(*view)(j), j.Status, j.Stage}
	if finishing && v.Status != "queued" && v.Status != "running" {
		v.Status = "running"
		v.Stage = "正在保存任务，请稍候"
	}
	if brief {
		payload, err = json.Marshal(struct {
			snapshot
			Entries int `json:"entries,omitempty"`
		}{snapshot: v})
	} else {
		payload, err = json.Marshal(v)
	}
	j.mu.Unlock()
	if err != nil {
		writeErr(w, err)
		return
	}
	var notes []byte
	if p != "" && !brief {
		notes, _ = os.ReadFile(p)
	}
	logLimit := int64(32000)
	if brief && r.URL.Query().Get("logs") != "1" {
		logLimit = 4096
	}
	body := map[string]any{"job": json.RawMessage(payload), "log": j.logTail(logLimit), "memCount": len(getMemoryGlossaryFor(lang).ZhEn)}
	if !brief {
		body["notesText"] = string(notes)
	}
	writeJSON(w, 200, body)
}

func submitReview(w http.ResponseWriter, r *http.Request, finalize bool) {
	var req struct {
		ID       string         `json:"id"`
		Edits    map[int]string `json:"edits"`
		Rerun    bool           `json:"rerun"`
		Revision *int64         `json:"revision"`
	}
	if finalize {
		// The finalize action takes its arguments from the URL. Some GUI
		// clients still POST "{}". Drain that small body even on rejection,
		// or a Windows close can race the upload and hide the 400 response.
		if r.Body != nil {
			if _, err := io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, 4096)); err != nil {
				writeErr(w, fmt.Errorf("确认请求无效，请刷新后重试"))
				return
			}
		}
		req.ID = strings.TrimSpace(r.URL.Query().Get("id"))
		req.Rerun = true
		if raw := r.URL.Query().Get("revision"); raw != "" {
			v, e := strconv.ParseInt(raw, 10, 64)
			if e != nil {
				writeErr(w, fmt.Errorf("校对版本无效，请刷新"))
				return
			}
			req.Revision = &v
		}
	} else if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, err)
		return
	}
	if !requireJobID(w, req.ID) {
		return
	}
	un, err := lockJobMutation(req.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	defer un()
	j, err := loadJob(req.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	s := getSettings()
	j.mu.Lock()
	if j.Status == "running" || j.Status == "queued" || localTaskActive(j.ID) || liveMCPTask(j.ID) {
		j.mu.Unlock()
		writeErr(w, fmt.Errorf("任务正在运行或排队，请等待完成后再修改"))
		return
	}
	if req.Revision != nil && *req.Revision != j.Revision {
		j.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "另一窗口或助手已更新任务。请保留本次修改，刷新后核对。"})
		return
	}
	// Keep an undo image until both validation and disk write succeed.
	before := make(map[int]Entry, len(req.Edits))
	for idx, e := range j.Entries {
		if e != nil {
			if _, ok := req.Edits[e.ID]; ok {
				before[idx] = *e
			}
		}
	}
	oldRun := j.RunRevision
	oldStatus, oldStage, oldErr, oldP, oldETA := j.Status, j.Stage, j.Err, j.Progress, j.ETA
	rollback := func() {
		for id, e := range before {
			*j.Entries[id] = e
		}
		j.RunRevision = oldRun
		j.Status, j.Stage, j.Err, j.Progress, j.ETA = oldStatus, oldStage, oldErr, oldP, oldETA
	}
	if len(req.Edits) > 0 {
		if _, err = applyManualEditsLocked(j, req.Edits, s); err != nil {
			rollback()
			j.mu.Unlock()
			writeErr(w, err)
			return
		}
	}
	if !req.Rerun && len(req.Edits) > 0 && j.Status == "done" {
		j.Status, j.Stage = "waiting_finalize", "校对修改已保存，等待重新生成"
	}
	if !req.Rerun && j.Engine == "paste" && j.Status == "waiting_finalize" {
		fileTaskStageLocked(j)
	}
	if req.Rerun {
		needPrep := !finalize && len(j.Entries) == 0
		if !needPrep {
			if err = validateForWriteLocked(j); err != nil {
				rollback()
				j.mu.Unlock()
				writeErr(w, err)
				return
			}
		}
		j.Status, j.Stage, j.Err = "queued", "继续生成", ""
		j.RunRevision = j.Revision + 1
		if needPrep {
			j.Stage = "排队中"
		}
		j.Progress, j.ETA = 0, ""
	}
	status, lang := j.Status, j.memLang()
	j.mu.Unlock()
	if err = j.save(); err != nil {
		j.mu.Lock()
		rollback()
		j.mu.Unlock()
		writeErr(w, err)
		return
	}
	j.mu.Lock()
	rev := j.Revision
	j.mu.Unlock()
	if req.Rerun {
		activeMu.Lock()
		active[j.ID] = j
		activeMu.Unlock()
		j.logf("确认生成 DWG，校对版本 %d 已保存。", rev)
		pushQueue(j)
	}
	writeJSON(w, 200, map[string]any{"ok": true, "status": status, "revision": rev, "updated": len(req.Edits), "memCount": len(getMemoryGlossaryFor(lang).ZhEn)})
}
