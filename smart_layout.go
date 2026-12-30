package main

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// smartLayoutText sends the complete translation, never a clipped or pre-scaled
// approximation. Only AutoCAD knows the actual font, object type and cell size.
// A hint is the ordinal of an ASCII space (one-based), not a byte offset.
// This also works with Unicode text and older AutoLISP engines using \U+xxxx.
func smartLayoutText(src, dst string, singleOnly bool) (string, float64, float64, string) {
	if strings.ContainsRune(dst, '\r') {
		dst = strings.ReplaceAll(strings.ReplaceAll(dst, "\r\n", "\n"), "\r", "\n")
	}
	if singleOnly {
		// Do not strip lower-case \p...; (a paragraph style, not a line break).
		dst = strings.ReplaceAll(dst, "\n", " ")
		// A literal path such as D:\Power is ordinary single-line text.
		if !strings.Contains(dst, `:\`) && !strings.Contains(dst, `\\`) {
			dst = strings.ReplaceAll(dst, `\P`, " ")
		}
		return dst, 1, 1, "smart-single"
	}
	dst = strings.ReplaceAll(dst, "\n", `\P`)
	// Preserve explicitly formatted paragraphs and fields. A guessed wrap
	// inside an MTEXT font name, inline parameter, or field can corrupt it.
	if strings.ContainsAny(dst, "\\{}\t") || strings.Contains(dst, "%<") ||
		strings.Contains(src, `\P`) || strings.Contains(src, "%<") {
		return dst, 1, 1, "smart"
	}
	if cut := smartWordBreak(dst); cut != 0 {
		return dst, 1, 1, "smart:" + strconv.Itoa(cut)
	}
	if lines := smartHanLines(dst); lines != "" {
		// A legacy Core Console may count Unicode as literal \U+xxxx
		// sequences. Supply both alternatives instead of a byte offset.
		return dst, 1, 1, "smart:H" + encodeRepl(lines)
	}
	return dst, 1, 1, "smart"
}

// Suggest a split at a Chinese phrase boundary. Do not invent spaces in
// identifiers, divide values from units, or break inside parentheses.
func smartHanLines(s string) string {
	if len(s) < 18 || len(s) > 180 || strings.ContainsAny(s, "\\{}% \t\r\n") || !hasCJK(s) {
		return ""
	}
	r := []rune(s)
	if len(r) < 6 || len(r) > 54 {
		return ""
	}
	terms := []string{"电流互感器", "电压互感器", "电能质量", "直流电源", "交流电源", "电缆沟", "控制电源", "光伏组件", "光纤配线架", "监控系统", "断路器", "隔离开关", "逆变器", "变压器", "电压等级", "开关量", "继电保护", "电气二次", "防孤岛", "端子排", "接线图", "原理图", "交换机", "通讯管理机", "通信管理机", "不间断电源", "蓄电池", "保护装置", "跳闸回路", "合闸回路", "变电站", "避雷器", "接地开关", "开关柜", "配电柜", "检测装置", "通信接口", "通信网络", "千伏", "千瓦", "毫米"}
	guards := make([]bool, len(r)+1)
	bonus := make([]bool, len(r)+1)
	for _, word := range terms {
		count := utf8.RuneCountInString(word)
		for start := 0; start < len(s); {
			j := strings.Index(s[start:], word)
			if j < 0 {
				break
			}
			j += start
			i := utf8.RuneCountInString(s[:j])
			for k := i + 1; k < i+count; k++ {
				guards[k] = true
			}
			bonus[i] = true
			bonus[i+count] = true
			start = j + len(word)
		}
	}
	depth, best := 0, 0
	score := math.Inf(1)
	for i := 1; i < len(r)-1; i++ {
		switch r[i-1] {
		case '（', '(', '[', '【':
			depth++
		case '）', ')', ']', '】':
			if depth > 0 {
				depth--
			}
		}
		if depth != 0 || i < 2 || guards[i] || !unicode.Is(unicode.Han, r[i-1]) || !unicode.Is(unicode.Han, r[i]) {
			continue
		}
		if !bonus[i] && i%2 != 0 {
			continue
		}
		left, right := cadVisualWidth(string(r[:i])), cadVisualWidth(string(r[i:]))
		if math.Min(left, right) < .35*math.Max(left, right) {
			continue
		}
		cost := math.Abs(left - right)
		if bonus[i] {
			cost -= 3
		}
		if cost < score {
			score, best = cost, i
		}
	}
	if best == 0 {
		return ""
	}
	return string(r[:best]) + `\P` + string(r[best:])
}

var smartUnit = regexp.MustCompile(`(?i)^(?:[μµnumkg]?(?:[avwhzΩf]|w[hpt]|v[ac]?|va[rh]?|varh?|hz|ah|ohm|m[²³23]?|m/s|n·?m|amp|sec|s)|[av]?(?:ac|dc)|[av]_(?:ac|dc)|rpm|bar|pa|kpa|mpa|db|dbm|dbi|kwh|kvah|sq\.?mm|[kmgt]?b(?:it)?(?:ps|/s)|[km]?baud|°[cf]?|℃|%)[,;:.]?$`)

// A separate AC/DC suffix belongs to the preceding voltage or current.
// Require a value too so that ordinary phrases such as "a DC supply" remain breakable.
var smartPowerUnit = regexp.MustCompile(`(?i)^[μµnumkg]?[av]$`)

func smartNumberedLabel(s string) bool {
	switch strings.TrimLeft(s, "-+=") {
	case "XT", "XJ", "XP", "XS", "QF", "QS", "FU", "KM", "KA", "KT",
		"CT", "PT", "VT", "RS", "IP", "IK", "IEC", "IEEE", "ISO", "GB", "GB/T", "DL/T":
		return true
	}
	return false
}

// smartWordBreak proposes a balanced two-line layout in a single linear pass.
// Only existing spaces can be replaced; never divide an equipment identifier,
// a parenthesized circuit number, a dimension, or a value and its unit.
func smartWordBreak(s string) int {
	if !strings.Contains(s, " ") || len(s) > 8192 {
		return 0
	}
	words := strings.Split(s, " ")
	total := cadVisualWidth(s)
	left, best, split, depth := 0.0, math.Inf(1), 0, 0
	space := cadVisualWidth(" ")
	for i, word := range words[:len(words)-1] {
		next := words[i+1]
		if i != 0 {
			left += space
		}
		left += cadVisualWidth(word)
		for _, ch := range word {
			switch ch {
			case '(', '[', '（', '【':
				depth++
			case ')', ']', '）', '】':
				if depth > 0 {
					depth--
				}
			}
		}
		right := total - left - space
		if depth != 0 || word == "" || next == "" || left < 1 || right < 1 {
			continue
		}
		if !smartSeparable(word, next) {
			continue
		}
		if i > 0 && smartPowerUnit.MatchString(word) && strings.IndexFunc(words[i-1], unicode.IsDigit) >= 0 {
			suffix := strings.TrimRight(next, ",;:.")
			if strings.EqualFold(suffix, "AC") || strings.EqualFold(suffix, "DC") {
				continue
			}
		}
		cost := math.Abs(left - right)
		switch strings.ToUpper(word) {
		case "A", "AN", "FOR", "FROM", "AND", "WITH", "OF", "TO", "BY", "AT", "THE", "IN", "ON", "OR":
			cost += 3.5
		}
		if cost < best {
			best, split = cost, i+1
		}
	}
	return split
}

func smartSeparable(left, right string) bool {
	const connectors = "-/×+±~–—*=:."
	l, r := strings.ToUpper(left), strings.ToUpper(right)
	if l == "X" || r == "X" || l == "NO" || l == "NO." || l == "N°" || l == "Nº" || l == "№" ||
		strings.TrimRight(left, connectors) != left || strings.TrimLeft(right, connectors+",;)]") != right {
		return false
	}
	// Require an actual number after a recognized tag. Do not couple every
	// short English word to a following number, or adjacent rated values.
	digit := strings.IndexFunc(right, unicode.IsDigit)
	if ((l == "AC" || l == "DC") && digit >= 0) || (digit == 0 && smartNumberedLabel(l)) {
		return false
	}
	if strings.IndexFunc(left, unicode.IsDigit) >= 0 {
		if digit >= 0 || smartUnit.MatchString(right) {
			return false
		}
	}
	return true
}
