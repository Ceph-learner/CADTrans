package main

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// 目标语言（中文图纸译成哪种语言）。
//
// 设计：内部流程仍按「中文源 zh2en / 英文源 en2zh」两条通道走，
// 中文源再用 Job.Target 区分译成哪种语言（空或 "en" = 英语，保持老行为）。
// 对外的 direction 参数可以直接写 "zh2vi"、"zh2th" 这类值，newJob 会拆成
// Direction="zh2en" + Target="vi"，所以 HTTP、MCP、命令行都不用改参数结构。
type langInfo struct {
	Code   string // ISO 639-1，用于方向值 zh2xx
	Name   string // 界面显示的中文名
	NameEN string // 写进 AI 提示词的英文名
	Native string // 本语言自称，提示词里给 AI 看
	Suffix string // 输出文件后缀，例如 _VI
	Font   string // 回写时译文改用的 TrueType 字体；英语为空（沿用 gbenor 规则）
	Upper  bool   // 短标签是否用全大写（英语习惯）
}

var targetLangs = []langInfo{
	{Code: "en", Name: "英语", NameEN: "English", Native: "English", Suffix: "_EN", Upper: true},
	{Code: "vi", Name: "越南语", NameEN: "Vietnamese", Native: "Tiếng Việt", Suffix: "_VI", Font: "arial.ttf"},
	{Code: "th", Name: "泰语", NameEN: "Thai", Native: "ภาษาไทย", Suffix: "_TH", Font: "tahoma.ttf"},
	{Code: "id", Name: "印尼语", NameEN: "Indonesian", Native: "Bahasa Indonesia", Suffix: "_ID", Font: "arial.ttf", Upper: true},
	{Code: "ms", Name: "马来语", NameEN: "Malay", Native: "Bahasa Melayu", Suffix: "_MS", Font: "arial.ttf", Upper: true},
	{Code: "ru", Name: "俄语", NameEN: "Russian", Native: "Русский", Suffix: "_RU", Font: "arial.ttf"},
	{Code: "es", Name: "西班牙语", NameEN: "Spanish", Native: "Español", Suffix: "_ES", Font: "arial.ttf"},
	{Code: "fr", Name: "法语", NameEN: "French", Native: "Français", Suffix: "_FR", Font: "arial.ttf"},
	{Code: "pt", Name: "葡萄牙语", NameEN: "Portuguese", Native: "Português", Suffix: "_PT", Font: "arial.ttf"},
}

// langOf 返回目标语言信息；未知或空值一律按英语处理，保证老任务行为不变。
func langOf(code string) langInfo {
	code = strings.ToLower(strings.TrimSpace(code))
	for _, l := range targetLangs {
		if l.Code == code {
			return l
		}
	}
	return targetLangs[0]
}

func isKnownLang(code string) bool {
	code = strings.ToLower(strings.TrimSpace(code))
	for _, l := range targetLangs {
		if l.Code == code {
			return true
		}
	}
	return false
}

var dirLangRe = regexp.MustCompile(`^zh2([a-z]{2})$`)

// splitDirection 把外部传入的方向值拆成内部通道和目标语言。
//
//	"zh2vi" → ("zh2en", "vi")
//	"zh2en" → ("zh2en", "")
//	"en2zh" / "auto" / "" → 原样，目标语言为空
//
// 不认识的 zh2xx 保持原值，交给后面的校验报错，避免静默译成英语。
func splitDirection(dir string) (string, string) {
	d := strings.ToLower(strings.TrimSpace(dir))
	if m := dirLangRe.FindStringSubmatch(d); m != nil && m[1] != "en" && isKnownLang(m[1]) {
		return "zh2en", m[1]
	}
	return d, ""
}

// validDirection 判断方向值是否可接受（含 zh2xx 多语言写法）。
func validDirection(dir string) bool {
	d, _ := splitDirection(dir)
	return d == "" || d == "auto" || d == "zh2en" || d == "en2zh"
}

// target 返回任务的目标语言；英文源（en2zh）恒为空。
func (j *Job) target() langInfo {
	if j.Direction == "en2zh" {
		return langInfo{}
	}
	return langOf(j.Target)
}

// foreign 表示中文图纸译成英语以外的语言。
// 这类任务不能直接套用中英对照表、英文图签规则和中英记忆库。
func (j *Job) foreign() bool {
	return j.Direction != "en2zh" && j.Target != "" && j.Target != "en" && isKnownLang(j.Target)
}

// aiDir 是交给 AI 提示词的方向：中文译外语时写成 zh2vi 这类值。
func (j *Job) aiDir() string {
	if j.foreign() {
		return "zh2" + j.Target
	}
	return j.Direction
}

// translateRule 是 get_pending 返回给外部 AI 的翻译要求。
// 外部 AI 只看得到这里和工具说明，所以目标语言必须写明，否则它会按 direction=zh2en 译成英语。
func (j *Job) translateRule() string {
	if j.Direction == "en2zh" {
		return "把每条 s 从英文译成简体中文工程术语（GB 习惯），简洁。编号、位号、标准号、PLC/UPS 等通用缩写保持不变。⟦n⟧ 占位符原样保留、数量不变。标点只用 ASCII 半角。"
	}
	l := j.target()
	if !j.foreign() {
		return "把每条 s 从中文译成工程图纸英语，简洁、能放进原位置。短标签和表头全大写，说明句用句首大写。数字、单位、图号、位号（QF1、XT1、401-1）保持不变。⟦n⟧ 占位符原样保留、数量不变。只用 ASCII 字符：Φ 写 %%c，° 写 %%d，± 写 %%p，其余符号用 - x \" ' ... <= >=。"
	}
	upper := "按" + l.Name + "图纸的常规大小写（标签和说明用句首大写，缩写保持大写）。"
	if l.Upper {
		upper = "短标签和表头全大写，说明句用句首大写。"
	}
	return "把每条 s 从中文译成" + l.Name + "（" + l.NameEN + " / " + l.Native + "），不要译成英语。用当地工程图纸的规范术语，简洁、能放进原位置。" +
		"必须写出" + l.Name + "自己的字母和声调/重音符号，不要去掉，也不要改写成拼音式的纯 ASCII；PLC、UPS、SCADA、PV、AC、DC 等国际通用缩写保持不变。" + upper +
		"数字、单位、图号、位号（QF1、XT1、401-1）保持不变。⟦n⟧ 占位符原样保留、数量不变。glossaryHints 是中英对照，只用来理解词义，再译成" + l.Name + "。" +
		"标点只用 ASCII：Φ 写 %%c，° 写 %%d，± 写 %%p，其余用 - x \" ' ... <= >=。"
}

// memLang 本任务用哪个记忆库（""=中英 memory.tsv）
func (j *Job) memLang() string {
	if j.foreign() {
		return j.Target
	}
	return ""
}

// gloLookup 对照表直接填译文：外语任务只接受看得出是目标语言的条目（见 looksLikeLang）
func (j *Job) gloLookup(g *Glossary, core, dir string) (string, bool) {
	if g == nil {
		return "", false
	}
	v, ok := g.lookup(core, dir)
	if !ok {
		return "", false
	}
	if dir == "zh2en" && (j.foreign() && !looksLikeLang(v, j.Target) || !j.foreign() && !englishScript(v)) {
		return "", false
	}
	if dir == "en2zh" && !englishScript(core) {
		return "", false
	}
	return v, true
}

// dirLabel 是界面和报告里显示的方向名，例如「中译越南语」。
func dirLabel(dir, target string) string {
	if dir == "en2zh" {
		return "英译中"
	}
	l := langOf(target)
	if l.Code == "en" {
		return "中译英"
	}
	return "中译" + l.Name
}

// isLangOutputName 判断文件名是否是本软件生成的译文图纸（任意目标语言），
// 扫描文件夹添加图纸时要跳过它们，免得把译好的图又当原图翻一遍。
// name 要传原始文件名（不要先转小写）。
func isLangOutputName(name string) bool {
	return langOutOldRe.MatchString(name) || langOutRe.MatchString(name)
}

// 兼容旧版 _EN(2)，以及新版 _VI_自然折行版_待复核 (2)_无标记 (3)。
// _EN / _ZH 沿用老规则不分大小写；其他语种只认应用生成的大写后缀，
// 免得把用户自己叫 xxx_id.dwg、plan_es.dwg 的原图当成译文跳过。
const outputTail = `(_([^_\\/]*版|智能排版))?(_待复核)?( ?\(\d+\))?(_无标记( ?\(\d+\))?)?\.(?i:dwg)$`

var (
	langOutOldRe = regexp.MustCompile(`_(?i:en|zh)` + outputTail)
	langOutRe    = func() *regexp.Regexp {
		var codes []string
		for _, l := range targetLangs {
			if l.Code != "en" {
				codes = append(codes, strings.ToUpper(l.Code))
			}
		}
		return regexp.MustCompile(`_(` + strings.Join(codes, "|") + `)` + outputTail)
	}()
)

// looksLikeLang 判断对照表里的一条译文是否像是目标语言写的。
// 用途：用户可能放进一份「中越对照表」，这时可以直接填；但常用的对照表是中英的，
// 英文直接填进越南语图纸就错了。只有能从文字本身认出来的语言才放行：
// 越南语看声调字母，泰语看泰文，俄语看西里尔字母；其余（印尼语等）和英语长得一样，一律不直接填。
func looksLikeLang(v, lang string) bool {
	for _, r := range norm.NFC.String(v) {
		switch lang {
		case "vi":
			// ×、Ø、± 和单独的 é 都不足以判断这是一条越南语术语。
			if strings.ContainsRune("ĂăĐđƠơƯư", r) || (r >= 0x1EA0 && r <= 0x1EF9) {
				return true
			}
		case "th":
			if unicode.IsLetter(r) && unicode.Is(unicode.Thai, r) {
				return true
			}
		case "ru":
			if unicode.IsLetter(r) && unicode.Is(unicode.Cyrillic, r) {
				return true
			}
		}
	}
	return false
}

func englishScript(v string) bool {
	for _, r := range norm.NFC.String(v) {
		if r > unicode.MaxASCII && unicode.IsLetter(r) && !strings.ContainsRune("ØøΩωΦφµμΔαβγδεζηθλπσ℃", r) {
			return false
		}
	}
	return true
}

// 不同语言的词库按任务分开。读旧文件时同样排除明显混用的文字。
// 印尼语、马来语等可能只有普通拉丁字母，不能凭这一点断言它是英语。
func memoryLanguageOK(v, lang string) bool {
	if hasCJK(v) {
		return false
	}
	switch lang {
	case "", "en":
		return englishScript(v)
	case "vi", "th", "ru":
		return looksLikeLang(v, lang)
	default:
		return isKnownLang(lang) && !looksLikeLang(v, "vi") && !looksLikeLang(v, "th") && !looksLikeLang(v, "ru")
	}
}

// 只有部分文字系统可直接辨认。保留通用缩写和人工确认的名称，
// 其余可疑结果供人校对，尤其不能将混入的源文当作已验证的术语。
func translationLanguageFlag(e *Entry, direction string) string {
	if e.Origin == "人工" || e.Origin == "规则" || e.Dst == "" {
		return ""
	}
	v := e.DstCore
	if v == "" {
		v = mask(e.Dst).Core
	}
	v = strings.TrimSpace(stripPH(v))
	if direction == "en2zh" {
		if !hasCJK(v) && likelyWords(v) {
			return "疑似未翻译"
		}
		return ""
	}
	if !hasCJK(e.Src) {
		return ""
	}
	if hasCJK(v) {
		return "疑似未翻译"
	}
	if direction == "zh2en" {
		if !englishScript(v) {
			return "语种待核"
		}
		return ""
	}
	_, target := splitDirection(direction)
	if target != "" && likelyWords(v) && !memoryLanguageOK(v, target) {
		return "语种待核"
	}
	return ""
}

func likelyWords(v string) bool {
	for _, word := range strings.Fields(v) {
		switch strings.ToUpper(strings.Trim(word, ",.:;()[]")) {
		case "PLC", "CPU", "UPS", "SCADA", "CCTV", "DCS", "BMS", "RTU", "PV", "AC", "DC", "CT", "PT", "VT", "SPD", "MCCB", "MCB", "IEC", "LAN", "WAN", "TCP/IP":
			continue
		}
		if strings.IndexFunc(word, unicode.IsLetter) >= 0 && !digRe.MatchString(word) {
			return true
		}
	}
	return false
}

// mtextFontRe 匹配 MTEXT 里的字体切换码 \fArial|b0|i0;  \Fsimplex;
var mtextFontRe = regexp.MustCompile(`\\[fF][^;\\{}]*;`)

// stripFontCodes 去掉 MTEXT 字体切换码。译成外语时这些码多半指向宋体等中文字体，
// 留着会盖过回写时设的 Unicode 字体，越南语声调、泰文会显示成问号。
func stripFontCodes(s string) string {
	return mtextFontRe.ReplaceAllString(s, "")
}
