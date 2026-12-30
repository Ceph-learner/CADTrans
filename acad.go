package main

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

//go:embed cadtr.lsp
var lispSrc []byte

// Entity 一个文字实体
type Entity struct {
	Type, Handle, Owner, Layer, Text string
}

type ExtractResult struct {
	Enc, AcadVer string
	Ents         []Entity
	Stats        map[string]int
	Tables       map[string]string
	Protected    map[string]string
	Skipped      []ReviewSpot
}

var dwgVers = map[string]string{"AC1015": "2000", "AC1018": "2004", "AC1021": "2007", "AC1024": "2010", "AC1027": "2013", "AC1032": "2018"}

func dwgVersion(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b := make([]byte, 6)
	if _, err := io.ReadFull(f, b); err != nil {
		return ""
	}
	if v, ok := dwgVers[string(b)]; ok {
		return v
	}
	if strings.HasPrefix(string(b), "AC10") {
		return "2018" // 更新的格式：SAVEAS 最高可选 2018
	}
	return ""
}

// saveFormat 决定 SAVEAS 的格式参数，并按 AutoCAD 版本封顶
func saveFormat(src, acad string) string {
	v := getSettings().OutVersion
	if v == "" || v == "same" {
		v = dwgVersion(src)
		if v == "" {
			v = "2004"
		}
	}
	y := acadYear(acad)
	maxv := "2018"
	switch {
	case y == 0 || y >= 2018:
	case y >= 2013:
		maxv = "2013"
	case y >= 2010:
		maxv = "2010"
	case y >= 2007:
		maxv = "2007"
	default:
		maxv = "2004"
	}
	vi, err1 := strconv.Atoi(v)
	mi, err2 := strconv.Atoi(maxv)
	if err1 != nil {
		return maxv
	}
	if err2 == nil && vi > mi {
		v = maxv
	}
	return v
}

func fwd(p string) string { return strings.ReplaceAll(p, `\`, "/") }

// Run against an isolated Core Console profile. Never change SECURELOAD,
// TRUSTEDPATHS or the user's interactive AutoCAD preferences. User paths
// travel as Unicode arguments, never as commands in a generated script.
func runAcad(ctx context.Context, dwg, dir, tag string, body []string) error {
	return runAcadIO(ctx, dwg, dir, tag, body, "")
}

func runAcadIO(ctx context.Context, dwg, dir, tag string, body []string, tableIO string) error {
	if _, err := os.Stat(dwg); err != nil {
		return fmt.Errorf("找不到源 DWG 文件: %w", err)
	}
	acad := acadPath()
	if acad == "" {
		return fmt.Errorf("没找到 accoreconsole.exe，请在「设置」里指定 AutoCAD 安装目录下的 accoreconsole.exe")
	}
	lsp := filepath.Join(dir, "cadtr.lsp")
	if err := os.WriteFile(lsp, lispSrc, 0644); err != nil {
		return err
	}
	lines := []string{
		`(setvar "CMDECHO" 0)`,
		`(setq cadtr:dir (getvar "DWGPREFIX"))`,
		`(load (strcat cadtr:dir "cadtr.lsp"))`,
	}
	lines = append(lines, body...)
	lines = append(lines, "_.QUIT", "_Y", "")
	scr := filepath.Join(dir, tag+".scr")
	if err := os.WriteFile(scr, []byte(strings.Join(lines, "\r\n")), 0644); err != nil {
		return err
	}
	to := time.Duration(getSettings().TimeoutMin) * time.Minute
	if to <= 0 {
		to = 30 * time.Minute
	}
	c, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	profile := filepath.Join(dataDir, "cad-profile", fmt.Sprintf("v%d", acadYear(acad)))
	if err := os.MkdirAll(profile, 0700); err != nil {
		return err
	}
	// Sharing the private profile avoids copying 20+ MB per input DWG. A
	// separate app/MCP process must wait for the profile's prior user.
	for {
		unlock, e := exclusiveLock(filepath.Join(profile, "console.lock"))
		if e == nil {
			defer unlock()
			break
		}
		if !sleepCtx(c, 200*time.Millisecond) {
			return fmt.Errorf("等待 AutoCAD 空闲超时或已取消：%w", c.Err())
		}
	}
	cmd := exec.CommandContext(c, acad, "/i", dwg, "/s", scr, "/isolate", "CADTransCore_v1", profile)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CADTRANS_TABLE_IO="+tableIO)
	cmd.WaitDelay = 5 * time.Second
	hideWindow(cmd)
	var out consoleTail
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	_ = os.WriteFile(filepath.Join(dir, tag+"_acad.log"), []byte(decodeConsole(out)), 0600)
	if err != nil && cmd.ProcessState == nil {
		return fmt.Errorf("无法启动 AutoCAD：%w", err)
	}
	if c.Err() == context.DeadlineExceeded {
		return fmt.Errorf("AutoCAD 超时（%v），日志见 %s_acad.log", to, tag)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	_ = err // accoreconsole 退出码不可靠，以结果文件为准
	return nil
}

type consoleTail []byte

func (b *consoleTail) Write(p []byte) (int, error) {
	const maxBytes = 512 * 1024
	n := len(p)
	if n >= maxBytes {
		*b = append((*b)[:0], p[n-maxBytes:]...)
	} else {
		if extra := len(*b) + n - maxBytes; extra > 0 {
			*b = (*b)[:copy(*b, (*b)[extra:])]
		}
		*b = append(*b, p...)
	}
	return n, nil
}

// accoreconsole 的 stdout 通常是 UTF-16LE
func decodeConsole(b []byte) string {
	hasBOM := len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE
	if hasBOM {
		b = b[2:]
	}
	oddNulls := 0
	for i := 1; i < len(b); i += 2 {
		if b[i] == 0 {
			oddNulls++
		}
	}
	if len(b) >= 2 && len(b)%2 == 0 && (hasBOM || oddNulls*4 > len(b)) {
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
		}
		return string(utf16.Decode(u))
	}
	return string(b)
}

func codepageEnc(cp int) encoding.Encoding {
	switch cp {
	case 950:
		return traditionalchinese.Big5
	case 932:
		return japanese.ShiftJIS
	case 949:
		return korean.EUCKR
	case 1252:
		return charmap.Windows1252
	case 1251:
		return charmap.Windows1251
	}
	return simplifiedchinese.GB18030
}

var uEsc = regexp.MustCompile(`\\[Uu]\+([0-9A-Fa-f]{4})`)

func unescapeU(s string) string {
	if !strings.Contains(s, `+`) {
		return s
	}
	return uEsc.ReplaceAllStringFunc(s, func(m string) string {
		n, _ := strconv.ParseUint(m[3:], 16, 32)
		return string(rune(n))
	})
}

func parseExtract(path string) (*ExtractResult, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("AutoCAD 没有生成提取结果（%v）", err)
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	r := &ExtractResult{Stats: map[string]int{}, Tables: map[string]string{}, Protected: map[string]string{}}
	if !bytes.Contains(raw[:min(len(raw), 64)], []byte("utf8")) {
		if d, err := codepageEnc(getSettings().Codepage).NewDecoder().Bytes(raw); err == nil {
			raw = d
		}
		r.Enc = "ansi"
	} else {
		r.Enc = "utf8"
	}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	seen := map[string]bool{}
	end := false
	for sc.Scan() {
		f := strings.Split(strings.TrimRight(sc.Text(), "\r"), "\x01")
		if end && f[0] != "" {
			return r, fmt.Errorf("提取结果在结束行后仍有数据")
		}
		switch {
		case f[0] == "#TABLE" && len(f) >= 5:
			r.Tables[strings.ToUpper(f[1])] = strings.Join(f[5:], "×")
		case f[0] == "#END":
			end = true
		case f[0] == "#ACADVER" && len(f) > 1:
			r.AcadVer = f[1]
		case f[0] == "#STAT" && len(f) > 2:
			r.Stats[f[1]], _ = strconv.Atoi(f[2])
		case len(f) >= 5 && !strings.HasPrefix(f[0], "#"):
			h := strings.ToUpper(f[1])
			if seen[h] {
				continue
			}
			seen[h] = true
			r.Ents = append(r.Ents, Entity{f[0], h, f[2], f[3], unescapeU(strings.Join(f[4:], "\x01"))})
		}
	}
	if err := sc.Err(); err != nil {
		return r, err
	}
	if !end {
		return r, fmt.Errorf("提取结果不完整（AutoCAD 中途出错），请看工作目录里的 *_acad.log")
	}
	if len(r.Tables) > 0 {
		if err := readCells(path+".cells", r); err != nil {
			return r, err
		}
	}
	return r, nil
}

// encodeRepl 非 ASCII 字符 → <chr2>XXXX; ，让 repl.txt 成为纯 ASCII
func encodeRepl(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == 1 || r == 2 || r == '\r' || r == '\n':
			b.WriteByte(' ')
		case r < 128:
			b.WriteRune(r)
		case r > 0xFFFF:
			b.WriteByte('?')
		default:
			fmt.Fprintf(&b, "\x02%04X;", r)
		}
	}
	return b.String()
}

type ReplResult struct {
	Total, OK, Fail, Swept int
	Mode                   string
	Fails                  []string
}

func parseReplLog(path string) (*ReplResult, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("回写没有完成（%v）", err)
	}
	r := &ReplResult{}
	got := false
	for _, ln := range strings.Split(string(b), "\n") {
		f := strings.Split(strings.TrimSpace(ln), "\x01")
		if f[0] == "FAIL" && len(f) > 1 {
			r.Fails = append(r.Fails, f[1])
		}
		if f[0] == "RESULT" && len(f) >= 5 {
			total, e1 := strconv.Atoi(f[1])
			ok, e2 := strconv.Atoi(f[2])
			fail, e3 := strconv.Atoi(f[3])
			if got || e1 != nil || e2 != nil || e3 != nil || ok < 0 || fail < 0 || total != ok+fail {
				return r, fmt.Errorf("回写数量不一致，未发布图纸")
			}
			r.Total, r.OK, r.Fail = total, ok, fail
			r.Mode = f[4]
			if len(f) >= 6 {
				r.Swept, _ = strconv.Atoi(f[5])
			}
			got = true
		}
	}
	if !got {
		return r, fmt.Errorf("回写日志不完整，请看 *_acad.log")
	}
	return r, nil
}
