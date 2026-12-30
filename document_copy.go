package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

var (
	errCopyScope   = errors.New("只能另存当前任务明确列出的 DWG、翻译对照表或校对说明")
	errCopyChanged = errors.New("文件或任务已经变化，请刷新任务并核对后再另存")
	errCopyFolder  = errors.New("所选目录不可用，请重新选择已有的普通文件夹")
	errCopyBusy    = errors.New("任务正在处理，请等处理结束后再另存")
)

type copyRequest struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

type documentPicker func(context.Context, string) ([]string, error)

func registerDocumentCopy(mux *http.ServeMux, picker *sync.Mutex) {
	mux.HandleFunc("/api/save-document", documentCopyHandler(picker, pickDialog))
}

func documentCopyHandler(picker *sync.Mutex, pick documentPicker) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !requirePOST(w, r) {
			return
		}
		var req copyRequest
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128<<10))
		if err != nil || r.URL.RawQuery != "" || !utf8.Valid(body) ||
			checkJSONFields(json.NewDecoder(bytes.NewReader(body)), 0, map[string]bool{"id": true, "path": true}) != nil ||
			json.Unmarshal(body, &req) != nil || !safeJobID(req.ID) || !documentPath(req.Path) {
			writeErr(w, errors.New("请选择任务列表中的文件"))
			return
		}
		if !picker.TryLock() {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "请先关闭之前的文件选择窗口"})
			return
		}
		defer picker.Unlock()
		maintenance.Add(1)
		defer maintenance.Add(-1)
		path, err := saveDocument(r.Context(), req, pick)
		switch {
		case errors.Is(err, errCopyScope):
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
		case errors.Is(err, errCopyBusy), errors.Is(err, errCopyChanged):
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		case err != nil:
			writeErr(w, err)
		case path == "":
			writeJSON(w, 200, map[string]bool{"cancelled": true})
		default:
			writeJSON(w, 200, map[string]string{"path": path})
		}
	}
}

func documentPath(p string) bool {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p || strings.IndexFunc(p, unicode.IsControl) >= 0 || strings.ContainsRune(p, utf8.RuneError) {
		return false
	}
	// Reject drive-relative aliases, Windows device namespaces and alternate streams.
	win := strings.ReplaceAll(p, "/", "\\")
	if strings.HasPrefix(win, `\\?\`) || strings.HasPrefix(win, `\\.\`) || strings.ContainsAny(p[len(filepath.VolumeName(p)):], `:*?"<>|`) {
		return false
	}
	for _, part := range strings.Split(p[len(filepath.VolumeName(p)):], string(filepath.Separator)) {
		if part != "" && (!filepath.IsLocal(part) || strings.TrimRight(part, ". ") != part) {
			return false
		}
	}
	return true
}

// Do not use the more general open/download roots for this operation. A second
// file next to a listed document, even under UserData, is not part of the job.
type documentReference struct {
	revision   int64
	sourceHash string
}

func currentDocument(req copyRequest) (documentReference, error) {
	var ref documentReference
	root, err := recoveryDir(req.ID)
	if err != nil {
		return ref, errCopyChanged
	}
	defer root.Close()
	job, err := root.Open("job.json")
	if err != nil {
		return ref, errCopyChanged
	}
	defer job.Close()
	st, err := job.Stat()
	if err != nil || !st.Mode().IsRegular() || isRedirectedFile(st) || !agentSingleLink(job) {
		return ref, errCopyScope
	}
	// Only decode fields needed to establish this particular document's scope.
	var j struct {
		ID, Status, Report, Notes string
		Revision                  int64
		Files                     []struct {
			Src, Out, SourceHash string
			OutFiles             []string
			Checks               []struct{ Path string }
		}
	}
	dec := json.NewDecoder(job)
	if dec.Decode(&j) != nil || dec.Decode(new(any)) != io.EOF || j.ID != req.ID {
		return ref, errCopyChanged
	}
	activeMu.Lock()
	busy := cancels[req.ID] != nil
	activeMu.Unlock()
	if busy || j.Status == "queued" || j.Status == "running" || localTaskActive(req.ID) || liveMCPTask(req.ID) {
		return ref, errCopyBusy
	}
	ref.revision = j.Revision
	switch strings.ToLower(filepath.Ext(req.Path)) {
	case ".dwg":
		for _, f := range j.Files {
			if req.Path == f.Src {
				ref.sourceHash = f.SourceHash
				return ref, nil
			}
			if req.Path == f.Out {
				return ref, nil
			}
			for _, out := range f.OutFiles {
				if req.Path == out {
					return ref, nil
				}
			}
			// The detail panel also lists scheme-specific output paths.
			for _, c := range f.Checks {
				if req.Path == c.Path {
					return ref, nil
				}
			}
		}
	case ".xlsx":
		if req.Path == j.Report {
			return ref, nil
		}
	case ".txt", ".md", ".markdown":
		if req.Path == j.Notes && !isReviewRecoveryFile(req.Path) {
			return ref, nil
		}
	}
	return ref, errCopyScope
}

func documentFolder(path string) (*os.Root, error) {
	if !documentPath(path) {
		return nil, errCopyFolder
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || !samePath(path, resolved) {
		return nil, errCopyFolder
	}
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() || isRedirectedFile(st) {
		return nil, errCopyFolder
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, errCopyFolder
	}
	current, e := root.Stat(".")
	if e != nil || !os.SameFile(st, current) {
		root.Close()
		return nil, errCopyFolder
	}
	return root, nil
}

func openDocument(path string) (*os.File, os.FileInfo, error) {
	root, err := documentFolder(filepath.Dir(path))
	if err != nil {
		return nil, nil, errCopyChanged
	}
	defer root.Close()
	name := filepath.Base(path)
	st, err := root.Lstat(name)
	if err != nil {
		return nil, nil, errors.New("文件已移除或无法访问，请检查文件位置")
	}
	if !st.Mode().IsRegular() || isRedirectedFile(st) {
		return nil, nil, errCopyScope
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, nil, errors.New("无法读取文件，请先保存并关闭文件后重试")
	}
	now, err := f.Stat()
	if err != nil || !sameHistoryVersion(st, now) || !agentSingleLink(f) {
		f.Close()
		return nil, nil, errCopyChanged
	}
	return f, now, nil
}

// Do not hold the DWG handle or the job's mutation lock while a person is
// choosing a directory. Recheck both the authoritative record and the file
// identity after the dialog, before creating any destination.
func saveDocument(ctx context.Context, req copyRequest, pick documentPicker) (string, error) {
	ref, err := currentDocument(req)
	if err != nil {
		return "", err
	}
	src, before, err := openDocument(req.Path)
	if err != nil {
		return "", err
	}
	// An original drawing may have been replaced since extraction. Check its
	// recorded content before asking for an export, then again in the copy
	// stream. Finished drawings may legitimately have been edited in CAD.
	if ref.sourceHash != "" {
		h := sha256.New()
		if _, e := io.CopyN(h, src, before.Size()); e != nil || fmt.Sprintf("%x", h.Sum(nil)) != ref.sourceHash {
			src.Close()
			return "", errCopyChanged
		}
	}
	src.Close()
	if err = ctx.Err(); err != nil {
		return "", err
	}
	folders, err := pick(ctx, "folder")
	if err != nil {
		return "", err
	}
	if len(folders) == 0 {
		return "", nil
	}
	if len(folders) != 1 {
		return "", errCopyFolder
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if _, err := resultFolder(folders[0]); err != nil {
		return "", err
	}
	dst, err := documentFolder(folders[0])
	if err != nil {
		return "", err
	}
	defer dst.Close()
	release, err := lockJobMutation(req.ID)
	if err != nil {
		return "", errCopyBusy
	}
	defer release()
	current, err := currentDocument(req)
	if err != nil {
		return "", err
	}
	if ref != current {
		return "", errCopyChanged
	}
	src, now, err := openDocument(req.Path)
	if err != nil {
		return "", err
	}
	defer src.Close()
	if !sameHistoryVersion(before, now) {
		return "", errCopyChanged
	}
	return copyIntoFolder(ctx, dst, src, now, req.Path, ref.sourceHash)
}

// Use the same collision convention as writeResult, but bind all operations
// to the directory chosen by the native picker. Never recreate a missing
// folder or follow a changed parent path in order to create or remove a file.
func copyIntoFolder(ctx context.Context, dst *os.Root, src *os.File, before os.FileInfo, path, expected string) (string, error) {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	for i := 1; i <= 10000; i++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(base, ext), i, ext)
		}
		out, err := dst.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", errors.New("无法在所选文件夹新建副本，请检查写入权限和可用空间")
		}
		created, err := out.Stat()
		if err == nil {
			h := sha256.New()
			var writer io.Writer = out
			if expected != "" {
				writer = io.MultiWriter(out, h)
			}
			_, err = io.CopyN(writer, src, before.Size())
			if err == nil && expected != "" && fmt.Sprintf("%x", h.Sum(nil)) != expected {
				err = errCopyChanged
			}
		}
		if err == nil {
			err = out.Sync()
		}
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
		after, e := os.Lstat(path)
		if err == nil && (e != nil || isRedirectedFile(after) || !sameHistoryVersion(before, after) || !agentSingleLink(src)) {
			err = errCopyChanged
		}
		if err == nil {
			err = ctx.Err()
		}
		pinned, pinErr := dst.Stat(".")
		selected, pathErr := os.Lstat(dst.Name())
		if pinErr != nil || pathErr != nil || isRedirectedFile(selected) || !os.SameFile(pinned, selected) {
			err = errCopyFolder
		}
		current, e := dst.Lstat(name)
		if created == nil || e != nil || isRedirectedFile(current) || !os.SameFile(created, current) {
			return "", errCopyChanged
		}
		if err != nil || current.Size() != before.Size() {
			_ = dst.Remove(name)
			if errors.Is(err, errCopyChanged) || errors.Is(err, errCopyFolder) {
				return "", err
			}
			return "", errors.New("另存失败，请检查磁盘可用空间和文件状态")
		}
		return filepath.Join(dst.Name(), name), nil
	}
	return "", errors.New("同名文件过多，请另选文件夹")
}
