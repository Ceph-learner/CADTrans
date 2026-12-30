package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	recoveryName   = ".review-recovery.json"
	recoveryHeader = "X-CADTrans-Recovery"
	recoveryLimit  = 2 << 20
)

var reviewWindow struct {
	sync.Mutex
	key  string
	rows recoveryRows
}

// Only the most recently edited file's identity and row IDs. No review
// text, task name or translation is cached here.
type recoveryRows struct {
	file     os.FileInfo
	id       string
	revision int64
	valid    map[int]bool
}

// Called only while the single-instance WebView is alive. The fragment isn't
// sent in HTTP requests. Browser fallback and serve never receive this key.
func startReviewRecovery(url string) (string, func()) {
	key := mustRandToken()
	reviewWindow.Lock()
	reviewWindow.key = key
	reviewWindow.rows = recoveryRows{}
	reviewWindow.Unlock()
	sep := "#"
	if strings.Contains(url, "#") {
		sep = "&"
	}
	return url + sep + "reviewRecovery=" + key, func() {
		reviewWindow.Lock()
		defer reviewWindow.Unlock()
		if reviewWindow.key == key {
			reviewWindow.key = ""
			reviewWindow.rows = recoveryRows{}
		}
	}
}

func isReviewRecoveryFile(path string) bool {
	private := func(path string) bool {
		name := strings.ToLower(filepath.Base(path))
		return strings.HasPrefix(name, ".review-recovery")
	}
	if private(path) {
		return true
	}
	resolved, err := filepath.EvalSymlinks(path)
	return err == nil && private(resolved)
}

type recoveryDraft struct {
	ID       string         `json:"id"`
	Revision int64          `json:"revision"`
	Stamp    string         `json:"stamp"`
	Edits    map[int]string `json:"edits"`
}

type recoveryRequest struct {
	ID       string         `json:"id"`
	Revision *int64         `json:"revision"`
	Stamp    string         `json:"stamp"`
	Action   string         `json:"action"`
	Edits    map[int]string `json:"edits"`
}

var errRecoveryGone = errors.New("任务目录已移除。")
var errRecoveryChanged = errors.New("任务或临时草稿已有更新，未合并修改。请重新打开任务核对。")
var errRecoveryInvalid = errors.New("临时草稿的任务或词条不匹配，未合并修改。")
var errRecoveryLarge = errors.New("临时草稿太大，请直接点「保存校对」。")

// Never accept a file name, create a missing job or follow a redirected job
// folder. Root keeps every subsequent operation inside the selected directory.
func recoveryDir(id string) (*os.Root, error) {
	if !safeJobID(id) || !filepath.IsAbs(dataDir) {
		return nil, errRecoveryInvalid
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return nil, err
	}
	for step, name := range []string{"jobs", id} {
		info, err := root.Lstat(name)
		// Only a missing job under an existing, checked jobs directory
		// proves its journal is gone. Inaccessible roots and missing
		// job.json with a remaining journal are not successful discards.
		if step == 1 && errors.Is(err, os.ErrNotExist) {
			root.Close()
			return nil, errRecoveryGone
		}
		if err != nil || !info.IsDir() || info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 || step == 1 && isMarkedDeleted(id) {
			root.Close()
			return nil, errRecoveryInvalid
		}
		next, err := root.OpenRoot(name)
		root.Close()
		if err != nil {
			return nil, err
		}
		root = next
	}
	info, err := root.Lstat("job.json")
	if err != nil || !info.Mode().IsRegular() {
		root.Close()
		return nil, errRecoveryInvalid
	}
	return root, nil
}

func getRecovery(root *os.Root, id string) (recoveryDraft, error) {
	var old recoveryDraft
	st, err := root.Lstat(recoveryName)
	if errors.Is(err, os.ErrNotExist) {
		return old, nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() > recoveryLimit {
		return old, errRecoveryInvalid
	}
	f, err := root.Open(recoveryName)
	if err != nil {
		return old, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, recoveryLimit+1))
	if err != nil || len(data) > recoveryLimit || json.Unmarshal(data, &old) != nil || old.ID != id || old.Stamp == "" || len(old.Edits) == 0 {
		return old, errRecoveryInvalid
	}
	return old, nil
}

func putRecovery(root *os.Root, draft recoveryDraft) error {
	data, err := json.Marshal(draft)
	if err != nil {
		return err
	}
	if len(data) > recoveryLimit {
		return errRecoveryLarge
	}
	tmp := ".review-recovery-" + mustRandToken() + ".tmp"
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return root.Rename(tmp, recoveryName)
}

// Read only the job identity and entry IDs. The draft API has no access to
// translation, job update, export or glossary routines.
func validateRecovery(root *os.Root, req recoveryRequest, edits map[int]string) error {
	f, err := root.Open("job.json")
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	// A normal save publishes job.json by atomic replacement. The same
	// path, size and timestamp are not sufficient to identify that file.
	// Probe and restore always re-read the authoritative job.
	rows := reviewWindow.rows
	if req.Action != "write" || rows.id != req.ID || rows.revision != *req.Revision || rows.file == nil ||
		info.Size() != rows.file.Size() || !info.ModTime().Equal(rows.file.ModTime()) || !os.SameFile(info, rows.file) {
		var j struct {
			ID       string
			Revision int64
			Status   string
			Entries  []*struct{ ID int }
		}
		if json.NewDecoder(f).Decode(&j) != nil || j.ID != req.ID {
			return errRecoveryInvalid
		}
		if j.Revision != *req.Revision || (j.Status != "waiting_finalize" && j.Status != "done") {
			return errRecoveryChanged
		}
		if len(edits) == 0 {
			return nil
		}
		rows = recoveryRows{file: info, id: j.ID, revision: j.Revision, valid: make(map[int]bool, len(j.Entries))}
		for _, e := range j.Entries {
			if e != nil {
				rows.valid[e.ID] = true
			}
		}
		if req.Action == "write" {
			reviewWindow.rows = rows
		}
	}
	for id := range edits {
		if !rows.valid[id] {
			return errRecoveryInvalid
		}
	}
	return nil
}

// The window key never goes to disk. A fresh instance can recover after a
// crash, but a delayed response cannot replace/delete a newer draft (stamp).
func reviewRecovery(req recoveryRequest) (any, error) {
	// Serialize draft replacement/removal with confirmed history deletion,
	// including a second process that shares this profile.
	if req.Action == "write" || req.Action == "discard" {
		if !safeJobID(req.ID) || !filepath.IsAbs(dataDir) {
			return nil, errRecoveryInvalid
		}
		unlock, err := lockJobMutation(req.ID)
		if err != nil {
			return nil, errRecoveryChanged
		}
		defer unlock()
	}
	root, err := recoveryDir(req.ID)
	if err == errRecoveryGone {
		if req.Action == "discard" {
			return map[string]any{"ok": true}, nil
		}
		return nil, errRecoveryInvalid
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	old, err := getRecovery(root, req.ID)
	if err != nil {
		return nil, err
	}
	ack := map[string]any{"ok": true}
	if req.Action == "discard" {
		if old.Stamp == "" {
			return ack, nil
		}
		if old.Stamp != req.Stamp || old.Revision != *req.Revision {
			return nil, errRecoveryChanged
		}
		return ack, root.Remove(recoveryName)
	}
	if req.Action == "probe" && old.Stamp == "" {
		return ack, nil
	}
	if req.Action != "probe" && (old.Stamp != req.Stamp || (old.Stamp != "" && old.Revision != *req.Revision)) {
		return nil, errRecoveryChanged
	}
	edits := req.Edits
	if req.Action == "restore" {
		if old.Stamp == "" {
			return nil, errRecoveryChanged
		}
		edits = old.Edits
	}
	if err = validateRecovery(root, req, edits); err != nil {
		return nil, err
	}
	switch req.Action {
	case "probe":
		ack["revision"], ack["stamp"], ack["count"] = old.Revision, old.Stamp, len(old.Edits)
		if old.Revision < *req.Revision {
			// Deliberately separate from "edits": stale text is for manual
			// comparison only and restore above rejects a revision mismatch.
			ack["previous"] = old.Edits
		}
	case "restore":
		ack["edits"] = old.Edits
	case "write":
		next := recoveryDraft{ID: req.ID, Revision: *req.Revision, Stamp: mustRandToken(), Edits: req.Edits}
		if err = putRecovery(root, next); err != nil {
			return nil, err
		}
		ack["stamp"] = next.Stamp
	}
	return ack, nil
}

func serveReviewRecovery(w http.ResponseWriter, r *http.Request) {
	if !requirePOST(w, r) {
		return
	}
	// Check desktop authorization before reading the request; recheck under
	// the journal lock so a window closing mid-request invalidates its key.
	allowed := func() bool {
		return reviewWindow.key != "" && subtle.ConstantTimeCompare([]byte(reviewWindow.key), []byte(r.Header.Get(recoveryHeader))) == 1
	}
	deny := func() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "仅桌面窗口可使用临时校对草稿。"})
	}
	reviewWindow.Lock()
	ok := allowed()
	reviewWindow.Unlock()
	if !ok {
		deny()
		return
	}
	var req recoveryRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, recoveryLimit))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || req.Revision == nil || *req.Revision < 0 ||
		(req.Action != "probe" && req.Action != "restore" && req.Action != "write" && req.Action != "discard") ||
		(req.Action == "write") != (len(req.Edits) > 0) || len(req.Stamp) > 64 {
		writeErr(w, errRecoveryInvalid)
		return
	}
	reviewWindow.Lock()
	if !allowed() {
		reviewWindow.Unlock()
		deny()
		return
	}
	result, err := reviewRecovery(req)
	reviewWindow.Unlock()
	if err == nil {
		writeJSON(w, http.StatusOK, result)
		return
	}
	switch err {
	case errRecoveryChanged:
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errRecoveryInvalid, errRecoveryLarge:
		writeErr(w, err)
	default:
		writeErr(w, errors.New("无法读写本机临时草稿，请检查数据目录权限或剩余空间。"))
	}
}
