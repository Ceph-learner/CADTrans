package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// The test double moves an isolated sample to another directory beneath
// t.TempDir. Unit tests never invoke the desktop shell or a real Recycle Bin.
type deletionFixture struct {
	t              *testing.T
	mux            *http.ServeMux
	s              *deleteService
	j              *Job
	bin, raw, work string
	moves          int
}

func deletionSample(t *testing.T) *deletionFixture {
	t.Helper()
	reviewRaceEnv(t)
	base := t.TempDir()
	j := reviewTempJob(t, "20261230-142656-177", "done")
	x := &deletionFixture{t: t, mux: http.NewServeMux(), j: j, bin: filepath.Join(base, "recycled"), raw: filepath.Join(dataDir, "uploads", "练习.dwg"), work: filepath.Join(workRoot, j.ID, "f1", "src.dwg")}
	for _, path := range []string{x.work, x.raw} {
		putFixture(t, path, "ORIGINAL")
	}
	j.Name, j.Created = "练习", "2026-12-30 14:26:56"
	j.OutDir = filepath.Join(base, jobFolderName([]string{x.raw}, j.ID))
	publish := func(name, text string) string {
		path, err := j.writePublished(filepath.Join(j.OutDir, name), func(w io.Writer) error { _, e := io.WriteString(w, text); return e })
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	dwg := publish("练习_EN.dwg", "OUTPUT")
	j.Report = publish("练习_翻译对照表.xlsx", "SHEET")
	j.Notes = publish("练习_须知.md", "NOTE")
	digest, err := hashFile(x.raw)
	if err != nil {
		t.Fatal(err)
	}
	j.Files = []*FileTask{{Work: filepath.Dir(x.work), Name: filepath.Base(x.raw), Src: x.raw, SourceHash: digest, Out: dwg, OutFiles: []string{dwg}, Checks: []SchemeCheck{{Path: dwg, ReviewLayer: "CADTR_REVIEW_1"}}}}
	x.save()
	x.s = registerDeletion(x.mux, func(p string) bool { return p == j.OutDir }, func(p string, names []string) error {
		x.moves++
		if p != j.OutDir || len(names) == 0 || !slices.IsSorted(names) {
			t.Fatalf("wrong folder or unsorted list %q %q", p, names)
		}
		for _, n := range names {
			if filepath.Base(n) != n || !fileExists(filepath.Join(p, n)) {
				t.Fatalf("unexpected target %q", n)
			}
		}
		return os.Rename(p, x.bin)
	})
	return x
}
func (x *deletionFixture) save() {
	x.t.Helper()
	if err := x.j.save(); err != nil {
		x.t.Fatal(err)
	}
}
func (x *deletionFixture) url(action string) string {
	return fmt.Sprintf("/api/job/%s?id=%s&revision=%d", action, x.j.ID, x.j.Revision)
}
func (x *deletionFixture) post(action, body string, want int, out any) {
	x.t.Helper()
	w := httptest.NewRecorder()
	x.mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, x.url(action), strings.NewReader(body)))
	if w.Code != want {
		x.t.Fatalf("%s got %d expected %d: %s", action, w.Code, want, w.Body.String())
	}
	if out != nil && json.Unmarshal(w.Body.Bytes(), out) != nil {
		x.t.Fatalf("invalid reply %q", w.Body.String())
	}
}
func (x *deletionFixture) preview(enabled bool) deletePreview {
	x.t.Helper()
	var p deletePreview
	x.post("delete-preview", "", 200, &p)
	if p.Token == "" || p.ID != x.j.ID || p.Revision != x.j.Revision || p.CanRecycle != enabled || !enabled && p.Reason == "" {
		x.t.Fatalf("preview %+v", p)
	}
	return p
}
func (x *deletionFixture) confirm(p deletePreview, opt bool, want int) deleteResult {
	x.t.Helper()
	var result deleteResult
	x.post("delete", fmt.Sprintf(`{"recycle":%t,"token":%q}`, opt, p.Token), want, &result)
	if want == 200 && (!result.OK || result.Recycled != opt || result.Warning != "") {
		x.t.Fatalf("wrong success message %+v", result)
	}
	return result
}
func (x *deletionFixture) preserved() {
	x.t.Helper()
	if x.moves != 0 || isMarkedDeleted(x.j.ID) || !fileExists(x.raw) || !fileExists(x.work) || !fileExists(filepath.Join(jobDir(x.j.ID), "job.json")) {
		x.t.Fatal("failed deletion changed the job, work or original")
	}
}
func TestDeleteKeepAndRecycle(t *testing.T) {
	for _, opt := range []bool{false, true} {
		t.Run(fmt.Sprint(opt), func(t *testing.T) {
			x := deletionSample(t)
			p := x.preview(true)
			if !p.HasOutput || !p.HasMarks || p.HasDraft || p.Reason != "" || len(p.Files) != 3 || p.Bytes != 15 || p.OutDir != x.j.OutDir {
				t.Fatalf("incomplete preview %+v", p)
			}
			x.preserved()
			result := x.confirm(p, opt, 200)
			if result.KeptOutput == opt || (x.moves == 1) != opt || !isMarkedDeleted(x.j.ID) || fileExists(x.work) || readFixture(t, x.raw) != "ORIGINAL" {
				t.Fatal(result)
			}
			if _, e := os.Stat(jobDir(x.j.ID)); !os.IsNotExist(e) {
				t.Fatal("history still present", e)
			}
			dir := x.j.OutDir
			if opt {
				dir = x.bin
				if _, e := os.Stat(x.j.OutDir); !os.IsNotExist(e) {
					t.Fatal("output still present")
				}
			}
			for _, stamp := range x.j.Published {
				hash, e := hashFile(filepath.Join(dir, stamp.Name))
				if e != nil || hash != stamp.SHA256 {
					t.Fatal("changed", stamp, e)
				}
			}
			x.confirm(p, opt, 409)
		})
	}
}
func TestDeleteRecordsAllRevisionsButNotSaveAs(t *testing.T) {
	x := deletionSample(t)
	file := x.j.Files[0]
	path, e := x.j.publishCopy(x.raw, file.Out)
	if e != nil || path == file.Out {
		t.Fatal(path, e)
	}
	file.Out = path
	file.OutFiles = nil
	file.Checks = nil
	x.save()
	if len(x.preview(true).Files) != 4 {
		t.Fatal("lost earlier result")
	}
	manual, e := publishCopy(x.raw, filepath.Join(x.j.OutDir, "另存无标记.dwg"))
	if e != nil {
		t.Fatal(e)
	}
	p := x.preview(false)
	x.confirm(p, false, 200)
	if readFixture(t, manual) != "ORIGINAL" {
		t.Fatal("save as deleted")
	}
}
func TestDeleteProtectsChangedResults(t *testing.T) {
	for name, change := range map[string]func(x *deletionFixture){
		"extra":       func(x *deletionFixture) { putFixture(x.t, filepath.Join(x.j.OutDir, "校对手记.txt"), "NOTE") },
		"extraFolder": func(x *deletionFixture) { putFixture(x.t, filepath.Join(x.j.OutDir, "备份", "说明.md"), "NOTE") },
		"manual":      func(x *deletionFixture) { putFixture(x.t, x.j.Report, "OTHER") },
		"lockedByCAD": func(x *deletionFixture) { putFixture(x.t, filepath.Join(x.j.OutDir, "练习.dwl"), "x") },
		"shared": func(x *deletionFixture) {
			if err := os.Link(x.j.Report, filepath.Join(filepath.Dir(x.j.OutDir), "link.xlsx")); err != nil {
				x.t.Fatal(err)
			}
		},
		"missing": func(x *deletionFixture) {
			if err := os.Remove(x.j.Report); err != nil {
				x.t.Fatal(err)
			}
		},
		"sameContentReplacement": func(x *deletionFixture) {
			st, e := os.Stat(x.j.Report)
			if e != nil {
				x.t.Fatal(e)
			}
			if e = os.Rename(x.j.Report, x.j.Report+".away"); e != nil {
				x.t.Fatal(e)
			}
			putFixture(x.t, x.j.Report, "SHEET")
			if e = os.Chtimes(x.j.Report, st.ModTime(), st.ModTime()); e != nil {
				x.t.Fatal(e)
			}
			if e = os.Rename(x.j.Report+".away", filepath.Join(filepath.Dir(x.j.OutDir), "old.xlsx")); e != nil {
				x.t.Fatal(e)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			x := deletionSample(t)
			p := x.preview(true)
			change(x)
			x.confirm(p, true, 409)
			x.preserved()
			next := x.preview(name == "missing" || name == "sameContentReplacement")
			if !next.CanRecycle {
				x.confirm(next, true, 409)
				x.preserved()
				next = x.preview(false)
			}
			x.confirm(next, false, 200)
			if !fileExists(x.j.Notes) || !fileExists(x.raw) {
				t.Fatal("default deleted outputs")
			}
		})
	}
}
func TestDeleteLegacyAndUnavailable(t *testing.T) {
	x := deletionSample(t)
	x.j.Published = nil
	x.save()
	p := x.preview(true)
	if !strings.Contains(p.Reason, "旧版") {
		t.Fatal("no warning")
	}
	x.s.available = func(string) bool { return false }
	x.confirm(p, true, 409)
	x.preserved()
	p = x.preview(false)
	x.s.available = func(string) bool { return true }
	x.confirm(p, true, 409)
	x.preserved()
	x.s.recycle = func(string, []string) error { return errors.New("file busy") }
	p = x.preview(true)
	x.confirm(p, true, 400)
	x.preserved()
	if !fileExists(x.j.Report) {
		t.Fatal("failed recycle lost results")
	}
}

func TestDeleteDependsOnOtherUsersOfFiles(t *testing.T) {
	for _, which := range []string{"work", "output", "staged", "settings", "source", "glossary", "otherReport", "privateDraft", "corrupt"} {
		t.Run(which, func(t *testing.T) {
			x := deletionSample(t)
			p := x.preview(true)
			second := reviewTempJob(t, "other", "waiting_ai")
			left := x.j.Files[0].Out
			blockRecord := false
			switch which {
			case "work":
				second.Files = []*FileTask{{Src: x.work}}
				blockRecord = true
			case "privateDraft":
				second.Files = []*FileTask{{Src: filepath.Join(jobDir(x.j.ID), "job.json")}}
				blockRecord = true
			case "output":
				second.Files = []*FileTask{{Src: left}}
				// The history drawer only shows 50. References outside it still count.
				for i := 0; i < recentJobLimit+2; i++ {
					reviewTempJob(t, fmt.Sprintf("recent-%d", i), "done")
				}
			case "staged":
				if err := saveStaged(StagedState{Files: []string{left}}); err != nil {
					t.Fatal(err)
				}
			case "settings":
				b, _ := json.Marshal(Settings{Glossaries: []string{x.j.Report}})
				putFixture(t, filepath.Join(dataDir, "settings.json"), string(b))
			case "source":
				x.j.Files[0].Src = filepath.Join(x.j.OutDir, filepath.Base(x.raw))
				putFixture(t, x.j.Files[0].Src, "ORIGINAL")
				x.save()
			case "glossary":
				x.j.Glossaries = []string{x.j.Report}
				x.save()
			case "otherReport":
				second.Report = x.j.Report
			case "corrupt":
				blockRecord = true
			}
			if which == "corrupt" {
				putFixture(t, filepath.Join(jobDir(second.ID), "job.json"), "{")
			} else if err := second.save(); err != nil {
				t.Fatal(err)
			}
			if blockRecord {
				x.confirm(p, true, 400)
				x.post("delete-preview", "", 400, nil)
				x.post("delete", "", 400, nil)
			} else {
				x.confirm(p, true, 409)
				_ = x.preview(false)
			}
			x.preserved()
		})
	}
}

func TestDeleteRequiresFreshExplicitConfirmation(t *testing.T) {
	x := deletionSample(t)
	p := x.preview(true)
	for _, body := range []string{" ", "null", "{}", "[]", `{"recycle":true}`, `{"recycle":true,"token":"a","path":"foreign"}`,
		`{"recycle":true,"recycle":false,"token":"x"}`, `{"recycle":null,"token":"x"}`, `{"token":"a","token":"b","recycle":false}`,
		`{"token":"abc","recycle":true}{}`, `{"token":"abc","recycle":true`, strings.Repeat("a", 1025)} {
		x.post("delete", body, 400, nil)
	}
	for _, suffix := range []string{"&recycle=true", "&id=two", "&revision=1", "&path=other", "&q=%zz"} {
		if c := reviewPost(x.mux, x.url("delete")+suffix, ""); c != 400 {
			t.Fatal(suffix, c)
		}
	}
	res := httptest.NewRecorder()
	x.mux.ServeHTTP(res, httptest.NewRequest("GET", x.url("delete"), nil))
	if res.Code == 200 {
		t.Fatal("GET deleted job")
	}
	x.post("delete-preview", "{}", 400, nil)
	x.post("delete", `{"token":"never issued","recycle":true}`, 409, nil)
	ticket := x.s.tickets[p.Token]
	ticket.expiry = time.Now().Add(-time.Second)
	x.s.tickets[p.Token] = ticket
	x.confirm(p, false, 409)
	p = x.preview(true)
	ticket = x.s.tickets[p.Token]
	ticket.id = "other"
	x.s.tickets[p.Token] = ticket
	x.confirm(p, true, 409)
	x.preserved()
	p = x.preview(true)
	putFixture(t, filepath.Join(jobDir(x.j.ID), recoveryName), "draft")
	x.post("delete", "", 409, nil)
	x.confirm(p, true, 409)
	x.preserved()
	p = x.preview(true)
	if !p.HasDraft {
		t.Fatal("missing draft warning")
	}
	putFixture(t, filepath.Join(jobDir(x.j.ID), recoveryName), "changed draft")
	x.confirm(p, false, 409)
	x.preserved()
}

func TestDeletePreflightAllLocations(t *testing.T) {
	for _, which := range []string{"foreignJobFile", "foreignSlot", "changedSource", "lockedJob", "lockedResult", "writeLock", "postCommit"} {
		t.Run(which, func(t *testing.T) {
			x := deletionSample(t)
			p := x.preview(true)
			switch which {
			case "foreignJobFile":
				putFixture(t, filepath.Join(jobDir(x.j.ID), "补图.dwg"), "MANUAL")
			case "foreignSlot":
				dir := filepath.Join(workRoot, x.j.ID, "f2")
				x.j.Files = append(x.j.Files, &FileTask{Work: dir})
				putFixture(t, filepath.Join(dir, "个人资料.txt"), "MANUAL")
				x.save()
				x.post("delete", "", 400, nil)
				x.preserved()
				return
			case "changedSource":
				putFixture(t, x.work, "MODIFIED")
			case "lockedJob", "lockedResult", "writeLock":
				if runtime.GOOS != "windows" {
					t.Skip("Windows sharing modes")
				}
				path := filepath.Join(jobDir(x.j.ID), "job.json")
				if which == "lockedResult" {
					path = x.j.Report
				}
				if which == "writeLock" {
					path = filepath.Join(jobDir(x.j.ID), "write.lock")
				}
				release, err := exclusiveLock(path)
				if err != nil {
					t.Fatal(err)
				}
				if which == "lockedResult" {
					x.confirm(p, true, 409)
				} else {
					x.confirm(p, true, 400)
				}
				release()
				x.preserved()
				p = x.preview(true)
				x.confirm(p, false, 200)
				return
			case "postCommit":
				// A new file arriving beyond the point of no return is kept.
				added := filepath.Join(filepath.Dir(x.work), "手工补图.dwg")
				x.s.recycle = func(dir string, _ []string) error {
					putFixture(t, added, "LATE")
					return os.Rename(dir, x.bin)
				}
				var r deleteResult
				x.post("delete", fmt.Sprintf(`{"token":%q,"recycle":true}`, p.Token), 200, &r)
				if !r.OK || !r.Recycled || r.Warning == "" || !isMarkedDeleted(x.j.ID) || readFixture(t, added) != "LATE" {
					t.Fatalf("lost late file or warning %+v", r)
				}
				return
			}
			x.confirm(p, true, 400)
			x.preserved()
		})
	}
}

func TestDeleteOpenFolderNeverRecreatesResults(t *testing.T) {
	x := deletionSample(t)
	var opened string
	open := outputFolderHandler(func(path string) error { opened = path; return nil })
	get := func(id string, want int) {
		t.Helper()
		opened = ""
		w := httptest.NewRecorder()
		open(w, httptest.NewRequest("GET", "/api/job/open-folder?id="+id, nil))
		if w.Code != want || want != 200 && opened != "" {
			t.Fatal(w.Code, opened, w.Body.String())
		}
	}
	get(x.j.ID, 200)
	if !samePath(opened, x.j.Files[0].Out) {
		t.Fatalf("did not select drawing: %s", opened)
	}
	get("", 400)
	get("unknown", 400)
	get(x.j.ID+"&id=unknown", 400)
	p := x.preview(true)
	if e := os.Rename(x.j.OutDir, x.bin); e != nil {
		t.Fatal(e)
	}
	get(x.j.ID, 400)
	x.confirm(p, true, 409)
	x.preserved()
	p = x.preview(false)
	if p.HasOutput {
		t.Fatal("directory missing")
	}
	x.confirm(p, false, 200)
	get(x.j.ID, 400)
	if _, e := os.Stat(x.j.OutDir); !os.IsNotExist(e) {
		t.Fatal("recreated output directory")
	}
}

func TestDeleteChangeAfterVerification(t *testing.T) {
	x := deletionSample(t)
	p := x.preview(true)
	x.s.available = func(string) bool {
		// Invoked after hashing the list. Simulate an editor saving the
		// first file while CADTrans was checking another drawing.
		putFixture(t, x.j.Files[0].Out, "CHANGED")
		return true
	}
	x.confirm(p, true, 409)
	x.preserved()
}

func confirmDiscardReply(t *testing.T, h http.Handler, id string, rev int64) {
	t.Helper()
	query := fmt.Sprintf("?id=%s&revision=%d", id, rev)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/api/job/delete-preview"+query, nil))
	var p deletePreview
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || !p.HasAgentFiles || !p.HasAgentReply || p.Token == "" {
		t.Fatal("missing warning about unimported reply", w.Code, w.Body.String())
	}
	if code := reviewPost(h, "/api/job/delete"+query, fmt.Sprintf(`{"token":%q,"recycle":false}`, p.Token)); code != 200 {
		t.Fatal("confirm discard", code)
	}
}

func TestDeleteLateReply(t *testing.T) {
	for _, stage := range []string{"preview", "verifying", "recycling"} {
		t.Run(stage, func(t *testing.T) {
			x := deletionSample(t)
			x.j.Engine = "paste"
			x.j.Status = "waiting_finalize"
			x.save()
			v := agentPrepare(t, newServerMux(), x.j.ID)
			reply := filepath.Join(v.Folder, agentReply)
			write := func() { putFixture(t, reply, agentGoodReply(v)) }
			p := x.preview(true)
			if !p.HasAgentFiles || p.HasAgentReply {
				t.Fatal(p)
			}
			switch stage {
			case "preview":
				write()
				x.confirm(p, false, 409)
				x.preserved()
			case "verifying":
				x.s.available = func(string) bool { write(); return true }
				x.confirm(p, true, 409)
				x.preserved()
			case "recycling":
				send := x.s.recycle
				x.s.recycle = func(path string, names []string) error { write(); return send(path, names) }
				x.confirm(p, true, 400)
				if !fileExists(x.work) || !fileExists(filepath.Join(jobDir(x.j.ID), "job.json")) || isMarkedDeleted(x.j.ID) {
					t.Fatal("lost task")
				}
			}
			if !fileExists(reply) || !fileExists(filepath.Join(v.Folder, agentSource)) {
				t.Fatal("reply or source lost")
			}
		})
	}
}

func TestDeleteReadOnlyOutput(t *testing.T) {
	x := deletionSample(t)
	path := x.j.Report
	if e := os.Chmod(path, 0400); e != nil {
		t.Fatal(e)
	}
	defer os.Chmod(path, 0600)
	p := x.preview(false)
	x.confirm(p, true, 409)
	x.preserved()
}
