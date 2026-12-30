package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const tableComponent = "CADTrans.Tables.dll"

// Supplied by installer/build.ps1. A component copied next to another release
// cannot silently override its native table editor.
var tableBuildHash string
var embeddedTables = map[int]string{}

// AutoCAD release families have different managed runtimes. Use the API
// targeting the first release in each family. The 2024 package also has a
// native component compiled and exercised directly against AutoCAD 2024.
func tableSDK(year int) int {
	switch {
	case year == 2018:
		return 22
	case year == 2019 || year == 2020:
		return 23
	case year >= 2021 && year <= 2024:
		return 24
	case year == 2025 || year == 2026:
		return 25
	case year == 2027:
		return 26
	default:
		return 0
	}
}

func loadTableComponent(dir string) bool {
	year := acadYear(acadPath())
	dst := filepath.Join(dir, tableComponent)
	if raw := embeddedTables[tableSDK(year)]; raw != "" && year != 2024 {
		dll, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || len(dll) < 2 || string(dll[:2]) != "MZ" {
			return false
		}
		return atomicFile(dst, dll) == nil
	}
	if year != 0 && tableSDK(year) == 0 {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	src := filepath.Join(filepath.Dir(exe), tableComponent)
	if !fileExists(src) {
		return false
	}
	if copyFile(src, dst) != nil {
		return false
	}
	if tableBuildHash != "" {
		got, e := hashFile(dst)
		if e != nil || !strings.EqualFold(got, tableBuildHash) {
			_ = os.Remove(dst)
			return false
		}
	}
	return true
}

func cadFile(name string) string {
	return `(strcat cadtr:dir "` + filepath.Base(name) + `")`
}

func tableCommand(verb string) string {
	return `(progn (command "_.NETLOAD" ` + cadFile(tableComponent) + `) (command "CADTRCELL` + verb + `"))`
}

func saveDrawing(format, out string) string {
	return `(command "_.SAVEAS" "` + format + `" ` + cadFile(out) + `)`
}

func extractDrawing(ctx context.Context, src, dir, tag, ext string) (*ExtractResult, error) {
	if err := clearIntermediates(ext, ext+".cells"); err != nil {
		return nil, err
	}
	body := []string{"(cadtr:extract " + cadFile(ext) + ")"}
	if loadTableComponent(dir) {
		defer os.Remove(filepath.Join(dir, tableComponent))
		body = append(body, `(if (assoc "ACAD_TABLE" cadtr:stat) `+tableCommand("READ")+")")
	}
	if err := runAcadIO(ctx, src, dir, tag, body, ext); err != nil {
		return nil, err
	}
	return parseExtract(ext)
}

func encodeCell(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
func decodeCell(s string) (string, error) {
	d, err := base64.StdEncoding.DecodeString(s)
	if err != nil || !utf8.Valid(d) {
		return "", fmt.Errorf("表格内容编码不完整")
	}
	return string(d), nil
}

// The bridge uses unpadded, one-based row/column indexes. Never let an
// incomplete key reach a map lookup or a log formatter as a cell address.
func cellAddress(key string) (string, int, int, bool) {
	f := strings.Split(key, ":")
	if len(f) != 4 || f[0] != "T" {
		return "", 0, 0, false
	}
	h, he := strconv.ParseUint(f[1], 16, 64)
	r, re := strconv.ParseUint(f[2], 10, 31)
	c, ce := strconv.ParseUint(f[3], 10, 31)
	if he != nil || re != nil || ce != nil || h == 0 || r == 0 || c == 0 ||
		f[2][0] == '0' || f[3][0] == '0' {
		return "", 0, 0, false
	}
	return f[1], int(r), int(c), true
}

func readCells(path string, r *ExtractResult) error {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		keys := make([]string, 0, len(r.Tables))
		for h := range r.Tables {
			keys = append(keys, h)
		}
		sort.Strings(keys)
		for _, h := range keys {
			r.Skipped = append(r.Skipped, ReviewSpot{Old: h, Target: h, Reason: "TABLE_UNAVAILABLE"})
		}
		r.Stats["TABLE_PENDING"] = len(keys)
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 65536), 16<<20)
	end := false
	seen := map[string]bool{}
	for sc.Scan() {
		line := strings.Split(sc.Text(), "\t")
		if end || len(line) < 2 {
			return fmt.Errorf("表格提取结果不完整")
		}
		key := line[1]
		if line[0] == "END" {
			n, e := strconv.Atoi(key)
			if len(line) != 2 || e != nil || n != len(r.Tables) {
				return fmt.Errorf("原生表格提取数有变化，应为 %d 张，实际为 %s 张。请保留原图并检查 CAD 日志", len(r.Tables), key)
			}
			end = true
			continue
		}
		handle, row, col, valid := cellAddress(key)
		if !valid || seen[key] {
			return fmt.Errorf("无效或重复单元格 %s", key)
		}
		dims, ok := r.Tables[handle]
		if !ok {
			return fmt.Errorf("原生表格句柄无效 %s", key)
		}
		if nr, nc, has := strings.Cut(dims, "×"); has {
			m, _ := strconv.Atoi(nr)
			n, _ := strconv.Atoi(nc)
			if (m > 0 && row > m) || (n > 0 && col > n) {
				return fmt.Errorf("单元格 %s 超出原表范围", key)
			}
		}
		seen[key] = true
		switch {
		case line[0] == "CELL" && len(line) == 6:
			owner, e1 := decodeCell(line[2])
			layer, e2 := decodeCell(line[3])
			raw, e3 := decodeCell(line[4])
			if e1 != nil || e2 != nil || e3 != nil {
				return fmt.Errorf("表格 %s 读取失败", key)
			}
			r.Ents = append(r.Ents, Entity{"ACAD_TABLE", key, owner, layer, raw})
			r.Stats["TABLE_TEXT"]++
		case line[0] == "SKIP" && len(line) == 4:
			reason := line[2]
			if _, err := decodeCell(line[3]); err != nil || reason == "" {
				return fmt.Errorf("表格 %s 保护记录不完整", key)
			}
			r.Stats["TABLE_"+reason]++
			if reason == "CELL" {
				return fmt.Errorf("单元格 %s 读取失败", key)
			}
			r.Protected[key] = strings.Join(line[2:], "/")
			switch reason {
			case "VALUE", "FORMULA", "FIELD", "BLOCK":
			default:
				r.Skipped = append(r.Skipped, ReviewSpot{Old: key, Target: key, Reason: "TABLE_" + reason})
			}
		default:
			return fmt.Errorf("原生表格记录格式错误 %s", key)
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if !end {
		return fmt.Errorf("原生表格读取中断，未写入图纸")
	}
	return nil
}

func readCellWrites(path string, expected map[string]bool, check *SchemeCheck) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("原生表格未写入：%w", err)
	}
	tables := make(map[string]bool)
	for key := range expected {
		h, _, _, valid := cellAddress(key)
		if !valid {
			return fmt.Errorf("无效的单元格地址 %s", key)
		}
		tables[h] = true
	}
	reviewed := make(map[string]bool)
	done := map[string]bool{}
	resized := map[string]bool{}
	rows := map[string]bool{}
	ended := false
	for _, ln := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		f := strings.Split(strings.TrimSuffix(ln, "\r"), "\t")
		if ended {
			return fmt.Errorf("表格回写记录格式错误")
		}
		if f[0] == "END" && len(f) == 1 {
			ended = true
			continue
		}
		if len(f) < 2 {
			return fmt.Errorf("表格回写记录缺少句柄")
		}
		key := f[1]
		switch f[0] {
		case "OK":
			if len(f) != 2 || !expected[key] || done[key] {
				return fmt.Errorf("原生表格回写记录不一致 %s", key)
			}
			done[key] = true
			check.Replaced++
		case "FAIL":
			return fmt.Errorf("单元格 %s 未写入，原图已保留。请检查单元格类型及表格是否锁定", key)
		case "SIZE":
			if len(f) != 2 || !tables[key] || resized[key] {
				return fmt.Errorf("表格尺寸记录与原表不符")
			}
			resized[key] = true
		case "ROW":
			if len(f) != 4 || !done[key] || reviewed[key] {
				return fmt.Errorf("表格行高记录不完整")
			}
			h, _, _, _ := cellAddress(key)
			if !resized[h] {
				return fmt.Errorf("表格行高记录与原表不符")
			}
			reviewed[key], rows[h] = true, true
			check.Reviews = append(check.Reviews, ReviewSpot{Old: key, Target: key, Original: f[2], Height: f[3], Reason: "TABLE_SIZE"})
		default:
			return fmt.Errorf("未知表格回写记录")
		}
	}
	for key := range resized {
		if !rows[key] {
			check.Reviews = append(check.Reviews, ReviewSpot{Old: key, Target: key, Reason: "TABLE_SIZE"})
		}
	}
	if !ended || len(expected) != len(done) {
		return fmt.Errorf("应回写 %d 个单元格，实际确认 %d 个", len(expected), len(done))
	}
	return nil
}
