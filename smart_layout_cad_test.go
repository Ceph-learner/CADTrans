package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestSmartLayoutCoreConsole is opt-in. The two paths point to accoreconsole.exe
// and a stock metric template (acadiso.dwt). Only ASCII commands go in the
// script. Resolve the DWG directory at run time, including spaces and CJK.
// All drawings are synthetic and use a separate temporary CAD profile.
func TestSmartLayoutCoreConsole(t *testing.T) {
	exe, seed := os.Getenv("CADTRANS_LAYOUT_EXE"), os.Getenv("CADTRANS_LAYOUT_DWT")
	if runtime.GOOS != "windows" || exe == "" || seed == "" {
		t.Skip("requires Windows, CADTRANS_LAYOUT_EXE and CADTRANS_LAYOUT_DWT")
	}
	if !strings.EqualFold(filepath.Base(exe), "accoreconsole.exe") || !strings.EqualFold(filepath.Base(seed), "acadiso.dwt") {
		t.Fatal("use the AutoCAD Core Console and stock acadiso.dwt")
	}
	work := filepath.ToSlash(t.TempDir()) + "/"
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(work+name, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	write("input.dwg", read(seed))
	write("cadtr.lsp", read("cadtr.lsp"))
	write("fixture.lsp", []byte(layoutFixture))
	run := func(name, drawing, body string) {
		t.Helper()
		script := "(setvar \"CMDECHO\" 0)\n(load (strcat (getvar \"DWGPREFIX\") \"cadtr.lsp\"))\n" + body + "\n_.QUIT\n_Y\n\n"
		write(name+".scr", []byte(script))
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "/i", work+drawing, "/s", work+name+".scr",
			"/isolate", "CADTransLayoutQA", work+"profile")
		cmd.Dir = filepath.FromSlash(work)
		cmd.Env = append(os.Environ(), "TEMP="+work, "TMP="+work)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s failed: %v\n%s", name, err, out)
		}
	}
	run("translate", "input.dwg", `(load (strcat (getvar "DWGPREFIX") "fixture.lsp"))
(command "_.SAVEAS" "2018" (strcat (getvar "DWGPREFIX") "output.dwg"))`)
	check := func(name, want string) {
		t.Helper()
		got := strings.TrimSpace(strings.ReplaceAll(string(read(work+name)), "\r", ""))
		if got != want {
			t.Fatalf("%s: got %q, want %q", name, got, want)
		}
	}
	check("assertions.txt", "PASS")
	check("replace.log", "RESULT\x0110\x0110\x010\x01uni\x010")
	check("symbols.log", "RESULT\x018\x018\x010\x01uni\x010")
	symbols := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(read(work+"symbols.rev")), "\r", "")), "\n")
	if len(symbols) != 5 || symbols[4] != "#END" {
		t.Fatalf("expected a wrap mapping and three new symbol hits: %q", symbols)
	}
	// Check the actual three handles, not just the total. This catches a
	// switched false positive and false negative on neighboring symbols.
	keys := strings.Fields(string(read(work + "hits.txt")))
	mapped := strings.Split(symbols[0], "\x01")
	if len(keys) != 3 || len(mapped) != 3 || mapped[0] != "MAP" || mapped[1] != keys[0] {
		t.Fatalf("lost wrapped text: %q / %q", keys, mapped)
	}
	for i, id := range keys {
		target := id
		if i == 0 {
			target = mapped[2]
		}
		row := strings.Split(symbols[i+1], "\x01")
		if len(row) != 11 || row[1] != id || row[2] != target || row[4] != "OVERLAP" {
			t.Fatalf("wrong overlap record for %s: %q", id, row)
		}
	}
	review := strings.ReplaceAll(string(read(work+"review.log")), "\r", "")
	if !strings.HasSuffix(review, "#END\n") || strings.Count(review, "MAP\x01") != 2 ||
		strings.Count(review, "REVIEW\x01") != 3 || strings.Count(review, "\x01OVERFLOW\x01") != 2 ||
		!strings.Contains(review, "\x01ROTATED\x01") || strings.Count(review, "\x01CADTR_REVIEW_2\x01") != 3 {
		t.Fatalf("unexpected review output: %q", review)
	}
	// A second export may include earlier markers. A selected batch must not
	// erase an unlisted marker, its source text, or the user's manual drawing.
	for _, row := range strings.Split(review, "\n") {
		fields := strings.Split(row, "\x01")
		if len(fields) != 11 || fields[0] != "REVIEW" {
			continue
		}
		handles := strings.Split(fields[10], ",")
		if len(handles) != 1+len(fields[3]) {
			t.Fatalf("expected a circle and one polyline per character: %q", row)
		}
		write("edits.txt", []byte(fields[2]+"\n"+mapped[2]+"\n"))
		write("markers.txt", []byte(strings.Join(append(handles, handles[0], fields[1], "FFFF"), "\n")))
		break
	}
	// Simulate a reviewer editing both an original TEXT and the newly
	// wrapped MTEXT after a real reopen, then saving the cleaned copy.
	run("partial", "output.dwg", `(setq f (open (strcat (getvar "DWGPREFIX") "edits.txt") "r"))
(setq first (entget (handent (read-line f))) second (entget (handent (read-line f))))
(close f)
(if (= "TEXT" (cdr (assoc 0 first))) (entmod (cadtr:put 1 "QF1 manual" first)))
(if (= "MTEXT" (cdr (assoc 0 second))) (cadtr:setm second "XT 01\\Pchecked"))
(cadtr:count-review-list (strcat (getvar "DWGPREFIX") "markers.txt") (strcat (getvar "DWGPREFIX") "count.log"))
(cadtr:clear-review-list (strcat (getvar "DWGPREFIX") "markers.txt") (strcat (getvar "DWGPREFIX") "selected.log"))
(command "_.SAVEAS" "2018" (strcat (getvar "DWGPREFIX") "partial.dwg"))`)
	check("count.log", "COUNT\x015\x010\n#END")
	check("selected.log", "CLEAN\x015\x010\n#END")
	run("clean", "partial.dwg", `(cadtr:count-review-list (strcat (getvar "DWGPREFIX") "markers.txt") (strcat (getvar "DWGPREFIX") "remaining.log"))
(cadtr:clear-review-file (strcat (getvar "DWGPREFIX") "clean.log"))
(cadtr:clear-review-file (strcat (getvar "DWGPREFIX") "again.log"))
(cadtr:extract (strcat (getvar "DWGPREFIX") "after.txt"))`)
	check("remaining.log", "COUNT\x010\x010\n#END")
	check("clean.log", "CLEAN\x0110\x010\n#END")
	check("again.log", "CLEAN\x010\x010\n#END")
	after := string(read(work + "after.txt"))
	for _, want := range []string{"Human edit", "QF1 manual", "XT 01\\Pchecked", "Control\\PCabinet", "Control Cabinet", "繁體字", "电压互感器\\P保护装置", "#END"} {
		if !strings.Contains(after, want) {
			t.Errorf("missing %q after save and cleanup: %s", want, after)
		}
	}
	if strings.Contains(after, "\x01R001") || strings.Contains(after, "\x01R002") || strings.Contains(after, "\x01R003") {
		t.Errorf("unexpected review text in extraction: %s", after)
	}
}

const layoutFixture = `
(defun qa-check (condition desc)
  (if (not condition)
    (progn (write-line desc qa-results) (close qa-results) (exit))))
(defun qa-box (x w h / points)
  (setq points (list (list x 0.0) (list (+ x w) 0.0) (list (+ x w) h) (list x h)))
  (entmakex (append '((0 . "LWPOLYLINE") (100 . "AcDbEntity") (8 . "0")
                    (100 . "AcDbPolyline") (90 . 4) (70 . 1))
                    (mapcar '(lambda (pt) (cons 10 pt)) points))))
(defun qa-note (x y rot / p)
  (setq p (list x y 0.0))
  (entmakex (list '(0 . "TEXT") '(100 . "AcDbEntity") '(8 . "0") '(62 . 6)
                  '(100 . "AcDbText") (cons 10 p) '(40 . 2.5) '(1 . "AB")
                  (cons 50 rot) '(41 . 1.0) '(7 . "Standard") '(72 . 1)
                  (cons 11 p) '(100 . "AcDbText") '(73 . 2))))
(defun qa-add (e dst / h)
  (setq h (cdr (assoc 5 (entget e))))
  (write-line (strcat h cadtr:sep dst cadtr:sep "1" cadtr:sep "0" cadtr:sep
                      "1" cadtr:sep "smart:1" cadtr:sep "AB") qa-repl)
  e)
(defun qa-cell (x w h)
  (qa-box x w h)
  (qa-add (qa-note (+ x (/ w 2.0)) (/ h 2.0) 0.0) "Control Cabinet"))

(defun qa-align (ha / p e before after)
  (setq p (list 0.0 (* 10.0 ha) 0.0)
        e (entmakex (list '(0 . "TEXT") '(100 . "AcDbEntity") '(8 . "0") '(100 . "AcDbText")
                     (cons 10 p) '(40 . 2.5) '(1 . "AB") '(41 . 1.0) '(7 . "Standard") (cons 72 ha)
                     (cons 11 (list 15.0 (* 10.0 ha) 0.0)) '(100 . "AcDbText") '(73 . 0)))
        before (entget e) cadtr:reason nil)
  (cadtr:set e "Translated Control Cabinet" "1" "0" "1" "smart:2")
  (setq after (entget e))
  (qa-check (= "ALIGN" cadtr:reason) "no review for extreme Align/Fit")
  (qa-check (equal (assoc 10 before) (assoc 10 after) 1e-6) "changed starting point")
  (qa-check (>= (cdr (assoc 40 after)) (* 0.85 (cdr (assoc 40 before)))) "Align height floor")
  (qa-check (>= (cdr (assoc 41 after)) (* 0.85 (cdr (assoc 41 before)))) "Fit width floor"))
(setq qa-results (open (strcat (getvar "DWGPREFIX") "assertions.txt") "w") qa-repl (open (strcat (getvar "DWGPREFIX") "repl.txt") "w"))
(entmake '((0 . "LAYER") (100 . "AcDbSymbolTableRecord")
           (100 . "AcDbLayerTableRecord") (2 . "CADTR_REVIEW_1") (70 . 0)
           (62 . 7) (6 . "Continuous") (290 . 1)))
(setq qa-keep (qa-cell 0.0 55.0 10.0)
      qa-wrap (qa-cell 300000.0 20.0 10.0)
      qa-small (qa-cell 300100.0 7.0 4.0)
      qa-rot (qa-add (qa-note 120.0 5.0 (/ pi 2.0)) "Control Cabinet"))
(qa-box 200.0 20.0 10.0)
(setq qa-mt (qa-add (entmakex '((0 . "MTEXT") (100 . "AcDbEntity") (8 . "0")
          (100 . "AcDbMText") (10 210.0 5.0 0.0) (40 . 2.5) (41 . 0.0)
          (71 . 5) (7 . "Standard") (1 . "AB"))) "Control Cabinet"))
(qa-box 400.0 55.0 10.0)
(qa-add (qa-note 427.5 5.0 0.0) (strcat (chr 2) "7E41;" (chr 2) "9AD4;" (chr 2) "5B57;"))
; Four rotations are checked using independent WCS boxes. The Han alternative
; travels in the actual ASCII replacement stream, not through a direct call.
(qa-box 500.0 10.0 55.0)
(setq qa-up (qa-add (qa-note 505.0 27.5 (/ pi 2.0)) "Control Cabinet"))
(qa-box 600.0 10.0 20.0)
(setq qa-upmt (qa-add (entmakex '((0 . "MTEXT") (100 . "AcDbEntity") (8 . "0")
          (100 . "AcDbMText") (10 605.0 10.0 0.0) (40 . 2.5) (41 . 0.0)
          (71 . 5) (7 . "Standard") (11 0.0 1.0 0.0) (1 . "AB"))) "Control Cabinet"))
(qa-box 700.0 10.0 16.0)
(setq qa-down (qa-note 705.0 8.0 (* 1.5 pi)) qa-id (cdr (assoc 5 (entget qa-down)))
      qa-l (strcat (chr 2) "7535;" (chr 2) "538B;" (chr 2) "4E92;" (chr 2) "611F;" (chr 2) "5668;")
      qa-r (strcat (chr 2) "4FDD;" (chr 2) "62A4;" (chr 2) "88C5;" (chr 2) "7F6E;")
      qa-lines (strcat qa-l "\\P" qa-r))
(write-line (strcat qa-id cadtr:sep qa-l qa-r cadtr:sep "1" cadtr:sep "0" cadtr:sep
                    "1" cadtr:sep "smart:H" qa-lines cadtr:sep "AB") qa-repl)
(qa-box 800.0 7.0 4.0)
(setq qa-back (qa-add (qa-note 803.5 2.0 pi) "Control Cabinet"))
(close qa-repl)
(setq *cadtr-review-path* (strcat (getvar "DWGPREFIX") "review.log"))
(cadtr:replace (strcat (getvar "DWGPREFIX") "repl.txt") (strcat (getvar "DWGPREFIX") "replace.log"))
(qa-check (= 2.5 (cdr (assoc 40 (entget qa-up)))) "shrunk vertical note in spacious box")
(qa-check (equal '(505.0 27.5 0.0) (cdr (assoc 11 (entget qa-up))) 1e-6) "moved vertical anchor")
(qa-check (equal (/ pi 2.0) (cdr (assoc 50 (entget qa-up))) 1e-6) "lost upward rotation")
(qa-check (equal '(0.0 1.0 0.0) (cdr (assoc 11 (entget qa-upmt))) 1e-6) "rotated existing MTEXT")
(qa-check (= "Control\\PCabinet" (cadtr:mtext (entget qa-upmt))) "vertical MTEXT did not wrap")
(qa-check (equal pi (cdr (assoc 50 (entget qa-back))) 1e-6) "lost reversed rotation")
(qa-check (equal 2.125 (cdr (assoc 40 (entget qa-back))) 1e-6) "reversed size floor")
(setq qa-file (open (strcat (getvar "DWGPREFIX") "review.log") "r") qa-new nil)
(while (setq qa-row (read-line qa-file))
  (setq qa-cols (cadtr:split qa-row cadtr:sep))
  (if (and (= "MAP" (car qa-cols)) (= qa-id (cadr qa-cols)))
    (setq qa-new (entget (handent (caddr qa-cols))))))
(close qa-file)
(qa-check (and qa-new (not (entget qa-down))) "Han wrap did not report a new handle")
(qa-check (= (cadtr:decode qa-lines) (cadtr:mtext qa-new)) "Han break or glyphs changed")
(qa-check (equal '(0.0 -1.0 0.0) (cdr (assoc 11 qa-new)) 1e-6) "vertical Han wrap lost direction")
(qa-check (equal '(705.0 8.0 0.0) (cdr (assoc 10 qa-new)) 1e-6) "vertical Han wrap moved the anchor")
(qa-check (>= (cdr (assoc 40 qa-new)) 2.125) "Han wrap went below height floor")
(qa-check (= 2.5 (cdr (assoc 40 (entget qa-keep)))) "changed height in spacious cell")
(qa-check (not (entget qa-wrap)) "tall cell did not convert")
(qa-check (equal 2.125 (cdr (assoc 40 (entget qa-small))) 1e-6) "height floor")
(qa-check (equal 0.85 (cdr (assoc 41 (entget qa-small))) 1e-6) "width floor")
(qa-check (= "Control Cabinet" (cdr (assoc 1 (entget qa-small)))) "lost text")
(qa-check (equal (/ pi 2.0) (cdr (assoc 50 (entget qa-rot))) 1e-6) "rotation changed")
(qa-check (= "Control\\PCabinet" (cadtr:mtext (entget qa-mt))) "stale MTEXT box")
(qa-check (= 0 (cdr (assoc 290 (entget (tblobjname "LAYER" "CADTR_REVIEW_2"))))) "printing marker")
(entmakex '((0 . "TEXT") (8 . "CADTR_REVIEW_2") (10 0.0 100.0 0.0)
            (40 . 2.5) (1 . "Human edit")))
(qa-align 3)
(qa-align 5)
(qa-check (not (cadtr:get-text '((0 . "ATTRIB") (70 . 9) (1 . "Hidden key")) "ATTRIB")) "hidden attribute")
(qa-check (= 2 (cadtr:valign '((0 . "ATTRIB") (73 . 0) (74 . 2)))) "attribute vertical alignment")
(qa-check (and (cadtr:display-block "*T1") (cadtr:display-block "*D4") (not (cadtr:display-block "*U2"))) "display-only blocks")
; Inside a closed cell, translated text may cross wiring or a terminal
; without exceeding the four edges. Only newly introduced hits qualify.
(setq qa-repl (open (strcat (getvar "DWGPREFIX") "symbols.in") "w")
      qa-hits (open (strcat (getvar "DWGPREFIX") "hits.txt") "w")
      *cadtr-review-path* (strcat (getvar "DWGPREFIX") "symbols.rev")
      *cadtr-mark-review* nil)
(defun qa-hit (e) (write-line (cdr (assoc 5 (entget e))) qa-hits))
(qa-hit (qa-cell 1000.0 20.0 10.0))
(entmakex '((0 . "LINE") (8 . "0") (10 1013.0 3.5 0.0) (11 1015.0 6.5 0.0)))
(qa-hit (qa-cell 1100.0 55.0 10.0))
(entmakex '((0 . "CIRCLE") (8 . "0") (10 1135.5 5.0 0.0) (40 . 0.5)))
(qa-box 1200.0 10.0 55.0)
(qa-hit (qa-add (qa-note 1205.0 27.5 (/ pi 2.0)) "Control Cabinet"))
(entmakex '((0 . "LWPOLYLINE") (100 . "AcDbEntity") (8 . "0") (100 . "AcDbPolyline")
            (90 . 2) (70 . 0) (10 1203.0 33.0) (10 1207.0 36.0)))
; An existing leader, a surrounding circle, two empty corners and a
; non-printing segment each have a bounding box that overlaps the text.
(qa-cell 1300.0 55.0 10.0)
(entmakex '((0 . "LINE") (8 . "0") (10 1309.0 4.0 0.0) (11 1346.0 6.0 0.0)))
(qa-cell 1400.0 55.0 10.0)
(entmakex '((0 . "CIRCLE") (8 . "0") (10 1427.5 5.0 0.0) (40 . 22.0)))
(qa-cell 1500.0 55.0 10.0)
(entmakex '((0 . "CIRCLE") (8 . "0") (10 1541.2 7.95 0.0) (40 . 2.0)))
(qa-cell 1600.0 55.0 10.0)
(entmakex '((0 . "LINE") (8 . "0") (10 1639.2 8.0 0.0) (11 1643.5 5.0 0.0)))
(qa-cell 1700.0 55.0 10.0)
(entmakex '((0 . "LINE") (8 . "CADTR_REVIEW_2") (10 1734.0 3.5 0.0) (11 1736.0 6.5 0.0)))
(close qa-repl) (close qa-hits)
(cadtr:replace (strcat (getvar "DWGPREFIX") "symbols.in") (strcat (getvar "DWGPREFIX") "symbols.log"))
(write-line "PASS" qa-results)
(close qa-results)
(princ)
`
