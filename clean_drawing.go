package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

func markerListPath(id, path string) string {
	return filepath.Join(jobDir(id), markerListName(path))
}

func markerListName(path string) string {
	key := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(path))))
	return fmt.Sprintf("marks-%x.txt", key[:16])
}

var validMarker = regexp.MustCompile(`^[A-F0-9]{1,16}$`)

func saveMarkerList(id string, c SchemeCheck) error {
	if c.ReviewLayer == "" {
		return nil
	}
	var b strings.Builder
	for _, s := range c.Reviews {
		if s.Markers == "" || s.Markers == "-" {
			continue
		}
		for _, h := range strings.Split(s.Markers, ",") {
			if !validMarker.MatchString(h) {
				return fmt.Errorf("标记记录无效")
			}
			b.WriteString(h)
			b.WriteByte('\n')
		}
	}
	if b.Len() == 0 {
		return fmt.Errorf("没有可识别的标记句柄")
	}
	return atomicFile(markerListPath(id, c.Path), []byte(b.String()))
}

// The "locate" dialog can point outside the default output folder. Keep
// only the exact, just-published file for this session. Do not widen a job
// folder's permissions or advance the user's revision for this UI action.
var cleanLocations sync.Map

func rememberCleanLocation(path string) {
	p, err := filepath.Abs(path)
	if err != nil || !strings.EqualFold(filepath.Ext(p), ".dwg") {
		return
	}
	if st, e := os.Lstat(p); e == nil && st.Mode().IsRegular() {
		cleanLocations.Store(p, st)
	}
}

func knownCleanLocation(path string) bool {
	p, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	st, ok := cleanLocations.Load(p)
	if !ok {
		return false
	}
	current, e := os.Lstat(p)
	if e != nil || !current.Mode().IsRegular() || !os.SameFile(current, st.(os.FileInfo)) {
		cleanLocations.Delete(p)
		return false
	}
	return true
}

func serveCleanDrawing(w http.ResponseWriter, r *http.Request) {
	var req struct{ ID, Path string }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, err)
		return
	}
	if !requireJobID(w, req.ID) {
		return
	}
	maintenance.Add(1)
	defer maintenance.Add(-1)
	unlock, err := lockJobMutation(req.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	defer unlock()
	j, err := loadJob(req.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	j.mu.Lock()
	path := ""
	if j.Status != "running" && j.Status != "queued" && !liveMCPTask(j.ID) && !localTaskActive(j.ID) {
		for _, f := range j.Files {
			for _, c := range f.Checks {
				if c.ReviewLayer != "" && c.Path != "" && samePath(c.Path, req.Path) && strings.EqualFold(filepath.Ext(c.Path), ".dwg") {
					path = c.Path
				}
			}
		}
	}
	j.mu.Unlock()
	if path == "" {
		writeErr(w, fmt.Errorf("请从已完成任务中选择带本次标记的 DWG"))
		return
	}
	out, n, err := makeCleanCopy(r.Context(), req.ID, path)
	if err != nil {
		writeErr(w, err)
		return
	}
	j.logf("已另存 %s，清理了 %d 个本次生成的标记对象，原文件未改动。", filepath.Base(out), n)
	writeJSON(w, 200, map[string]any{"ok": true, "path": out, "removed": n})
}

func readCleanResult(path, verb string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("没有收到标记检查结果：%w", err)
	}
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\r", "")), "\n")
	if len(lines) != 2 || lines[1] != "#END" {
		return 0, fmt.Errorf("标记检查中断")
	}
	f := strings.Split(lines[0], "\x01")
	if len(f) != 3 || f[0] != verb || f[2] != "0" {
		return 0, fmt.Errorf("部分标记无法识别或删除，请检查校对图层是否上锁")
	}
	n, err := strconv.Atoi(f[1])
	if err != nil || n < 0 {
		return 0, fmt.Errorf("标记计数有误")
	}
	return n, nil
}

// Work on the latest manually saved file. Never regenerate this copy from
// the untranslated source or remove objects merely because of a layer name.
func makeCleanCopy(ctx context.Context, id, path string) (string, int, error) {
	for _, ext := range []string{".dwl", ".dwl2"} {
		if fileExists(strings.TrimSuffix(path, filepath.Ext(path)) + ext) {
			return "", 0, fmt.Errorf("请先在 CAD 保存并关闭图纸，再导出无标记副本")
		}
	}
	marks, err := os.ReadFile(markerListPath(id, path))
	if err != nil || len(marks) == 0 {
		return "", 0, fmt.Errorf("没有找到本次成图的标记清单，未修改图纸")
	}
	for _, h := range strings.Fields(string(marks)) {
		if !validMarker.MatchString(h) {
			return "", 0, fmt.Errorf("本次标记清单不完整")
		}
	}
	parent, err := prepareWorkFolder(workRoot, id, 0)
	if err != nil {
		return "", 0, err
	}
	dir, err := os.MkdirTemp(parent, "clean-")
	if err != nil {
		return "", 0, err
	}
	defer os.RemoveAll(dir)
	local := func(n string) string { return filepath.Join(dir, n) }
	if err = copyFile(path, local("current.dwg")); err != nil {
		return "", 0, err
	}
	original, err := hashFile(local("current.dwg"))
	if err != nil {
		return "", 0, err
	}
	fmtDWG := dwgVersion(local("current.dwg"))
	if fmtDWG == "" {
		return "", 0, fmt.Errorf("无法识别成图格式")
	}
	if err = os.WriteFile(local("marks.txt"), marks, 0600); err != nil {
		return "", 0, err
	}
	tableOK := loadTableComponent(dir)
	run := func(src, tag, op string, save bool) (*ExtractResult, int, error) {
		ext, log := local(tag+".txt"), local(tag+".log")
		// Extract independently from both files; generated markers are
		// intentionally excluded from the editable content comparison.
		body := []string{"(cadtr:extract " + cadFile(ext) + ")"}
		if tableOK {
			body = append(body, `(if (assoc "ACAD_TABLE" cadtr:stat) `+tableCommand("READ")+")")
		}
		body = append(body, "(cadtr:"+op+"-review-list "+cadFile("marks.txt")+" "+cadFile(log)+")")
		verb := "COUNT"
		if save {
			verb = "CLEAN"
			body = append(body, "_.REGENALL", saveDrawing(fmtDWG, "clean.dwg"))
		}
		if err := runAcadIO(ctx, local(src), dir, tag, body, ext); err != nil {
			return nil, 0, err
		}
		n, err := readCleanResult(log, verb)
		if err != nil {
			return nil, 0, err
		}
		contents, err := parseExtract(ext)
		return contents, n, err
	}
	a, n, err := run("current.dwg", "before", "clear", true)
	if err != nil {
		return "", 0, err
	}
	b, left, err := run("clean.dwg", "after", "count", false)
	if err != nil {
		return "", 0, err
	}
	if left != 0 {
		return "", 0, fmt.Errorf("重开后仍有 %d 个本次标记，未发布副本", left)
	}
	if err = compareDrawings(a, b, nil, "zh2en", &SchemeCheck{}); err != nil {
		return "", 0, err
	}
	if a.Stats["TABLE_PENDING"]+b.Stats["TABLE_PENDING"] > 0 {
		return "", 0, fmt.Errorf("无法验证表格内容，保留原文件。请先检查原生表格组件")
	}
	if !sameFileDigest(path, original) {
		return "", 0, fmt.Errorf("操作期间图纸刚被修改，请保存关闭后重试")
	}
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	dest, err := publishCopy(local("clean.dwg"), strings.TrimSuffix(path, filepath.Ext(path))+"_无标记.dwg")
	if err == nil {
		rememberCleanLocation(dest)
	}
	return dest, n, err
}
