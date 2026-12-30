package main

import (
	"fmt"
	"os"
	"strings"
)

type SchemeCheck struct {
	Name         string            `json:"name"`
	Path         string            `json:"path"`
	Verified     bool              `json:"verified"`
	Replaced     int               `json:"replaced"`
	Failed       int               `json:"failed"`
	Residual     int               `json:"residual"`
	Mismatch     int               `json:"mismatch"`
	ReviewCount  int               `json:"reviewCount"`
	ContentCount int               `json:"contentCount"`
	LayoutCount  int               `json:"layoutCount"`
	ReviewLayer  string            `json:"reviewLayer,omitempty"`
	Warning      string            `json:"warning,omitempty"`
	Reviews      []ReviewSpot      `json:"-"`
	Mapping      map[string]string `json:"-"`
}

type ReviewSpot struct {
	Old, Target, ID, Reason, X, Y, Original, Height, Layer, Markers string
}

func reviewReason(key string) string {
	if more, ok := strings.CutPrefix(key, "PARAMETER+"); ok {
		return reasonNames["PARAMETER"] + "。" + reviewReason(more)
	}
	if s := reasonNames[key]; s != "" {
		return s
	}
	return "特殊对象，请在 CAD 中检查（" + key + "）"
}

// Priority is based on the evidence available, not a claim that all
// unbounded or rotated labels are actual collisions.
func reviewPriority(reason string) int {
	if strings.HasPrefix(reason, "PARAMETER+") {
		return 0
	}
	switch reason {
	case "PARAMETER", "MISMATCH", "WRITE_FAILED", "UNMATCHED", "RESIDUAL", "TABLE_UNAVAILABLE", "TABLE_LINK", "TABLE_LOCK", "TABLE_COMPLEX", "UNSUPPORTED":
		return 0
	case "TABLE_SIZE", "OVERFLOW", "OVERLAP":
		return 1
	default:
		return 2
	}
}

var priorityNames = [3]string{"1 核文字与参数", "2 查空间与表格", "3 看图面"}

func (c *SchemeCheck) classify(original *ExtractResult, entries map[string]Entry) {
	spots := make(map[string]int, len(c.Reviews))
	for i, s := range c.Reviews {
		spots[s.Old] = i
	}
	for _, e := range original.Ents {
		if strings.EqualFold(e.Layer, "CADTR_ORIGINAL") {
			continue
		}
		entry, ok := entries[e.Text]
		if !ok || entry.Src == entry.Dst || !strings.Contains(entry.Flags, "参数") {
			continue
		}
		if i, found := spots[e.Handle]; found {
			c.Reviews[i].Reason = "PARAMETER+" + c.Reviews[i].Reason
		} else {
			c.Reviews = append(c.Reviews, ReviewSpot{Old: e.Handle, Target: c.target(e.Handle), ID: fmt.Sprintf("S%03d", len(c.Reviews)+1), Reason: "PARAMETER"})
			spots[e.Handle] = len(c.Reviews) - 1
		}
	}
	c.ContentCount, c.LayoutCount, c.ReviewCount = 0, 0, len(c.Reviews)
	for _, r := range c.Reviews {
		switch reviewPriority(r.Reason) {
		case 0:
			c.ContentCount++
		case 1:
			c.LayoutCount++
		}
	}
}

var reasonNames = map[string]string{
	"PARAMETER":         "请对照原图核对编号、数值和单位",
	"ALIGN":             "双点对齐会过度缩放，已保留起点和方向，请检查另一端",
	"OVERFLOW":          "空间不足，已保留完整文字。请调位置或措辞",
	"OVERLAP":           "译文范围碰到斜线或圆形符号，请检查是否压线",
	"NO_BOUNDS":         "未找到可靠边界，请检查附近线框",
	"ROTATED":           "旋转文字，请检查方向和相邻线框",
	"FORMAT":            "有特殊格式或动态字段，请核对显示",
	"ATTRIBUTE":         "图块属性，请用属性编辑器检查",
	"DIMENSION":         "关联标注，请检查尺寸值和文字位置",
	"LEADER":            "引线文字，请核对箭头位置和断行",
	"TABLE":             "原生表格，请检查单元格",
	"TABLE_SIZE":        "单元格内容较长，行高或列宽有变化。请复核相邻图形",
	"TABLE_UNAVAILABLE": "表格组件未加载，已保留原表。请手工翻译",
	"TABLE_LINK":        "外部链接单元格，需在数据源修改",
	"TABLE_LOCK":        "只读单元格，已保留原值",
	"TABLE_COMPLEX":     "复合内容单元格，已保留原值",
	"UNSUPPORTED":       "不支持安全改写，保留原对象",
	"WRITE_FAILED":      "写入失败，请对照译文修改原对象",
	"MISMATCH":          "重开后文字与校对稿不一致，请检查",
	"RESIDUAL":          "可能有未译原文，请确认是否需要保留",
	"UNMATCHED":         "词库未命中，已保留原文",
}

// The separate map is necessary for editable TEXT -> MTEXT conversions:
// losing the old handle is expected only if its new entity is present.
func readReviews(path string, c *SchemeCheck, want map[string]string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("未收到排版记录：%w", err)
	}
	c.Mapping = make(map[string]string)
	used := map[string]bool{}
	reviewed := map[string]bool{}
	end := false
	for _, line := range strings.Split(strings.TrimRight(string(b), "\r\n"), "\n") {
		if end {
			return fmt.Errorf("排版记录有多余内容")
		}
		f := strings.Split(strings.TrimRight(line, "\r"), "\x01")
		switch {
		case len(f) == 1 && f[0] == "#END":
			end = true
		case len(f) == 3 && f[0] == "MAP":
			if want[f[1]] == "" || f[2] == "" || used[f[2]] || c.Mapping[f[1]] != "" {
				return fmt.Errorf("无法核对文字对象 %s 的新句柄", f[1])
			}
			c.Mapping[f[1]] = f[2]
			used[f[2]] = true
		case len(f) == 11 && f[0] == "REVIEW":
			if want[f[1]] == "" || f[3] == "" || reviewed[f[3]] || f[4] == "" || c.target(f[1]) != f[2] {
				return fmt.Errorf("手调记录无法匹配原对象 %s", f[1])
			}
			reviewed[f[3]] = true
			spot := ReviewSpot{f[1], f[2], f[3], f[4], f[5], f[6], f[7], f[8], f[9], f[10]}
			if spot.Layer != "" && spot.Layer != "-" {
				c.ReviewLayer = spot.Layer
			}
			c.Reviews = append(c.Reviews, spot)
		default:
			return fmt.Errorf("排版记录格式有误")
		}
	}
	if !end {
		return fmt.Errorf("排版记录中断，请检查 AutoCAD 日志")
	}
	return nil
}
func (c *SchemeCheck) target(old string) string {
	if h, ok := c.Mapping[old]; ok {
		return h
	}
	return old
}
func textContent(s string) string { return strings.Join(strings.Fields(plain(unescapeU(s))), " ") }

// Compare the saved DWG after a fresh Core Console launch. Fail closed on a
// missing entity, accidentally changed identifier, or changed table formula.
func compareDrawings(before, after *ExtractResult, want map[string]string, dir string, check *SchemeCheck) error {
	if len(before.Tables) != len(after.Tables) {
		return fmt.Errorf("重开后表格数量有变化，停止发布")
	}
	for k, v := range before.Tables {
		if v2, ok := after.Tables[k]; !ok || v2 != v {
			return fmt.Errorf("表格 %s 重开后行列数有变化，停止发布", k)
		}
	}
	for k, v := range before.Protected {
		if v2, ok := after.Protected[k]; !ok || v != v2 {
			return fmt.Errorf("表格 %s 的公式、字段或保护值有变化，停止发布", k)
		}
	}
	got := make(map[string]Entity, len(after.Ents))
	for _, e := range after.Ents {
		got[e.Handle] = e
	}
	spots := make(map[string]int)
	check.Reviews = append(check.Reviews, before.Skipped...)
	for i, p := range check.Reviews {
		spots[p.Old] = i
	}
	seen := 0
	for _, e := range before.Ents {
		if strings.EqualFold(e.Layer, "CADTR_ORIGINAL") {
			continue
		}
		h := check.target(e.Handle)
		actual, ok := got[h]
		if !ok {
			return fmt.Errorf("重开后找不到对象 %s（原句柄 %s），未发布图纸", h, e.Handle)
		}
		w, changed := want[e.Handle]
		if !changed {
			if e.Text != actual.Text && textContent(e.Text) != textContent(actual.Text) {
				return fmt.Errorf("未指定改写的文字 %s 发生变化，未发布图纸", h)
			}
		} else {
			seen++
		}
		reason := ""
		if changed && !sameTranslatedText(w, actual.Text) {
			check.Mismatch++
			reason = "MISMATCH"
		} else if needsTrans(mask(actual.Text).Core, dir) {
			check.Residual++
			reason = "RESIDUAL"
			if !changed {
				reason = "UNMATCHED"
			}
		}
		if reason != "" {
			if pos, ok := spots[e.Handle]; ok {
				if reason == "MISMATCH" && check.Reviews[pos].Reason != "WRITE_FAILED" {
					check.Reviews[pos].Reason = reason
				}
			} else {
				check.Reviews = append(check.Reviews, ReviewSpot{Old: e.Handle, Target: h, Reason: reason})
			}
		}
	}
	if seen != len(want) {
		return fmt.Errorf("任务与提取文件不一致，未发布图纸")
	}
	for i := range check.Reviews {
		if check.Reviews[i].ID == "" {
			check.Reviews[i].ID = fmt.Sprintf("S%03d", i+1)
		}
	}
	check.ReviewCount = len(check.Reviews)
	unknown := before.Stats["TABLE_PENDING"]+after.Stats["TABLE_PENDING"] > 0
	if unknown {
		check.Warning = "部分原生表格未读取，保留原表并列入清单"
	}
	check.Verified = !unknown && check.Failed == 0 && check.Mismatch == 0
	return nil
}

// Only accept a missing space at a Chinese paragraph break when that is the
// exact wrapping alternative offered to AutoCAD for this original phrase.
func sameTranslatedText(want, got string) bool {
	if want == got || textContent(want) == textContent(got) {
		return true
	}
	lines := smartHanLines(want)
	return lines != "" && textContent(lines) == textContent(got)
}
