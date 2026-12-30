package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/xuri/excelize/v2"
)

func sheetFixture(t *testing.T) (string, string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "ext.txt")
	putFixture(t, f, strings.ReplaceAll("#ENC|utf8\n#TABLE|2A|MODEL|Text|*T1|2|3\nTEXT|A|MODEL|Text|端子排\nTEXT|B|MODEL|Text|XT1:01\n#END\n", "|", "\x01"))
	cells := "CELL\tT:2A:1:1\t" + encodeCell("MODEL") + "\t" + encodeCell("Text") + "\t" + encodeCell("电压") + "\t2.5\n" +
		"SKIP\tT:2A:1:2\tFORMULA\t" + encodeCell("=C3+1") + "\n" +
		"SKIP\tT:2A:1:3\tVALUE\t" + encodeCell("2") + "\n" +
		"SKIP\tT:2A:2:1\tLINK\t" + encodeCell("parts:1") + "\n" +
		"SKIP\tT:2A:2:2\tFIELD\t" + encodeCell("field:AB") + "\nEND\t1\n"
	return f, cells
}
func TestTableReadAndStrictReopen(t *testing.T) {
	isolateSettings(t)
	f, cells := sheetFixture(t)
	pending, err := parseExtract(f)
	if err != nil || pending.Stats["TABLE_PENDING"] != 1 || len(pending.Skipped) != 1 {
		t.Fatalf("table missing fallback: %+v %v", pending, err)
	}
	var check SchemeCheck
	if err := compareDrawings(pending, pending, nil, "zh2en", &check); err != nil || check.Verified || check.Warning == "" {
		t.Fatal("unreadable tables cannot be verified")
	}
	putFixture(t, f+".cells", cells)
	before, err := parseExtract(f)
	if err != nil || before.Tables["2A"] != "2×3" || len(before.Ents) != 3 || len(before.Protected) != 4 || len(before.Skipped) != 1 {
		t.Fatalf("bad input %+v %v", before, err)
	}
	wants := map[string]string{"A": "Terminal strip", "T:2A:1:1": "Voltage"}
	success := func() *ExtractResult {
		after, err := parseExtract(f)
		if err != nil {
			t.Fatal(err)
		}
		after.Ents[0] = Entity{Type: "MTEXT", Handle: "AD", Text: `Terminal\Pstrip`}
		after.Ents[2].Text = "Voltage"
		return after
	}
	clean := func() *SchemeCheck { return &SchemeCheck{Mapping: map[string]string{"A": "AD"}} }
	c := clean()
	if err = compareDrawings(before, success(), wants, "zh2en", c); err != nil || !c.Verified || c.ReviewCount != 1 || c.Reviews[0].ID != "S001" {
		t.Fatal(c, err)
	}
	for name, change := range map[string]func(*ExtractResult){
		"missing handle":     func(r *ExtractResult) { r.Ents[0].Handle = "FF" },
		"changed identifier": func(r *ExtractResult) { r.Ents[1].Text = "XT1:02" },
		"changed formula":    func(r *ExtractResult) { r.Protected["T:2A:1:2"] = "=B3+1" },
		"lost value":         func(r *ExtractResult) { delete(r.Protected, "T:2A:1:3") },
		"changed row count":  func(r *ExtractResult) { r.Tables["2A"] = "4×3" },
		"lost table":         func(r *ExtractResult) { delete(r.Tables, "2A") },
	} {
		after := success()
		change(after)
		if compareDrawings(before, after, wants, "zh2en", clean()) == nil {
			t.Errorf("accepted %s", name)
		}
	}
	after := success()
	after.Ents[2].Text = "Current"
	c = clean()
	if err = compareDrawings(before, after, wants, "zh2en", c); err != nil || c.Verified || c.Mismatch != 1 || c.ReviewCount != 2 {
		t.Fatal(c, err)
	}
	for _, bad := range []string{"", cells + "END\t1\n", strings.TrimSuffix(cells, "END\t1\n"), strings.Replace(cells, "END\t1", "END\t2", 1), strings.Replace(cells, "T:2A:1:1", "T:2A:1:2", 1), strings.Replace(cells, "T:2A:1:1", "T:1E:1:1", 1), strings.Replace(cells, encodeCell("电压"), "!!!", 1)} {
		putFixture(t, f+".cells", bad)
		if _, err := parseExtract(f); err == nil {
			t.Fatal("malformed table accepted")
		}
	}
}

func TestOverlapReviewPriority(t *testing.T) {
	check := SchemeCheck{Reviews: []ReviewSpot{{Old: "A", Reason: "OVERLAP"}}}
	src := &ExtractResult{Ents: []Entity{{Handle: "A", Text: "端子排"}}}
	check.classify(src, nil)
	if check.LayoutCount != 1 || check.ContentCount != 0 || !strings.Contains(reviewReason("OVERLAP"), "压线") {
		t.Fatal("new linework overlap should be a layout warning", check)
	}
	check.classify(src, map[string]Entry{"端子排": {Src: "端子排", Dst: "Terminal", Flags: "参数"}})
	if check.ContentCount != 1 || check.ReviewCount != 1 || !strings.Contains(reviewReason(check.Reviews[0].Reason), "压线") {
		t.Fatal("a parameter warning must not lose the layout reason", check)
	}
}

func TestNativeCellLogAndMarkerRecords(t *testing.T) {
	file := filepath.Join(t.TempDir(), "write.log")
	expected := map[string]bool{"T:AB:1:2": true}
	c := &SchemeCheck{}
	putFixture(t, file, "OK\tT:AB:1:2\nSIZE\tAB\nROW\tT:AB:1:2\t3.0\t2.55\nEND\n")
	if err := readCellWrites(file, expected, c); err != nil || c.Replaced != 1 || len(c.Reviews) != 1 || c.Reviews[0].Reason != "TABLE_SIZE" {
		t.Fatal(c, err)
	}
	for _, log := range []string{"OK\tT:AB:1:2\n", "OK\tT:AB:1:2\nOK\tT:AB:1:2\nEND\n", "FAIL\tT:AB:1:2\nEND\n", "OK\tT:AB:1:3\nEND\n", "END\n"} {
		putFixture(t, file, log)
		if err := readCellWrites(file, expected, &SchemeCheck{}); err == nil {
			t.Fatal("incomplete cell confirmation accepted")
		}
	}
	wants := map[string]string{"1A": "Control room"}
	lines := "MAP|1A|2F\nREVIEW|1A|2F|R001|NO_BOUNDS|3|5|4|4|CADTR_REVIEW_1|C,D,E\n#END\n"
	putFixture(t, file, strings.ReplaceAll(lines, "|", "\x01"))
	c = &SchemeCheck{}
	if err := readReviews(file, c, wants); err != nil || c.target("1A") != "2F" || c.ReviewLayer != "CADTR_REVIEW_1" || len(c.Reviews) != 1 {
		t.Fatal(c, err)
	}
	for _, bad := range []string{"MAP|1A|2F\n", "MAP|1A|2F\nMAP|1A|20\n#END\n", "MAP|1B|2F\n#END\n", strings.Replace(lines, "REVIEW|1A|2F", "REVIEW|1A|FF", 1)} {
		putFixture(t, file, strings.ReplaceAll(bad, "|", "\x01"))
		if readReviews(file, &SchemeCheck{}, wants) == nil {
			t.Fatal("invalid mapping")
		}
	}
	for _, major := range []struct{ year, sdk int }{{2017, 0}, {2018, 22}, {2020, 23}, {2021, 24}, {2024, 24}, {2026, 25}, {2027, 26}, {2042, 0}} {
		if tableSDK(major.year) != major.sdk {
			t.Fatal(major)
		}
	}
}

func TestOutputNeverClobbersConcurrentEdits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "已修改的图_EN.dwg")
	putFixture(t, path, "manually changed")
	var group sync.WaitGroup
	results := make(chan string, 15)
	for i := 0; i < 15; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			output, err := writeResult(path, func(w io.Writer) error { _, err := fmt.Fprintf(w, "result-%d", i); return err })
			if err != nil {
				t.Error(err)
				return
			}
			results <- output
		}(i)
	}
	group.Wait()
	close(results)
	seen := map[string]bool{}
	for p := range results {
		if seen[p] || !isLangOutputName(filepath.Base(p)) {
			t.Fatal(p)
		}
		seen[p] = true
	}
	if len(seen) != 15 || readFixture(t, path) != "manually changed" {
		t.Fatal("overwrote output")
	}
	failure := errors.New("storage full")
	if out, err := writeResult(path, func(w io.Writer) error { _, _ = w.Write([]byte("partial")); return failure }); err != failure || out != "" {
		t.Fatal("partial write succeeded")
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*.dwg"))
	if len(matches) != 16 {
		t.Fatal("partial results left behind")
	}
}

func TestRefuseRevisedSourceAndReturnWorkbookSize(t *testing.T) {
	isolateDirs(t)
	isolateSettings(t)
	j := &Job{ID: "source-check", Name: "图", Direction: "zh2en", OutDir: t.TempDir()}
	f := &FileTask{Name: "test.dwg", Src: filepath.Join(t.TempDir(), "test.dwg")}
	putFixture(t, f.Src, "AC1032first")
	f.SourceHash, _ = hashFile(f.Src)
	putFixture(t, f.Src, "AC1032new revision")
	if _, err := j.prepareFile(context.Background(), f, 0, true); err == nil || !strings.Contains(err.Error(), "版本不同") {
		t.Fatal("changed source accepted", err)
	}
	j.Files = []*FileTask{f}
	j.Entries = []*Entry{{ID: 0, Src: "端子排", Dst: "=do_not_eval()"}}
	f.reportRows = 1
	f.Checks = []SchemeCheck{{Name: "智能排版", Path: "test_EN.dwg", Verified: true, Replaced: 1}}
	putFixture(t, filepath.Join(f.Work, "ext.txt"), "#ENC\x01utf8\nTEXT\x01A\x01MODEL\x01Text\x01端子排\n#END\n")
	if err := j.writeReport(getSettings()); err != nil {
		t.Fatal(err)
	}
	wb, err := excelize.OpenFile(j.Report)
	if err != nil {
		t.Fatal(err)
	}
	defer wb.Close()
	for name, rng := range map[string]string{"需手调": "A1:N2", "唯一词条": "A1:I2", "全部实体明细": "A1:K2", "逐图复检": "A1:N2"} {
		if got, e := wb.GetSheetDimension(name); e != nil || got != rng {
			t.Fatalf("%s wanted %q received %q %v", name, rng, got, e)
		}
	}
	formula, err := wb.GetCellFormula("唯一词条", "C2")
	if err != nil || formula != "" {
		t.Fatal("untrusted text became formula")
	}
	if got, err := wb.GetCellValue("唯一词条", "C2"); err != nil || got != "=do_not_eval()" {
		t.Fatal(got, err)
	}
	if _, err = os.Stat(j.Notes); err != nil {
		t.Fatal(err)
	}
}

func TestRejectInvalidNativeCellCoordinates(t *testing.T) {
	isolateSettings(t)
	f, cells := sheetFixture(t)
	for _, addr := range []string{"T", "T:2A:1", "T::1:2", "T:2A:-1:1", "T:2A:01:2", "T:2A:0:1", "T:2A:2:q", "T:2A:1:4", "T:2A:3:1", "T:2A:2147483648:1"} {
		putFixture(t, f+".cells", strings.Replace(cells, "T:2A:1:1", addr, 1))
		if _, err := parseExtract(f); err == nil {
			t.Fatalf("accepted cell %s outside 2 by 3 table", addr)
		}
	}
	for _, log := range []string{
		"OK\tT:2A:1:1\nSIZE\t30\nEND",
		"OK\tT:2A:1:1\nEND\textra",
		"OK\tT:2A:1:1\nSIZE\t2A\nSIZE\t2A\nEND",
		"OK\tT:2A:1:1\nROW\tT:2A:1:1\t1.0\t1.0\nEND",
	} {
		putFixture(t, f, log)
		if err := readCellWrites(f, map[string]bool{"T:2A:1:1": true}, &SchemeCheck{}); err == nil {
			t.Errorf("invalid log accepted %q", log)
		}
	}
	putFixture(t, f, "OK\tT\nROW\tT\t1.0\t0.9\nEND")
	if err := readCellWrites(f, map[string]bool{"T": true}, &SchemeCheck{}); err == nil {
		t.Error("invalid address accepted")
	}
}

func TestCleanResultCanBeLocatedOutsideDefaultOutput(t *testing.T) {
	reviewRaceEnv(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "副本_无标记.dwg")
	q := filepath.Join(dir, "其他.dwg")
	putFixture(t, p, "published")
	putFixture(t, q, "other")
	rememberCleanLocation(p)
	if !knownCleanLocation(p) || knownCleanLocation(q) || knownCleanLocation(dir) {
		t.Fatal("only the new file should be selectable")
	}
	if err := os.Rename(p, filepath.Join(dir, "moved.dwg")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(q, p); err != nil {
		t.Fatal(err)
	}
	if knownCleanLocation(p) {
		t.Fatal("different file reused the name")
	}
}

func TestReviewPriorityKeepsNumbersAndExistingLayoutWarnings(t *testing.T) {
	c := SchemeCheck{Reviews: []ReviewSpot{
		{Old: "A", ID: "R001", Reason: "NO_BOUNDS"},
		{Old: "B", ID: "R002", Reason: "OVERFLOW"},
		{Old: "C", ID: "R003", Reason: "OVERFLOW"},
	}}
	after := &ExtractResult{Ents: []Entity{{Handle: "C", Text: "电压"}, {Handle: "D", Text: "电流"}}}
	c.classify(after, map[string]Entry{
		"电压": {Src: "电压", Dst: "Voltage", Flags: "参数待核"},
		"电流": {Src: "电流", Dst: "Current", Flags: "参数待核"},
	})
	if c.ContentCount != 2 || c.LayoutCount != 1 || c.ReviewCount != 4 || c.Reviews[2].ID != "R003" || c.Reviews[3].ID != "S004" {
		t.Fatal(c)
	}
	reason := reviewReason(c.Reviews[2].Reason)
	if !strings.Contains(reason, "单位") || !strings.Contains(reason, "空间不足") {
		t.Fatal(reason)
	}
}
