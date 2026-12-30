package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// 比较可见的工程数值，避免把 MTEXT 字高、字体名或占位符的序号当成参数。
// 数值按多重集核对，允许翻译引起语序变化，保留重复项。单位不确定时提示人核查。
var (
	engineeringNumber = regexp.MustCompile(`[0-9]+(?:[.,][0-9]+)?`)
	engineeringUnit   = regexp.MustCompile(`(?i)^\s*(千伏安|千瓦时|千伏|毫伏|伏特?|千安|毫安|安培?|千瓦|瓦特?|千欧|欧姆|赫兹|千米|毫米|厘米|米|千赫|mm²|k?Ω|(?:kwh|kva|mva|kv|mv|v|ma|ka|a|kw|mw|w|hz|khz|mm|km|cm|m|kohm|ohm)\b|%)`)
	drawingTag        = regexp.MustCompile(`(?i)\b(?:[0-9]+)?(?:QF|QS|XT|X|KA|KM|KT|K|FU|FR|CT|VT|PT|TA|TV|UPS|PLC|SPD|IP|HL|SA|SB|PE|TB|TC|IEC|GB/T|GB)[ -]?[0-9]+(?:[-.:/][0-9]+)*[A-Z]?\b`)
	areaUnit          = regexp.MustCompile(`(?i)mm\^?2\b`)
	productSign       = regexp.MustCompile(`([0-9])\s*[xX*]\s*([0-9])`)
	numberGroup       = regexp.MustCompile(`([0-9]),([0-9]{3})(?:\b|$)`)
	// DC-110V 和 +110V/-110V 中的负号有时紧跟在 C 或斜杠后。
	negativeValue = regexp.MustCompile(`(?:^|[^A-Za-z0-9./-])-\s*[0-9]|(?i:(?:\bdc|/)-` + voltageValue + `)`)
	digitsOnly    = regexp.MustCompile(`[0-9]+`)
	engSymbols    = strings.NewReplacer("−", "-", "–", "-", "×", "x", "✕", "x", "Φ", "Ø", "φ", "Ø", "⌀", "Ø", "≤", "<=", "≥", ">=", "平方毫米", "mm²", "㎟", "mm²", "㎜", "mm")
)

type quantityUnit struct {
	group string
	shift int
}

var quantityUnits = map[string]quantityUnit{
	"v": {"V", 0}, "伏": {"V", 0}, "伏特": {"V", 0}, "kv": {"V", 3}, "千伏": {"V", 3}, "毫伏": {"V", -3},
	"a": {"A", 0}, "安": {"A", 0}, "安培": {"A", 0}, "ka": {"A", 3}, "千安": {"A", 3}, "ma": {"A", -3}, "毫安": {"A", -3},
	"w": {"W", 0}, "瓦": {"W", 0}, "瓦特": {"W", 0}, "kw": {"W", 3}, "千瓦": {"W", 3}, "mw": {"W", 6},
	"kva": {"VA", 3}, "千伏安": {"VA", 3}, "mva": {"VA", 6}, "kwh": {"Wh", 3}, "千瓦时": {"Wh", 3},
	"hz": {"Hz", 0}, "赫兹": {"Hz", 0}, "khz": {"Hz", 3}, "千赫": {"Hz", 3},
	"ω": {"Ω", 0}, "ohm": {"Ω", 0}, "欧姆": {"Ω", 0}, "kω": {"Ω", 3}, "kohm": {"Ω", 3}, "千欧": {"Ω", 3},
	"m": {"m", 0}, "米": {"m", 0}, "mm": {"m", -3}, "毫米": {"m", -3}, "cm": {"m", -2}, "厘米": {"m", -2}, "km": {"m", 3}, "千米": {"m", 3},
	"mm²": {"mm²", 0}, "%": {"%", 0},
}

// 十进制字符串移位，避免负载、长度和电压换算中的浮点误差。
// 例 0.4 kV 和 400 V 都会记成 4e2。
func quantityNumber(digits string, shift int) string {
	if i := strings.IndexAny(digits, ".,"); i >= 0 {
		shift -= len(digits) - i - 1
		digits = digits[:i] + digits[i+1:]
	}
	digits = strings.TrimLeft(digits, "0")
	if digits == "" {
		return "0"
	}
	m := strings.TrimRight(digits, "0")
	return fmt.Sprintf("%se%d", m, shift+len(digits)-len(m))
}

type drawingQuantities struct {
	numbers, dimensions, tags []string
	withUnits                 int
}

func readDrawingQuantities(text string) drawingQuantities {
	var result drawingQuantities
	for _, loc := range engineeringNumber.FindAllStringIndex(text, -1) {
		digits := text[loc[0]:loc[1]]
		unit := strings.TrimSpace(engineeringUnit.FindString(text[loc[1]:]))
		u := quantityUnits[strings.ToLower(unit)]
		// mV / MV 和 mW / MW 的大小写有工程含义。图纸大写 MV 指兆伏。
		if unit == "mV" {
			u = quantityUnit{"V", -3}
		} else if unit == "MV" {
			u = quantityUnit{"V", 6}
		} else if unit == "mW" {
			u = quantityUnit{"W", -3}
		} else if unit == "MA" {
			// 全大写图纸的 MA 既可能表示毫安，也可能是兆安。缺少上下文不做换算。
			u = quantityUnit{}
		}
		if u.group != "" {
			result.withUnits++
		}
		result.numbers = append(result.numbers, quantityNumber(digits, 0))
		result.dimensions = append(result.dimensions, u.group+":"+quantityNumber(digits, u.shift))
	}
	for _, tag := range drawingTag.FindAllString(text, -1) {
		result.tags = append(result.tags, strings.ToUpper(strings.ReplaceAll(tag, " ", "")))
	}
	slices.Sort(result.tags)
	slices.Sort(result.numbers)
	slices.Sort(result.dimensions)
	return result
}

func engineeringText(s string) string {
	if strings.ContainsAny(s, "\\{}%<^\t") {
		s = plain(s)
	}
	if hasFull(s) {
		s = fullToHalf(s)
	}
	if !strings.ContainsAny(s, "0123456789") {
		return s
	}
	s = areaUnit.ReplaceAllString(engSymbols.Replace(s), "mm²")
	// 220 VAC / 220VDC 和 AC 220 V / DC 220 V 都要同时核对电源种类和量值。
	if strings.ContainsAny(s, "Vv") && strings.ContainsAny(s, "Cc") {
		s = voltageKind.ReplaceAllString(s, "$1 $2")
	}
	// 3×4×2.5 与 3 x 4 x 2.5 都是乘积，不能把 x4 识别成端子。
	if strings.ContainsAny(s, "xX*") {
		for i := 0; i < 2; i++ {
			s = productSign.ReplaceAllString(s, "$1×$2")
		}
	}
	return s
}

func parameterFlag(src, dst string) string {
	if src == dst {
		return ""
	}
	a, b := engineeringText(src), engineeringText(dst)
	if a == b {
		return ""
	}
	if polarityReversed(a, b) {
		return "参数变动"
	}
	issue := supplyFlag(a, b)
	if issue == "参数变动" || !strings.ContainsAny(a, "0123456789") && !strings.ContainsAny(b, "0123456789") {
		return issue
	}
	wire := strings.Contains(a, "-") && wireLabel.MatchString(a)
	if wire {
		a, b = normalizeWireGroups(a), normalizeWireGroups(b)
	}
	s, t := readDrawingQuantities(a), readDrawingQuantities(b)
	if len(s.tags) > 0 && !slices.Equal(s.tags, t.tags) {
		return "参数变动"
	}
	// “端子号 01”是标识，不能像数值一样去零。仅限明确的独立端子号，
	// 不把端子数量、设备序号、日期、图表标题等当成端子号。
	if len(s.numbers) == 1 && strings.Contains(a, "0") && numberedTerminal.MatchString(a) && digitsOnly.FindString(a) != digitsOnly.FindString(b) {
		return "参数变动"
	}
	// 合法单位换算可能改变数值。仅在原数值未变时核对相连数字的相对位置。
	if len(s.numbers) >= 2 && slices.Equal(s.numbers, t.numbers) {
		if mark := compositeFlag(a, b, wire); mark == "参数变动" {
			return mark
		} else if mark != "" {
			issue = mark
		}
	}
	if !slices.Equal(s.dimensions, t.dimensions) {
		if translated, ok := matchDrawingPattern(src, "zh2en"); ok && strings.EqualFold(translated, dst) {
			return ""
		}
		if strings.ContainsAny(a+b, ",") {
			// 千位分隔、十进制逗号和枚举项目均可能使用逗号，歧义时只提示复核。
			if slices.Equal(digitsOnly.FindAllString(a, -1), digitsOnly.FindAllString(b, -1)) ||
				slices.Equal(readDrawingQuantities(numberGroup.ReplaceAllString(a, "$1$2")).numbers, readDrawingQuantities(numberGroup.ReplaceAllString(b, "$1$2")).numbers) {
				return "参数待核"
			}
		}
		// 数值明确缺失、替换，或者两侧都明确标注了单位却量值不等。
		if len(s.numbers) > 0 && (!slices.Equal(s.numbers, t.numbers) || (s.withUnits > 0 && s.withUnits == t.withUnits)) {
			return "参数变动"
		}
		return "参数待核"
	}
	if len(s.numbers) > 0 {
		if len(s.numbers) == 1 && strings.ContainsAny(a, "<>") && limitReversed(a, b) {
			return "参数变动"
		}
		if len(negativeValue.FindAllString(a, -1)) != len(negativeValue.FindAllString(b, -1)) {
			if strings.ContainsAny(a+b, "°℃") {
				return "参数变动"
			}
			return "参数待核"
		}
		for _, sym := range []string{"±", "Ø", "<=", ">=", "-"} {
			if strings.Count(a, sym) != strings.Count(b, sym) {
				return "参数待核"
			}
		}
	}
	return issue
}

// 保护 AutoCAD 字段。对象属性可包含嵌套的 %<...>%，按成对标记扫描；
// 未闭合时保守地把后半段全部保留，避免把对象 ID 和内部表达式交给模型。
func drawingFieldPositions(raw string) [][2]int {
	if !strings.Contains(raw, "%<") {
		return nil
	}
	var out [][2]int
	start, depth := 0, 0
	for i := 0; i+1 < len(raw); i++ {
		switch raw[i : i+2] {
		case "%<":
			if depth == 0 {
				start = i
			}
			depth++
			i++
		case ">%":
			if depth > 0 {
				depth--
				if depth == 0 {
					out = append(out, [2]int{start, i + 2})
				}
				i++
			}
		}
	}
	if depth > 0 {
		out = append(out, [2]int{start, len(raw)})
	}
	return out
}

func maskedCodePositions(raw string) [][]int {
	if !strings.ContainsAny(raw, "\\{}%<^\t") {
		return nil
	}
	fields := drawingFieldPositions(raw)
	if len(fields) == 0 {
		return codeRe.FindAllStringIndex(raw, -1)
	}
	var locs [][]int
	start := 0
	addCodes := func(end int) {
		for _, l := range codeRe.FindAllStringIndex(raw[start:end], -1) {
			locs = append(locs, []int{start + l[0], start + l[1]})
		}
	}
	for _, f := range fields {
		addCodes(f[0])
		locs = append(locs, []int{f[0], f[1]})
		start = f[1]
	}
	addCodes(len(raw))
	return locs
}

// 普通的直径、角度和正负号允许用 AutoCAD 符号表示。其余控制码必须来自原图，
// 连出现顺序也要一致，防止新增 MTEXT 样式、断行、字段或尺寸占位符。
func drawingControlSequence(raw string) []string {
	var codes []string
	for _, loc := range maskedCodePositions(raw) {
		c := raw[loc[0]:loc[1]]
		if strings.EqualFold(c, "%%c") || strings.EqualFold(c, "%%p") || strings.EqualFold(c, "%%d") {
			continue
		}
		codes = append(codes, c)
	}
	return codes
}

func hasFormatIssue(e *Entry) bool {
	return e.PHFail || strings.ContainsAny(e.Dst, "⟦⟧\ufffd\x00\r\n") ||
		strings.Count(e.Src, "\t") != strings.Count(e.Dst, "\t") ||
		!slices.Equal(drawingControlSequence(e.Src), drawingControlSequence(e.Dst)) ||
		strings.Count(e.Src, "%<") != strings.Count(e.Dst, "%<") || strings.Count(e.Src, ">%") != strings.Count(e.Dst, ">%")
}

func translationBlock(e *Entry, allowOriginal bool) string {
	if strings.TrimSpace(e.Dst) == "" {
		if allowOriginal && e.Origin != "人工" {
			return ""
		}
		return "未翻译"
	}
	if hasFormatIssue(e) {
		return "格式码有误，请保留原有的 ⟦n⟧ 并按顺序各写一次"
	}
	if parameterFlag(e.Src, e.Dst) == "参数变动" {
		return "参数变动，请核对极性、交直流电压、变比、编号、限值和单位"
	}
	return ""
}

// 调用方在 GUI、CLI、MCP 最终回写前持有 j.mu。逐条重算，避免旧任务缺少 flags 而绕过。
func validateForWriteLocked(j *Job) error {
	for _, e := range j.Entries {
		if e == nil {
			return fmt.Errorf("任务中存在无效词条，请重新提取")
		}
		if reason := translationBlock(e, j.Engine == "none"); reason != "" {
			return fmt.Errorf("词条 ID %d：%s。请先校对后再生成图纸", e.ID, reason)
		}
	}
	return nil
}

func setReadyForReviewLocked(j *Job) {
	j.Status, j.Err, j.Progress, j.ETA = "waiting_finalize", "", 0.95, "待确认写入"
	j.Stage = "译文已就绪，请校对后确认生成"
	if len(j.Entries) == 0 {
		j.Stage = "没有需要翻译的文字，请检查图纸和翻译方向"
	} else if j.Engine == "none" {
		j.Stage = "已完成词库匹配，未命中的文字将保留原文，请确认"
	} else if err := validateForWriteLocked(j); err != nil {
		j.Stage = err.Error()
	} else if j.AIErrors > 0 {
		j.Stage = "部分译文未完成 AI 复核，请人工校对后再生成"
	}
}

// 熟悉 CAD 的校对员可以粘贴完整的 MTEXT 原码，或只粘贴中间的 \P 等控制码。
// 只接受原文已有的相同序列。其余输入保留为草稿，由确认检查提示修正。
func manualTranslationCore(src, tr string) string {
	tr = strings.TrimSpace(tr)
	if tr == "" || phRe.MatchString(tr) || !strings.ContainsAny(tr, `\{}%<>^`) {
		return tr
	}
	original, candidate := mask(src), mask(tr)
	if !slices.Equal(original.Toks, candidate.Toks) {
		return tr
	}
	pre, suf := strings.TrimSpace(candidate.Pre), strings.TrimSpace(candidate.Suf)
	if pre == "" && suf == "" || pre == strings.TrimSpace(original.Pre) && suf == strings.TrimSpace(original.Suf) {
		return candidate.Core
	}
	return tr
}

// 自动保存允许暂时留空或保留待核内容，确认生成时再严格校验。
// 先一次性核对所有 ID，不能因其中一个 ID 过期而只改掉前半批。
func applyManualEditsLocked(j *Job, edits map[int]string, s Settings) ([][2]string, error) {
	if len(edits) == 0 {
		return nil, nil
	}
	index := make(map[int]*Entry, len(edits))
	for _, e := range j.Entries {
		if e == nil || index[e.ID] != nil {
			return nil, fmt.Errorf("任务词条重复或损坏，请重新载入")
		}
		if _, ok := edits[e.ID]; ok {
			index[e.ID] = e
		}
	}
	for id := range edits {
		if index[id] == nil {
			return nil, fmt.Errorf("没有 ID 为 %d 的词条，请刷新任务后重新校对", id)
		}
	}
	changed := &Job{Direction: j.Direction, Target: j.Target}
	for id, tr := range edits {
		e := index[id]
		tr = manualTranslationCore(e.Src, tr)
		if tr == e.DstCore && !hasFormatIssue(e) {
			continue
		}
		e.AIWidth = 0
		j.setTransWithSettings(e, tr, "人工", 1, "", s)
		changed.Entries = append(changed.Entries, e)
	}
	if j.Status == "waiting_ai" && pendingCountLocked(j) == 0 {
		setReadyForReviewLocked(j)
	}
	return manualMemoryPairsLocked(changed), nil
}
