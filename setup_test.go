package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func putFixture(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}
func putJSONFixture(t *testing.T, path string, obj any) {
	t.Helper()
	b, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	putFixture(t, path, string(b))
}
func readFixture(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
func TestPortableMigrationAndRecovery(t *testing.T) {
	isolateDirs(t)
	root := t.TempDir()
	old := filepath.Join(root, "旧版 文件夹")
	src := filepath.Join(old, "CADTrans_data")
	dest := filepath.Join(root, "新程序 数据", "UserData")
	ext := filepath.Join(root, "另外的图纸", "外部位置.dwg")
	putFixture(t, ext, "new revision")
	dict := filepath.Join(src, "自建目录", "表格.tsv")
	putFixture(t, dict, "电压\tVoltage")
	manual := filepath.Join(old, "手册.MARKDOWN")
	uploaded := filepath.Join(src, "uploads", "02", "表格.markdown")
	putFixture(t, manual, "# first")
	putFixture(t, uploaded, "# second")
	putFixture(t, filepath.Join(src, "memory_vi.tsv"), "备用\tDự phòng")
	putFixture(t, filepath.Join(src, "instance.json"), "{}")
	putFixture(t, filepath.Join(src, "uploads", "01", "selected.dwg"), "upload")
	putFixture(t, filepath.Join(src, "uploads", "01", "~$book.xlsx"), "not a saved file")
	putFixture(t, filepath.Join(old, "翻译输出", "往期", "file_EN.dwg"), "reviewed cad drawing")
	putFixture(t, filepath.Join(old, "翻译输出", "往期", "ignored.exe"), "excluded")
	putJSONFixture(t, filepath.Join(src, "settings.json"), map[string]any{"glossaries": []string{dict, manual, uploaded}, "futureField": "preserved", "outputDir": filepath.Dir(ext), "markReview": false})
	putJSONFixture(t, filepath.Join(src, "staged.json"), map[string]any{"files": []string{filepath.Join(src, "uploads", "01", "selected.dwg")}, "handoffId": "old"})
	j := &Job{ID: "job123", Status: "running", Direction: "zh2en", Entries: []*Entry{{ID: 0, Src: "保护", Dst: "Protection", Origin: "人工"}}, Files: []*FileTask{
		{Src: filepath.Join(src, "uploads", "missing.dwg"), Name: "图一.dwg", Out: filepath.Join(old, "翻译输出", "往期", "file_EN.dwg")},
		{Src: ext, Name: "图二.dwg"},
	}}
	j.Files[0].Checks = []SchemeCheck{{ReviewLayer: "CADTR_REVIEW_1", Path: j.Files[0].Out}}
	putFixture(t, filepath.Join(src, "jobs", j.ID, markerListName(j.Files[0].Out)), "A4\n")
	putJSONFixture(t, filepath.Join(src, "jobs", j.ID, "job.json"), j)
	putFixture(t, filepath.Join(src, "work", j.ID, "f1", "src.dwg"), "lost original")
	putFixture(t, filepath.Join(src, "work", j.ID, "f2", "src.dwg"), "original reviewed revision")
	putFixture(t, filepath.Join(src, "work", j.ID, "f2", "ext.txt"), "obsolete extract")
	orig := readFixture(t, filepath.Join(src, "jobs", j.ID, "job.json"))
	folder, err := portableSource(src)
	if err != nil || folder.root != old {
		t.Fatal(folder, err)
	}
	if err = migratePortable(folder, dest); err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err = json.Unmarshal([]byte(readFixture(t, filepath.Join(dest, "settings.json"))), &settings); err != nil {
		t.Fatal(err)
	}
	if settings["futureField"] != "preserved" || settings["outputDir"] != filepath.Dir(ext) || settings["markReview"] != false {
		t.Fatal("configuration lost")
	}
	relocated := settings["glossaries"].([]any)[0].(string)
	if !underPath(dest, relocated) || readFixture(t, relocated) != "电压\tVoltage" {
		t.Fatal("glossary missing")
	}
	for i, value := range []string{"# first", "# second"} {
		p := settings["glossaries"].([]any)[i+1].(string)
		if !underPath(dest, p) || readFixture(t, p) != value {
			t.Fatal("missing Markdown manual after import")
		}
	}
	var restored Job
	if err = json.Unmarshal([]byte(readFixture(t, filepath.Join(dest, "jobs", j.ID, "job.json"))), &restored); err != nil {
		t.Fatal(err)
	}
	newOutput := restored.Files[0].Checks[0].Path
	if newOutput == j.Files[0].Out || readFixture(t, filepath.Join(dest, "jobs", j.ID, markerListName(newOutput))) != "A4\n" {
		t.Fatal("lost marker list after moving reviewed DWG")
	}
	if restored.Status != "interrupted" || restored.Entries[0].Dst != "Protection" || readFixture(t, restored.Files[0].Out) != "reviewed cad drawing" {
		t.Fatal("failed to recover reviewed job")
	}
	for i, f := range restored.Files {
		if !underPath(dest, f.Src) || !underPath(dest, f.Work) || f.ExtractHash != "" || !sameFileDigest(f.Src, f.SourceHash) ||
			readFixture(t, f.Src) != []string{"lost original", "original reviewed revision"}[i] {
			t.Fatalf("file %d was not recovered", i)
		}
	}
	if readFixture(t, ext) != "new revision" || orig != readFixture(t, filepath.Join(src, "jobs", j.ID, "job.json")) {
		t.Fatal("source changed")
	}
	for _, n := range []string{"instance.json", "work", "旧版成果/往期/ignored.exe", "uploads/01/~$book.xlsx"} {
		if fileExists(filepath.Join(dest, n)) {
			t.Fatalf("unexpectedly imported %s", n)
		}
	}
	if strings.Contains(readFixture(t, filepath.Join(dest, "staged.json")), "handoffId") {
		t.Fatal("stale handoff")
	}
	if !fileExists(filepath.Join(dest, "portable-import.json")) || !fileExists(filepath.Join(dest, "memory_vi.tsv")) {
		t.Fatal("missing migration data")
	}
	putFixture(t, filepath.Join(dest, "settings.json"), "operator changed")
	if err = migratePortable(folder, dest); err == nil || readFixture(t, filepath.Join(dest, "settings.json")) != "operator changed" {
		t.Fatal("reimported over new data")
	}
}
func TestMigrationNeverPublishesPartialState(t *testing.T) {
	isolateDirs(t)
	root := t.TempDir()
	p := filepath.Join(root, "old", "CADTrans_data")
	dest := filepath.Join(root, "new", "UserData")
	putFixture(t, filepath.Join(p, "memory.tsv"), "old")
	putFixture(t, filepath.Join(p, "settings.json"), "{malformed")
	old, err := portableSource(filepath.Dir(p))
	if err != nil {
		t.Fatal(err)
	}
	for _, where := range []string{dest, p, filepath.Join(p, "new")} {
		if err = migratePortable(old, where); err == nil {
			t.Fatal("accepted corrupted or overlapping data")
		}
	}
	if fileExists(dest) || readFixture(t, filepath.Join(p, "memory.tsv")) != "old" {
		t.Fatal("published partial data")
	}
	if tmp, _ := filepath.Glob(filepath.Join(root, "new", ".import-*")); len(tmp) > 0 {
		t.Fatal("staging files remain")
	}
	if _, err = portableSource(""); err == nil {
		t.Fatal("blank source")
	}
}
func TestInstallDefaultsKeepExplicitChoices(t *testing.T) {
	s := Settings{LayoutSchemes: []string{"width"}, LayoutSchemesEnZh: []string{"asis"}}
	migrateLayoutDefaults(&s)
	if !s.MarkReview || s.LayoutSchemes[0] != "width" || s.LayoutSchemesEnZh[0] != "asis" {
		t.Fatal("lost explicit choices")
	}
	s.LayoutSchemes, s.LayoutSchemesEnZh = []string{"wrap", "width"}, []string{"unbreak", "center"}
	migrateLayoutDefaults(&s)
	if strings.Join(s.LayoutSchemes, ",") != "smart" || strings.Join(s.LayoutSchemesEnZh, ",") != "smart" {
		t.Fatal("did not migrate the paired old defaults")
	}
}

func TestKnownReadonlyFallbackAndCustomDeliverables(t *testing.T) {
	isolateDirs(t)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dest := installedDataDir()
	old := filepath.Dir(dest)
	outDir := filepath.Join(old, "自定义成果", "二次")
	draw := filepath.Join(outDir, "样图_EN.dwg")
	book := filepath.Join(outDir, "对照.xlsx")
	putFixture(t, draw, "editable")
	putFixture(t, book, "confirmed")
	putFixture(t, filepath.Join(outDir, "无关.dwg"), "unrelated")
	j := &Job{ID: "readonly-job", Status: "done", OutDir: outDir, Report: book, Files: []*FileTask{{Out: draw, OutFiles: []string{draw}, Checks: []SchemeCheck{{Path: draw}}}}}
	putJSONFixture(t, filepath.Join(old, "jobs", j.ID, "job.json"), j)
	source, e := portableSource(old)
	if e != nil || source.data != old {
		t.Fatalf("detect fallback: %v", e)
	}
	if e = migratePortable(source, dest); e != nil {
		t.Fatal(e)
	}
	var imported Job
	if e = json.Unmarshal([]byte(readFixture(t, filepath.Join(dest, "jobs", j.ID, "job.json"))), &imported); e != nil {
		t.Fatal(e)
	}
	f := imported.Files[0]
	if !underPath(dest, f.Out) || f.Out != f.OutFiles[0] || f.Out != f.Checks[0].Path ||
		readFixture(t, f.Out) != "editable" || readFixture(t, imported.Report) != "confirmed" || readFixture(t, draw) != "editable" {
		t.Fatal("local results were not preserved")
	}
	if fileExists(filepath.Join(imported.OutDir, "无关.dwg")) {
		t.Fatal("unrelated drawing imported")
	}
	if e = migratePortable(source, dest); e == nil {
		t.Fatal("existing data overwritten")
	}
}

func TestMigrationCaseVariantsOfSameUpload(t *testing.T) {
	isolateDirs(t)
	root := t.TempDir()
	old := filepath.Join(root, "portable")
	data := filepath.Join(old, "CADTrans_data")
	dest := filepath.Join(root, "new", "UserData")
	orig := filepath.Join(data, "uploads", "up-123", "一次图.dwg")
	alt := filepath.Join(data, "uploads", "up-123", "一次图.DWG")
	putFixture(t, orig, "same drawing")
	if !fileExists(alt) {
		t.Skip("case sensitive filesystem")
	}
	putJSONFixture(t, filepath.Join(data, "staged.json"), map[string]any{"files": []string{alt}})
	folder, err := portableSource(old)
	if err != nil {
		t.Fatal(err)
	}
	if err = migratePortable(folder, dest); err != nil {
		t.Fatal(err)
	}
	if readFixture(t, filepath.Join(dest, "uploads", "up-123", "一次图.dwg")) != "same drawing" {
		t.Fatal("upload lost")
	}
	var receipt struct{ Files int }
	if err = json.Unmarshal([]byte(readFixture(t, filepath.Join(dest, "portable-import.json"))), &receipt); err != nil || receipt.Files != 2 {
		t.Fatal("duplicate upload", receipt, err)
	}
}

func TestMovedPortablePaths(t *testing.T) {
	for _, kind := range []string{"instance", "work", "upload", "output", "unrelated"} {
		t.Run(kind, func(t *testing.T) {
			isolateDirs(t)
			root := t.TempDir()
			prior := filepath.Join(root, "旧位置")
			selected := filepath.Join(root, "搬家 后")
			dest := filepath.Join(root, "安装数据", "UserData")
			data := filepath.Join(selected, "CADTrans_data")
			before := filepath.Join(prior, "CADTrans_data")
			upload := filepath.Join("uploads", "up-109451", "输入.dwg")
			if kind != "upload" {
				upload = filepath.Join("uploads", "历史文件", "输入.dwg")
			}
			jobid := "previous123"
			result := filepath.Join("翻译输出", "历史成果")
			if kind == "output" {
				result = filepath.Join("翻译输出", "输入_"+jobid)
			}
			ext := filepath.Join(root, "工程其他位置", "输入.dwg")
			putFixture(t, ext, "external")
			putFixture(t, filepath.Join(selected, "输入.dwg"), "must not remap by name")
			putFixture(t, filepath.Join(data, upload), "selected copy")
			putFixture(t, filepath.Join(before, upload), "stale different drawing")
			putFixture(t, filepath.Join(data, "手册", "术语表.md"), "dictionary")
			putFixture(t, filepath.Join(selected, "便携手册.tsv"), "second dictionary")
			putFixture(t, filepath.Join(selected, result, "成图.dwg"), "selected result")
			putFixture(t, filepath.Join(selected, result, "对照.xlsx"), "workbook")
			putFixture(t, filepath.Join(selected, result, "须知.md"), "notice")
			src, work := filepath.Join(before, upload), filepath.Join(root, "otherWork", jobid, "f1")
			if kind == "instance" {
				putJSONFixture(t, filepath.Join(data, "instance.json"), InstanceInfo{DataDir: before})
			}
			if kind == "work" {
				work = filepath.Join(before, "work", jobid, "f1")
			}
			if kind == "output" {
				src = ext
			}
			if kind == "unrelated" {
				// An external folder with the same names, but no matching work, upload or job-specific folder.
				before = filepath.Join(root, "external", "CADTrans_data")
				prior = filepath.Dir(before)
				src = ext
				result = filepath.Join("翻译输出", "不属于本任务")
				putFixture(t, filepath.Join(selected, result, "成图.dwg"), "not the right project")
			}
			dict := []string{filepath.Join(before, "手册", "术语表.md"), filepath.Join(prior, "便携手册.tsv")}
			originalOut := filepath.Join(prior, result, "成图.dwg")
			putJSONFixture(t, filepath.Join(data, "staged.json"), map[string]any{"files": []string{src, ext}, "glossaries": dict})
			putJSONFixture(t, filepath.Join(data, "settings.json"), map[string]any{"outputDir": filepath.Join(prior, "翻译输出"), "glossaries": dict})
			j := Job{ID: jobid, Status: "done", Glossaries: dict, OutDir: filepath.Dir(originalOut), Report: filepath.Join(prior, result, "对照.xlsx"), Notes: filepath.Join(prior, result, "须知.md"),
				Files: []*FileTask{{Name: "输入.dwg", Src: src, Work: work, Out: originalOut, OutFiles: []string{originalOut}, Checks: []SchemeCheck{{Path: originalOut, ReviewLayer: "CADTR_REVIEW_1"}}}}}
			jobpath := filepath.Join("jobs", jobid, "job.json")
			putJSONFixture(t, filepath.Join(data, jobpath), &j)
			putFixture(t, filepath.Join(data, "jobs", jobid, markerListName(originalOut)), "markers")
			old, err := portableSource(selected)
			if err != nil {
				t.Fatal(err)
			}
			if err = migratePortable(old, dest); err != nil {
				t.Fatal(err)
			}
			var got Job
			var staged StagedState
			var prefs Settings
			for name, obj := range map[string]any{jobpath: &got, "staged.json": &staged, "settings.json": &prefs} {
				if err = json.Unmarshal([]byte(readFixture(t, filepath.Join(dest, name))), obj); err != nil {
					t.Fatal(err)
				}
			}
			task := got.Files[0]
			if staged.Files[1] != ext || readFixture(t, ext) != "external" || readFixture(t, filepath.Join(root, "旧位置", "CADTrans_data", upload)) != "stale different drawing" {
				t.Fatal("external or prior location modified")
			}
			if kind == "unrelated" {
				if task.Src != ext || task.Out != originalOut || prefs.Glossaries[0] != dict[0] || prefs.OutputDir != filepath.Join(prior, "翻译输出") {
					t.Fatal("guessed an unrelated root")
				}
				return
			}
			if kind == "output" {
				if task.Src != ext {
					t.Fatal("remapped external DWG")
				}
			} else if !underPath(dest, task.Src) || readFixture(t, task.Src) != "selected copy" {
				t.Fatal("lost selected upload", task.Src)
			}
			if staged.Files[0] != task.Src || prefs.OutputDir != "" {
				t.Fatal("stale staged file or default output path")
			}
			for _, terms := range [][]string{staged.Glossaries, prefs.Glossaries, got.Glossaries} {
				if len(terms) != 2 || !underPath(dest, terms[0]) || !underPath(dest, terms[1]) || readFixture(t, terms[0]) != "dictionary" || readFixture(t, terms[1]) != "second dictionary" {
					t.Fatal("lost dictionary", terms)
				}
			}
			if !underPath(dest, task.Out) || task.Checks[0].Path != task.Out || task.OutFiles[0] != task.Out || got.OutDir != filepath.Dir(task.Out) || readFixture(t, task.Out) != "selected result" || readFixture(t, got.Report) != "workbook" || readFixture(t, got.Notes) != "notice" || readFixture(t, filepath.Join(dest, "jobs", jobid, markerListName(task.Out))) != "markers" {
				t.Fatal("lost outputs or marker ids")
			}
		})
	}
}

func TestMovedPendingUploadWithoutHistory(t *testing.T) {
	isolateDirs(t)
	root := t.TempDir()
	data := filepath.Join(root, "选中的便携版", "CADTrans_data")
	saved := filepath.Join(root, "搬家前", "CADTrans_data")
	target := filepath.Join(root, "安装资料", "UserData")
	rel := filepath.Join("uploads", "up-123901", "系统图.dwg")
	external := filepath.Join(root, "工程", "翻译输出", "系统图.dwg")
	putFixture(t, filepath.Join(data, rel), "staged only")
	putFixture(t, filepath.Join(data, "术语.tsv"), "old term")
	putFixture(t, external, "different")
	putJSONFixture(t, filepath.Join(data, "settings.json"), map[string]any{"glossaries": []string{filepath.Join(saved, "术语.tsv")}})
	putJSONFixture(t, filepath.Join(data, "staged.json"), map[string]any{"files": []string{filepath.Join(saved, rel), external}, "handoffId": "stale"})
	old, err := portableSource(data)
	if err != nil {
		t.Fatal(err)
	}
	if err = migratePortable(old, target); err != nil {
		t.Fatal(err)
	}
	var staged StagedState
	var pref Settings
	if err = json.Unmarshal([]byte(readFixture(t, filepath.Join(target, "staged.json"))), &staged); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal([]byte(readFixture(t, filepath.Join(target, "settings.json"))), &pref); err != nil {
		t.Fatal(err)
	}
	if staged.HandoffID != "" || len(staged.Files) != 2 || staged.Files[0] != filepath.Join(target, rel) || readFixture(t, staged.Files[0]) != "staged only" ||
		staged.Files[1] != external || len(pref.Glossaries) != 1 || readFixture(t, pref.Glossaries[0]) != "old term" {
		t.Fatal("lost staged-only portable references")
	}
}

func TestDifferentFilesAtSameMigrationTargetFail(t *testing.T) {
	isolateDirs(t)
	root := t.TempDir()
	data := filepath.Join(root, "source", "CADTrans_data")
	target := filepath.Join(root, "dest", "UserData")
	// A custom data subfolder that collides with the destination reserved
	// for portable outputs must never silently substitute another file.
	first := filepath.Join(data, "旧版成果", "a.dwg")
	second := filepath.Join(filepath.Dir(data), "翻译输出", "a.dwg")
	putFixture(t, first, "first")
	putFixture(t, second, "second")
	putJSONFixture(t, filepath.Join(data, "staged.json"), map[string]any{"files": []string{first}})
	old, err := portableSource(data)
	if err != nil {
		t.Fatal(err)
	}
	if err = migratePortable(old, target); err == nil || occupiedUserData(target) || readFixture(t, first) != "first" || readFixture(t, second) != "second" {
		t.Fatal("silently merged a conflicting source or changed the originals")
	}
}

func TestSetupDestinationReadOnly(t *testing.T) {
	program := isolateInstalledFolders(t)
	missing := filepath.Join(program, "新 目录", "CADTrans")
	reply := filepath.Join(t.TempDir(), "result.txt")
	// An unrelated profile must never be opened or normalized by Setup.
	settingsPath := filepath.Join(dataDir, "settings.json")
	putFixture(t, settingsPath, "existing private settings")
	for _, target := range []string{missing, program} {
		if err := setupCommand("setup-destination", []string{reply, target}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(readFixture(t, reply), "安装目录已验证") || fileExists(missing) || fileExists(installedCache) {
			t.Fatal("preflight changed target", target)
		}
		// The wizard clears its own temporary response file before each retry.
		if err := os.Remove(reply); err != nil {
			t.Fatal(err)
		}
	}
	colliding := filepath.Join(program, "快速上手.html")
	putFixture(t, colliding, "user's guide")
	if err := setupCommand("setup-destination", []string{reply, program}); err == nil ||
		!strings.Contains(readFixture(t, reply), filepath.Base(colliding)) {
		t.Fatal("unknown file not identified")
	}
	for _, status := range []string{settingsPath, filepath.Join(program, "result.txt")} {
		if err := setupCommand("setup-destination", []string{status, program}); err == nil {
			t.Fatal("unsafe report path", status)
		}
	}
	if fileExists(filepath.Join(program, "result.txt")) {
		t.Fatal("created an unwanted file in the selected folder")
	}
	if readFixture(t, colliding) != "user's guide" || readFixture(t, settingsPath) != "existing private settings" {
		t.Fatal("preflight altered user data")
	}
}

func TestSetupDestinationRepairAndMarker(t *testing.T) {
	program := isolateInstalledFolders(t)
	marker := filepath.Join(program, "CADTrans.install")
	component := filepath.Join(program, "CADTrans.Desktop.dll")
	guide := filepath.Join(program, "快速上手.html")
	putFixture(t, guide, "guide")
	putFixture(t, marker, "CADTrans 1.1.0")
	if err := validateInstallTarget(program); err != nil {
		t.Fatal("1.1.0 upgrade", err)
	}
	putFixture(t, component, "native library")
	for _, bad := range []string{"", "CADTrans 1.1.0", "unrelated", "CADTrans 1.1.4\nanother line", "CADTrans 9.9.9", strings.Repeat("x", 999)} {
		putFixture(t, marker, bad)
		if err := validateInstallTarget(program); err == nil || readFixture(t, marker) != bad || readFixture(t, component) != "native library" {
			t.Fatalf("accepted or modified unconfirmed marker of %d bytes", len(bad))
		}
	}
	for _, v := range []string{"1.1.1", "1.1.2", "1.1.3", "1.1.4", "1.1.5", "1.1.6", "1.1.7", "1.1.8", appVersion, appVersion + "\r\n"} {
		putFixture(t, marker, "CADTrans "+v)
		if err := validateInstallTarget(program); err != nil || fileExists(filepath.Join(program, "CADTrans.exe")) {
			t.Fatalf("cannot recover missing main program for %s: %v", v, err)
		}
	}
}

func TestSetupAndRuntimeCacheRulesAgree(t *testing.T) {
	for _, tc := range []struct {
		name, file                string
		directory, marker, wantOK bool
	}{
		{"shell", "", false, true, true},
		{"without-marker", "", false, false, false},
		{"wrong-type", "desktop.ini", true, true, false},
		{"mixed-profile", "settings.json", false, true, false},
		{"mixed-shell", "个人图纸.dwg", false, true, false},
		{"other-contents", "记录.txt", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			program := isolateInstalledFolders(t)
			if tc.marker {
				putFixture(t, filepath.Join(installedCache, cacheMarker), cacheSignature)
			}
			if tc.name == "shell" || tc.name == "mixed-shell" || tc.name == "without-marker" {
				putFixture(t, filepath.Join(installedCache, "DeSkToP.InI"), "metadata")
				putFixture(t, filepath.Join(installedCache, "Thumbs.db"), "thumbnail")
			}
			putFixture(t, filepath.Join(workRoot, "task", "f1", "src.dwg"), "saved")
			putFixture(t, filepath.Join(uploadDirectory(), "old", "图.dwg"), "upload")
			if tc.directory {
				if err := os.Mkdir(filepath.Join(installedCache, tc.file), 0700); err != nil {
					t.Fatal(err)
				}
			} else if tc.file != "" {
				putFixture(t, filepath.Join(installedCache, tc.file), "other")
			}
			for _, err := range []error{validateInstallTarget(program), checkInstalledCache(false), checkInstalledCache(true)} {
				if (err == nil) != tc.wantOK || (tc.file != "" && !strings.Contains(err.Error(), tc.file)) {
					t.Fatal("unexpected cache decision", err)
				}
			}
			if tc.wantOK && (readFixture(t, filepath.Join(installedCache, "DeSkToP.InI")) != "metadata" ||
				readFixture(t, filepath.Join(installedCache, "Thumbs.db")) != "thumbnail") {
				t.Fatal("system metadata was modified")
			}
			if readFixture(t, filepath.Join(workRoot, "task", "f1", "src.dwg")) != "saved" ||
				readFixture(t, filepath.Join(uploadDirectory(), "old", "图.dwg")) != "upload" {
				t.Fatal("work or upload modified by preflight")
			}
		})
	}
}

func TestSetupRefusesSharedCacheMarker(t *testing.T) {
	program := isolateInstalledFolders(t)
	other := filepath.Join(program, "另一份标志.txt")
	putFixture(t, other, cacheSignature)
	if err := os.Mkdir(installedCache, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(other, filepath.Join(installedCache, cacheMarker)); err != nil {
		t.Skip("hard links unavailable", err)
	}
	if validateInstallTarget(program) == nil || checkInstalledCache(true) == nil || readFixture(t, other) != cacheSignature {
		t.Fatal("shared cache marker was trusted or modified")
	}
}
