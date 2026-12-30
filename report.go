package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/xuri/excelize/v2"
)

type reportTable struct {
	writer    *excelize.StreamWriter
	num, cols int
	name      string
	err       error
}

func newReportTable(x *excelize.File, sheet, name string, widths []float64, headers []any, head, dataRows int) *reportTable {
	t := &reportTable{cols: len(widths), name: name}
	// A stream writer serializes the dimension before its first row. The
	// default "A1" makes read-only spreadsheet importers see just one cell.
	last, err := excelize.CoordinatesToCellName(t.cols, dataRows+1)
	if err != nil {
		t.err = err
		return t
	}
	if t.err = x.SetSheetDimension(sheet, "A1:"+last); t.err != nil {
		return t
	}
	t.writer, t.err = x.NewStreamWriter(sheet)
	if t.err != nil {
		return t
	}
	for col, w := range widths {
		if t.err = t.writer.SetColWidth(col+1, col+1, w); t.err != nil {
			return t
		}
	}
	t.err = t.writer.SetPanes(&excelize.Panes{Freeze: true, XSplit: 1, YSplit: 1, TopLeftCell: "B2", ActivePane: "bottomRight"})
	t.row(headers, head, 30)
	return t
}
func (t *reportTable) row(values []any, style int, height float64) {
	if t.err != nil {
		return
	}
	t.num++
	if len(values) != t.cols {
		t.err = fmt.Errorf("工作表 %s 第 %d 行列数不正确", t.name, t.num)
		return
	}
	for i, v := range values {
		// Always store translated strings as text, including leading "=",
		// terminal IDs, and numbers with significant zeroes.
		values[i] = excelize.Cell{StyleID: style, Value: v}
	}
	t.err = t.writer.SetRow(fmt.Sprintf("A%d", t.num), values, excelize.RowOpts{Height: height})
}
func (t *reportTable) finish() error {
	if t.err != nil {
		return t.err
	}
	if t.num >= 2 {
		end, err := excelize.CoordinatesToCellName(t.cols, t.num)
		if err != nil {
			return err
		}
		if err = t.writer.AddTable(&excelize.Table{Name: t.name, Range: "A1:" + end, StyleName: "TableStyleLight1"}); err != nil {
			return err
		}
	}
	return t.writer.Flush()
}

func drawPosition(spot ReviewSpot, ent Entity) string {
	if parts := strings.Split(spot.Old, ":"); len(parts) == 4 && parts[0] == "T" {
		return fmt.Sprintf("表 %s · 第 %s 行第 %s 列", parts[1], parts[2], parts[3])
	}
	owner := ent.Owner
	if owner == "" {
		return "对象 " + spot.Old
	}
	if spot.X != "" && spot.Y != "" {
		return owner + "  (" + spot.X + ", " + spot.Y + ")"
	}
	return owner
}
func reviewLocation(spot ReviewSpot) string {
	if spot.Layer != "" && spot.Layer != "-" {
		return spot.Layer
	}
	return "看清单定位"
}
func reviewStatus(c SchemeCheck) string {
	if !c.Verified {
		return "未通过或未核验"
	}
	if c.ReviewCount > 0 {
		return "文字已核对，需看清单"
	}
	return "文字已核对"
}
func mdCell(s string) string {
	return strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "|", `\|`).Replace(strings.TrimSpace(s))
}
func round2(v float64) float64 { return float64(int(v*100+.5)) / 100 }
func (j *Job) writeReport(s Settings) error {
	j.mu.Lock()
	id, created, dir, target, jobName, od := j.ID, j.Created, j.Direction, j.Target, j.Name, j.OutDir
	foreign, tl := j.foreign(), j.target()
	entries := make([]Entry, 0, len(j.Entries))
	for _, e := range j.Entries {
		if e != nil {
			entries = append(entries, *e)
		}
	}
	files := make([]FileTask, 0, len(j.Files))
	for _, f := range j.Files {
		if f != nil {
			files = append(files, *f)
		}
	}
	j.mu.Unlock()
	if od == "" {
		od = s.OutputDir
	}
	if od == "" {
		exe, _ := os.Executable()
		od = defaultOutputDir(filepath.Dir(exe))
	}
	base := "CADTrans"
	if len(files) > 0 && files[0].Name != "" {
		base = strings.TrimSuffix(filepath.Base(files[0].Name), filepath.Ext(files[0].Name))
	} else if jobName != "" {
		base = filepath.Base(jobName)
	}
	if len(files) > 1 {
		base += "_批量"
	}

	xf := excelize.NewFile()
	defer xf.Close()
	sheets := []string{"需手调", "唯一词条", "全部实体明细", "逐图复检"}
	if err := xf.SetSheetName("Sheet1", sheets[0]); err != nil {
		return err
	}
	for _, name := range sheets[1:] {
		if _, err := xf.NewSheet(name); err != nil {
			return err
		}
	}
	styles := []int{}
	for i, bg := range []string{"213657", "FFFFFF", "F1F6FB", "FFF1C8", "FCE4E4", "E0F4EC"} {
		fg := "1C334F"
		if i == 0 {
			fg = "FFFFFF"
		}
		st, err := xf.NewStyle(&excelize.Style{Font: &excelize.Font{Family: "Microsoft YaHei", Bold: i == 0, Color: fg, Size: 10}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{bg}}, Alignment: &excelize.Alignment{Vertical: "center", WrapText: true, Indent: 1}})
		if err != nil {
			return err
		}
		styles = append(styles, st)
	}
	header, normal, alt, warn, red, green := styles[0], styles[1], styles[2], styles[3], styles[4], styles[5]
	style := func(e Entry, i int) int {
		if e.Dst == "" || strings.Contains(e.Flags, "参数") || strings.Contains(e.Flags, "格式") {
			return red
		}
		if e.Flags != "" {
			return warn
		}
		if i%2 == 1 {
			return alt
		}
		return normal
	}
	reviewRows, detailRows, qualityRows := 0, 0, 0
	for _, f := range files {
		detailRows += f.reportRows
		qualityRows += len(f.Checks)
		for _, c := range f.Checks {
			reviewRows += len(c.Reviews)
		}
	}
	manual := newReportTable(xf, sheets[0], "ReviewList", []float64{12, 19, 37, 35, 31, 34, 34, 16, 18, 19, 16, 16, 20, 19},
		[]any{"复核号", "复核顺序", "处理建议", "图纸文件", "图内位置或块内坐标", "原文", "校对稿", "排版", "图中标记层", "原图层", "原句柄", "成图句柄", "原字高", "成图字高"}, header, max(1, reviewRows))
	terms := newReportTable(xf, sheets[1], "TermList", []float64{10, 40, 44, 11, 13, 14, 13, 18, 35},
		[]any{"序号", "原文", "译文", "出现次数", "估算宽度比", "来源", "置信度", "提示", "说明"}, header, len(entries))
	detail := newReportTable(xf, sheets[2], "EntityList", []float64{32, 19, 18, 23, 20, 35, 40, 15, 14, 18, 20},
		[]any{"主图文件", "成图句柄", "类型", "块或空间", "图层", "原文", "校对稿", "估算宽度比", "来源", "提示", "原句柄"}, header, detailRows)
	quality := newReportTable(xf, sheets[3], "DrawingList", []float64{35, 16, 29, 13, 13, 14, 14, 14, 16, 13, 13, 14, 15, 34},
		[]any{"成图文件", "排版", "重开复检", "写入", "失败", "可能未译", "文字不符", "需复核", "原生表格", "公式格", "字段格", "外部参照", "DWG 格式", "备注"}, header, qualityRows)
	sort.SliceStable(entries, func(a, b int) bool {
		x, y := entries[a], entries[b]
		xCritical := x.Dst == "" || strings.Contains(x.Flags, "参数") || strings.Contains(x.Flags, "格式")
		yCritical := y.Dst == "" || strings.Contains(y.Flags, "参数") || strings.Contains(y.Flags, "格式")
		if xCritical != yCritical {
			return xCritical
		}
		if (x.Flags != "") != (y.Flags != "") {
			return x.Flags != ""
		}
		return x.Width > y.Width
	})
	byRaw := make(map[string]*Entry, len(entries))
	uncertain, untranslated := 0, 0
	for i := range entries {
		e := &entries[i]
		byRaw[e.Src] = e
		conf := any(nil)
		if strings.Contains(e.Origin, "AI") {
			conf = round2(e.Conf)
			if e.Conf < s.ReviewConf {
				uncertain++
			}
		}
		if e.Dst == "" {
			untranslated++
		}
		terms.row([]any{e.ID + 1, plain(e.Src), plain(e.Dst), e.Count, round2(e.Width), e.Origin, conf, e.Flags, e.Note}, style(*e, i), 38)
	}
	var summary strings.Builder
	summary.WriteString("| 成图 | 重开复检 | 写入 | 失败 | 可能未译 | 文字不符 | 需复核 |\n|---|---|---:|---:|---:|---:|---:|\n")
	total, marked, tables, xrefs := 0, 0, 0, 0
	var priorityTotals [3]int
	for _, f := range files {
		er, err := parseExtract(filepath.Join(f.Work, "ext.txt"))
		if err != nil {
			return fmt.Errorf("无法为 %s 准备明细：%w", f.Name, err)
		}
		lookup := make(map[string]Entity, len(er.Ents))
		for _, ent := range er.Ents {
			lookup[ent.Handle] = ent
			e := byRaw[ent.Text]
			if e == nil {
				continue
			}
			h := ent.Handle
			if len(f.Checks) > 0 {
				h = f.Checks[0].target(h)
			}
			detail.row([]any{filepath.Base(f.Out), h, ent.Type, ent.Owner, ent.Layer, plain(ent.Text), plain(e.Dst), round2(e.Width), e.Origin, e.Flags, ent.Handle}, style(*e, detail.num), 33)
		}
		tables += f.Stats["ACAD_TABLE"]
		xrefs += f.Stats["XREF"]
		for _, c := range f.Checks {
			status := reviewStatus(c)
			st := green
			if c.ReviewCount > 0 {
				st = warn
			}
			if !c.Verified || c.Failed+c.Mismatch > 0 {
				st = red
			}
			name := filepath.Base(c.Path)
			quality.row([]any{name, c.Name, status, c.Replaced, c.Failed, c.Residual, c.Mismatch, c.ReviewCount, f.Stats["ACAD_TABLE"], f.Stats["TABLE_FORMULA"], f.Stats["TABLE_FIELD"], f.Stats["XREF"], f.Ver + " → " + f.SaveFmt, c.Warning}, st, 38)
			fmt.Fprintf(&summary, "| %s | %s | %d | %d | %d | %d | %d |\n", mdCell(name), status, c.Replaced, c.Failed, c.Residual, c.Mismatch, c.ReviewCount)
			// Stable groups keep CAD marker numbers and source order within
			// each priority. No separate copy of a large drawing is needed.
			for rank, label := range priorityNames {
				for _, p := range c.Reviews {
					if reviewPriority(p.Reason) != rank {
						continue
					}
					priorityTotals[rank]++
					ent := lookup[p.Old]
					dst := ""
					if e := byRaw[ent.Text]; e != nil {
						dst = plain(e.Dst)
					}
					st := red
					if rank == 1 {
						st = warn
					}
					if rank == 2 {
						st = normal
						if total%2 == 0 {
							st = alt
						}
					}
					if p.Layer != "" && p.Layer != "-" {
						marked++
					}
					manual.row([]any{p.ID, label, reviewReason(p.Reason), name, drawPosition(p, ent), plain(ent.Text), dst, c.Name, reviewLocation(p), ent.Layer, p.Old, p.Target, p.Original, p.Height}, st, 56)
					total++
				}
			}
		}
	}
	if total == 0 {
		manual.row([]any{"—", "—", "未检出需手调的位置。交付前请按图面比例复核。", "", "", "", "", "", "", "", "", "", "", ""}, green, 48)
		xf.SetActiveSheet(1)
	}
	if detail.num != detailRows+1 && detail.err == nil {
		return fmt.Errorf("图纸文字明细数量发生变化，请重新生成")
	}
	for _, table := range []*reportTable{manual, terms, detail, quality} {
		if err := table.finish(); err != nil {
			return err
		}
	}
	xlsx, err := j.writePublished(filepath.Join(od, base+"_翻译对照表.xlsx"), func(w io.Writer) error { return xf.Write(w) })
	if err != nil {
		return err
	}
	j.mu.Lock()
	j.Report = xlsx
	j.mu.Unlock()

	var b strings.Builder
	fmt.Fprintf(&b, "# 图纸校对清单\n\n%s · %s · 任务 %s\n\n", dirLabel(dir, target), created, id)
	fmt.Fprintf(&b, "**先看《%s》**。%d 处需复核，其中 %d 处有图内编号。%d 条译文置信度偏低，%d 条未填译文。\n\n", filepath.Base(xlsx), total, marked, uncertain, untranslated)
	if total > 0 {
		fmt.Fprintf(&b, "按图纸筛选后，先核文字和参数 %d 处，再查空间不足或表格尺寸变化 %d 处，最后检查其余图面 %d 处。边界不确定只表示需要看图，不代表已发生碰撞。\n\n", priorityTotals[0], priorityTotals[1], priorityTotals[2])
	}
	b.WriteString("1. 打开“需手调”，按成图文件筛选。R 编号有圈时可在图上找，其他位置按图层、块名、坐标或表格行列定位。块内坐标以块为准。\n")
	b.WriteString("2. 对照“唯一词条”检查术语、图签、图号、版本、回路编号、端子号、数值和单位。估算宽度比只供参考。\n")
	b.WriteString("3. 在 CAD 里修改后保存并关闭 DWG，再用程序生成无标记副本。重新生成译图会从原图开始，之前的成果保留在原处。\n")
	b.WriteString("4. 按实际出图比例预览，复核字高、缺字、压线和遮挡。文字复检只核对可读取的对象，不能代替人工审图。\n\n")
	b.WriteString(summary.String())
	if tables > 0 {
		fmt.Fprintf(&b, "\n原图含 %d 张原生表格。普通文本按单元格处理，公式、字段、数值和链接需单独复核。原生表格的 T:句柄:行:列 编号从 1 起算。\n", tables)
	}
	if xrefs > 0 {
		fmt.Fprintf(&b, "\n发现 %d 个外部参照，请另行检查被引用的 DWG。\n", xrefs)
	}
	if foreign {
		fmt.Fprintf(&b, "\n%s文字请检查 %s 字体、重音和特殊符号，标注、引线及接收方电脑尤其需要确认字体可用。\n", tl.Name, tl.Font)
	}
	if dir == "en2zh" {
		b.WriteString("\n若汉字显示问号，请在 CAD 文字样式中检查中文字体和大字体文件。\n")
	}
	notes, err := j.writePublished(filepath.Join(od, base+"_须知.md"), func(w io.Writer) error { _, e := io.WriteString(w, b.String()); return e })
	if err != nil {
		return err
	}
	j.mu.Lock()
	j.Notes = notes
	j.mu.Unlock()
	return nil
}
