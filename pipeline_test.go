package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMaskUnmask(t *testing.T) {
	cases := []struct{ raw, core, tr, want string }{
		{`{\fSimSun|b0;端子排接线图}`, `端子排接线图`, `TERMINAL WIRING`, `{\fSimSun|b0;TERMINAL WIRING}`},
		{`固定于绝缘子上\P末端采用120mm²接地线`, `固定于绝缘子上⟦0⟧末端采用120mm²接地线`, `Fixed on insulators⟦0⟧End uses 120mm² earthing wire`, `固定于绝缘子上`[:0] + `Fixed on insulators\PEnd uses 120mm² earthing wire`},
		{`<> (共4处)`, `(共4处)`, `(4 PLACES)`, `<> (4 PLACES)`},
		{`前<>后`, `前⟦0⟧后`, `A⟦0⟧B`, `A<>B`},
	}
	for _, c := range cases {
		m := mask(c.raw)
		if m.Core != c.core {
			t.Fatalf("core(%q) = %q, want %q", c.raw, m.Core, c.core)
		}
		got, ok := unmask(m, c.tr)
		if !ok || got != c.want {
			t.Fatalf("unmask(%q) = %q (%v), want %q", c.raw, got, ok, c.want)
		}
	}
}

func TestMarkdownGlossary(t *testing.T) {
	mdContent := `
# 电气专业词汇手册

| 序号 | 类别 | 英文词汇 | 音标 | 中文 | 备注 |
|---|---|---|---|---|---|
| 1 | 一次设备 | Transformer | ... | n. 变压器 | 主变 |
| 2 | 保护测控 | Surge Arrester | ... | 避雷器 | 氧化锌 |
| 3 | 开关设备 | Circuit Breaker | ... | 断路器 | 真空 |

## 常用图纸注释
- 隔离开关: Disconnector
- 母线槽：Bus Duct
* 接地铜排 = Copper Earthing Bar
`
	tmp := filepath.Join(t.TempDir(), "terms.md")
	if err := os.WriteFile(tmp, []byte(mdContent), 0644); err != nil {
		t.Fatal(err)
	}
	rows, err := loadTable(tmp)
	if err != nil {
		t.Fatalf("loadTable(md) failed: %v", err)
	}
	t.Logf("Extracted %d pairs from MD: %#v", len(rows), rows)
	if len(rows) < 6 {
		t.Fatalf("expected at least 6 pairs, got %d: %#v", len(rows), rows)
	}
	g := newGlossary()
	for _, r := range rows {
		g.add(r[0], r[1], true)
	}
	if v, ok := g.lookup("变压器", "zh2en"); !ok || v != "Transformer" {
		t.Fatalf("lookup(变压器) = %q, want Transformer", v)
	}
	if v, ok := g.lookup("隔离开关", "zh2en"); !ok || v != "Disconnector" {
		t.Fatalf("lookup(隔离开关) = %q, want Disconnector", v)
	}
	if v, ok := g.lookup("接地铜排", "zh2en"); !ok || v != "Copper Earthing Bar" {
		t.Fatalf("lookup(接地铜排) = %q, want Copper Earthing Bar", v)
	}
}

func TestSyntheticProjectData(t *testing.T) {
	// Generate the entire fixture here. No local drawings, settings or glossaries.
	isolateDirs(t)
	const terms, entities = 2500, 52502
	var table strings.Builder
	table.WriteString("中文\t英文\n")
	for i := 0; i < terms; i++ {
		fmt.Fprintf(&table, "控制回路%04d\tControl circuit %04d\n", i, i)
	}
	path := filepath.Join(t.TempDir(), "glossary.tsv")
	if err := os.WriteFile(path, []byte(table.String()), 0600); err != nil {
		t.Fatal(err)
	}
	g, _ := buildGlossary([]string{path}, false, t.Logf)
	if len(g.ZhEn) != terms {
		t.Fatalf("expected %d pairs, got %d", terms, len(g.ZhEn))
	}
	if got, ok := g.lookup("控制回路2499", "zh2en"); !ok || got != "Control circuit 2499" {
		t.Fatalf("last glossary row: %q (%v)", got, ok)
	}

	var ext strings.Builder
	ext.WriteString("#ENC\x01utf8\n#ACADVER\x0124.3\n")
	for i := 0; i < entities; i++ {
		fmt.Fprintf(&ext, "TEXT\x01%X\x010\x01Model\x01控制回路%04d\n", i+1, i%terms)
	}
	ext.WriteString("#STAT\x01ACAD_TABLE\x013\n#END\n")
	extPath := filepath.Join(t.TempDir(), "ext.txt")
	if err := os.WriteFile(extPath, []byte(ext.String()), 0600); err != nil {
		t.Fatal(err)
	}
	er, err := parseExtract(extPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(er.Ents) != entities || er.Stats["ACAD_TABLE"] != 3 {
		t.Fatalf("unexpected extract: %d entities, %d tables", len(er.Ents), er.Stats["ACAD_TABLE"])
	}

	// 验证 encodeRepl 是纯 ASCII，且包含 \x02XXXX; 转义
	enc := encodeRepl("16 mm² 端子 (C)")
	for i := 0; i < len(enc); i++ {
		if enc[i] >= 128 {
			t.Fatalf("non-ascii byte in encodeRepl: %d", enc[i])
		}
	}
	if !strings.Contains(enc, "\x0200B2;") || !strings.Contains(enc, "\x025B50;") {
		t.Fatalf("unexpected encodeRepl: %q", enc)
	}
}

func TestParseItems(t *testing.T) {
	// 场景 1：标准数组
	res1 := parseItems(`[{"i":0,"t":"MEASURING INSTRUMENTS","c":1.0,"n":""}]`)
	if len(res1) != 1 || res1[0].T != "MEASURING INSTRUMENTS" {
		t.Fatalf("res1 failed: %#v", res1)
	}

	// 场景 2：用户遇到的真实报错情况（单条对象，未带方括号）
	res2 := parseItems(`{"i":0,"t":"MEASURING INSTRUMENTS","c":1.0,"n":""}`)
	if len(res2) != 1 || res2[0].T != "MEASURING INSTRUMENTS" {
		t.Fatalf("res2 failed: %#v", res2)
	}

	// 场景 3：带 thinking 标签以及未带方括号的多条 JSON 对象
	res3 := parseItems("<think>\nsome reasoning\n</think>\n{\"i\":0,\"t\":\"AAA\",\"c\":1.0}\n{\"i\":1,\"t\":\"BBB\",\"c\":0.9}")
	if len(res3) != 2 || res3[0].T != "AAA" || res3[1].T != "BBB" {
		t.Fatalf("res3 failed: %#v", res3)
	}

	// 场景 4：最终回答被截断，完整条目仍可抢救
	res4 := parseItems("<think>\nThinking about items...\n</think>\n[{\"i\":0,\"t\":\"TERMINAL BLOCK\",\"c\":0.95,\"w\":0.85},{\"i\":1,\"t\":\"CIRCUIT BREAKER\",\"c\":0.92},{\"i\":2,\"t\":\"TRUNCATED")
	if len(res4) != 2 || res4[0].T != "TERMINAL BLOCK" || res4[0].W != 0.85 || res4[1].T != "CIRCUIT BREAKER" {
		t.Fatalf("res4 failed: %#v", res4)
	}

	if got := parseItems(`<think>draft [{"i":0,"t":"NOT A FINAL TRANSLATION"}]`); len(got) != 0 {
		t.Fatalf("未结束的思考内容不应当作最终译文：%v", got)
	}
}

func TestTitleBlockNamesOutsideKeywordList(t *testing.T) {
	for _, src := range []string{"王小明", "陈 工", "张工", "李  工"} {
		if isEngineeringKeyword(src, "") {
			t.Errorf("title-block label appeared in suggested terms: %s", src)
		}
	}
	for _, src := range []string{"高压", "温控器", "保护柜", "接地线", "变压器"} {
		for _, dst := range []string{"", "Sample term"} {
			if !isEngineeringKeyword(src, dst) {
				t.Errorf("electrical keyword filtered: %s", src)
			}
		}
	}
}

func TestVer16Features(t *testing.T) {
	// 1. 图号/设备位号/编号/长句子/日期/图框标签过滤测试（防止污染翻译记忆库与术语检索）
	noisy := []struct{ src, dst string }{
		{"图号", "TEST-0000-A00-01"},
		{"图纸编号", "DEMO-PLAN-001"},
		{"A1-02-05", "A1-02-05"},
		{"QF1", "QF1"},
		{"XT-DEMO-12", "XT-DEMO-12"},
		{"1. 施工前必须核对尺寸", "Check dimensions before construction"},
		{"所有外露金属部件均应可靠接地", "All exposed metal parts shall be reliably grounded"},
		{"年", "Year"},
		{"月", "Month"},
		{"日", "Day"},
		{"审核", "Checked"},
		{"比例", "Scale"},
		{"未注焊缝高度为6mm", "Unnoted weld height 6mm"},
	}
	for _, c := range noisy {
		if !isDrawingCodeOrNoisy(c.src, c.dst) {
			t.Fatalf("expected noisy/drawing code true for (%q -> %q)", c.src, c.dst)
		}
		if isTerminology(c.src, c.dst) {
			t.Fatalf("expected isTerminology false for (%q -> %q)", c.src, c.dst)
		}
	}
	clean := []struct{ src, dst string }{
		{"断路器", "Circuit Breaker"},
		{"端子排接线图", "Terminal Block Wiring Diagram"},
		{"接地铜排", "Copper Earthing Bar"},
		{"避雷器", "Surge Arrester"},
		{"配电箱", "Distribution Board"},
	}
	for _, c := range clean {
		if isDrawingCodeOrNoisy(c.src, c.dst) {
			t.Fatalf("expected clean term false for (%q -> %q)", c.src, c.dst)
		}
		if !isTerminology(c.src, c.dst) {
			t.Fatalf("expected isTerminology true for (%q -> %q)", c.src, c.dst)
		}
	}

	// 1.1 图纸高频电气词与无关词过滤测试 (isEngineeringKeyword)
	if isEngineeringKeyword("年", "") || isEngineeringKeyword("月", "") || isEngineeringKeyword("日", "") || isEngineeringKeyword("  月  日", "  MONTH  DAY") {
		t.Fatalf("expected date words and spaced '  月  日' to be rejected by isEngineeringKeyword")
	}
	if isEngineeringKeyword("图号", "") || isEngineeringKeyword("比例", "") || isEngineeringKeyword("设    计", "DESIGN") || isEngineeringKeyword("审    核", "CHECK") || isEngineeringKeyword("名  称", "NAME") {
		t.Fatalf("expected title block meta and spaced labels to be rejected by isEngineeringKeyword")
	}
	if isEngineeringKeyword("张三", "ZHANG SAN") || isEngineeringKeyword("王小明", "WANG XIAOMING") || isEngineeringKeyword("未定义1234:1", "UNDEFINED 1234:1") {
		t.Fatalf("expected person names and undefined layer tags to be rejected by isEngineeringKeyword")
	}
	if isEngineeringKeyword("1. 施工前必须仔细核对各专业尺寸", "") {
		t.Fatalf("expected sentence notes to be rejected by isEngineeringKeyword")
	}
	if !isEngineeringKeyword("断路器", "Circuit Breaker") || !isEngineeringKeyword("变压器", "Transformer") || !isEngineeringKeyword("CIRCUIT BREAKER", "断路器") {
		t.Fatalf("expected engineering electrical terms to pass isEngineeringKeyword")
	}

	// 用自建数据区分中文释义、拼读列和被意外断开的术语。
	for _, p := range []string{"兰德马克 必尔丁", "阿克塞普蒂德 康特拉克特 阿芒特", "布雷克尔 斯维奇"} {
		if !isPhoneticTransliteration(p) || isTerminology(p, "Circuit Breaker") {
			t.Fatalf("phonetic text classified as a term: %q", p)
		}
	}
	table := `
| 序号 | 类别 | 英文 | 音标 | 中式拼读 | 中文 |
|---|---|---|---|---|---|
| 1 | 配电 | Circuit Breaker | /br/ | 瑟克特 布雷克尔 | 断路器 |
| 2 | 保护 | Trip Relay | /tr/ | 特里普 瑞雷 | 跳闸继电器 |
| 3 | 测量 | Current Transformer | /ct/ | 卡伦特 特兰斯福默 | 电流互 感器 |
`
	parsed := parseMarkdownGlossary(table)
	if len(parsed) != 3 || parsed[0][0] != "断路器" || parsed[0][1] != "Circuit Breaker" || parsed[2][0] != "电流互感器" {
		t.Fatalf("unexpected glossary columns or spacing: %#v", parsed)
	}

	// Exercise the on-disk reader without searching for any external files.
	var bulk strings.Builder
	bulk.WriteString("| 序号 | 英文 | 中式拼读 | 中文 |\n|---|---|---|---|\n")
	for i := 1; i <= 500; i++ {
		fmt.Fprintf(&bulk, "| %d | Circuit %03d | 瑟克特 布雷克尔 | 线路%03d |\n", i, i, i)
	}
	testTable := filepath.Join(t.TempDir(), "terms.md")
	if err := os.WriteFile(testTable, []byte(bulk.String()), 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := loadTable(testTable)
	if err != nil || len(rows) != 500 {
		t.Fatalf("Markdown import: %d rows, %v", len(rows), err)
	}
	for i, r := range rows {
		if len(r) < 2 || r[0] != fmt.Sprintf("线路%03d", i+1) || r[1] != fmt.Sprintf("Circuit %03d", i+1) {
			t.Fatalf("wrong glossary columns at row %d", i+1)
		}
	}

	// 2. 专业英语近义表达容错测试
	if !isSemanticallyClose("Earthing Bar", "Grounding Bar") {
		t.Fatalf("expected Earthing Bar and Grounding Bar to be semantically close")
	}
	if !isSemanticallyClose("Switchgear Cabinet", "Switchboard Cubicle") {
		t.Fatalf("expected Switchgear Cabinet and Switchboard Cubicle to be semantically close")
	}
	if !isSemanticallyClose("Measuring Instrument", "Measuring Instruments") {
		t.Fatalf("expected singular/plural to be semantically close")
	}

	// 3. 超框字宽自动缩窄测试（升级为反比例高密度压缩 0.48~0.94）
	cfgAuto := Settings{WidthMode: "auto", WidthPreset: 0.85}
	if wf := calcWidthFactor(1.05, 0, cfgAuto); wf != 1.0 {
		t.Fatalf("expected wf=1.0 for narrow text (<=1.08), got %v", wf)
	}
	if wf := calcWidthFactor(2.0, 0, cfgAuto); wf > 0.65 || wf < 0.48 {
		t.Fatalf("expected auto scaled wf between 0.48 and 0.65 for 2.0x width, got %v", wf)
	}
	cfgLock := Settings{WidthMode: "lock", WidthPreset: 0.82}
	if wf := calcWidthFactor(1.8, 0, cfgLock); wf != 0.82 {
		t.Fatalf("expected locked wf=0.82, got %v", wf)
	}
}

// isolateDirs 将 dataDir/workRoot 指向测试临时目录并在结束后恢复，
// 避免测试副作用写入宿主真实数据目录（含 staged.json 与 jobs 等状态）。
func isolateDirs(t *testing.T) {
	t.Helper()
	oldDataDir, oldWorkRoot := dataDir, workRoot
	tmpRoot := t.TempDir()
	dataDir = filepath.Join(tmpRoot, "data")
	workRoot = filepath.Join(tmpRoot, "work")
	if err := os.MkdirAll(filepath.Join(dataDir, "jobs"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workRoot, 0755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		dataDir, workRoot = oldDataDir, oldWorkRoot
	})
}

func TestMCPTools(t *testing.T) {
	isolateDirs(t)
	// 验证 list_jobs 在空任务时返回 "[]" 而非 "null"
	resList, err := mcpCall("list_jobs", nil)
	if err != nil {
		t.Fatalf("mcpCall list_jobs failed: %v", err)
	}
	if strings.TrimSpace(resList) == "null" {
		t.Fatalf("expected [] for list_jobs, got null")
	}

	// 验证 get_staged 接口返回
	resStaged, err := mcpCall("get_staged", nil)
	if err != nil {
		t.Fatalf("mcpCall get_staged failed: %v", err)
	}
	if !strings.Contains(resStaged, "hasStaged") || !strings.Contains(resStaged, "instructions") {
		t.Fatalf("get_staged response invalid: %s", resStaged)
	}

	// 验证 parseSubmittedItems 的高容错性（支持字符串 ID、translation 别名、confidence 字符串）
	testJSON := []byte(`{
		"jobId": "test-job-001",
		"items": [
			{"id": "1", "translation": "Transformer", "confidence": "0.98", "note": "IEC 60076"},
			{"id": 2, "dst": "Circuit Breaker", "conf": 0.95},
			{"id": 3, "t": "Surge Arrester", "s": "避雷器"}
		]
	}`)
	jobID, items, err := parseSubmittedItems(testJSON)
	if err != nil {
		t.Fatalf("parseSubmittedItems failed: %v", err)
	}
	if jobID != "test-job-001" || len(items) != 3 {
		t.Fatalf("unexpected parsed result: jobID=%s len=%d", jobID, len(items))
	}
	if items[0].ID != 1 || items[0].T != "Transformer" || items[0].Conf != 0.98 {
		t.Fatalf("item[0] mismatch: %+v", items[0])
	}
	if items[1].ID != 2 || items[1].T != "Circuit Breaker" {
		t.Fatalf("item[1] mismatch: %+v", items[1])
	}
	if items[2].ID != 3 || items[2].T != "Surge Arrester" || items[2].S != "避雷器" {
		t.Fatalf("item[2] mismatch: %+v", items[2])
	}
}

func TestMultiSchemeLayout(t *testing.T) {
	// 1. 测试平衡断行 balanceWrapEnglish（按 CAD 视觉宽度智能折为 2~3 行）
	sample := "MEASURING INSTRUMENTS FOR HYDRAULIC SYSTEM"
	wrapped, lines := balanceWrapEnglish(sample)
	if lines < 2 || lines > 3 {
		t.Fatalf("expected 2 or 3 lines, got %d", lines)
	}
	if !strings.Contains(wrapped, `\P`) {
		t.Fatalf("expected \\P in wrapped string: %s", wrapped)
	}
	t.Logf("Wrapped: %s (lines=%d)", wrapped, lines)

	// 2. 测试所有方案定义
	if len(AvailableSchemes) != 5 || AvailableSchemes[0].ID != "smart" {
		t.Fatalf("expected smart plus 4 available schemes, got %d", len(AvailableSchemes))
	}

	// 3. 测试 formatForScheme
	s := Settings{
		WidthMode:     "auto",
		WidthPreset:   0.85,
		LayoutSchemes: []string{"wrap", "width", "mask", "rayfit"},
	}

	// 方案一：wrap (二维折行 + 自适应字宽与字高)
	tWrap, wfWrap, hfWrap, modeWrap := formatForScheme("wrap", sample, 2.2, 0.85, s)
	if modeWrap != "wrap" || hfWrap > 0.90 || hfWrap < 0.64 || !strings.Contains(tWrap, `\P`) {
		t.Fatalf("unexpected wrap result: text=%s, wf=%f, hf=%f, mode=%s", tWrap, wfWrap, hfWrap, modeWrap)
	}

	// 方案二：width (严格单行，二维字宽+字高联动防溢出)
	tWidth, wfWidth, hfWidth, modeWidth := formatForScheme("width", sample, 2.2, 0.73, s)
	if modeWidth != "width" || wfWidth > 0.65 || hfWidth > 1.0 || strings.Contains(tWidth, `\P`) {
		t.Fatalf("unexpected width result: text=%s, wf=%f, hf=%f, mode=%s", tWidth, wfWidth, hfWidth, modeWidth)
	}

	// 方案三：mask
	_, _, _, modeMask := formatForScheme("mask", sample, 2.2, 0.85, s)
	if modeMask != "mask" {
		t.Fatalf("unexpected mask mode: %s", modeMask)
	}

	// 方案四：rayfit
	_, _, _, modeRay := formatForScheme("rayfit", sample, 2.2, 0.85, s)
	if modeRay != "rayfit" {
		t.Fatalf("unexpected rayfit mode: %s", modeRay)
	}

	// 4. 测试 activeSchemes
	act := activeSchemes(s)
	if len(act) != 4 {
		t.Fatalf("expected 4 active schemes, got %d", len(act))
	}
}

func TestMultiSchemeLayoutEnZh(t *testing.T) {
	if len(AvailableSchemesEnZh) != 5 || AvailableSchemesEnZh[0].ID != "smart" {
		t.Fatalf("expected 5 available EN->ZH schemes, got %d", len(AvailableSchemesEnZh))
	}

	s := Settings{
		LayoutSchemesEnZh: []string{"unbreak", "center", "expand", "asis"},
	}

	act := activeSchemesEnZh(s)
	if len(act) != 4 {
		t.Fatalf("expected 4 active EN->ZH schemes, got %d", len(act))
	}

	rawSrcBroken := "MEASURING\\PINSTRUMENTS\\PFOR HYDRAULIC"
	dstBrokenZh := "液压\\P系统\\P测量仪表"

	// 1. unbreak: 智能合流为单行
	txtUnbreak, wfUnbreak, hfUnbreak, modeUnbreak := formatForSchemeEnZh("unbreak", rawSrcBroken, dstBrokenZh, s)
	if strings.Contains(txtUnbreak, `\P`) || strings.Contains(txtUnbreak, "\n") {
		t.Fatalf("unbreak failed to remove line breaks: %s", txtUnbreak)
	}
	if wfUnbreak != 1.0 || hfUnbreak != 1.0 || modeUnbreak != "unbreak" {
		t.Fatalf("unexpected unbreak values: wf=%f, hf=%f, mode=%s", wfUnbreak, hfUnbreak, modeUnbreak)
	}

	// 2. center: 居中对齐
	_, wfCenter, hfCenter, modeCenter := formatForSchemeEnZh("center", rawSrcBroken, dstBrokenZh, s)
	if modeCenter != "center" || wfCenter != 1.0 || hfCenter != 1.0 {
		t.Fatalf("unexpected center values: wf=%f, hf=%f, mode=%s", wfCenter, hfCenter, modeCenter)
	}

	// 3. expand: 适度饱满填补 (hf=1.15, wf=1.05)
	_, wfExpand, hfExpand, modeExpand := formatForSchemeEnZh("expand", rawSrcBroken, dstBrokenZh, s)
	if modeExpand != "expand" || wfExpand != 1.05 || hfExpand != 1.15 {
		t.Fatalf("unexpected expand values: wf=%f, hf=%f, mode=%s", wfExpand, hfExpand, modeExpand)
	}

	// 4. asis: 原位保真
	txtAsis, wfAsis, hfAsis, modeAsis := formatForSchemeEnZh("asis", rawSrcBroken, dstBrokenZh, s)
	if modeAsis != "asis" || wfAsis != 1.0 || hfAsis != 1.0 || txtAsis != dstBrokenZh {
		t.Fatalf("unexpected asis values: txt=%s, wf=%f, hf=%f, mode=%s", txtAsis, wfAsis, hfAsis, modeAsis)
	}
}

func TestStagedStateAndMCPFallback(t *testing.T) {
	isolateDirs(t)

	// 刻意使用无效文件头，让测试止于工作副本校验。伪造 AC1027 会
	// 在装有 AutoCAD 的机器上启动真实控制台，偶发占用测试目录。
	tmpDwg := filepath.Join(t.TempDir(), "test_panel.dwg")
	if err := os.WriteFile(tmpDwg, []byte("INVALID_DWG_HEADER"), 0600); err != nil {
		t.Fatal(err)
	}

	// 测试 saveStaged 与 getStaged
	st := StagedState{
		Files:      []string{tmpDwg},
		Glossaries: []string{"test_glo.md"},
		Direction:  "zh2en",
		OutDir:     t.TempDir(),
	}
	if err := saveStaged(st); err != nil {
		t.Fatalf("saveStaged failed: %v", err)
	}

	loaded := getStaged()
	if len(loaded.Files) != 1 || loaded.Files[0] != tmpDwg {
		t.Fatalf("getStaged failed: %+v", loaded)
	}

	// 测试 create_job 在未传 files 参数时自动使用暂存图纸
	res, err := mcpCall("create_job", []byte(`{}`))
	if err == nil {
		t.Fatalf("expected invalid staged drawing to fail extraction, got %s", res)
	}
	jobs := listJobSummaries()
	if len(jobs) != 1 || !strings.Contains(err.Error(), "jobId="+jobs[0].ID) {
		t.Fatalf("expected one staged job, got %d: %v", len(jobs), err)
	}
	j, readErr := readJobFile(filepath.Join(jobDir(jobs[0].ID), "job.json"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if j.Status != "error" || j.Direction != st.Direction || len(j.Files) != 1 ||
		j.Files[0].Src != tmpDwg || !strings.Contains(j.Files[0].Err, "不是可识别的 DWG") {
		t.Fatalf("unexpected staged job: status=%s direction=%s files=%+v err=%s", j.Status, j.Direction, j.Files, j.Err)
	}
}

func TestBlockAndResidualSweep(t *testing.T) {
	// 1. 图框与目录高频动态模板匹配测试（含 CAD 对齐空格）
	patterns := []struct {
		src  string
		want string
	}{
		{"第 1 页", "PAGE 1"},
		{"第  12  页", "PAGE 12"},
		{"共  5  页", "TOTAL 5 PAGES"},
		{"第 1 分册", "SUB-VOLUME 1"},
		{"第  3  分 册", "SUB-VOLUME 3"},
		{"第 2 册", "VOLUME 2"},
		{"共 4 册", "TOTAL 4 VOLUMES"},
		{"卷 册 说 明", "VOLUME DESCRIPTION"},
		{"图 纸 目 录", "DRAWING DIRECTORY"},
		{"设    计", "DESIGNED BY"},
		{"校    对", "CHECKED BY"},
		{"审    核", "EXAMINED BY"},
		{"2025年11月", "2025-11"},
		{"2025年11月10日", "2025-11-10"},
	}
	for _, p := range patterns {
		got, ok := matchDrawingPattern(p.src, "zh2en")
		if !ok || got != p.want {
			t.Fatalf("matchDrawingPattern(%q) = (%q, %v), want (%q, true)", p.src, got, ok, p.want)
		}
	}

	// 2. 词库对内部 CAD 空格词条的自动归一化匹配测试
	g := newGlossary()
	g.add("端子排接线图", "TERMINAL BLOCK WIRING DIAGRAM", true)
	g.add("接地铜排", "COPPER EARTHING BAR", true)
	if v, ok := g.lookup("端 子 排 接 线 图", "zh2en"); !ok || v != "TERMINAL BLOCK WIRING DIAGRAM" {
		t.Fatalf("spaced glossary lookup failed: got (%q, %v)", v, ok)
	}

	// 3. 回写前原文残留清扫测试 (cleanResidualCJK)
	jobDict := map[string]string{
		"控制柜": "CONTROL CABINET",
	}
	dirty := "1. 接地铜排 - 控制柜 (第 2 分册 / 共 5 页)"
	cleaned := cleanResidualCJK(dirty, jobDict, g, nil)
	if hasCJK(cleaned) {
		t.Fatalf("cleanResidualCJK failed to remove all CJK: %q -> %q", dirty, cleaned)
	}
	if !strings.Contains(cleaned, "COPPER EARTHING BAR") || !strings.Contains(cleaned, "CONTROL CABINET") || !strings.Contains(cleaned, "SUB-VOLUME 2") || !strings.Contains(cleaned, "TOTAL 5 PAGES") {
		t.Fatalf("unexpected cleanResidualCJK output: %q", cleaned)
	}
	t.Logf("cleanResidualCJK: %q -> %q", dirty, cleaned)
}

func TestMemoryBankAndTableCompression(t *testing.T) {
	// 1. 验证 cadtr.lsp 括号完全平衡
	lspBytes, err := os.ReadFile("cadtr.lsp")
	if err != nil {
		t.Fatalf("read cadtr.lsp failed: %v", err)
	}
	inStr := false
	inComment := false
	esc := false
	depth := 0
	for _, b := range lspBytes {
		if inComment {
			if b == '\n' {
				inComment = false
			}
			continue
		}
		if inStr {
			if esc {
				esc = false
			} else if b == '\\' {
				esc = true
			} else if b == '"' {
				inStr = false
			}
			continue
		}
		if b == ';' {
			inComment = true
		} else if b == '"' {
			inStr = true
		} else if b == '(' {
			depth++
		} else if b == ')' {
			depth--
			if depth < 0 {
				t.Fatalf("cadtr.lsp has unmatched closing parenthesis")
			}
		}
	}
	if depth != 0 {
		t.Fatalf("cadtr.lsp parenthesis depth = %d, want 0", depth)
	}

	// 2. 验证带 "超框风险" 标记的专业词条能够正常沉淀到 memory.tsv 且更新计数与日志
	oldDataDir := dataDir
	dataDir = t.TempDir()
	defer func() { dataDir = oldDataDir }()

	useMemTrue := true
	j := &Job{
		ID:        "test-mem-job",
		Direction: "zh2en",
		UseMemory: &useMemTrue,
		Entries: []*Entry{
			{
				ID:      1,
				Src:     "断路器控制回路",
				Dst:     "CIRCUIT BREAKER CONTROL CIRCUIT",
				DstCore: "CIRCUIT BREAKER CONTROL CIRCUIT",
				Origin:  "AI",
				Conf:    0.95,
				Width:   2.85,
				Flags:   "超框风险", // 之前因 Flags != "" 被误拦截，现在必须正常沉淀！
			},
			{
				ID:      2,
				Src:     "微机综合保护装置",
				Dst:     "MICROCOMPUTER PROTECTION DEVICE",
				DstCore: "MICROCOMPUTER PROTECTION DEVICE",
				Origin:  "AI",
				Conf:    0.92,
				Width:   2.40,
				Flags:   "超框风险",
			},
			{
				ID:      3,
				Src:     "模糊词条",
				Dst:     "UNCERTAIN TERM",
				DstCore: "UNCERTAIN TERM",
				Origin:  "AI",
				Conf:    0.50,
				Flags:   "AI不确定;超框风险", // 含 AI不确定 的不应沉淀
			},
		},
	}
	os.MkdirAll(jobDir(j.ID), 0755)
	s := getSettings()
	added, total := j.updateMemory(s)
	if added != 2 || total != 2 {
		t.Fatalf("updateMemory expected added=2, total=2, got added=%d, total=%d", added, total)
	}
	if !strings.Contains(j.logTail(4096), "🧠 [知识库沉淀]") {
		t.Fatalf("expected knowledge precipitation log in job log, got: %s", j.logTail(4096))
	}

	// 3. 验证单任务 UseMemory 开关优先级
	useMemFalse := false
	j.UseMemory = &useMemFalse
	if j.shouldUseMemory(s) {
		t.Fatalf("expected shouldUseMemory=false when job.UseMemory is false")
	}

	// 4. 验证 CAD 视觉宽度与二维自适应字宽+字高算法
	vwZh := cadVisualWidth("接地铜排")         // 4 * 2.0 = 8.0
	vwEn := cadVisualWidth("EARTHING BAR") // 大写字母视觉宽度 > 1.0
	if vwZh != 8.0 || vwEn <= 12.0 {
		t.Fatalf("unexpected cadVisualWidth: zh=%.2f, en=%.2f", vwZh, vwEn)
	}

	// 当超框倍数达到 2.8x 时，单行压缩必须联动缩窄字宽 (<=0.56) 与微降字高 (<1.0)
	wf1, hf1 := calcSingleLineFit(2.8, 0.85)
	if wf1 > 0.56 || hf1 >= 1.0 {
		t.Fatalf("calcSingleLineFit(2.8) too conservative: wf=%.2f, hf=%.2f", wf1, hf1)
	}

	// 折行方案在超框 3.0x 时，不仅自动折行，单行最长若仍超框也会同步压缩字宽与字高
	txtWrap, wfWrap, hfWrap, modeWrap := formatForScheme("wrap", "TRANSFORMER DIFFERENTIAL PROTECTION", 3.0, 0.70, s)
	if modeWrap != "wrap" || !strings.Contains(txtWrap, `\P`) || wfWrap > 0.85 || hfWrap > 0.90 {
		t.Fatalf("formatForScheme(wrap, 3.0x) unexpected: txt=%q, wf=%.2f, hf=%.2f, mode=%s", txtWrap, wfWrap, hfWrap, modeWrap)
	}
	t.Logf("formatForScheme(wrap, 3.0x) -> txt=%q, wf=%.2f, hf=%.2f, mode=%s", txtWrap, wfWrap, hfWrap, modeWrap)
}

func TestServerHTTPAPI(t *testing.T) {
	oldDataDir := dataDir
	oldWorkRoot := workRoot
	tmpRoot := t.TempDir()
	dataDir = filepath.Join(tmpRoot, "data")
	workRoot = filepath.Join(tmpRoot, "work")
	if err := os.MkdirAll(filepath.Join(dataDir, "jobs"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workRoot, 0755); err != nil {
		t.Fatal(err)
	}
	defer func() {
		for {
			select {
			case <-queue:
			default:
				goto drained
			}
		}
	drained:
		activeMu.Lock()
		delete(active, "http-test-job")
		activeMu.Unlock()
		dataDir = oldDataDir
		workRoot = oldWorkRoot
	}()

	ts := httptest.NewServer(newServerMux())
	defer ts.Close()

	// 1. 静态前端页面与 toast/过滤条渲染检查
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET / failed: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(bodyBytes), `id="toastWrap"`) || !strings.Contains(string(bodyBytes), `setGloSource`) {
		t.Fatalf("GET / unexpected response: status=%d len=%d", resp.StatusCode, len(bodyBytes))
	}

	// 2. /api/info 基础信息
	resp, err = http.Get(ts.URL + "/api/info")
	if err != nil {
		t.Fatalf("GET /api/info failed: %v", err)
	}
	var infoResp struct {
		Version  string   `json:"version"`
		MemCount int      `json:"memCount"`
		Settings Settings `json:"settings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&infoResp); err != nil {
		resp.Body.Close()
		t.Fatalf("decode /api/info failed: %v", err)
	}
	resp.Body.Close()
	if infoResp.Version == "" {
		t.Fatalf("expected non-empty version in /api/info")
	}

	// 3. /api/staged 暂存读写往返（getStaged 会校验文件真实存在）
	demoDwg := filepath.Join(tmpRoot, "a.dwg")
	if err := os.WriteFile(demoDwg, []byte("AC1027"), 0644); err != nil {
		t.Fatal(err)
	}
	stagedPayload := fmt.Sprintf(`{"files":[%q],"glossaries":[],"direction":"zh2en","useMemory":false}`, demoDwg)
	resp, err = http.Post(ts.URL+"/api/staged", "application/json", strings.NewReader(stagedPayload))
	if err != nil {
		t.Fatalf("POST /api/staged failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("POST /api/staged status = %d", resp.StatusCode)
	}
	resp, err = http.Get(ts.URL + "/api/staged")
	if err != nil {
		t.Fatalf("GET /api/staged failed: %v", err)
	}
	var stagedOut StagedState
	if err := json.NewDecoder(resp.Body).Decode(&stagedOut); err != nil {
		resp.Body.Close()
		t.Fatalf("decode GET /api/staged failed: %v", err)
	}
	resp.Body.Close()
	if len(stagedOut.Files) != 1 || stagedOut.Files[0] != demoDwg || stagedOut.UseMemory == nil || *stagedOut.UseMemory {
		t.Fatalf("unexpected staged roundtrip: %+v", stagedOut)
	}

	// 4. 术语与记忆库分源检索 (source=mem / source=glo)
	gloPath := filepath.Join(tmpRoot, "terms.md")
	if err := os.WriteFile(gloPath, []byte("| 中文 | 英文 |\n|---|---|\n| 断路器 | CIRCUIT BREAKER |\n"), 0644); err != nil {
		t.Fatal(err)
	}
	appendMemory([][2]string{{"母联开关", "BUS COUPLER BREAKER"}})

	resp, err = http.Get(ts.URL + "/api/glossary-search?source=mem&q=COUPLER")
	if err != nil {
		t.Fatalf("GET /api/glossary-search failed: %v", err)
	}
	var searchMem struct {
		Items []struct {
			Zh     string `json:"zh"`
			En     string `json:"en"`
			Source string `json:"source"`
		} `json:"items"`
		MatchedCount int `json:"matchedCount"`
		TotalMem     int `json:"totalMem"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&searchMem); err != nil {
		resp.Body.Close()
		t.Fatalf("decode glossary-search mem failed: %v", err)
	}
	resp.Body.Close()
	if searchMem.TotalMem != 1 || len(searchMem.Items) != 1 || searchMem.Items[0].Source != "记忆库" {
		t.Fatalf("unexpected mem glossary-search response: %+v", searchMem)
	}

	postSearchBody := fmt.Sprintf(`{"q":"BREAKER","source":"glo","glossaries":[%q]}`, gloPath)
	resp, err = http.Post(ts.URL+"/api/glossary-search", "application/json", strings.NewReader(postSearchBody))
	if err != nil {
		t.Fatalf("POST /api/glossary-search failed: %v", err)
	}
	var searchGlo struct {
		Items []struct {
			Zh     string `json:"zh"`
			Source string `json:"source"`
		} `json:"items"`
		TotalGlo int `json:"totalGlo"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&searchGlo); err != nil {
		resp.Body.Close()
		t.Fatalf("decode POST glossary-search failed: %v", err)
	}
	resp.Body.Close()
	if searchGlo.TotalGlo != 1 || len(searchGlo.Items) != 1 || searchGlo.Items[0].Source != "术语表" || searchGlo.Items[0].Zh != "断路器" {
		t.Fatalf("unexpected glo glossary-search response: %+v", searchGlo)
	}

	// 5. /api/job/update 草稿不提前沉淀到记忆库 + /api/job/finalize 队列防重保护
	j := &Job{
		ID:        "http-test-job",
		Name:      "test_panel",
		Direction: "zh2en",
		Status:    "waiting_finalize",
		Stage:     "等待确认写入",
		Entries: []*Entry{
			{ID: 0, Src: "电压互感器", Dst: "POTENTIAL TRANSFORMER", DstCore: "POTENTIAL TRANSFORMER", Origin: "AI", Conf: 0.9},
		},
	}
	if err := os.MkdirAll(jobDir(j.ID), 0755); err != nil {
		t.Fatal(err)
	}
	activeMu.Lock()
	active[j.ID] = j
	activeMu.Unlock()
	if err := j.save(); err != nil {
		t.Fatal(err)
	}

	updReq := `{"id":"http-test-job","edits":{"0":"VOLTAGE TRANSFORMER"},"rerun":false}`
	resp, err = http.Post(ts.URL+"/api/job/update", "application/json", strings.NewReader(updReq))
	if err != nil {
		t.Fatalf("POST /api/job/update failed: %v", err)
	}
	var updOut struct {
		OK       bool `json:"ok"`
		Updated  int  `json:"updated"`
		MemCount int  `json:"memCount"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&updOut); err != nil {
		resp.Body.Close()
		t.Fatalf("decode /api/job/update failed: %v", err)
	}
	resp.Body.Close()
	if !updOut.OK || updOut.Updated != 1 || updOut.MemCount != 1 {
		t.Fatalf("unexpected /api/job/update result: %+v", updOut)
	}
	if j.Status != "waiting_finalize" || j.Entries[0].DstCore != "VOLTAGE TRANSFORMER" {
		t.Fatalf("unexpected job state after edit: status=%s dstCore=%s", j.Status, j.Entries[0].DstCore)
	}

	resp, err = http.Post(ts.URL+"/api/job/finalize?id=http-test-job", "application/json", nil)
	if err != nil {
		t.Fatalf("POST /api/job/finalize failed: %v", err)
	}
	var finOut struct {
		OK     bool   `json:"ok"`
		Status string `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&finOut); err != nil {
		resp.Body.Close()
		t.Fatalf("decode /api/job/finalize failed: %v", err)
	}
	resp.Body.Close()
	if !finOut.OK || finOut.Status != "queued" {
		t.Fatalf("unexpected finalize response: %+v", finOut)
	}

	// 重复提交应拒绝，避免并发重跑
	resp, err = http.Post(ts.URL+"/api/job/finalize?id=http-test-job", "application/json", nil)
	if err != nil {
		t.Fatalf("duplicate finalize request failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("expected 400 on duplicate finalize, got %d", resp.StatusCode)
	}

	// 6. 状态写接口必须拒绝 GET（浏览器预取/直开链接不得改动任务状态）
	for _, ep := range []string{"/api/job/finalize", "/api/job/cancel", "/api/job/retry", "/api/job/delete"} {
		resp, err = http.Get(ts.URL + ep + "?id=http-test-job")
		if err != nil {
			t.Fatalf("GET %s failed: %v", ep, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("GET %s: expected 405, got %d", ep, resp.StatusCode)
		}
	}
}
