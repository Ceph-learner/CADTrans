package main

import (
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Only treat an explicit supply type as evidence. In particular, 技术交流 is
// not AC, HVAC is not a voltage, and Vietnamese một chiều can also mean one-way.
var (
	voltageKind = regexp.MustCompile(`(?i)([0-9]\s*[mk]?v)(ac|dc)\b`)
	mixedSupply = regexp.MustCompile(`(?:交(?:流)?\s*[,/、和或及兼]?\s*直流|直(?:流)?\s*[,/、和或及兼]?\s*交流)`)
	acSupply    = regexp.MustCompile(`(?i)\bac(?:\b|[0-9])|\balternating[ -]+current\b|xoay\s+chiều|^\s*交流\s*$|[0-9]\s*k?v\s*交流|交流\s*(?:[0-9]|电|侧|屏|柜|母线|馈线|负荷|回路|接触器|输电|配电|供电|输入|输出|系统|充电|逆变)`)
	dcSupply    = regexp.MustCompile(`(?i)\bdc(?:\b|[0-9])|\bdirect[ -]+current\b|直流|(?:dòng(?:\s+điện)?|nguồn(?:\s+(?:điện|cấp))?|điện(?:\s+áp)?|mạch)\s+một\s+chiều`)
)

func supplyKinds(s string) (ac, dc bool) {
	if !strings.ContainsAny(s, "流cC") {
		return false, false
	}
	if strings.Contains(s, "流") && mixedSupply.MatchString(s) {
		return true, true
	}
	s = norm.NFC.String(s)
	return acSupply.MatchString(s), dcSupply.MatchString(s)
}

// 只拦截单一上限/下限对调。4 Ω ≥ R 与 R ≤ 4 Ω 是同一个限制，
// 区间表达式和改写成普通语言的限制也需要人工结合上下文判断。
func limitReversed(a, b string) bool {
	direction := func(s string) byte {
		if strings.Count(s, "<")+strings.Count(s, ">") != 1 {
			return 0
		}
		i := strings.IndexAny(s, "<>")
		if i < 0 || !strings.HasPrefix(s[i+1:], "=") {
			return 0
		}
		tail := strings.TrimSpace(s[i+2:])
		if len(tail) > 0 && (tail[0] == '-' || tail[0] == '+') {
			tail = strings.TrimSpace(tail[1:])
		}
		if len(tail) == 0 || tail[0] < '0' || tail[0] > '9' {
			return 0
		}
		return s[i]
	}
	left, right := direction(a), direction(b)
	return left != 0 && right != 0 && left != right
}

func supplyFlag(src, dst string) string {
	ac, dc := supplyKinds(src)
	if !ac && !dc {
		return ""
	}
	a, d := supplyKinds(dst)
	if ac && dc && a && d {
		av, dv := supplyVoltages(src)
		if av != "" && dv != "" && av != dv {
			x, y := supplyVoltages(dst)
			if av == y && dv == x {
				return "参数变动"
			}
		}
	}
	if !a && !d || a == ac && d == dc {
		return ""
	}
	if ac && dc || a && d {
		// A combined label may have been reworded. Its order is not a polarity.
		return "参数待核"
	}
	return "参数变动"
}

const (
	voltageValue = `[0-9]+(?:[.,][0-9]+)?\s*(?:[mk]?v\b|千伏|毫伏|伏特?)`
	supplyName   = `交流|直流|xoay\s+chiều|một\s+chiều`
)

var (
	sharedSupply = regexp.MustCompile(`(?i)\b(?:ac\s*[/+&]\s*dc|dc\s*[/+&]\s*ac)\b`)
	supplyPair   = regexp.MustCompile(`(?i)(\b[ad]c|` + supplyName + `)\s*(?:电源|电压|(?:power\s+)?supply|voltage)?\s*:?\s*(` + voltageValue + `)|\b(` + voltageValue + `)\s*(\b[ad]c\b|` + supplyName + `)`)
)

// 仅比较明确标注的两组电压，允许组间换序、单位换算和 AC/DC 前后置。
// “交直流 220 V、110 V”等共用标题无法确定归属，不推断哪一个是直流。
func supplyVoltages(s string) (ac, dc string) {
	s = mixedSupply.ReplaceAllString(norm.NFC.String(s), " ")
	s = sharedSupply.ReplaceAllString(s, " ")
	matches := supplyPair.FindAllStringSubmatch(s, 3)
	if len(matches) != 2 {
		return "", ""
	}
	for _, m := range matches {
		kind, voltage := m[1], m[2]
		if kind == "" {
			kind, voltage = m[4], m[3]
		}
		v := readDrawingQuantities(voltage)
		if v.withUnits != 1 {
			return "", ""
		}
		if strings.EqualFold(kind, "AC") || kind == "交流" || strings.HasPrefix(strings.ToLower(kind), "xoay") {
			ac = v.dimensions[0]
		} else {
			dc = v.dimensions[0]
		}
	}
	return ac, dc
}

var (
	polarityContext  = regexp.MustCompile(`(?i)电源|直流|回路|母线|端子|电池|极性|[正负]极|合闸|跳闸|\b(?:power|supply|circuit|busbar|terminal|battery|polarity|dc)\b|nguồn|mạch|cầu đấu|ắc quy|phân cực`)
	polarityHeading  = regexp.MustCompile(`(?i)^\s*[\[(]\s*[+−-]\s*[\])].*(?:列表|清单|标题|目录|\b(?:list|index|heading)\b|danh sách)`)
	polaritySymbol   = regexp.MustCompile(`(?i)\(\s*[+−-]\s*\)|\[\s*[+−-]\s*\]|(?:^|[^A-Za-z0-9±+.−-]|\bdc)[+−-](?:(KM|HM)\b|(` + voltageValue + `))`)
	numberedTerminal = regexp.MustCompile(`(?i)^\s*(?:(?:(?:接线)?端子(?:编号|号码?)|terminal\s*(?:no\.?|number|#)|cầu\s+đấu\s+số)\s*[:#]?\s*(?:0[0-9]+|\(\s*0[0-9]+\s*\)|\[\s*0[0-9]+\s*\])|0[0-9]+\s*号端子)\s*$`)
)

// 一条明确电气标注、两边各有一个同类的极性符号才能判为接反。
// 正负成对时可换序，普通连字符、±公差、标题中的列表符号不用于推断极性。
func polarityReversed(src, dst string) bool {
	if !strings.ContainsAny(src, "+−-") || !strings.ContainsAny(dst, "+−-") || !polarityContext.MatchString(src) || polarityHeading.MatchString(src) {
		return false
	}
	marker := func(s string) (kind string, positive bool) {
		all := polaritySymbol.FindAllStringSubmatch(s, 2)
		if len(all) != 1 {
			return "", false
		}
		m := all[0]
		switch {
		case m[1] != "":
			kind = strings.ToUpper(m[1])
		case m[2] != "":
			kind = "V"
		default:
			kind = "pole"
		}
		return kind, strings.Contains(m[0], "+")
	}
	k, p := marker(src)
	other, q := marker(dst)
	return k != "" && k == other && p != q
}

// 数值相同也可能接反。只比较有明确语境的复合标号，整组可换序。
// 例如“变比 600/5”和“600:5 ratio”相同，“5/600”则不同。
var (
	ratioLabel = regexp.MustCompile(`(?i)变比|电流比|电压比|变流比|变压比|匝数?比|互感器|\b(?:ratios?|[cvp]t[0-9]*|(?:current|voltage|potential)[ -]+transformers?)\b`)
	ratioGroup = regexp.MustCompile(`[0-9]+(?:[.,][0-9]+)?(?:\s*[/∶:]\s*[0-9]+(?:[.,][0-9]+)?)+`)
	wireLabel  = regexp.MustCompile(`(?i)端子|回路|线号|图号|位号|接线编号|\b(?:terminals?|circuits?|loops?|(?:wire|drawing|dwg)[ .-]+(?:no|number)s?)\b`)
	wireGroup  = regexp.MustCompile(`\b[0-9]+(?:\.[0-9]+)?(?:\s*-\s*[0-9]+(?:\.[0-9]+)?)+\b`)
)

// 401 - 01 中的短横不是负号；401-1,502-2 中的逗号不是小数点。
func normalizeWireGroups(s string) string {
	parts := wireGroup.FindAllStringIndex(s, -1)
	if len(parts) == 0 {
		return s
	}
	var b strings.Builder
	prev := 0
	for _, loc := range parts {
		b.WriteString(s[prev:loc[0]])
		if prev > 0 && s[prev:loc[0]] == "," {
			b.WriteByte(' ')
		}
		b.WriteString(strings.Join(strings.Fields(s[loc[0]:loc[1]]), ""))
		prev = loc[1]
	}
	b.WriteString(s[prev:])
	return b.String()
}

func orderedGroups(s string, ratio bool) []string {
	group := wireGroup
	if ratio {
		group = ratioGroup
	} else {
		// XT 1-02 与 XT1-02 由 drawingTag 统一核对，避免只对带空格的一种再次比对。
		s = drawingTag.ReplaceAllString(s, " ")
	}
	var groups []string
	for _, g := range group.FindAllString(s, -1) {
		if !ratio && strings.Contains(g, ".") {
			continue // 端子截面、温度等小数范围，不作为编号。
		}
		parts := engineeringNumber.FindAllString(g, -1)
		if len(parts) == 3 && (len(parts[0]) == 4 || len(parts[2]) == 4) {
			continue // 可能是日期，翻译时年月日顺序会变。
		}
		if ratio {
			for i := range parts {
				parts[i] = quantityNumber(parts[i], 0)
			}
		}
		groups = append(groups, strings.Join(parts, "/"))
	}
	slices.Sort(groups)
	return groups
}

func compositeFlag(src, dst string, wire bool) string {
	check := func(ratio bool) string {
		a, b := orderedGroups(src, ratio), orderedGroups(dst, ratio)
		if len(a) == 0 || slices.Equal(a, b) {
			return ""
		}
		if len(a) != len(b) {
			return "参数待核"
		}
		return "参数变动"
	}
	if wire {
		if issue := check(false); issue != "" {
			return issue
		}
	}
	if strings.ContainsAny(src, "/∶:") && ratioLabel.MatchString(src) {
		return check(true)
	}
	return ""
}
