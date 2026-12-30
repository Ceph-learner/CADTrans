package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type drawingPlan struct {
	settings                 Settings
	dir, suffix, font, style string
	schemes                  []SchemeInfo
	entries                  map[string]Entry
}

func (j *Job) drawingPlan(s Settings) (drawingPlan, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := validateForWriteLocked(j); err != nil {
		return drawingPlan{}, err
	}
	if !safeJobID(j.ID) || len(j.Files) == 0 {
		return drawingPlan{}, fmt.Errorf("没有可生成的图纸")
	}
	p := drawingPlan{settings: s, dir: j.Direction, suffix: "_EN", schemes: activeSchemes(s), entries: make(map[string]Entry, len(j.Entries))}
	if j.foreign() {
		tl := j.target()
		p.suffix, p.font, p.style = tl.Suffix, tl.Font, "CADTR"+tl.Suffix
	}
	if j.Direction == "en2zh" {
		p.schemes = activeSchemesEnZh(s)
		p.suffix = "_ZH"
	}
	for _, e := range j.Entries {
		updateEntryFlags(e, s, j.aiDir())
		if old, ok := p.entries[e.Src]; ok && old.Dst != e.Dst {
			return p, fmt.Errorf("同一原文存在不同校对稿，请检查 ID %d", e.ID)
		}
		p.entries[e.Src] = *e
	}
	if j.OutDir == "" {
		j.OutDir = s.OutputDir
	}
	if j.OutDir == "" {
		exe, _ := os.Executable()
		j.OutDir = defaultOutputDir(filepath.Dir(exe))
	}
	return p, nil
}

func (p drawingPlan) format(sc SchemeInfo, e Entity, en Entry) (string, float64, float64, string) {
	text := en.Dst
	if p.font != "" {
		text = stripFontCodes(text)
	}
	if e.Type == "ACAD_TABLE" {
		return text, 1, 1, "table"
	}
	single := e.Type != "TEXT" && e.Type != "MTEXT"
	if sc.ID == "smart" {
		return smartLayoutText(e.Text, text, single)
	}
	if p.dir == "en2zh" {
		return formatForSchemeEnZh(sc.ID, e.Text, text, p.settings)
	}
	if single || (!strings.EqualFold(e.Owner, "MODEL") && e.Type != "MTEXT") {
		w, h := calcSingleLineFit(en.Width, en.WidthFactor)
		return strings.ReplaceAll(text, `\P`, " "), w, h, "width"
	}
	return formatForScheme(sc.ID, text, en.Width, en.WidthFactor, p.settings)
}

func (j *Job) prepareFile(ctx context.Context, f *FileTask, i int, again bool) (*ExtractResult, error) {
	j.mu.Lock()
	previous := f.Work
	j.mu.Unlock()
	dir, err := prepareWorkFolder(workBase(j.ID, i, previous), j.ID, i+1)
	if err != nil {
		return nil, err
	}
	j.mu.Lock()
	f.Work = dir
	path, prior, oldExt := f.Src, f.SourceHash, f.ExtractHash
	j.mu.Unlock()
	src, ext := filepath.Join(dir, "src.dwg"), filepath.Join(dir, "ext.txt")
	if samePath(src, path) {
		return nil, fmt.Errorf("源图与工作副本位置冲突")
	}
	if again && prior != "" {
		hash, err := hashFile(path)
		if err == nil && hash != prior {
			return nil, fmt.Errorf("当前原图与提取时的版本不同。为避免把译文写到错误位置，请将新版原图作为新任务导入")
		}
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	if !again || prior == "" || !sameFileDigest(src, prior) {
		if err := copyFile(path, src); err != nil {
			return nil, fmt.Errorf("复制源图失败：%w", err)
		}
	}
	digest, err := hashFile(src)
	if err != nil {
		return nil, err
	}
	if again && prior != "" && digest != prior {
		return nil, fmt.Errorf("工作副本与提取时的原图不符，请重新导入")
	}
	if dwgVersion(src) == "" {
		return nil, fmt.Errorf("文件不是可识别的 DWG，请检查原图是否损坏")
	}
	var r *ExtractResult
	if again && prior == digest && oldExt != "" && oldExt == extractionDigest(ext) {
		r, err = parseExtract(ext)
		if err == nil && r.Stats["TABLE_PENDING"] == 0 {
			return r, nil
		}
	}
	r, err = extractDrawing(ctx, src, dir, "extract", ext)
	if err != nil {
		return nil, err
	}
	cache := extractionDigest(ext)
	j.mu.Lock()
	f.SourceHash = digest
	f.ExtractHash = cache
	f.Ver = dwgVersion(src)
	f.Ents, f.Enc, f.AcadVer, f.Stats = len(r.Ents), r.Enc, r.AcadVer, r.Stats
	j.mu.Unlock()
	if r.Stats["TABLE_PENDING"] > 0 {
		j.logf("有 %d 张原生表格无法安全读取，保留原表并在清单中提示。", r.Stats["TABLE_PENDING"])
	}
	if again {
		j.logf("%s 工作缓存已重建，提取到 %d 个对象。", f.Name, len(r.Ents))
	}
	return r, nil
}

func sameFileDigest(path, expected string) bool {
	got, err := hashFile(path)
	return err == nil && got == expected
}
func extractionDigest(ext string) string {
	h, err := hashFile(ext)
	if err != nil {
		return ""
	}
	t, err := hashFile(ext + ".cells")
	if err != nil && !os.IsNotExist(err) {
		return ""
	}
	return h + t
}

func boolCad(b bool) string {
	if b {
		return "T"
	}
	return "nil"
}

func (p drawingPlan) writeScheme(ctx context.Context, sc SchemeInfo, f *FileTask, r *ExtractResult, progress func()) (SchemeCheck, error) {
	c := SchemeCheck{Name: sc.Name}
	var repl, tables strings.Builder
	want := make(map[string]string)
	cells := make(map[string]bool)
	bkp := "0"
	if p.settings.BackupLayer {
		bkp = "1"
	}
	for _, e := range r.Ents {
		if strings.EqualFold(e.Layer, "CADTR_ORIGINAL") {
			continue
		}
		en, ok := p.entries[e.Text]
		if !ok || en.Dst == "" || en.Dst == e.Text {
			continue
		}
		dst, w, h, mode := p.format(sc, e, en)
		if strings.TrimSpace(dst) == "" {
			return c, fmt.Errorf("词条 %d 排版后为空", en.ID)
		}
		if e.Type == "ACAD_TABLE" {
			fmt.Fprintf(&tables, "%s\t%s\t%s\t%s\n", e.Handle, encodeCell(e.Text), encodeCell(dst), p.style)
			cells[e.Handle] = true
		} else {
			for _, ch := range dst {
				if ch > 0xffff || ch == '\x00' {
					return c, fmt.Errorf("词条 %d 含当前 CAD 接口不能无损写入的字符，请校对", en.ID)
				}
			}
			fmt.Fprintf(&repl, "%s\x01%s\x01%.4f\x01%s\x01%.4f\x01%s\x01%s\r\n", e.Handle, encodeRepl(dst), w, bkp, h, mode, encodeRepl(e.Text))
		}
		want[e.Handle] = dst
	}
	local := func(name string) string { return filepath.Join(f.Work, name) }
	rp, logp, review := local("repl_"+sc.ID+".txt"), local("repl_"+sc.ID+".log"), local("review_"+sc.ID+".txt")
	tablePath := local("table_" + sc.ID + ".tsv")
	out := local("out_" + sc.ID + ".dwg")
	if err := clearIntermediates(logp, review, out, tablePath+".done"); err != nil {
		return c, err
	}
	if err := os.WriteFile(rp, []byte(repl.String()), 0600); err != nil {
		return c, err
	}
	smart := sc.ID == "smart"
	body := []string{"(setq *cadtr-review-path* " + cadFile(review) + " *cadtr-mark-review* " + boolCad(p.settings.MarkReview) + " *cadtr-keep-style* " + boolCad(smart) + ")"}
	if smart && p.dir == "en2zh" && p.settings.FixFonts {
		body = append(body, "(setq *cadtr-zh-font* (findfile \"gbcbig.shx\"))")
	}
	if !smart && p.dir == "en2zh" && p.settings.FixFonts {
		body = append(body, "(cadtr:fixfonts)")
	}
	if !smart && p.dir != "en2zh" && p.settings.EnFont != "keep" && p.font == "" {
		body = append(body, "(cadtr:enfonts)")
	}
	if p.font != "" {
		body = append(body, fmt.Sprintf(`(cadtr:unifont "%s" "%s")`, p.font, p.style))
	}
	// Commit table edits first. The optional open-space check must see the
	// actual table extents (including rows that grew after wrapping).
	if smart || len(cells) > 0 {
		loaded := loadTableComponent(f.Work)
		if loaded {
			defer os.Remove(local(tableComponent))
		}
		if len(cells) > 0 {
			if !loaded {
				return c, fmt.Errorf("原生表格组件缺失或版本不符，请用原安装包修复")
			}
			if err := os.WriteFile(tablePath, []byte(tables.String()), 0600); err != nil {
				return c, err
			}
			body = append(body, tableCommand("WRITE"))
		}
		// Without the helper the LISP retains all uncertain reviews.
		if smart && loaded {
			body = append(body, "(setq *cadtr-clearance* "+cadFile(tableComponent)+")")
		}
	}
	body = append(body, "(cadtr:replace "+cadFile(rp)+" "+cadFile(logp)+")")
	body = append(body, "_.REGENALL", saveDrawing(f.SaveFmt, out))
	if err := runAcadIO(ctx, local("src.dwg"), f.Work, "replace_"+sc.ID, body, tablePath); err != nil {
		return c, err
	}
	rr, err := parseReplLog(logp)
	if err != nil {
		return c, err
	}
	if rr.Total != len(want)-len(cells) || rr.Fail != len(rr.Fails) {
		return c, fmt.Errorf("回写记录数量与原图不一致，请查看 CAD 日志")
	}
	c.Replaced, c.Failed = rr.OK, rr.Fail
	if err = readReviews(review, &c, want); err != nil {
		return c, err
	}
	if len(cells) > 0 {
		if err = readCellWrites(tablePath+".done", cells, &c); err != nil {
			return c, err
		}
	}
	if dwgVersion(out) == "" {
		return c, fmt.Errorf("AutoCAD 未生成有效 DWG，请检查输出格式和 CAD 日志")
	}
	progress()
	after := local("after_" + sc.ID + ".txt")
	ar, err := extractDrawing(ctx, out, f.Work, "verify_"+sc.ID, after)
	if err != nil {
		return c, fmt.Errorf("无法重新打开成图复检：%w", err)
	}
	if err = compareDrawings(r, ar, want, p.dir, &c); err != nil {
		return c, err
	}
	c.classify(r, p.entries)
	c.Path = out
	if c.Verified {
		_ = clearIntermediates(rp, tablePath, after, after+".cells",
			local("replace_"+sc.ID+".scr"), local("verify_"+sc.ID+".scr"),
			local("cadtr.lsp"), local("extract.scr"))
	}
	return c, nil
}

func (j *Job) writeDrawing(ctx context.Context, p drawingPlan, f *FileTask, i int) error {
	j.mu.Lock()
	f.Status, f.Err, f.Stage, f.Progress = "正在回写", "", "检查原图及工作副本", .05
	j.ETA = fmtDur(time.Duration((len(j.Files)-i)*len(p.schemes)*12) * time.Second)
	j.mu.Unlock()
	r, err := j.prepareFile(ctx, f, i, true)
	if err != nil {
		return err
	}
	src := filepath.Join(f.Work, "src.dwg")
	format := saveFormat(src, acadPath())
	j.mu.Lock()
	f.SaveFmt, f.Fonts = format, p.dir == "en2zh" && p.settings.FixFonts
	j.mu.Unlock()
	base := strings.TrimSuffix(filepath.Base(f.Name), filepath.Ext(f.Name))
	var checks []SchemeCheck
	for idx, sc := range p.schemes {
		if err := ctx.Err(); err != nil {
			return err
		}
		stage := func(phase string, part float64) {
			per := (float64(idx) + part) / float64(len(p.schemes))
			desc := fmt.Sprintf("%s [%d/%d] %s · %s", phase, i+1, len(j.Files), f.Name, sc.Name)
			j.mu.Lock()
			f.Stage, f.Progress = desc, per
			j.mu.Unlock()
			j.stage(desc, .76+.19*(float64(i)+per)/float64(len(j.Files)))
		}
		stage("写入可编辑副本", .12)
		t0 := time.Now()
		c, err := p.writeScheme(ctx, sc, f, r, func() { stage("重新打开 DWG 核对文字", .65) })
		if err != nil {
			return fmt.Errorf("%s：%w", sc.Name, err)
		}
		j.logf("%s · %s 已写入 %d 处，失败 %d 处，需校对 %d 处，重开后不一致 %d 处，用时 %.1f 秒。", f.Name, sc.Name, c.Replaced, c.Failed, c.ReviewCount, c.Mismatch, time.Since(t0).Seconds())
		checks = append(checks, c)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var outputs []string
	for idx, c := range checks {
		name := base + p.suffix
		if idx > 0 {
			name += "_" + p.schemes[idx].Suffix
		}
		if !c.Verified {
			name += "_待复核"
		}
		dest, err := j.publishCopy(c.Path, filepath.Join(j.OutDir, name+".dwg"))
		if err != nil {
			return err
		}
		outputs = append(outputs, dest)
		checks[idx].Path = dest
		if err := saveMarkerList(j.ID, checks[idx]); err != nil {
			return fmt.Errorf("保存校对标记清单失败，已保留成图：%w", err)
		}
		if c.Verified {
			_ = os.Remove(c.Path)
		}
	}
	first := checks[0]
	detailRows := 0
	for _, ent := range r.Ents {
		if _, ok := p.entries[ent.Text]; ok {
			detailRows++
		}
	}
	j.mu.Lock()
	f.reportRows = detailRows
	f.Checks, f.Out, f.OutFiles = checks, first.Path, outputs
	f.Replaced, f.Failed, f.ToTrans = first.Replaced, first.Failed, first.Replaced+first.Failed
	f.Mismatch, f.Residual, f.Verified = first.Mismatch, first.Residual, first.Verified
	f.ReviewCount, f.ReviewLayer = first.ReviewCount, first.ReviewLayer
	f.Status, f.Stage, f.Progress = "完成", fmt.Sprintf("主图写入 %d 处，清单中需复核 %d 处", f.Replaced, f.ReviewCount), 1
	for _, c := range checks {
		if !c.Verified {
			f.Status = "待复核"
		}
	}
	j.mu.Unlock()
	if err := j.save(); err != nil {
		return err
	}
	if first.Verified && sameFileDigest(f.Src, f.SourceHash) {
		_ = os.Remove(src)
	}
	return nil
}

func (j *Job) Finalize(ctx context.Context) error {
	s := getSettings()
	if j.Example {
		s.LayoutSchemes = []string{"smart"}
		s.MarkReview = true
		s.BackupLayer = false
		s.OutVersion = "same"
	}
	p, err := j.drawingPlan(s)
	if err != nil {
		return err
	}
	j.stage("确认校对稿和排版方式", .75)
	verified, review := true, 0
	for i, f := range j.Files {
		if err := j.writeDrawing(ctx, p, f, i); err != nil {
			j.mu.Lock()
			f.Status, f.Stage, f.Err = "失败", "未完成生成或复检", err.Error()
			j.mu.Unlock()
			return fmt.Errorf("%s：%w", f.Name, err)
		}
		for _, c := range f.Checks {
			verified = verified && c.Verified
			review += c.ReviewCount
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	j.stage("生成校对清单和对照表", .96)
	if err := j.writeReport(s); err != nil {
		return fmt.Errorf("图纸已保留，生成报告失败：%w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	stage := "已生成，请核对图面和术语"
	if review > 0 {
		stage = fmt.Sprintf("已生成，需复核 %d 处，详见对照表", review)
	}
	if verified {
		if !j.Example {
			j.updateMemory(s)
		}
	} else {
		stage = "部分内容未通过复检，请打开对照表核对。未更新词库"
	}
	j.mu.Lock()
	j.Status, j.Stage, j.Progress, j.ETA = "done", stage, 1, "已完成"
	j.mu.Unlock()
	j.logf("%s", stage)
	if err := j.save(); err != nil {
		return err
	}
	notifyWindows("CADTrans 图纸翻译", stage)
	return nil
}
