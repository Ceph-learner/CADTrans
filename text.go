package main

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func hasCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func isWide(r rune) bool {
	return unicode.Is(unicode.Han, r) || (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF00 && r <= 0xFFEF)
}

// dispWidth 显示宽度：汉字/全角 2，其余 1
func dispWidth(s string) int {
	n := 0
	for _, r := range s {
		if isWide(r) {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// cadVisualWidth 精确估算 AutoCAD SHX/TTF 字体在图纸上的真实几何物理宽度
// （在 CAD 工程字体中，大写英文字母实际宽度约为汉字的 0.68~0.80 倍，而非 0.5 倍）
func cadVisualWidth(s string) float64 {
	var w float64
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Mn, r):
			// 组合附加符号（泰文上下元音、分离写法的越南语声调）不占宽度
		case isWide(r):
			w += 2.0
		case r == 'M' || r == 'W' || r == '@' || r == '%':
			w += 1.60
		case r == 'I' || r == 'J' || r == '1' || r == 'l' || r == 'i' || r == 't' || r == 'f' || r == 'r' || r == '.' || r == ',' || r == ':' || r == ';' || r == '-' || r == '/' || r == '(' || r == ')' || r == '[' || r == ']' || r == '\'' || r == '|':
			w += 0.75
		case r >= 'A' && r <= 'Z':
			w += 1.35
		case r == 'm' || r == 'w':
			w += 1.35
		case r >= '0' && r <= '9':
			w += 1.10
		case r == ' ':
			w += 0.65
		default:
			w += 1.05
		}
	}
	return w
}

// ---------------- 格式码保护 ----------------
// MTEXT 格式码、%%c 之类特殊符号、标注的 <> 都换成 ⟦n⟧，AI 只看到纯文字

var codeRe = regexp.MustCompile(`\\[ACcFfHhQTWp][^;\\{}]*;|\\S[^;]*;|\\[PNXLlOoKk~]|\\\\|\\[{}]|[{}]|%%[cdpCDP%]|%%\d{3}|<>|\^[IJM]|\t`)

type Masked struct {
	Pre, Core, Suf string
	Toks           []string
}

func mask(raw string) Masked {
	locs := maskedCodePositions(raw)
	// 合并相邻格式码
	var segs [][2]int
	for _, l := range locs {
		if n := len(segs); n > 0 && segs[n-1][1] == l[0] {
			segs[n-1][1] = l[1]
		} else {
			segs = append(segs, [2]int{l[0], l[1]})
		}
	}
	m := Masked{}
	start, end := 0, len(raw)
	if len(segs) > 0 && segs[0][0] == 0 {
		m.Pre = raw[:segs[0][1]]
		start = segs[0][1]
		segs = segs[1:]
	}
	if n := len(segs); n > 0 && segs[n-1][1] == len(raw) {
		m.Suf = raw[segs[n-1][0]:]
		end = segs[n-1][0]
		segs = segs[:n-1]
	}
	var b strings.Builder
	p := start
	for _, s := range segs {
		b.WriteString(raw[p:s[0]])
		fmt.Fprintf(&b, "⟦%d⟧", len(m.Toks))
		m.Toks = append(m.Toks, raw[s[0]:s[1]])
		p = s[1]
	}
	if p < end {
		b.WriteString(raw[p:end])
	}
	// 首尾空白放到前后缀，不让 AI 处理
	core := b.String()
	t := strings.TrimLeft(core, " \t\u3000")
	m.Pre += core[:len(core)-len(t)]
	core = t
	t = strings.TrimRight(core, " \t\u3000")
	m.Suf = core[len(t):] + m.Suf
	m.Core = t
	return m
}

var phRe = regexp.MustCompile(`⟦(\d+)⟧`)

// 字符串里带括号的数字通常是回路号、图号或序号。只在本条原文确实含有
// 该编号的格式码，译文缺少它且只有一种明确补法时，才尝试修复变形占位符。
var phLooseRe = regexp.MustCompile(`([?\[<{(［【（])\s*([0-9]{1,4})\s*([?\]>})］】）])`)
var phPairs = map[string]string{"?": "?", "[": "]", "<": ">", "{": "}", "(": ")", "［": "］", "【": "】", "（": "）"}

func normalizePh(m Masked, tr string) string {
	if len(m.Toks) == 0 || !strings.ContainsAny(tr, "?[<{(［【（") {
		return tr
	}
	missing := make(map[string]bool, len(m.Toks))
	for i := range m.Toks {
		missing[strconv.Itoa(i)] = true
	}
	for _, p := range phRe.FindAllStringSubmatch(tr, -1) {
		delete(missing, p[1])
	}
	if len(missing) == 0 {
		return tr
	}
	for _, p := range phLooseRe.FindAllStringSubmatch(fullToHalf(m.Core), -1) {
		if phPairs[p[1]] == p[3] {
			delete(missing, p[2])
		}
	}
	count := make(map[string]int)
	for _, p := range phLooseRe.FindAllStringSubmatch(tr, -1) {
		if missing[p[2]] && phPairs[p[1]] == p[3] {
			count[p[2]]++
		}
	}
	return phLooseRe.ReplaceAllStringFunc(tr, func(t string) string {
		p := phLooseRe.FindStringSubmatch(t)
		if count[p[2]] == 1 && phPairs[p[1]] == p[3] {
			return "⟦" + p[2] + "⟧"
		}
		return t
	})
}

// stripEchoedPrefix 去掉 AI 复述回来的格式码前缀。
// 提示词只让 AI 翻译纯文字（格式码已被掩码成 ⟦n⟧），但实测云端/本地模型常把
// 原文的 {\fSimHei|b0|i0|c134|p2; 之类前缀原样带回，与 unmask 补回的 m.Pre 叠加成
// "{\f...;{\f...;"，成品图里就成了重复怪码。这里剥掉与 Pre 完全重复的开头。
func stripEchoedPrefix(pre, tr string) string {
	if pre == "" || tr == "" {
		return tr
	}
	// 逐段尝试：整个 Pre、以及 Pre 内以 ; 或 } 结尾的各片段
	cands := []string{pre}
	if i := strings.LastIndex(strings.TrimSuffix(strings.TrimSuffix(pre, "}"), "{"), ";"); i > 0 {
		cands = append(cands, strings.TrimSuffix(strings.TrimSuffix(pre, "}"), "{")[:i+1])
	}
	for _, c := range cands {
		c = strings.TrimSpace(c)
		if c != "" && strings.HasPrefix(strings.TrimSpace(tr), c) {
			return strings.TrimPrefix(strings.TrimSpace(tr), c)
		}
	}
	// 兜底：开头是「{ + 格式码;」这类结构但整体不属于 Pre 时，仅剥离重复的格式码段
	if i := strings.Index(strings.TrimSpace(tr), ";"); i > 0 {
		head := strings.TrimSpace(tr)[:i+1]
		if strings.HasPrefix(head, "\\f") || strings.HasPrefix(head, "\\F") || strings.HasPrefix(head, "\\C") ||
			strings.HasPrefix(head, "\\H") || strings.HasPrefix(head, "\\W") || strings.HasPrefix(head, "\\A") {
			if strings.Contains(pre, head) {
				return strings.TrimPrefix(strings.TrimSpace(tr), head)
			}
		}
	}
	return tr
}

// repairMojibake 修复 AI 译文里的「GBK/ANSI 双字节被当作 UTF-8 解码」造成的替换字符。
//
// 典型症状：源文纯 ASCII 的 "X2" 被译成 "��2"，"1500*500" -> "1500 �� 500"，
// 中文引号 "“标识”" -> "��identification��"。根因是中文 AI 把 ×/“/”/— 等
// GBK A1 行符号按 GBK 双字节写出、却被按 UTF-8 解码，每个字节退化成一个 U+FFFD。
//
// 注意：走到这里时原始字节已经丢失（U+FFFD 是 AI 直接输出的字符，不是本程序
// 解码失败产生），因此**无法**用 GB18030 无损回解——强行回解只会得到全角空格
// 一类的错误结果。只能按「连续替换字符长度 + 左右相邻字符」做启发式还原。
// 治本手段是在 system prompt 里禁止 AI 输出非 ASCII 符号（见 ai.go sysPrompt）。
func repairMojibake(s string) string {
	if !strings.ContainsRune(s, 0xFFFD) {
		return s
	}
	var b strings.Builder
	i := 0
	n := len([]rune(s))
	rs := []rune(s)
	for i = 0; i < n; i++ {
		if rs[i] != 0xFFFD {
			b.WriteRune(rs[i])
			continue
		}
		j := i
		for j < n && rs[j] == 0xFFFD {
			j++
		}
		run := j - i
		prev, next := rune(0), rune(0)
		if i > 0 {
			prev = rs[i-1]
		}
		if j < n {
			next = rs[j]
		}
		b.WriteString(mojibakeReplacement(run, prev, next))
		i = j - 1
	}
	return b.String()
}

// mojibakeReplacement 依据「连续替换字符长度 + 左右相邻字符」选择最可能的本义。
// GBK 单符号均为 2 字节 → 2 个 U+FFFD；三个 U+FFFD 多为 GBK 引号串或 3 字节符号。
func mojibakeReplacement(run int, prev, next rune) string {
	// 紧邻数字或单位时，最常是尺寸乘号 ×
	isDim := func(r rune) bool {
		return (r >= '0' && r <= '9') || r == ' ' || r == 'm' || r == 'M' || r == 'k' || r == 'K' ||
			r == 'V' || r == 'v' || r == 'A' || r == 'W' || r == 'w' || r == 'L' || r == 'x'
	}
	switch {
	case run >= 4:
		// 「��identification��」这类：两侧成对引号被压成连续替换字符
		return "\u201c\u201d"
	case run == 3:
		return "\u2014" // 破折号
	case run == 2:
		if isDim(prev) && isDim(next) {
			return "\u00d7" // × 乘号
		}
		if next == ' ' || next == 0 {
			return "\u201d" // 收尾引号
		}
		if prev == ' ' || prev == 0 || prev == '(' || prev == '[' || prev == '-' {
			return "\u201c" // 起始引号
		}
		return "\u00d7"
	default:
		// 单个替换字符：外部 AI 常把范围连接符写坏成单个 U+FFFD（实测：源文 "5#--7#" 被
		// 译成 "Areas 5\ufffdC7"、"1#--4#" 被译成 "Areas 1\ufffdC4"）。夹在 ASCII 字母/数字
		// 之间时按范围连接符修复为 "-"（ASCII 安全，shx 字体可正常显示）。
		if isASCIIAlnum(prev) && isASCIIAlnum(next) {
			return "-"
		}
		// 形如 "5\ufffd7"（两侧都是数字）同样是范围连接符，上面已覆盖；
		// 其余场景无法判断，保留原样等待人工校对。
		return "\ufffd"
	}
}

var translationWhitespace = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ")

func translationCore(m Masked, tr string) string {
	tr = translationWhitespace.Replace(tr)
	tr = stripEchoedPrefix(m.Pre, tr)
	return normalizePh(m, repairMojibake(tr))
}

// unmask 还原格式码。缺失、重复、越界或乱序的占位符留待校对，
// 不删除原有编号，也不清除包裹整行文字的 MTEXT 样式。
func unmask(m Masked, tr string) (string, bool) {
	return expandCore(m, translationCore(m, tr))
}

func expandCore(m Masked, core string) (string, bool) {
	n := 0
	ok := true
	out := phRe.ReplaceAllStringFunc(core, func(s string) string {
		i, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(s, "⟦"), "⟧"))
		if err != nil || i != n || i >= len(m.Toks) {
			ok = false
			return s
		}
		n++
		return m.Toks[i]
	})
	return m.Pre + out + m.Suf, ok && n == len(m.Toks)
}

func stripPH(s string) string { return phRe.ReplaceAllString(s, " ") }

var (
	wordRe = regexp.MustCompile(`[A-Za-z]+`)
	digRe  = regexp.MustCompile(`\d`)
)

// needsTrans 这条文字要不要翻
func needsTrans(core, dir string) bool {
	t := stripPH(core)
	if dir == "zh2en" {
		return hasCJK(t)
	}
	if hasCJK(t) {
		return false
	}
	ws := wordRe.FindAllString(t, -1)
	long := false
	for _, w := range ws {
		if len(w) >= 3 {
			long = true
		}
	}
	if !long {
		return false
	}
	// 单个无空格且带数字的串视为编号/位号（QF1、AC380V、XT1-5）
	if !strings.ContainsAny(strings.TrimSpace(t), " ") && digRe.MatchString(t) {
		return false
	}
	return true
}

// fullToHalf 全角标点/字母 → 半角（中译英时对不含汉字的串直接处理）
func fullToHalf(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == 0x3000:
			b.WriteRune(' ')
		case r >= 0xFF01 && r <= 0xFF5E:
			b.WriteRune(r - 0xFEE0)
		case r == '、':
			b.WriteRune(',')
		case r == '。':
			b.WriteRune('.')
		case r == '“' || r == '”':
			b.WriteRune('"')
		case r == '‘' || r == '’':
			b.WriteRune('\'')
		case r == '—':
			b.WriteRune('-')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func hasFull(s string) bool {
	for _, r := range s {
		if (r >= 0xFF01 && r <= 0xFF5E) || strings.ContainsRune("、。“”‘’—\u3000", r) {
			return true
		}
	}
	return false
}

func normKey(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// ---------------- 对照表 / 记忆库 ----------------

type Glossary struct {
	ZhEn, EnZh map[string]string
	Terms      []Term // 用于给 AI 提示，按长度降序
}
type Term struct{ Zh, En string }

func newGlossary() *Glossary { return &Glossary{ZhEn: map[string]string{}, EnZh: map[string]string{}} }

func (g *Glossary) add(zh, en string, hint bool) {
	zh, en = strings.TrimSpace(zh), strings.TrimSpace(en)
	if zh == "" || en == "" || !hasCJK(zh) || hasCJK(en) {
		return
	}
	kz, ke := normKey(zh), normKey(en)
	if _, ok := g.ZhEn[kz]; !ok {
		g.ZhEn[kz] = en
		if hint && utf8.RuneCountInString(zh) <= 30 {
			g.Terms = append(g.Terms, Term{zh, en})
		}
	}
	if _, ok := g.EnZh[ke]; !ok {
		g.EnZh[ke] = zh
	}
}

func (g *Glossary) lookup(core, dir string) (string, bool) {
	if g == nil {
		return "", false
	}
	k := normKey(core)
	if dir == "zh2en" {
		if v, ok := g.ZhEn[k]; ok {
			return v, true
		}
		// 兼容 CAD 图签/目录中汉字带对齐空格的情况（如 "日  期" -> "日期", "端 子 排 接 线 图" -> "端子排接线图"）
		compact := core
		for i := 0; i < 4; i++ {
			compact = cjkSpaceRe.ReplaceAllString(compact, "$1$2")
		}
		kCompact := normKey(compact)
		if kCompact != k {
			if v, ok := g.ZhEn[kCompact]; ok {
				return v, true
			}
		}
		return "", false
	}
	v, ok := g.EnZh[k]
	return v, ok
}

var (
	zhNumMap = map[string]string{
		"一": "1", "二": "2", "三": "3", "四": "4", "五": "5",
		"六": "6", "七": "7", "八": "8", "九": "9", "十": "10",
		"十一": "11", "十二": "12", "十三": "13", "十四": "14", "十五": "15",
		"十六": "16", "十七": "17", "十八": "18", "十九": "19", "二十": "20",
	}
	rePageOfTotal  = regexp.MustCompile(`^第\s*([0-9一二三四五六七八九十]+)\s*[页张]\s*[/,，]?\s*共\s*([0-9一二三四五六七八九十]+)\s*[页张]$`)
	rePageN        = regexp.MustCompile(`^第\s*([0-9一二三四五六七八九十]+)\s*页$`)
	reTotalPageN   = regexp.MustCompile(`^共\s*([0-9一二三四五六七八九十]+)\s*页$`)
	reSheetN       = regexp.MustCompile(`^第\s*([0-9一二三四五六七八九十]+)\s*张$`)
	reTotalSheetN  = regexp.MustCompile(`^共\s*([0-9一二三四五六七八九十]+)\s*张$`)
	reSubVolN      = regexp.MustCompile(`^第\s*([0-9一二三四五六七八九十]+)\s*分\s*册(.*)$`)
	reVolN         = regexp.MustCompile(`^第\s*([0-9一二三四五六七八九十]+)\s*[册卷](.*)$`)
	reTotalVolN    = regexp.MustCompile(`^共\s*([0-9一二三四五六七八九十]+)\s*[册卷]$`)
	rePartN        = regexp.MustCompile(`^第\s*([0-9一二三四五六七八九十]+)\s*部\s*分(.*)$`)
	reChapterN     = regexp.MustCompile(`^第\s*([0-9一二三四五六七八九十]+)\s*[章节](.*)$`)
	reFullDate     = regexp.MustCompile(`^(\d{4})\s*年\s*(\d{1,2})\s*月\s*(\d{1,2})\s*日$`)
	reYearMonth    = regexp.MustCompile(`^(\d{4})\s*年\s*(\d{1,2})\s*月$`)
	reMonthDay     = regexp.MustCompile(`^(\d{1,2})\s*月\s*(\d{1,2})\s*日$`)
	cjkSubPhraseRe = regexp.MustCompile(`[\p{Han}]+(?:\s*[0-9一二三四五六七八九十]+\s*[\p{Han}]+|\s+[\p{Han}]+)*`)
)

func toArabicNum(s string) string {
	s = strings.TrimSpace(s)
	if v, ok := zhNumMap[s]; ok {
		return v
	}
	return s
}

var builtInTitleBlockMap = map[string]string{
	"卷册说明":    "VOLUME DESCRIPTION",
	"卷册目录":    "VOLUME DIRECTORY",
	"图纸目录":    "DRAWING DIRECTORY",
	"电缆清册":    "CABLE SCHEDULE",
	"端子排图":    "TERMINAL BLOCK DIAGRAM",
	"原理图":     "SCHEMATIC DIAGRAM",
	"接线图":     "WIRING DIAGRAM",
	"配置图":     "ARRANGEMENT DIAGRAM",
	"页号":      "PAGE NO.",
	"页码":      "PAGE NO.",
	"图号":      "DWG NO.",
	"图纸编号":    "DRAWING NO.",
	"图名":      "DRAWING TITLE",
	"图纸名称":    "DRAWING TITLE",
	"工程名称":    "PROJECT NAME",
	"项目名称":    "PROJECT NAME",
	"建设单位":    "CLIENT",
	"业主":      "EMPLOYER",
	"设计单位":    "DESIGN INSTITUTE",
	"施工单位":    "CONTRACTOR",
	"监理单位":    "SUPERVISOR",
	"合作设计单位":  "CO-DESIGNED BY",
	"比例":      "SCALE",
	"日期":      "DATE",
	"设计":      "DESIGNED BY",
	"设计人":     "DESIGNED BY",
	"制图":      "DRAWN BY",
	"绘图":      "DRAWN BY",
	"描图":      "TRACED BY",
	"校对":      "CHECKED BY",
	"校核":      "CHECKED BY",
	"审核":      "EXAMINED BY",
	"审定":      "APPROVED BY",
	"批准":      "AUTHORIZED BY",
	"核准":      "APPROVED BY",
	"标准化":     "STANDARDIZED",
	"会签":      "COUNTERSIGNED",
	"工程负责人":   "PROJECT MANAGER",
	"专业负责人":   "DISCIPLINE LEAD",
	"设计负责人":   "DESIGN LEAD",
	"本工程项目经理": "PROJECT MANAGER",
	"专业":      "DISCIPLINE",
	"图别":      "DRAWING TYPE",
	"阶段":      "STAGE",
	"设计阶段":    "DESIGN STAGE",
	"版次":      "REV.",
	"版本":      "VERSION",
	"版本号":     "REV. NO.",
	"修改内容":    "DESCRIPTION",
	"更改文件号":   "ECN NO.",
	"图样标记":    "DRAWING MARK",
	"档案号":     "ARCHIVE NO.",
	"合同号":     "CONTRACT NO.",
	"柜号":      "CABINET NO.",
	"位号":      "TAG NO.",
	"处数":      "COUNT",
	"标记":      "MARK",
	"签名":      "SIGNATURE",
	"签字":      "SIGNATURE",
	"重量":      "WEIGHT",
	"用于审批":    "FOR APPROVAL",
	"用于施工":    "FOR CONSTRUCTION",
	"施工图":     "FOR CONSTRUCTION",
	"初步设计":    "PRELIMINARY DESIGN",
	"竣工图":     "AS-BUILT DRAWING",
	"建筑":      "ARCHITECTURE",
	"结构":      "STRUCTURE",
	"工艺":      "PROCESS",
	"总图":      "GENERAL LAYOUT",
	"设备":      "EQUIPMENT",
	"给排水":     "WATER SUPPLY & DRAINAGE",
	"电气":      "ELECTRICAL",
	"动力":      "POWER",
	"暖通":      "HVAC",
	"环保":      "ENVIRONMENTAL",
	"说明":      "NOTES",
	"说明:":     "NOTES:",
	"说明：":     "NOTES:",
	"注:":      "NOTE:",
	"注：":      "NOTE:",
	"备注":      "REMARKS",
	"序号":      "NO.",
	"编号":      "NO.",
	"数量":      "QTY",
	"单位":      "UNIT",
	"型号":      "MODEL",
	"规格":      "SPECIFICATION",
	"型号规格":    "MODEL & SPEC.",
	"名称":      "DESCRIPTION",
	"标号":      "LABEL",
	"合计":      "TOTAL",
	"总计":      "GRAND TOTAL",
	"小计":      "SUBTOTAL",
	"年月日":     "DATE",
	"年月":      "YEAR/MONTH",
	"月日":      "MONTH/DAY",
	"第张":      "SHEET",
	"共张":      "TOTAL SHEETS",
	"第页":      "PAGE",
	"共页":      "TOTAL PAGES",
}

// matchDrawingPattern 针对图纸中常见的“第X页”、“共X页”、“第X分册”、“第X册”、带空格图签词条进行 100% 确定性精确转换
func matchDrawingPattern(core, dir string) (string, bool) {
	if dir != "zh2en" {
		return "", false
	}
	s := strings.TrimSpace(core)
	if s == "" {
		return "", false
	}
	compact := strings.Join(strings.Fields(s), "")

	// 1. 内置标准图签与目录表头词典（自动兼容任意内部空格）
	if v, ok := builtInTitleBlockMap[compact]; ok {
		return v, true
	}

	// 2. 页码、张数、卷册、分册正则匹配
	if m := rePageOfTotal.FindStringSubmatch(s); m != nil {
		return fmt.Sprintf("PAGE %s OF %s", toArabicNum(m[1]), toArabicNum(m[2])), true
	}
	if m := rePageN.FindStringSubmatch(s); m != nil {
		return fmt.Sprintf("PAGE %s", toArabicNum(m[1])), true
	}
	if m := reTotalPageN.FindStringSubmatch(s); m != nil {
		return fmt.Sprintf("TOTAL %s PAGES", toArabicNum(m[1])), true
	}
	if m := reSheetN.FindStringSubmatch(s); m != nil {
		return fmt.Sprintf("SHEET %s", toArabicNum(m[1])), true
	}
	if m := reTotalSheetN.FindStringSubmatch(s); m != nil {
		return fmt.Sprintf("TOTAL %s SHEETS", toArabicNum(m[1])), true
	}
	if m := reSubVolN.FindStringSubmatch(s); m != nil {
		tail := strings.TrimSpace(m[2])
		if tail == "" {
			return fmt.Sprintf("SUB-VOLUME %s", toArabicNum(m[1])), true
		}
	}
	if m := reVolN.FindStringSubmatch(s); m != nil {
		tail := strings.TrimSpace(m[2])
		if tail == "" {
			return fmt.Sprintf("VOLUME %s", toArabicNum(m[1])), true
		}
	}
	if m := reTotalVolN.FindStringSubmatch(s); m != nil {
		return fmt.Sprintf("TOTAL %s VOLUMES", toArabicNum(m[1])), true
	}
	if m := rePartN.FindStringSubmatch(s); m != nil {
		if strings.TrimSpace(m[2]) == "" {
			return fmt.Sprintf("PART %s", toArabicNum(m[1])), true
		}
	}
	if m := reChapterN.FindStringSubmatch(s); m != nil {
		if strings.TrimSpace(m[2]) == "" {
			return fmt.Sprintf("SECTION %s", toArabicNum(m[1])), true
		}
	}
	if m := reFullDate.FindStringSubmatch(s); m != nil {
		return fmt.Sprintf("%s-%02s-%02s", m[1], m[2], m[3]), true
	}
	if m := reYearMonth.FindStringSubmatch(s); m != nil {
		return fmt.Sprintf("%s-%02s", m[1], m[2]), true
	}
	if m := reMonthDay.FindStringSubmatch(s); m != nil {
		return fmt.Sprintf("%02s-%02s", m[1], m[2]), true
	}
	// 处理诸如 "通信对时屏图纸目录"、"综合保护屏图纸目录" 等以 "图纸目录" 结尾的复合词
	if strings.HasSuffix(compact, "图纸目录") && len([]rune(compact)) > 4 {
		prefix := strings.TrimSuffix(compact, "图纸目录")
		if v, ok := builtInTitleBlockMap[prefix]; ok {
			return v + " DRAWING DIRECTORY", true
		}
	}
	return "", false
}

// cleanResidualCJK 针对中译英译文中可能残留的局部中文片段（如 AI 漏译的“第1分册”、“第2页”或复合词中的中文）进行二次复检替换
func cleanResidualCJK(dst string, jobDict map[string]string, g, mem *Glossary) string {
	if !hasCJK(dst) {
		return dst
	}
	res := cjkSubPhraseRe.ReplaceAllStringFunc(dst, func(seg string) string {
		trimmed := strings.TrimSpace(seg)
		if trimmed == "" {
			return seg
		}
		compact := strings.Join(strings.Fields(trimmed), "")
		// 1. 优先查当前任务已译词典
		if v, ok := jobDict[normKey(trimmed)]; ok && englishScript(v) {
			return " " + v + " "
		}
		if v, ok := jobDict[normKey(compact)]; ok && englishScript(v) {
			return " " + v + " "
		}
		// 2. 查内置页码/分册/图签规则
		if v, ok := matchDrawingPattern(trimmed, "zh2en"); ok {
			return " " + v + " "
		}
		if v, ok := matchDrawingPattern(compact, "zh2en"); ok {
			return " " + v + " "
		}
		// 3. 查对照表与记忆库
		if g != nil {
			if v, ok := g.lookup(trimmed, "zh2en"); ok && englishScript(v) {
				return " " + v + " "
			}
		}
		if mem != nil {
			if v, ok := mem.lookup(trimmed, "zh2en"); ok && englishScript(v) {
				return " " + v + " "
			}
		}
		// 4. 尝试最长子串切分替换（例如 "第1分册图纸目录" -> "SUB-VOLUME 1" + "DRAWING DIRECTORY"）
		replaced := compact
		if m := reSubVolN.FindStringSubmatch(replaced); m != nil && m[2] != "" {
			prefixEn := fmt.Sprintf("SUB-VOLUME %s ", toArabicNum(m[1]))
			replaced = prefixEn + m[2]
		} else if m := reVolN.FindStringSubmatch(replaced); m != nil && m[2] != "" {
			prefixEn := fmt.Sprintf("VOLUME %s ", toArabicNum(m[1]))
			replaced = prefixEn + m[2]
		}
		if g != nil {
			for _, t := range g.Terms {
				if len([]rune(t.Zh)) >= 2 && strings.Contains(replaced, t.Zh) && englishScript(t.En) {
					replaced = strings.ReplaceAll(replaced, t.Zh, " "+t.En+" ")
				}
			}
		}
		if mem != nil && hasCJK(replaced) {
			for _, t := range mem.Terms {
				if len([]rune(t.Zh)) >= 2 && strings.Contains(replaced, t.Zh) && englishScript(t.En) {
					replaced = strings.ReplaceAll(replaced, t.Zh, " "+t.En+" ")
				}
			}
		}
		if hasCJK(replaced) {
			// 按长度降序匹配内置图签词典
			type kv struct{ k, v string }
			var bList []kv
			for k, v := range builtInTitleBlockMap {
				bList = append(bList, kv{k, v})
			}
			sort.Slice(bList, func(i, j int) bool { return len(bList[i].k) > len(bList[j].k) })
			for _, item := range bList {
				if strings.Contains(replaced, item.k) {
					replaced = strings.ReplaceAll(replaced, item.k, " "+item.v+" ")
				}
			}
		}
		return replaced
	})
	// 压缩多余连续空格并清理全角标点
	res = fullToHalf(res)
	res = spaceRe.ReplaceAllString(res, " ")
	return strings.TrimSpace(res)
}

func (g *Glossary) finish() {
	sort.SliceStable(g.Terms, func(i, j int) bool { return len(g.Terms[i].Zh) > len(g.Terms[j].Zh) })
}

// hints 返回出现在 texts 里的术语（最多 max 条）
func (g *Glossary) hints(texts []string, dir string, max int) []Term {
	all := strings.Join(texts, "\n")
	low := strings.ToLower(all)
	var out []Term
	for _, t := range g.Terms {
		if dir == "zh2en" {
			if utf8.RuneCountInString(t.Zh) >= 2 && strings.Contains(all, t.Zh) && englishScript(t.En) {
				out = append(out, t)
			}
		} else if len(t.En) >= 3 && strings.Contains(low, strings.ToLower(t.En)) && englishScript(t.En) {
			out = append(out, t)
		}
		if len(out) >= max {
			break
		}
	}
	return out
}

func readTextFile(p string) string {
	b, _ := os.ReadFile(p)
	b = bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
	if !utf8.Valid(b) {
		if d, err := simplifiedchinese.GB18030.NewDecoder().Bytes(b); err == nil {
			b = d
		}
	}
	return string(b)
}

var (
	posRe   = regexp.MustCompile(`^(n|v|vt|vi|adj|adv|prep|conj|pron|num|art|phr)\.\s*`)
	spaceRe = regexp.MustCompile(`\s+`)
)

var cjkSpaceRe = regexp.MustCompile(`([\p{Han}])[ \t]+([\p{Han}])`)

func cleanTerm(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "&amp;", "&")
	s = strings.Trim(s, "`*_~")
	s = strings.TrimSpace(s)
	s = posRe.ReplaceAllString(s, "")
	s = spaceRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// cleanZhOCR 消除 PDF OCR 在纯中文词语内部误插入的断行空格（如“能源与环境设计先 锋认证” -> “能源与环境设计先锋认证”），
// 但绝不处理带音译特征的字符串
func cleanZhOCR(s string) string {
	s = cleanTerm(s)
	if !strings.Contains(s, " ") {
		return s
	}
	// 如果已经像是中式拼读音译，不要去空格，保留原样以便被 isPhoneticTransliteration 拦截
	if isPhoneticTransliteration(s) {
		return s
	}
	for i := 0; i < 3; i++ {
		s = cjkSpaceRe.ReplaceAllString(s, "$1$2")
	}
	return s
}

// isPhoneticTransliteration 检测是否为“中式拼读 / 谐音注音”（如“阿克塞普蒂德 康特拉克特 阿芒特”、“帕布里克 必尔丁”）
func isPhoneticTransliteration(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	// 典型特征 1：由空格分隔为多个纯汉字分节（如 "兰德马克 必尔丁", "阿克塞普蒂德 康特拉克特 阿芒特"）
	parts := strings.Fields(s)
	if len(parts) >= 2 {
		allHanParts := true
		totalHan := 0
		maxPartLen := 0
		for _, p := range parts {
			pRunes := []rune(p)
			if len(pRunes) == 0 {
				allHanParts = false
				break
			}
			if len(pRunes) > maxPartLen {
				maxPartLen = len(pRunes)
			}
			for _, r := range pRunes {
				if !unicode.Is(unicode.Han, r) {
					allHanParts = false
					break
				}
				totalHan++
			}
		}
		// 单字加空格（如 "卷 册 说 明"、"端 子 排 接 线 图"）是 CAD 分散对齐，绝非英文谐音注音（谐音词至少有 >=2 字的音节词）
		if allHanParts && totalHan >= 4 && maxPartLen >= 2 {
			// 检查是否包含高频中式拼读用字
			phoneticChars := "阿克塞普蒂德康特拉芒赖查斯门佛姆尤梅索泰欧奈泽布当车比兹尼因休瑞恩罗费刷姆波利瓦伊俄伦गजा米内洛尔珍塔夫兰马克必尔丁帕里奥柯默肖格林立什埃纳吉安怀润赛恩扣来夫克瑟维批阿准则维尤麦韦洛"
			hit := 0
			for _, r := range s {
				if strings.ContainsRune(phoneticChars, r) {
					hit++
				}
			}
			if hit >= 2 || (hit >= 1 && len(parts) >= 3) {
				return true
			}
		}
	}
	// 典型特征 2：高频西文音译连缀字密集出现（即使没有空格）
	transChars := "阿克塞普蒂德康特拉克芒特赖斯查佛姆尤梅索泰欧奈泽布休瑞恩刷姆尼瓦伊俄伦扎米内洛伊珍塔夫必尔丁帕里克蒂赛恩"
	hitCount := 0
	hanCount := 0
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			hanCount++
			if strings.ContainsRune(transChars, r) {
				hitCount++
			}
		}
	}
	if hanCount >= 5 && float64(hitCount)/float64(hanCount) >= 0.55 {
		return true
	}
	return false
}

// parseMarkdownGlossary 解析 Markdown 文件：支持 Markdown 表格与列表/键值对行
func parseMarkdownGlossary(txt string) [][]string {
	var out [][]string
	lines := strings.Split(txt, "\n")

	// 1. Markdown 术语表支持双列与多列格式。
	var tableRows [][]string
	sepRe := regexp.MustCompile(`^[ \t:\-\|]+$`)
	for _, line := range lines {
		l := strings.TrimSpace(line)
		if strings.HasPrefix(l, "|") || strings.HasSuffix(l, "|") || strings.Count(l, "|") >= 2 {
			l = strings.Trim(l, "|")
			rawCells := strings.Split(l, "|")
			var cells []string
			isSep := true
			for _, c := range rawCells {
				cs := cleanTerm(c)
				cells = append(cells, cs)
				if !sepRe.MatchString(cs) && cs != "" {
					isSep = false
				}
			}
			if !isSep && len(cells) >= 2 {
				tableRows = append(tableRows, cells)
			}
		}
	}
	if len(tableRows) > 0 {
		out = append(out, pickCols(tableRows)...)
	}

	// 2. 列表与键值对行解析
	// 例如: - 变压器: Transformer  或  * 避雷器 = Surge Arrester 或 变压器 — Transformer
	kvDelims := []string{"：", ":", "=", "->", "=>", "—", "——", "\t"}
	bulletRe := regexp.MustCompile(`^[ \t]*([-*+]|\d+\.)?[ \t]*`)
	for _, line := range lines {
		l := strings.TrimSpace(line)
		if strings.HasPrefix(l, "|") || strings.HasPrefix(l, "#") {
			continue // 标题和表格行跳过
		}
		l = bulletRe.ReplaceAllString(l, "")
		for _, d := range kvDelims {
			if idx := strings.Index(l, d); idx > 0 {
				k := cleanTerm(l[:idx])
				v := cleanTerm(l[idx+len(d):])
				if k != "" && v != "" {
					if hasCJK(k) && wordRe.MatchString(v) && !hasCJK(v) {
						if !isPhoneticTransliteration(k) {
							out = append(out, []string{cleanZhOCR(k), v})
						}
						break
					} else if hasCJK(v) && wordRe.MatchString(k) && !hasCJK(k) {
						if !isPhoneticTransliteration(v) {
							out = append(out, []string{cleanZhOCR(v), k})
						}
						break
					}
				}
			}
		}
	}
	return out
}

// loadTable 读 xlsx/csv/tsv/md，自动判断哪列是中文、哪列是英文
func loadTable(path string) ([][]string, error) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".xlsx", ".xlsm":
		f, err := excelize.OpenFile(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		var rows [][]string
		sheets := f.GetSheetList()
		// CADTrans reports also have file names, warnings and identifiers.
		// Only reuse the explicitly labelled term columns from such a report.
		if idx, err := f.GetSheetIndex("唯一词条"); err == nil && idx >= 0 {
			r, err := f.GetRows("唯一词条")
			if err != nil {
				return nil, err
			}
			if len(r) > 0 && len(r[0]) >= 3 && r[0][1] == "原文" && r[0][2] == "译文" {
				for _, v := range r[1:] {
					if len(v) < 3 || v[1] == "" || v[2] == "" {
						continue
					}
					if hasCJK(v[1]) && !hasCJK(v[2]) {
						rows = append(rows, []string{v[1], v[2]})
					} else if hasCJK(v[2]) && !hasCJK(v[1]) {
						rows = append(rows, []string{v[2], v[1]})
					}
				}
				return rows, nil
			}
		}
		for _, sh := range sheets {
			r, err := f.GetRows(sh)
			if err != nil {
				return nil, err
			}
			rows = append(rows, pickCols(r)...)
		}
		return rows, nil
	case ".md", ".markdown":
		txt := readTextFile(path)
		return parseMarkdownGlossary(txt), nil
	default:
		txt := readTextFile(path)
		// 如果文本文件里含有 markdown 表格或者大量 pipe，优先走 markdown 解析
		if strings.Contains(txt, "|") {
			if mdRows := parseMarkdownGlossary(txt); len(mdRows) > 0 {
				return mdRows, nil
			}
		}
		rd := csv.NewReader(strings.NewReader(txt))
		rd.FieldsPerRecord = -1
		rd.LazyQuotes = true
		if strings.Count(txt, "\t") > strings.Count(txt, ",")/2 {
			rd.Comma = '\t'
		}
		r, err := rd.ReadAll()
		if err != nil && len(r) == 0 {
			if mdRows := parseMarkdownGlossary(txt); len(mdRows) > 0 {
				return mdRows, nil
			}
			return nil, err
		}
		res := pickCols(r)
		if len(res) == 0 {
			if mdRows := parseMarkdownGlossary(txt); len(mdRows) > 0 {
				return mdRows, nil
			}
		}
		return res, nil
	}
}

func pickCols(rows [][]string) [][]string {
	if len(rows) == 0 {
		return nil
	}
	nc := 0
	for _, r := range rows {
		nc = max(nc, len(r))
	}
	type sc struct{ zh, en float64 }
	scores := make([]sc, nc)
	head := rows[0]
	for c := 0; c < nc; c++ {
		var cjk, lat, tot, ln, phoneticCnt, slashCnt, sentenceCnt float64
		uniq := map[string]bool{}
		for _, r := range rows[1:] {
			if c >= len(r) || strings.TrimSpace(r[c]) == "" {
				continue
			}
			v := strings.TrimSpace(r[c])
			// 跳过表格中间重复出现的表头行
			if v == "序号" || v == "类别" || v == "英文" || v == "英文词汇" || v == "音标" || v == "中式拼读" || v == "中文" || v == "英文例句" || v == "中文翻译" {
				continue
			}
			tot++
			ln += float64(utf8.RuneCountInString(v))
			uniq[v] = true
			if strings.HasPrefix(v, "/") && strings.HasSuffix(v, "/") {
				slashCnt++
			}
			if isPhoneticTransliteration(v) {
				phoneticCnt++
			}
			if strings.HasSuffix(v, "。") || strings.HasSuffix(v, ".") {
				sentenceCnt++
			}
			if hasCJK(v) {
				cjk++
			} else if strings.IndexFunc(v, unicode.IsLetter) >= 0 {
				lat++
			}
		}
		if tot == 0 {
			continue
		}
		u := float64(len(uniq)) / tot
		l := min(1, ln/tot/6)
		scores[c] = sc{cjk / tot * u, lat / tot * u * l}

		// 若该列大量包含 /.../ 音标、中式拼读谐音或整句例句，大幅扣减权重！
		if slashCnt/tot > 0.3 {
			scores[c].zh = 0
			scores[c].en = 0
		}
		if phoneticCnt/tot > 0.2 {
			scores[c].zh *= 0.01 // 严禁选中“中式拼读”列！
		}
		if sentenceCnt/tot > 0.3 {
			scores[c].zh *= 0.15 // 避免选中“中文例句翻译”列而非“中文词汇”列
			scores[c].en *= 0.15 // 避免选中“英文例句”列而非“英文词汇”列
		}

		if c < len(head) {
			h := strings.ToLower(strings.TrimSpace(head[c]))
			// 明确排除非目标列（中式拼读、音标、例句、类别、序号）
			if strings.Contains(h, "拼读") || strings.Contains(h, "谐音") || strings.Contains(h, "注音") ||
				strings.Contains(h, "音标") || strings.Contains(h, "phonetic") ||
				strings.Contains(h, "类别") || strings.Contains(h, "分类") || strings.Contains(h, "category") ||
				strings.Contains(h, "序号") || h == "id" || h == "no" || h == "no." {
				scores[c].zh = 0
				scores[c].en = 0
				continue
			}
			if strings.Contains(h, "例句") || strings.Contains(h, "example") || strings.Contains(h, "说明") {
				scores[c].zh *= 0.05
				scores[c].en *= 0.05
				continue
			}
			// 精准表头高优先级加权
			if h == "中文" || h == "中文词汇" || h == "中文术语" || h == "中文名称" || h == "原文" {
				scores[c].zh *= 5.0
			} else if strings.Contains(h, "中文") || strings.Contains(h, "chinese") || strings.Contains(h, "汉语") {
				scores[c].zh *= 2.5
			}
			if h == "英文" || h == "英文词汇" || h == "英文术语" || h == "英文名称" || h == "译文" || h == "english" {
				scores[c].en *= 5.0
			} else if strings.Contains(h, "英") || strings.Contains(h, "english") {
				scores[c].en *= 2.5
			}
		}
	}
	zc, ec := -1, -1
	for c := range scores {
		if zc < 0 || scores[c].zh > scores[zc].zh {
			zc = c
		}
	}
	for c := range scores {
		if c != zc && (ec < 0 || scores[c].en > scores[ec].en) {
			ec = c
		}
	}
	if zc < 0 || ec < 0 || scores[zc].zh == 0 || scores[ec].en == 0 {
		return nil
	}
	start := 0
	if len(rows) > 1 && zc < len(rows[0]) && ec < len(rows[0]) {
		h0, h1 := strings.ToLower(rows[0][zc]), strings.ToLower(rows[0][ec])
		if strings.Contains(h0, "中") || strings.Contains(h0, "chinese") || strings.Contains(h0, "原文") ||
			strings.Contains(h1, "英") || strings.Contains(h1, "english") || strings.Contains(h1, "译文") ||
			strings.Contains(h0, "序号") || strings.Contains(h1, "序号") {
			start = 1
		}
	}
	var out [][]string
	for _, r := range rows[start:] {
		if zc < len(r) && ec < len(r) {
			rawZh, rawEn := cleanTerm(r[zc]), cleanTerm(r[ec])
			// 跳过分页重复表头行
			if rawZh == "中文" || rawZh == "中文词汇" || rawZh == "中式拼读" || rawEn == "英文" || rawEn == "英文词汇" {
				continue
			}
			// 拦截中式拼读音译
			if isPhoneticTransliteration(rawZh) {
				continue
			}
			zh := cleanZhOCR(rawZh)
			en := rawEn
			if zh != "" && en != "" {
				out = append(out, []string{zh, en})
			}
		}
	}
	return out
}

type memCacheEntry struct {
	mod  time.Time
	size int64
	g    *Glossary
}

var (
	memMu    sync.Mutex
	memCache = map[string]memCacheEntry{}
)

func memPath() string { return memPathFor("") }

// memPathFor 每种目标语言一个记忆库：英语沿用 memory.tsv，越南语是 memory_vi.tsv……
// 分开存放，免得越南语译文混进中英记忆库，之后中译英时被直接填成越南语。
func memPathFor(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if lang == "" || lang == "en" || !isKnownLang(lang) {
		return filepath.Join(dataDir, "memory.tsv")
	}
	return filepath.Join(dataDir, "memory_"+lang+".tsv")
}

// getMemoryGlossaryCached 中英记忆库（老接口，等同 getMemoryGlossaryFor("")）
func getMemoryGlossaryCached() *Glossary { return getMemoryGlossaryFor("") }

// getMemoryGlossaryFor 带文件 Stat 校验的内存缓存，避免 /api/job 高频轮询时重复从磁盘解析记忆库
func getMemoryGlossaryFor(lang string) *Glossary {
	memMu.Lock()
	defer memMu.Unlock()
	return memoryGlossaryLocked(strings.ToLower(strings.TrimSpace(lang)))
}

func memoryGlossaryLocked(lang string) *Glossary {
	if lang != "" && !isKnownLang(lang) {
		return newGlossary()
	}
	p := memPathFor(lang)
	st, err := os.Stat(p)
	if err != nil {
		g := newGlossary()
		memCache[p] = memCacheEntry{size: -1, g: g}
		return g
	}
	if c, ok := memCache[p]; ok && c.g != nil && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		return c.g
	}

	// 保留旧表的三列和追加顺序。第 4 列标记人工校对，最近一次人工修订
	// 优先于任何旧译文。被替换的译文也不再参与反向检索。
	var manual, automatic []Term
	for _, ln := range strings.Split(readTextFile(p), "\n") {
		f := strings.Split(strings.TrimRight(ln, "\r"), "\t")
		if len(f) >= 2 {
			zh, en := strings.TrimSpace(f[0]), strings.TrimSpace(f[1])
			// 严格过滤：旧记忆库中若有句子、中式拼读或非术语内容，自动剔除不载入
			if validMemoryTerm(zh, en, lang) {
				if len(f) >= 4 && f[3] == "人工" {
					manual = append(manual, Term{zh, en})
				} else {
					automatic = append(automatic, Term{zh, en})
				}
			}
		}
	}
	mem := newGlossary()
	for i := len(manual) - 1; i >= 0; i-- {
		t := manual[i]
		if _, ok := mem.ZhEn[normKey(t.Zh)]; !ok {
			mem.add(t.Zh, t.En, true)
		}
	}
	for _, t := range automatic {
		if _, ok := mem.ZhEn[normKey(t.Zh)]; !ok {
			mem.add(t.Zh, t.En, true)
		}
	}
	mem.finish()
	memCache[p] = memCacheEntry{mod: st.ModTime(), size: st.Size(), g: mem}
	return mem
}

type tableCacheEntry struct {
	mod  time.Time
	size int64
	rows [][]string
}

var (
	tableCacheMu sync.Mutex
	tableCache   = map[string]tableCacheEntry{}
)

func loadTableCached(path string) ([][]string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	tableCacheMu.Lock()
	if c, ok := tableCache[path]; ok && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		rows := c.rows
		tableCacheMu.Unlock()
		return rows, nil
	}
	tableCacheMu.Unlock()

	rows, err := loadTable(path)
	if err != nil {
		return nil, err
	}
	tableCacheMu.Lock()
	tableCache[path] = tableCacheEntry{mod: st.ModTime(), size: st.Size(), rows: rows}
	tableCacheMu.Unlock()
	return rows, nil
}

// buildGlossary 对照表优先（按文件顺序），记忆库其次
func buildGlossary(files []string, useMem bool, logf func(string, ...any)) (*Glossary, *Glossary) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	g := newGlossary()
	for _, f := range files {
		rows, err := loadTableCached(f)
		if err != nil || len(rows) == 0 {
			logf("⚠ 对照表读取失败或没识别出中英两列：%s %v", filepath.Base(f), err)
			continue
		}
		n := len(g.ZhEn)
		for _, r := range rows {
			if !isPhoneticTransliteration(r[0]) {
				g.add(r[0], r[1], true)
			}
		}
		logf("对照表 %s：新增 %d 条", filepath.Base(f), len(g.ZhEn)-n)
	}
	g.finish()
	var mem *Glossary
	if useMem {
		mem = getMemoryGlossaryCached()
		if len(mem.ZhEn) > 0 {
			logf("翻译记忆库：%d 条专业术语", len(mem.ZhEn))
		}
	} else {
		mem = newGlossary()
	}
	return g, mem
}

func appendMemory(pairs [][2]string) { appendMemoryFor("", pairs) }

func appendMemoryFor(lang string, pairs [][2]string) {
	_, _ = storeMemoryPairs(lang, nil, pairs)
}

func appendManualMemoryFor(lang string, pairs [][2]string) error {
	_, err := storeMemoryPairs(lang, pairs, nil)
	return err
}

func validMemoryTerm(zh, en, lang string) bool {
	return isTerminology(zh, en) && memoryLanguageOK(en, lang) &&
		!strings.ContainsAny(zh+en, "⟦⟧\ufffd\x00\r\n\t\\") && !codeRe.MatchString(zh+en) &&
		parameterFlag(zh, en) == ""
}

// 写入时序列化同一语言的 GUI、CLI 和多个助手。保留旧表内容和编码，
// 新增条目一次原子发布，磁盘写满或进程中断也不会留下半行术语。
func storeMemoryPairs(lang string, manual, automatic [][2]string) (int, error) {
	if len(manual)+len(automatic) == 0 {
		return 0, nil
	}
	lang = strings.ToLower(strings.TrimSpace(lang))
	if lang != "" && !isKnownLang(lang) {
		return 0, fmt.Errorf("未识别的记忆库语言")
	}
	memMu.Lock()
	defer memMu.Unlock()
	mp := memPathFor(lang)
	var unlock func()
	var err error
	for i := 0; i < 8; i++ {
		unlock, err = exclusiveLock(mp + ".lock")
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		return 0, fmt.Errorf("记忆库暂时无法写入：%w", err)
	}
	defer unlock()
	mem := memoryGlossaryLocked(lang)
	var rows strings.Builder
	seen := map[string]bool{}
	n := 0
	date := time.Now().Format("2006-01-02")
	add := func(pairs [][2]string, human bool) {
		stamp := date
		if human {
			stamp += "\t人工"
		}
		for _, p := range pairs {
			zh, en := strings.TrimSpace(p[0]), strings.TrimSpace(p[1])
			key := normKey(zh)
			if seen[key] || !validMemoryTerm(zh, en, lang) {
				continue
			}
			seen[key] = true
			if current, ok := mem.ZhEn[key]; ok && (!human || current == en && mem.EnZh[normKey(en)] == zh) {
				continue
			}
			fmt.Fprintf(&rows, "%s\t%s\t%s\n", zh, en, stamp)
			n++
		}
	}
	add(manual, true)
	add(automatic, false)
	if n == 0 {
		return 0, nil
	}
	old, err := os.ReadFile(mp)
	if err != nil && !os.IsNotExist(err) {
		return 0, err
	}
	fresh := []byte(rows.String())
	if !utf8.Valid(old) {
		fresh, err = simplifiedchinese.GB18030.NewEncoder().Bytes(fresh)
		if err != nil {
			return 0, err
		}
	}
	if len(old) > 0 && old[len(old)-1] != '\n' {
		old = append(old, '\n')
	}
	if err := atomicFile(mp, append(old, fresh...)); err != nil {
		return 0, err
	}
	delete(memCache, mp)
	return n, nil
}

// Compile these filters once. Reviewing or saving a large drawing invokes
// both classifiers thousands of times, including for repeated labels.
var (
	termDateZh          = regexp.MustCompile(`^\d{4}[-/.年]\d{1,2}([-/.月]\d{1,2})?`)
	termDateLatin       = regexp.MustCompile(`^\d{4}[-/.]\d{1,2}([-/.]\d{1,2})?`)
	keywordDateStart    = regexp.MustCompile(`^\d{1,4}[-/.年]\d{1,2}`)
	keywordMonthDay     = regexp.MustCompile(`\d{1,2}月\d{1,2}日`)
	keywordDateOnly     = regexp.MustCompile(`^[年|月|日|\d|\s|\-|\.\/]+$`)
	keywordDrawingCode  = regexp.MustCompile(`^(?i)[A-Z]\d{1,3}(~[A-Z]?\d{1,3})?柜?$`)
	keywordDrawingScale = regexp.MustCompile(`^1:\d+$`)
	keywordArea         = regexp.MustCompile(`^[\d./]+平方$`)
	keywordMetric       = regexp.MustCompile(`^[\d./]+mm`)
)

// isTerminology 严格判定是否为精炼的工程专业术语/设备构件词组，
// 坚决排除中式拼读音译、长句说明、施工技术要求、图纸标题栏元数据、纯日期、纯编号与杂质，防止污染术语记忆库与检索。
func isTerminology(zh, en string) bool {
	zh = strings.TrimSpace(zh)
	en = strings.TrimSpace(en)
	if zh == "" || en == "" || strings.EqualFold(zh, en) {
		return false
	}

	// 0. 严禁中式拼读/谐音注音进入术语库！
	if isPhoneticTransliteration(zh) {
		return false
	}

	// 1. 字符长度限制：真正的中文工程术语通常在 2~16 个汉字之间（排除单字“年/月/日/图/页”与长说明段落）
	zhRunes := []rune(zh)
	rCount := len(zhRunes)
	if rCount < 2 || rCount > 16 {
		return false
	}

	// 英文词汇长度与单词数限制（通常 1~5 个词，单词数超过 6 或字母数超过 55 通常是说明句子）
	// 按字符数而不是字节数：越南语、俄语一个字母占 2~3 字节
	enWords := strings.Fields(en)
	if len(enWords) > 6 || utf8.RuneCountInString(en) > 55 {
		return false
	}

	// 2. 标点符号过滤：术语不应包含句号、分号、感叹号、问号、换行符、反斜杠格式码
	if strings.ContainsAny(zh, "。；;！？!?\n\r\t") || strings.Contains(zh, `\P`) || strings.Contains(zh, `\p`) {
		return false
	}
	if strings.ContainsAny(en, ".;!?\n\r\t") || strings.Contains(en, `\P`) || strings.Contains(en, `\p`) {
		return false
	}
	// 逗号检查：逗号超过 1 个多为复合从句或枚举长句
	if strings.Count(zh, "，")+strings.Count(zh, ",") > 1 || strings.Count(en, ",") > 1 {
		return false
	}

	// 3. 序号与条目编号过滤（如 1. 施工前...、2、各专业...、(1) 核对...、一、总则...）
	if rCount >= 2 {
		r0 := zhRunes[0]
		if (r0 >= '0' && r0 <= '9') || r0 == '(' || r0 == '（' || r0 == '[' || r0 == '【' || r0 == '①' || r0 == '②' || r0 == '③' || r0 == '④' || r0 == '⑤' {
			return false
		}
	}
	if strings.HasPrefix(zh, "一、") || strings.HasPrefix(zh, "二、") || strings.HasPrefix(zh, "三、") || strings.HasPrefix(zh, "四、") || strings.HasPrefix(zh, "五、") {
		return false
	}
	if strings.HasPrefix(zh, "注：") || strings.HasPrefix(zh, "注:") || strings.HasPrefix(zh, "说明：") || strings.HasPrefix(zh, "说明:") || strings.HasPrefix(zh, "要求：") || strings.HasPrefix(zh, "要求:") {
		return false
	}

	// 4. 施工说明与设计技术要求中的高频谓语动词/连词判定（命中即判定为句子而非名词术语）
	sentencePhrases := []string{
		"必须", "严禁", "应按", "应在", "应由", "均应", "应当", "不得", "不得有", "未注", "施工前", "施工时", "发现矛盾",
		"详见", "见详图", "详见设计", "参见图", "参考图纸", "以现场为准", "核对尺寸", "预埋管", "凡本图", "本工程", "技术要求",
		"按设计", "施工要求", "注意事", "图纸所注", "单位为", "毫米计", "标高以", "所有外露",
	}
	for _, p := range sentencePhrases {
		if strings.Contains(zh, p) {
			return false
		}
	}

	enSentencePhrases := []string{
		"shall be", "must be", "refer to", "in accordance with", "unless otherwise", "as shown in", "general note", "all dimensions",
	}
	lowerEn := strings.ToLower(en)
	for _, p := range enSentencePhrases {
		if strings.Contains(lowerEn, p) {
			return false
		}
	}

	// 5. 汉字与英文字母存在性及数字占比
	hasHan, digits := false, 0
	for _, r := range zhRunes {
		if unicode.Is(unicode.Han, r) {
			hasHan = true
		} else if unicode.IsDigit(r) {
			digits++
		}
	}
	if !hasHan {
		return false
	}
	if float64(digits)/float64(rCount) > 0.35 {
		return false // 数字占比过高，属于型号或参数
	}

	enLetters, enDigits := 0, 0
	for _, r := range en {
		// 任何文字的字母都算（越南语、泰语、俄语记忆库也要用这条规则），汉字除外
		if unicode.IsLetter(r) && !unicode.Is(unicode.Han, r) {
			enLetters++
		} else if r >= '0' && r <= '9' {
			enDigits++
		}
	}
	if enLetters < 2 || enDigits > enLetters {
		return false
	}
	// 无空格且带连字符/斜杠/下划线与数字的字段按图号、位号或型号处理。
	if !strings.Contains(en, " ") && enDigits > 0 && strings.ContainsAny(en, "-_/") {
		return false
	}

	// 6. 图框元数据与非电气专业通用制图标签（排除图号、图纸编号、设计人名、日期等）
	noSpaceZh := strings.Join(strings.Fields(zh), "")
	if noSpaceZh == "月日" || noSpaceZh == "年月" || noSpaceZh == "年月日" || noSpaceZh == "日期" || noSpaceZh == "时间" {
		return false
	}
	metaWords := []string{
		"图号", "图纸编号", "工程编号", "设备位号", "位号", "图名", "工程名称", "项目名称", "设计", "制图", "描图", "校对", "校核", "审核", "审定", "核准", "批准", "会签",
		"专业负责人", "项目负责人", "总设计师", "总工程师", "审定人", "审核人", "设计人", "制图人", "比例", "版次", "版本", "阶段",
		"工号", "共页", "第页", "日期", "签名", "建设单位", "设计单位", "子项", "序号", "编号", "数量", "名称", "标号", "备注", "单位", "未定义",
	}
	for _, mw := range metaWords {
		if noSpaceZh == mw || strings.HasPrefix(noSpaceZh, mw+":") || strings.HasPrefix(noSpaceZh, mw+"：") {
			return false
		}
	}

	noisyPatterns := []string{"图号", "工程编号", "图纸编号", "版次", "日期", "比例", "审定", "审核", "校核", "设计", "制图", "项目名称", "未定义"}
	for _, kw := range noisyPatterns {
		if strings.Contains(noSpaceZh, kw) && (digits > 0 || enDigits > 0 || noSpaceZh == kw) {
			return false
		}
	}

	enMetaWords := []string{
		"dwg no", "dwg no.", "drawing no", "project name", "title", "scale", "rev", "revision", "sheet", "sheet no",
		"designed", "drawn", "checked", "approved", "date", "signature", "status", "stage", "no.", "qty", "month day", "undefined",
	}
	for _, emw := range enMetaWords {
		if lowerEn == emw || strings.HasPrefix(lowerEn, emw+":") {
			return false
		}
	}

	// 7. 日期格式（如 2024-05-12, 2023.11 等）
	if termDateZh.MatchString(noSpaceZh) ||
		termDateLatin.MatchString(en) {
		return false
	}

	return true
}

// isEngineeringKeyword 判断图纸词条是否为值得重点展示与记忆的工程/电气设备、元件或专业术语
// 严格过滤与电气工程无关的图框元数据（图号/比例/审核/月日）、人员姓名、未定义图层名、日期（年月日）、纯数字尺寸与整句长说明
func isEngineeringKeyword(src, dst string) bool {
	return engineeringKeywordCore(keywordSource(src), dst)
}

// Return the same normalized text both to the classifier and to the menu.
func keywordSource(src string) string {
	core := strings.TrimSpace(plain(mask(strings.TrimSpace(src)).Core))
	if strings.Contains(core, "⟦") {
		core = strings.TrimSpace(phRe.ReplaceAllString(core, ""))
	}
	return core
}

func engineeringKeywordCore(core, dst string) bool {
	if core == "" {
		return false
	}

	// 排除中式拼读音译
	if isPhoneticTransliteration(core) {
		return false
	}

	// 合并内部多余空格后的紧凑字符串（用于识别 "  月  日"、"设    计"、"审    核"、"名  称" 等图签词）
	compact := strings.Join(strings.Fields(core), "")
	if compact == "" {
		return false
	}

	// 1. 长度限制：紧凑字符长度必须在 2~15 之间（排除单字“年/月/日/电/流/只/无”及长句）
	runes := []rune(compact)
	rCount := len(runes)
	if rCount < 2 || rCount > 15 {
		return false
	}

	// 2. 标点符号与说明句子检查
	if strings.ContainsAny(core, "。；;！？!?\n\r\t") {
		return false
	}
	if strings.Count(core, "，")+strings.Count(core, ",") > 0 {
		// 电气核心术语极少含逗号（如 "备用 出厂短接" 或 "RSH2.5-2E,红色" 属于具体标注而非标准词汇）
		return false
	}

	// 3. 排除序号与列表开头
	r0 := runes[0]
	if (r0 >= '0' && r0 <= '9') || r0 == '(' || r0 == '（' || r0 == '[' || r0 == '【' || r0 == '①' || r0 == '②' || r0 == '③' || r0 == '*' || r0 == '+' || r0 == '-' {
		return false
	}
	if strings.HasPrefix(compact, "一、") || strings.HasPrefix(compact, "二、") || strings.HasPrefix(compact, "三、") || strings.HasPrefix(compact, "四、") || strings.HasPrefix(compact, "五、") {
		return false
	}
	if strings.HasPrefix(compact, "注：") || strings.HasPrefix(compact, "注:") || strings.HasPrefix(compact, "说明") || strings.HasPrefix(compact, "要求") || strings.HasPrefix(compact, "未定义") {
		return false
	}

	// 4. 排除以“至...”开头的具体柜间去向连线说明（如“至邻柜”、“至对应低压柜D1”、“至D2辅助电源柜”）
	if strings.HasPrefix(compact, "至") && rCount >= 3 {
		return false
	}

	// 5. 排除长说明中出现的句子谓语动词或非专业描述
	sentencePhrases := []string{
		"必须", "严禁", "应按", "应在", "应由", "均应", "应当", "不得", "不得有", "未注", "施工前", "施工时", "发现矛盾",
		"详见", "见详图", "详见设计", "参见图", "参考图纸", "以现场为准", "核对尺寸", "预埋管", "凡本图", "本工程", "技术要求",
		"按设计", "施工要求", "注意事", "图纸所注", "单位为", "毫米计", "标高以", "所有外露", "每台柜", "不用绝缘", "直接固定",
		"项目", "科技", "公司", "有限", "厂供", "出厂",
	}
	for _, p := range sentencePhrases {
		if strings.Contains(compact, p) {
			return false
		}
	}

	// 6. 排除所有日期与时间相关词（包括 "月日"、"年月"、"年月日"、"2026.09"、"MONTH DAY" 等）
	dateWords := []string{
		"年", "月", "日", "时", "分", "秒", "月日", "年月", "年月日", "日期", "时间",
		"星期", "礼拜", "上午", "下午", "date", "time", "month", "day", "year", "monthday",
	}
	lowerCompact := strings.ToLower(compact)
	for _, dw := range dateWords {
		if lowerCompact == dw {
			return false
		}
	}
	if keywordDateStart.MatchString(compact) ||
		keywordMonthDay.MatchString(compact) ||
		keywordDateOnly.MatchString(core) {
		return false
	}
	lowerDst := strings.ToLower(strings.TrimSpace(dst))
	if lowerDst == "month day" || lowerDst == "date" || lowerDst == "year month" || strings.HasPrefix(lowerDst, "undefined") {
		return false
	}

	// 7. 排除图框标题栏元数据和表头通用词
	metaWords := []string{
		"图号", "图纸编号", "工程编号", "图名", "工程名称", "项目名称", "设计", "制图", "描图", "校对", "校核", "审核", "审定", "核准", "批准", "会签",
		"专业负责人", "项目负责人", "总设计师", "总工程师", "审定人", "审核人", "设计人", "制图人", "比例", "版次", "版本", "阶段",
		"工号", "共页", "第页", "页码", "图幅", "建设单位", "设计单位", "施工单位", "监理单位", "子项", "序号", "编号", "数量",
		"名称", "型号", "规格", "型号规格", "标号", "备注", "单位", "合计", "小计", "总计", "签名", "签字", "专业", "图别",
	}
	for _, mw := range metaWords {
		if compact == mw || strings.HasPrefix(compact, mw+":") || strings.HasPrefix(compact, mw+"：") {
			return false
		}
	}

	enMetaWords := []string{
		"dwg no", "dwg no.", "drawing no", "project name", "title", "scale", "rev", "revision", "sheet", "sheet no",
		"designed", "drawn", "checked", "approved", "date", "signature", "status", "stage", "no.", "qty", "name", "remark", "remarks",
		"model", "spec", "tag no.", "pcs", "none", "note", "notes", "symbol",
	}
	lowerCore := strings.ToLower(core)
	for _, emw := range enMetaWords {
		if lowerCore == emw || strings.HasPrefix(lowerCore, emw+":") {
			return false
		}
	}

	// 8. 只在热词列表过滤疑似署名。三字署名及“姓氏 + 工”在待译时也适用。
	if rCount >= 2 && rCount <= 3 && (lowerDst != "" || rCount == 3 || strings.HasSuffix(compact, "工")) {
		allHan := true
		for _, r := range runes {
			if !unicode.Is(unicode.Han, r) {
				allHan = false
				break
			}
		}
		if allHan {
			// 电气字根优先，避免把高压、温控等专业词识别为姓名
			commonSurnames := "赵钱孙李周吴郑王冯陈褚卫蒋沈韩杨朱秦尤许何吕施张孔曹严华金魏陶姜戚谢邹喻柏水窦章云苏潘葛奚范彭郎鲁韦昌马苗凤花方俞任袁柳酆鲍史唐费廉岑薛雷贺倪汤滕殷罗毕郝邬安常乐于时傅皮卞齐康伍余元卜顾孟平黄和穆萧尹姚邵湛汪祁毛禹狄米贝明臧计伏成戴谈宋茅庞熊纪舒屈项祝董梁杜阮蓝闵席季麻强贾路娄危江童颜郭梅盛林刁钟徐邱骆高夏蔡田樊胡凌霍虞万支柯昝管卢莫经房裘缪干解应宗丁宣贲邓郁单杭洪包诸左石崔吉钮龚程嵇邢滑裴陆荣翁荀羊於惠甄曲家封芮羿储靳汲邴糜松井段富巫乌焦巴弓牧隗山谷车侯宓蓬全郗班仰秋仲伊宫宁仇栾暴甘钭厉戎祖武符刘景詹束龙叶幸司韶郜黎蓟薄印宿白怀蒲邰从鄂索咸籍赖卓蔺屠蒙池乔阴郁胥能苍双闻莘党翟谭贡劳逄姬申扶堵冉宰郦雍却璩桑桂濮牛寿通边扈燕冀郏浦尚农温别庄晏柴瞿阎充慕连茹习宦艾鱼容向古易慎戈廖庾终暨居衡步都耿满弘匡国文寇广禄阙东欧殳沃利蔚越夔隆师巩厍聂晁勾敖融冷訾辛阚那简饶空曾毋沙乜养鞠须丰巢关蒯相查后荆红游竺权逯盖益桓公"
			if strings.ContainsRune(commonSurnames, runes[0]) {
				// 常见电气词汇首字白名单（如 断、隔、电、变、母、接、保、控、信、温、储、合、分、遥、光、网、屏、柜、端、辅、指、按、旋、转、零、交、直、智、逆、轴、加、电、差、过、低、高、防、避、熔、开、闭、联、并、进、出、馈、备、公、远、就、手、自、跳、警、故、障、投、退、复、归、校、计、测、量）
				elecChars := "断隔电变母接保控信温储合分遥光网屏柜端辅指按旋转零交直智逆轴加差过低高防避熔开闭联并进出馈备公远就手自跳警故障投退复归校计测量相线流压器刀闸源表灯锁扇机室板盒排槽桥架缆芯套管孔座端子回路主副数模"
				hasElecChar := false
				for _, r := range runes {
					if strings.ContainsRune(elecChars, r) {
						hasElecChar = true
						break
					}
				}
				if !hasElecChar {
					return false
				}
			}
		}
	}

	// 9. 排除纯数字、尺寸标注、标高、坐标或纯符号
	hasAlphaOrHan := false
	digits := 0
	for _, r := range runes {
		if unicode.Is(unicode.Han, r) || unicode.IsLetter(r) {
			hasAlphaOrHan = true
		} else if unicode.IsDigit(r) {
			digits++
		}
	}
	if !hasAlphaOrHan {
		return false
	}
	if float64(digits)/float64(rCount) > 0.40 {
		return false
	}

	// 排除典型纯图纸幅面代号与图例代号（如 A0~A4, G01~G08, D1~D9, 1:100, ±0.000, 2.5平方 等）
	if keywordDrawingCode.MatchString(compact) ||
		keywordDrawingScale.MatchString(compact) ||
		keywordArea.MatchString(compact) ||
		keywordMetric.MatchString(compact) {
		return false
	}

	return true
}

// SchemeInfo 定义每种排版避让方案的元信息
type SchemeInfo struct {
	ID     string `json:"id"`     // "wrap", "width", "mask", "rayfit"
	Name   string `json:"name"`   // "自然折行版", "字宽压缩版", "背景遮罩版", "线框适配版"
	Suffix string `json:"suffix"` // "自然折行版", "字宽压缩版", "背景遮罩版", "线框适配版"
	Tag    string `json:"tag"`    // 简短标签
	Desc   string `json:"desc"`   // 算法机制
	Pros   string `json:"pros"`   // 核心优势
	Cons   string `json:"cons"`   // 注意事项
}

var AvailableSchemes = []SchemeInfo{
	{ID: "smart", Name: "智能排版", Suffix: "智能排版", Tag: "逐处适配 · 可编辑", Desc: "原位优先，有空间就换行，空间不足时有限缩小。", Pros: "按位置调整文字，减少手工排版。", Cons: "边界不明确或空间不足时请复核。"},
	{
		ID:     "wrap",
		Name:   "自然折行版",
		Suffix: "自然折行版",
		Tag:    "按词断行",
		Desc:   "按空格整词平衡折行（\\P 换行，字高 0.85x，字宽 0.85x，TEXT 智能转 MTEXT）",
		Pros:   "平衡两行长度，减轻横向挤压",
		Cons:   "若表格单元格垂直行高极窄，垂直方向需占用 2 行空间",
	},
	{
		ID:     "width",
		Name:   "字宽压缩版",
		Suffix: "字宽压缩版",
		Tag:    "单行优先",
		Desc:   "压缩字宽，极长内容会减小字高，请校对可读性",
		Pros:   "适用于行高较窄的内容",
		Cons:   "长句字体视觉上偏扁瘦，极端长词可能仍有轻微超框",
	},
	{
		ID:     "mask",
		Name:   "背景遮罩版",
		Suffix: "背景遮罩版",
		Tag:    "杂线消隐 · 文字最清爽",
		Desc:   "适度微调字宽与折行，开启 AutoCAD 原生背景遮罩（BackgroundFill 组码 90/63/45）",
		Pros:   "文字下方穿过的管线、引线、剖面杂线自动遮蔽，文字清晰绝不与底图杂线缠绕",
		Cons:   "遮罩范围内的底图线条暂时被掩盖（在 AutoCAD 中移开文字即可显露底线）",
	},
	{
		ID:     "rayfit",
		Name:   "线框适配版",
		Suffix: "线框适配版",
		Tag:    "射线探测 · 边缘感知",
		Desc:   "AutoLISP 沿文字左右发射射线探测最近的图纸竖向边线与表格线框，自适应计算空闲宽度",
		Pros:   "结合几何图线感应，把表格或线框内的每一毫米可用空间利用到极致",
		Cons:   "在超大规模图纸中探测略耗时，极碎的多段线可能探测不全",
	},
}

// activeSchemes 根据设置获取启用的方案列表（保证至少有 1 种方案）
func activeSchemes(s Settings) []SchemeInfo {
	selected := map[string]bool{}
	for _, sc := range s.LayoutSchemes {
		selected[strings.ToLower(strings.TrimSpace(sc))] = true
	}
	var out []SchemeInfo
	for _, info := range AvailableSchemes {
		if selected[info.ID] {
			out = append(out, info)
		}
	}
	if len(out) == 0 {
		out = append(out, AvailableSchemes[0]) // 默认 smart
	}
	return out
}

// balanceWrapEnglish 将英文工程短语按真实 CAD 视觉宽度与排版美学进行平衡断行（先掩码 MTEXT 格式码，绝不在 {\fTimes New Roman;...} 等字体名内部误插 \P）
func balanceWrapEnglish(s string) (string, int) {
	s = strings.TrimSpace(s)
	if s == "" {
		return s, 1
	}
	if strings.Contains(s, "\r\n") || strings.Contains(s, "\n") {
		s = strings.NewReplacer("\r\n", `\P`, "\n", `\P`).Replace(s)
	}
	if strings.Contains(s, `\P`) {
		n := strings.Count(s, `\P`) + 1
		return s, max(2, n)
	}

	m := mask(s)
	core := strings.TrimSpace(m.Core)
	if core == "" {
		return s, 1
	}

	// 计算片段在还原格式占位符后的真实 CAD 物理视觉宽度
	chunkVis := func(chunk string) float64 {
		rendered := phRe.ReplaceAllStringFunc(chunk, func(tok string) string {
			var idx int
			if _, err := fmt.Sscanf(tok, "⟦%d⟧", &idx); err == nil && idx >= 0 && idx < len(m.Toks) {
				return plain(m.Toks[idx])
			}
			return " "
		})
		return cadVisualWidth(rendered)
	}

	// 清理词尾标点以便识别悬空介词/连词
	isDanglingEnd := func(w string) bool {
		upper := strings.ToUpper(strings.Trim(w, ",;:"))
		switch upper {
		case "OF", "FOR", "TO", "IN", "ON", "AT", "BY", "WITH", "FROM",
			"AND", "OR", "THE", "A", "AN", "AS", "PER", "VS", "&", "-", "/":
			return true
		}
		return false
	}
	isCleanStart := func(w string) bool {
		upper := strings.ToUpper(strings.Trim(w, ",;:"))
		switch upper {
		case "FOR", "WITH", "AND", "&", "OR", "IN", "ON", "OF", "TO", "BY":
			return true
		}
		return false
	}

	// 评估多行划分的综合视觉美学代价（越低越好）
	evalLines := func(segs []string) (cost, maxW float64) {
		ws := make([]float64, len(segs))
		minW := 1e9
		for i, seg := range segs {
			w := chunkVis(seg)
			ws[i] = w
			if w > maxW {
				maxW = w
			}
			if w < minW {
				minW = w
			}
		}
		cost = maxW - minW
		// 若各行中有明显的长行 (>=10) 却拖着极短孤儿词 (<4.2)，加惩罚
		if maxW >= 10.0 && minW < 4.2 {
			cost += 3.8
		}
		for i, seg := range segs {
			flds := strings.Fields(seg)
			if len(flds) == 0 {
				cost += 20.0
				continue
			}
			if i < len(segs)-1 && isDanglingEnd(flds[len(flds)-1]) {
				cost += 3.4
			}
			if i > 0 && isCleanStart(flds[0]) {
				cost -= 0.9
			}
		}
		return cost, maxW
	}

	totalVis := chunkVis(core)
	words := strings.Fields(core)
	if len(words) <= 1 {
		// 单个无空格超长复合词（如 PROTECTION/MONITORING/CONTROL 或 SELF-SYNCHRONIZATION），尝试按斜杠/连字符切分
		if strings.Contains(core, "/") && totalVis >= 14.0 && !strings.Contains(core, "⟦") {
			parts := strings.Split(core, "/")
			if len(parts) >= 2 {
				bestDiff := 1e9
				bestK := -1
				for k := 1; k < len(parts); k++ {
					l1 := strings.Join(parts[:k], "/") + "/"
					l2 := strings.Join(parts[k:], "/")
					// 两段都需要有足够的实际英文字符（避免切碎 1/2kV 等编号）
					if len(wordRe.FindAllString(l1, -1)) > 0 && len(wordRe.FindAllString(l2, -1)) > 0 &&
						chunkVis(l1) >= 4.5 && chunkVis(l2) >= 4.5 {
						d := chunkVis(l1) - chunkVis(l2)
						if d < 0 {
							d = -d
						}
						if d < bestDiff {
							bestDiff = d
							bestK = k
						}
					}
				}
				if bestK > 0 {
					wrappedCore := strings.Join(parts[:bestK], "/") + `/\P` + strings.Join(parts[bestK:], "/")
					if out, ok := unmask(m, wrappedCore); ok {
						return out, 2
					}
				}
			}
		}
		if strings.Contains(core, "-") && totalVis >= 18.0 && !strings.Contains(core, "⟦") {
			parts := strings.Split(core, "-")
			if len(parts) >= 2 {
				bestDiff := 1e9
				bestK := -1
				for k := 1; k < len(parts); k++ {
					l1 := strings.Join(parts[:k], "-") + "-"
					l2 := strings.Join(parts[k:], "-")
					if len([]rune(strings.TrimSpace(l1))) >= 4 && len([]rune(strings.TrimSpace(l2))) >= 4 &&
						len(wordRe.FindAllString(l1, -1)) > 0 && len(wordRe.FindAllString(l2, -1)) > 0 {
						d := chunkVis(l1) - chunkVis(l2)
						if d < 0 {
							d = -d
						}
						if d < bestDiff {
							bestDiff = d
							bestK = k
						}
					}
				}
				if bestK > 0 {
					wrappedCore := strings.Join(parts[:bestK], "-") + `-\P` + strings.Join(parts[bestK:], "-")
					if out, ok := unmask(m, wrappedCore); ok {
						return out, 2
					}
				}
			}
		}
		return s, 1
	}

	if utf8.RuneCountInString(plain(s)) < 9 && totalVis < 11.5 {
		return s, 1
	}

	// 1. 寻找最佳 2 行方案
	bestCost2 := 1e9
	bestMaxW2 := 1e9
	bestSplit2 := []string{}
	for k := 1; k < len(words); k++ {
		cand := []string{strings.Join(words[:k], " "), strings.Join(words[k:], " ")}
		c, mw := evalLines(cand)
		if c < bestCost2 {
			bestCost2 = c
			bestMaxW2 = mw
			bestSplit2 = cand
		}
	}

	chosen := bestSplit2
	chosenCost := bestCost2
	chosenMaxW := bestMaxW2

	// 2. 长短语（>=4词 且 总宽度 > 44 或 > 36字）评估 3 行视觉平衡方案
	if len(words) >= 4 && (totalVis > 44.0 || len(core) > 36) {
		bestCost3 := 1e9
		bestMaxW3 := 1e9
		bestSplit3 := []string{}
		for i := 1; i < len(words)-1; i++ {
			for j := i + 1; j < len(words); j++ {
				cand := []string{
					strings.Join(words[:i], " "),
					strings.Join(words[i:j], " "),
					strings.Join(words[j:], " "),
				}
				c, mw := evalLines(cand)
				if c < bestCost3 {
					bestCost3 = c
					bestMaxW3 = mw
					bestSplit3 = cand
				}
			}
		}
		if len(bestSplit3) == 3 && ((bestMaxW2 > 30.0 && bestCost3 <= 16.0) || bestMaxW3 < bestMaxW2*0.72) {
			chosen = bestSplit3
			chosenCost = bestCost3
			chosenMaxW = bestMaxW3
		}
	}

	// 3. 超长注释（>=6词 且 总视觉宽 > 78）评估 4 行方案（贪心+局部搜索避免 O(n^3) 开销）
	if len(words) >= 6 && totalVis > 78.0 {
		target := totalVis / 4.0
		var cuts []int
		acc := ""
		for i := 0; i < len(words)-1; i++ {
			if acc == "" {
				acc = words[i]
			} else {
				acc += " " + words[i]
			}
			nextAcc := acc + " " + words[i+1]
			if len(cuts) < 3 && chunkVis(nextAcc) > target*1.08 && len(words)-1-i >= 3-len(cuts) {
				cuts = append(cuts, i+1)
				acc = ""
			}
		}
		if len(cuts) == 3 {
			// 在贪心切点附近 ±1 微调寻优（最多 27 次组合）
			bestCost4 := chosenCost
			bestMaxW4 := chosenMaxW
			var bestSplit4 []string
			for d0 := -1; d0 <= 1; d0++ {
				c0 := cuts[0] + d0
				if c0 < 1 || c0 >= len(words)-2 {
					continue
				}
				for d1 := -1; d1 <= 1; d1++ {
					c1 := cuts[1] + d1
					if c1 <= c0 || c1 >= len(words)-1 {
						continue
					}
					for d2 := -1; d2 <= 1; d2++ {
						c2 := cuts[2] + d2
						if c2 <= c1 || c2 >= len(words) {
							continue
						}
						cand := []string{
							strings.Join(words[:c0], " "),
							strings.Join(words[c0:c1], " "),
							strings.Join(words[c1:c2], " "),
							strings.Join(words[c2:], " "),
						}
						c, mw := evalLines(cand)
						if mw < bestMaxW4*0.85 && c < bestCost4+6.0 {
							bestCost4 = c
							bestMaxW4 = mw
							bestSplit4 = cand
						}
					}
				}
			}
			if len(bestSplit4) == 4 {
				chosen = bestSplit4
			}
		}
	}

	if len(chosen) < 2 {
		return s, 1
	}
	wrappedCore := strings.Join(chosen, `\P`)
	if out, ok := unmask(m, wrappedCore); ok {
		return out, len(chosen)
	}
	return s, 1
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func maxLineVisualWidth(s string) float64 {
	norm := strings.ReplaceAll(s, "\n", `\P`)
	parts := strings.Split(norm, `\P`)
	maxW := 0.0
	for _, p := range parts {
		w := cadVisualWidth(plain(strings.TrimSpace(p)))
		if w > maxW {
			maxW = w
		}
	}
	if maxW <= 0 {
		return cadVisualWidth(plain(s))
	}
	return maxW
}

// calcSingleLineFit 针对单行文字（width 方案、单长词或块内单行文字）联合计算字宽系数 wf 与字高系数 hf，
// 确保单行英文物理总长 widthRatio * wf * hf 严格收敛在原中文格宽以内
func calcSingleLineFit(widthRatio, baseWF float64) (wf float64, hf float64) {
	if baseWF <= 0.3 || baseWF > 1.0 {
		baseWF = 0.85
	}
	wf = baseWF
	hf = 1.0
	if widthRatio <= 1.08 {
		return wf, 1.0
	}
	// 先压窄字宽因子（最低可至 0.42，略留 2% 呼吸边距防压右侧框线）
	targetWF := 0.98 / widthRatio
	if targetWF < wf {
		wf = clampFloat(targetWF, 0.42, wf)
	}
	// 若压窄字宽后总物理宽度仍大于原格宽（如窄表格里的超长词 2.8x~4.5x），联动缩减字高 (0.58 ~ 0.95)
	remRatio := widthRatio * wf
	if remRatio > 0.99 {
		hf = clampFloat(0.98/remRatio, 0.58, 0.95)
	}
	return wf, hf
}

// calcWrappedFit 针对折行后的多行文字，综合最长单行水平宽比 lineRatio 与总行数动态计算 wf 与 hf
func calcWrappedFit(wrapped, dst string, widthRatio float64, lines int, preset float64) (wf float64, hf float64) {
	totalVis := maxFloat(1.0, cadVisualWidth(plain(dst)))
	maxLineVis := maxLineVisualWidth(wrapped)
	lineRatio := widthRatio * (maxLineVis / totalVis)

	if lines >= 4 {
		hf = 0.60
	} else if lines == 3 {
		hf = 0.66
		if lineRatio > 1.45 {
			hf = 0.64
		}
	} else {
		hf = 0.76
		if lineRatio > 1.45 {
			hf = 0.70
		}
	}
	wf = minFloat(preset, 0.84)
	if lineRatio*hf*wf > 0.98 {
		wf = clampFloat(0.96/(lineRatio*hf), 0.44, wf)
	}
	// 二次收敛保护：若压至 0.44 水平仍溢出单元格，适度按比例降低字高以消除右溢
	if lineRatio*hf*wf > 1.0 {
		minHF := 0.56
		if lines >= 3 {
			minHF = 0.50
		}
		hf = clampFloat(0.98/(lineRatio*wf), minHF, hf)
	}
	return wf, hf
}

// formatForScheme 为指定的排版方案生成最终文本、字宽比率、字高比率和模式
func formatForScheme(scheme string, dst string, widthRatio float64, baseWF float64, s Settings) (outText string, wf float64, hf float64, mode string) {
	preset := s.WidthPreset
	if preset <= 0.3 || preset > 1.0 {
		preset = 0.85
	}
	switch scheme {
	case "wrap": // 方案一：面积守恒与自然折行版
		if widthRatio >= 1.32 {
			wrapped, lines := balanceWrapEnglish(dst)
			if lines >= 2 {
				w, h := calcWrappedFit(wrapped, dst, widthRatio, lines, preset)
				return wrapped, w, h, "wrap"
			}
		}
		w, h := calcSingleLineFit(widthRatio, baseWF)
		return dst, w, h, "wrap"

	case "width": // 方案二：智能字宽压缩版（单行不折行，联合压缩字宽与适度字高确保不超框）
		w, h := calcSingleLineFit(widthRatio, baseWF)
		return dst, w, h, "width"

	case "mask": // 方案三：文字背景遮罩清爽版
		if widthRatio >= 1.32 {
			wrapped, lines := balanceWrapEnglish(dst)
			if lines >= 2 {
				w, h := calcWrappedFit(wrapped, dst, widthRatio, lines, preset)
				return wrapped, w, h, "mask"
			}
		}
		w, h := calcSingleLineFit(widthRatio, baseWF)
		return dst, w, h, "mask"

	case "rayfit": // 方案四：线框射线边界自适应版
		if widthRatio >= 1.50 {
			wrapped, lines := balanceWrapEnglish(dst)
			if lines >= 2 {
				w, h := calcWrappedFit(wrapped, dst, widthRatio, lines, preset)
				return wrapped, w, h, "rayfit"
			}
		}
		w, h := calcSingleLineFit(widthRatio, baseWF)
		return dst, w, h, "rayfit"

	default:
		w, h := calcSingleLineFit(widthRatio, baseWF)
		return dst, w, h, "width"
	}
}

// AvailableSchemesEnZh 定义英译中（EN -> ZH）的排版方案
var AvailableSchemesEnZh = []SchemeInfo{
	{ID: "smart", Name: "智能排版", Suffix: "智能排版", Tag: "保留段落 · 可编辑", Desc: "尽量保留原有位置和分段，按边框尝试折行或有限缩小。", Pros: "特别适合带编号说明、回路名称和表格。", Cons: "边界不明确或字数过多时需按清单复核。"},
	{
		ID:     "unbreak",
		Name:   "智能合流版",
		Suffix: "智能合流版",
		Tag:    "多行合并 · 告别碎词",
		Desc:   "将原英文因长度太长而折成的多行智能合流为单行，标准字高 1.0x，字宽 1.0x",
		Pros:   "中文阅读最自然流畅，彻底消除‘每行两三个汉字’的竖条碎行难看现象",
		Cons:   "如果单元格原本属于极窄的高竖条格子，合并为单行后水平方向可能略宽",
	},
	{
		ID:     "center",
		Name:   "居中对齐版",
		Suffix: "居中对齐版",
		Tag:    "端正居中 · 左右对称",
		Desc:   "保持原字高与单行，将对齐点自动转为 MiddleCenter 居中对齐，左右留白均匀对称",
		Pros:   "端正严谨，消除中文缩在左下角的空荡感，在表格单元格与标题栏中视觉效果最佳",
		Cons:   "对于左对齐的技术要求或施工注释段落，居中可能会破坏段落整齐度",
	},
	{
		ID:     "expand",
		Name:   "饱满填补版",
		Suffix: "饱满填补版",
		Tag:    "字高微提 · 消除空旷",
		Desc:   "中文总面积偏小时适度将字高提升至 1.15x，字宽设为 1.05x，优雅填充原英文大框",
		Pros:   "视觉饱满有张力，消除大图框内小字体的空旷感",
		Cons:   "若原图纸上下线距极为扁窄，字高微增可能逼近上下标线",
	},
	{
		ID:     "asis",
		Name:   "原位保真版",
		Suffix: "原位保真版",
		Tag:    "位置保真 · 零几何干涉",
		Desc:   "原英文在第几词换行，中文按对应词位换行，基准点与字高 100% 原样保留",
		Pros:   "对原图图元属性零侵入，最安全保守",
		Cons:   "留白偏多，折行位置受英文影响可能不符合中文习惯",
	},
}

// activeSchemesEnZh 根据设置获取启用的英译中方案列表（保证至少有 1 种方案）
func activeSchemesEnZh(s Settings) []SchemeInfo {
	selected := map[string]bool{}
	for _, sc := range s.LayoutSchemesEnZh {
		selected[strings.ToLower(strings.TrimSpace(sc))] = true
	}
	var out []SchemeInfo
	for _, info := range AvailableSchemesEnZh {
		if selected[info.ID] {
			out = append(out, info)
		}
	}
	if len(out) == 0 {
		out = append(out, AvailableSchemesEnZh[0]) // 默认 smart
	}
	return out
}

func isASCIIAlnum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

// unbreakZh 智能合并英译中多行断行（中文间无缝拼接，相邻均为 ASCII 字母/数字时补空格防粘连）
func unbreakZh(s string) string {
	// Lower-case \p...; is an MTEXT paragraph property, not a line break.
	if strings.Contains(s, `\p`) || strings.Contains(s, `\\`) || strings.Contains(s, "%<") || strings.Contains(s, `:\`) {
		return s
	}
	s = strings.NewReplacer("\r\n", `\P`, "\n", `\P`, "\r", `\P`).Replace(s)
	if !strings.Contains(s, `\P`) {
		return strings.TrimSpace(s)
	}
	parts := strings.Split(s, `\P`)
	var b strings.Builder
	var lastRune rune
	hasLast := false
	for _, p := range parts {
		seg := strings.TrimSpace(p)
		if seg == "" {
			continue
		}
		firstRune, _ := utf8.DecodeRuneInString(seg)
		if hasLast && isASCIIAlnum(lastRune) && isASCIIAlnum(firstRune) {
			b.WriteByte(' ')
		}
		b.WriteString(seg)
		lastRune, _ = utf8.DecodeLastRuneInString(seg)
		hasLast = true
	}
	return b.String()
}

// formatForSchemeEnZh 为指定的英译中排版方案生成最终文本、字宽比率、字高比率和模式
func formatForSchemeEnZh(scheme string, rawSrc string, dst string, s Settings) (outText string, wf float64, hf float64, mode string) {
	dst = strings.TrimSpace(dst)
	switch scheme {
	case "smart":
		return smartLayoutText(rawSrc, dst, false)
	case "unbreak": // 方案一：智能合流单行版
		return unbreakZh(dst), 1.0, 1.0, "unbreak"

	case "center": // 方案二：居中对齐版
		return unbreakZh(dst), 1.0, 1.0, "center"

	case "expand": // 方案三：饱满填补版
		return unbreakZh(dst), 1.05, 1.15, "expand"

	case "asis": // 方案四：原位保真版
		return dst, 1.0, 1.0, "asis"

	default:
		return unbreakZh(dst), 1.0, 1.0, "unbreak"
	}
}
