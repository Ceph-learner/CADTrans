package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

type deletePreview struct {
	ID            string   `json:"id"`
	Revision      int64    `json:"revision"`
	Name          string   `json:"name"`
	Created       string   `json:"created"`
	OutDir        string   `json:"outDir"`
	Files         []string `json:"files"`
	Bytes         int64    `json:"bytes"`
	CanRecycle    bool     `json:"canRecycle"`
	Reason        string   `json:"reason"`
	Token         string   `json:"token"`
	HasMarks      bool     `json:"hasMarks"`
	HasDraft      bool     `json:"hasDraft"`
	HasAgentFiles bool     `json:"hasAgentFiles,omitempty"`
	HasAgentReply bool     `json:"hasAgentReply,omitempty"`
	HasOutput     bool     `json:"hasOutput"`
}

type deleteRequest struct {
	Recycle *bool  `json:"recycle"`
	Token   string `json:"token"`
}
type deleteResult struct {
	OK         bool   `json:"ok"`
	Recycled   bool   `json:"recycled"`
	KeptOutput bool   `json:"keptOutput"`
	Warning    string `json:"warning,omitempty"`
}

// A preview authorizes exactly one confirmation on this server. No path
// from the request participates in file operations. Do not retain drawings,
// translations or drafts while a confirmation dialog is open.
type deleteTicket struct {
	id            string
	rev           int64
	record, draft os.FileInfo
	output        outputSnapshot
	agent         agentInventory
	canRecycle    bool
	expiry        time.Time
}
type deleteService struct {
	mu        sync.Mutex
	tickets   map[string]deleteTicket
	available func(string) bool
	recycle   func(string, []string) error
}

func registerDeletion(mux *http.ServeMux, available func(string) bool, recycle func(string, []string) error) *deleteService {
	s := &deleteService{tickets: map[string]deleteTicket{}, available: available, recycle: recycle}
	for _, preview := range []bool{true, false} {
		route := "/api/job/delete"
		if preview {
			route += "-preview"
		}
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if !requirePOST(w, r) {
				return
			}
			result, err := s.handle(r, preview)
			if errors.Is(err, errJobChanged) || errors.Is(err, errDeleteChanged) || errors.Is(err, errAgentDeleteChanged) {
				writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			} else if err != nil {
				writeErr(w, err)
			} else {
				writeJSON(w, http.StatusOK, result)
			}
		})
	}
	return s
}

func (s *deleteService) remember(t deleteTicket) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	var oldest string
	for key, v := range s.tickets {
		if !now.Before(v.expiry) {
			delete(s.tickets, key)
			continue
		}
		if oldest == "" || v.expiry.Before(s.tickets[oldest].expiry) {
			oldest = key
		}
	}
	if len(s.tickets) >= 16 {
		delete(s.tickets, oldest)
	}
	t.expiry = now.Add(10 * time.Minute)
	key := mustRandToken()
	s.tickets[key] = t
	return key
}

var errAgentDeleteChanged = errors.New("助手任务文件有更新，历史和助手文件已保留。请先检查并导入译文")
var errDeleteChanged = errors.New("删除范围、草稿或文件已变化，或确认已过期。请关闭后重新核对")

func (s *deleteService) consume(key string, j *Job, draft os.FileInfo) (deleteTicket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tickets[key]
	delete(s.tickets, key)
	if !ok || !time.Now().Before(t.expiry) || t.id != j.ID || t.rev != j.Revision || !sameHistoryVersion(t.record, j.savedFile) ||
		((draft != nil || t.draft != nil) && !sameHistoryVersion(draft, t.draft)) {
		return t, errDeleteChanged
	}
	return t, nil
}

// Older clients send a genuinely empty body and can only keep results.
// Do not silently interpret truncated JSON, duplicate fields or a wrong
// method as the non-recycling operation: that would still destroy history.
func deletionRequest(r *http.Request, preview bool) (deleteRequest, error) {
	var req deleteRequest
	const maxBody = 1024
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	invalid := errors.New("删除请求不完整，请重新打开历史任务")
	if err != nil || len(body) > maxBody {
		return req, invalid
	}
	if len(body) == 0 {
		return req, nil
	}
	if preview {
		return req, invalid
	}
	d := json.NewDecoder(bytes.NewReader(body))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return req, invalid
	}
	seen := map[string]bool{}
	for d.More() {
		k, e := d.Token()
		key, ok := k.(string)
		if e != nil || !ok || seen[key] {
			return req, invalid
		}
		seen[key] = true
		switch key {
		case "recycle":
			e = d.Decode(&req.Recycle)
		case "token":
			e = d.Decode(&req.Token)
		default:
			return req, invalid
		}
		if e != nil {
			return req, invalid
		}
	}
	end, err := d.Token()
	if err != nil || end != json.Delim('}') || d.Decode(new(any)) != io.EOF || req.Recycle == nil || req.Token == "" {
		return req, invalid
	}
	return req, nil
}

func deletionJob(id string, revision int64) (*Job, cleanupFolder, error) {
	var plan cleanupFolder
	if isMarkedDeleted(id) || workRoot == "" {
		return nil, plan, errJobChanged
	}
	activeMu.Lock()
	busy := cancels[id] != nil
	activeMu.Unlock()
	if busy || isFinalizing(id) || liveMCPTask(id) || localTaskActive(id) {
		return nil, plan, errors.New("任务正在处理，请等处理结束后再删除")
	}
	plan, err := inspectCleanup(jobDir(id), knownJobFile)
	if err != nil {
		return nil, plan, err
	}
	j, err := readJobFile(filepath.Join(jobDir(id), "job.json"))
	if err != nil || j.ID != id || j.Revision != revision || !sameHistoryVersion(plan.files["job.json"], j.savedFile) {
		return nil, plan, errJobChanged
	}
	if j.Status == "running" || j.Status == "queued" {
		return nil, plan, errors.New("任务正在处理，请等处理结束后再删除")
	}
	return j, plan, nil
}

func (s *deleteService) handle(r *http.Request, preview bool) (any, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	id := q.Get("id")
	rev, e := strconv.ParseInt(q.Get("revision"), 10, 64)
	if err != nil || e != nil || rev < 0 || !safeJobID(id) || len(q["id"]) != 1 || len(q["revision"]) != 1 || len(q) != 2+len(q["token"]) || len(q["token"]) > 1 {
		return nil, errors.New("没有有效的任务版本，请刷新后再操作")
	}
	req, err := deletionRequest(r, preview)
	if err != nil {
		return nil, err
	}
	maintenance.Add(1)
	defer maintenance.Add(-1)
	release, err := lockJobMutation(id)
	if err != nil {
		return nil, err
	}
	defer release()
	j, record, err := deletionJob(id, rev)
	if err != nil {
		return nil, err
	}
	draft := record.files[recoveryName]
	var ticket deleteTicket
	if !preview {
		if req.Recycle != nil {
			ticket, err = s.consume(req.Token, j, draft)
			if err != nil {
				return nil, err
			}
		} else if draft != nil {
			return nil, errDeleteChanged
		}
	}
	work, err := inspectJobWork(j)
	if err != nil {
		return nil, err
	}
	agent, err := inspectAgentBatches(id, "")
	if err != nil {
		return nil, errors.New("助手任务文件正在使用或无法确认。请先关闭相关文件，再删除历史")
	}
	if !preview && req.Recycle != nil && !ticket.agent.matches(agent) {
		return nil, errAgentDeleteChanged
	}
	settings := getSettings()
	if !preview {
		unlock, e := lockJobMutation("staged-selection")
		if e != nil {
			return nil, e
		}
		defer unlock()
		unlockRefs, e := lockReferences()
		if e != nil {
			return nil, e
		}
		defer unlockRefs()
	}
	refs := referenceScan{private: work.roots, output: j.OutDir}
	if err = refs.users(r.Context(), id, settings); err != nil {
		return nil, err
	}
	p := deletePreview{ID: id, Revision: rev, Name: j.Name, Created: j.Created, OutDir: j.OutDir, HasDraft: draft != nil}
	p.HasAgentFiles = len(agent) > 0
	for _, batch := range agent {
		p.HasAgentReply = p.HasAgentReply || batch.reply != nil
	}
	if !preview && req.Recycle == nil && p.HasAgentReply {
		return nil, errAgentDeleteChanged
	}
	for _, f := range j.Files {
		if f == nil {
			continue
		}
		p.HasMarks = p.HasMarks || f.ReviewLayer != ""
		for _, c := range f.Checks {
			p.HasMarks = p.HasMarks || c.ReviewLayer != ""
		}
	}
	recycle := req.Recycle != nil && *req.Recycle
	if preview || recycle {
		output := s.inspectOutputs(r.Context(), j, &p, refs.used)
		if preview {
			p.Token = s.remember(deleteTicket{id: id, rev: rev, record: j.savedFile, draft: draft, output: output, agent: agent, canRecycle: p.CanRecycle})
			return p, nil
		}
		if !ticket.canRecycle || !p.CanRecycle || !ticket.output.matches(output) {
			return nil, errDeleteChanged
		}
	} else {
		_, e := os.Lstat(j.OutDir)
		p.HasOutput = e == nil || (j.OutDir != "" && !os.IsNotExist(e))
		if !p.HasOutput {
			_, _, reason := recordedResults(j)
			p.HasOutput = reason != ""
		}
	}
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	return s.commit(record, work, p, recycle, ticket.output, agent)
}

// job.json is the commit point. Until it is gone another window can still
// see/retry the job. Never tombstone an unsuccessful removal, and never
// turn a failed Recycle Bin request into a permanent delete.
func (s *deleteService) commit(record cleanupFolder, work workCleanup, p deletePreview, recycle bool, output outputSnapshot, agent agentInventory) (deleteResult, error) {
	var result deleteResult
	err := func() error {
		dir, err := record.open()
		if err != nil {
			return err
		}
		defer dir.Close()
		unlock, err := exclusiveLock(filepath.Join(record.path, "write.lock"))
		if err != nil {
			return errors.New("任务正在保存，请稍后再删除")
		}
		defer unlock()
		for _, name := range []string{"job.json", recoveryName} {
			now, _, e := agentFile(dir, name, 0)
			old := record.files[name]
			if e != nil || ((now != nil || old != nil) && !sameHistoryVersion(now, old)) {
				return errDeleteChanged
			}
		}
		if !canRemoveFile(filepath.Join(record.path, "job.json")) {
			return errors.New("历史记录正在使用，请稍后重试")
		}
		if !agent.current(p.ID) {
			return errAgentDeleteChanged
		}
		if recycle {
			if !output.current() {
				return errDeleteChanged
			}
			if err = s.recycle(p.OutDir, p.Files); err != nil {
				return fmt.Errorf("未能确认回收成功，历史和工作副本保留。%w", err)
			}
			result.Recycled = true
			if !agent.current(p.ID) {
				return errors.New("成果已移到回收站。助手刚更新了文件，历史和助手文件已保留。请先检查译文")
			}
		}
		if err = dir.Remove("job.json"); err != nil {
			if result.Recycled {
				return errors.New("成果已移到回收站，但历史删除失败，工作副本保留。请刷新后重试或从回收站还原")
			}
			return errors.New("无法删除任务记录，工作副本和成果已保留。请检查文件占用及权限")
		}
		markDeleted(p.ID)
		delete(record.files, "job.json")
		return nil
	}()
	if err != nil {
		return result, err
	}
	result.OK = true
	result.KeptOutput = p.HasOutput && !result.Recycled
	// Older records may never have had a write lock.
	if record.files["write.lock"] == nil {
		if st, e := savedJobInfo(filepath.Join(record.path, "write.lock")); e == nil && st.Size() == 0 {
			record.files["write.lock"] = st
		}
	}
	workErr := work.remove()
	agentErr := agent.remove(p.ID, "")
	recordErr := record.remove()
	if workErr != nil || agentErr != nil || recordErr != nil {
		result.Warning = "历史已删除。部分临时文件被占用或发生变化，未清理。"
	}
	return result, nil
}
