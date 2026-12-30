package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestDrawingReferenceProtection(t *testing.T) {
	for _, tc := range []struct {
		src, tr, want string
		ok            bool
	}{
		{"回路 (2) [1]", "CIRCUIT (2) [1]", "CIRCUIT (2) [1]", true},
		{"端子 ［01］ 【3】 <4>", "TERMINAL ［01］ 【3】 <4>", "TERMINAL ［01］ 【3】 <4>", true},
		{`回路(0)\P电源 [1]`, "CIRCUIT (0)⟦0⟧SUPPLY [1]", `CIRCUIT (0)\PSUPPLY [1]`, true},
		{`回路(0)\P电源`, "CIRCUIT (0) SUPPLY", "CIRCUIT (0) SUPPLY", false},
		{`回路\P电源`, "CIRCUIT [0] SUPPLY", `CIRCUIT \P SUPPLY`, true},
		{`回路\P电源`, "CIRCUIT [0] (0) SUPPLY", "CIRCUIT [0] (0) SUPPLY", false},
		{`回路\P电源`, "CIRCUIT ⟦44⟧ SUPPLY", "CIRCUIT ⟦44⟧ SUPPLY", false},
		{`回路\P电源`, "CIRCUIT ⟦0⟧⟦0⟧ SUPPLY", `CIRCUIT \P⟦0⟧ SUPPLY`, false},
	} {
		got, ok := unmask(mask(tc.src), tc.tr)
		if got != tc.want || ok != tc.ok {
			t.Errorf("unmask(%q,%q)=%q,%v want %q,%v", tc.src, tc.tr, got, ok, tc.want, tc.ok)
		}
	}
	src := `图号%<\AcObjProp Object(%<\_ObjId 984276>%).Name>%\P电压`
	m := mask(src)
	if strings.Contains(m.Core, "984276") || m.Core != "图号⟦0⟧电压" {
		t.Fatalf("nested field leaked: %#v", m)
	}
	dst, ok := unmask(m, "DWG⟦0⟧VOLTAGE")
	if !ok || dst != `DWG%<\AcObjProp Object(%<\_ObjId 984276>%).Name>%\PVOLTAGE` {
		t.Fatal(dst)
	}
	if !hasFormatIssue(&Entry{Src: src, Dst: strings.ReplaceAll(dst, "984276", "984277")}) {
		t.Fatal("field mutation allowed")
	}
}

func TestDrawingParameterProtection(t *testing.T) {
	for _, tc := range []struct{ src, dst, want string }{
		{"端子 XT1:02", "TERMINAL XT1:02", ""},
		{"端子 XT1:02", "TERMINAL XT1:2", "参数变动"},
		{"进线 QF1", "FEEDER QS1", "参数变动"},
		{"回路 401-1", "CIRCUIT 401-2", "参数变动"},
		{"回路 (2) [1]", "CIRCUIT [1]", "参数变动"},
		{"电源 DC 220V", "SUPPLY AC 220 V", "参数变动"},
		{"电源 220 V", "SUPPLY 220 kV", "参数变动"},
		{"电源 220 V", "SUPPLY 220", "参数待核"},
		{"电源 220 V", "SUPPLY 220 A", "参数变动"},
		{"电源 0.4 千伏", "SUPPLY 400 V", ""},
		{"电源 0.4kV", "Nguồn 0,4 kV", ""},
		{"电缆 3×4×2.5mm²", "CABLE 3 x 4 x 2.5 MM2", ""},
		{"电缆 3×4×2.5mm²", "CABLE 3 x 4 x 2.5 mm", "参数变动"},
		{"接地线 ４×２．５平方毫米", "WIRE 4x2.5 mm²", ""},
		{"接地电阻≤4Ω", "RESISTANCE <=4 ohm", ""},
		{"温度 -25℃", "TEMPERATURE 25 C", "参数变动"},
		{"角度 45°±2°", "ANGLE 45%%d%%p2%%d", ""},
		{"第十二页", "PAGE 12", ""},
		{"线路 1、2、3", "LINES 1, 2, 3", "参数待核"},
		{"线路 1,000 V", "LINE 1000 V", "参数待核"},
		{"输出 10 V 20 A", "OUTPUT 20 A 10 V", ""},
		{"输出 10 V 20 A", "OUTPUT 10 A 20 V", "参数变动"},
	} {
		if got := parameterFlag(tc.src, tc.dst); got != tc.want {
			t.Errorf("%q -> %q: got %q want %q", tc.src, tc.dst, got, tc.want)
		}
	}
}

func TestManualDraftAndWriteValidation(t *testing.T) {
	isolateDirs(t)
	s := getSettings()
	j := &Job{ID: "manual-draft", Engine: "external", Direction: "zh2en", Entries: []*Entry{
		{ID: 4, Src: `{\fSimSun;线路\P编号 (2)}`},
		{ID: 9, Src: "断路器"},
	}}
	if _, err := applyManualEditsLocked(j, map[int]string{4: "LINE⟦0⟧NO. (2)", 987: "invalid"}, s); err == nil || j.Entries[0].Dst != "" {
		t.Fatal("invalid edit changed a different row")
	}
	if _, err := applyManualEditsLocked(j, map[int]string{4: "LINE⟦0⟧NO. (2)", 9: "BREAKER"}, s); err != nil {
		t.Fatal(err)
	}
	if j.Entries[0].Origin != "人工" || j.Entries[0].Dst != `{\fSimSun;LINE\PNO. (2)}` {
		t.Fatalf("edited row %+v", j.Entries[0])
	}
	if err := validateForWriteLocked(j); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(memPath()); !os.IsNotExist(err) {
		t.Fatal("draft entered memory")
	}
	for _, draft := range []string{"", "LINE NO. (2)", "LINE⟦0⟧NO. (3)", `LINE⟦0⟧\C1;NO. (2)`} {
		if _, err := applyManualEditsLocked(j, map[int]string{4: draft}, s); err != nil {
			t.Fatal(err)
		}
		if err := validateForWriteLocked(j); err == nil {
			t.Errorf("accepted invalid output %q", draft)
		}
	}
	j.Entries = []*Entry{{ID: 8, Src: "保持原文"}}
	if err := validateForWriteLocked(j); err == nil {
		t.Fatal("untranslated entry allowed")
	}
	j.Engine = "none"
	if err := validateForWriteLocked(j); err != nil {
		t.Fatal(err)
	}
}

func TestManualPasteOriginalCADCodes(t *testing.T) {
	for _, tc := range []struct{ src, paste, core, raw string }{
		{`接线说明\P端子排`, `Wiring notes\PTerminal strip`, "Wiring notes⟦0⟧Terminal strip", `Wiring notes\PTerminal strip`},
		{`{\fSimSun;接线说明\P端子排}`, `{\fSimSun;Wiring notes\PTerminal strip}`, "Wiring notes⟦0⟧Terminal strip", `{\fSimSun;Wiring notes\PTerminal strip}`},
		{`{\fSimSun;接线说明\P端子排}`, `Wiring notes\PTerminal strip`, "Wiring notes⟦0⟧Terminal strip", `{\fSimSun;Wiring notes\PTerminal strip}`},
		{`<> (共 2 处)`, `<> (2 PLACES)`, "(2 PLACES)", `<> (2 PLACES)`},
		{`端子\P回路\N合闸 (2)`, `Terminals\PCircuit\NClose (2)`, "Terminals⟦0⟧Circuit⟦1⟧Close (2)", `Terminals\PCircuit\NClose (2)`},
	} {
		e := &Entry{ID: 3, Src: tc.src}
		j := &Job{Engine: "external", Direction: "zh2en", Entries: []*Entry{e}}
		if _, err := applyManualEditsLocked(j, map[int]string{3: tc.paste}, getSettings()); err != nil {
			t.Fatal(err)
		}
		if err := validateForWriteLocked(j); err != nil || e.DstCore != tc.core || e.Dst != tc.raw || e.PHFail {
			t.Errorf("%q -> %+v, %v", tc.paste, e, err)
		}
	}
	for _, raw := range []string{`Wiring notes\NTerminal strip`, `Wiring notes\PTerminal\Pstrip`, `{\fArial;Wiring notes\PTerminal strip}`, `Wiring notes\C1;\PTerminal strip`} {
		j := &Job{Engine: "external", Direction: "zh2en", Entries: []*Entry{{ID: 3, Src: `{\fSimSun;接线说明\P端子排}`}}}
		if _, err := applyManualEditsLocked(j, map[int]string{3: raw}, getSettings()); err != nil {
			t.Fatal(err)
		}
		if err := validateForWriteLocked(j); err == nil {
			t.Errorf("accepted new or modified control codes: %s", raw)
		}
	}
}

func TestManualMemoryPriorityAndLanguageFilter(t *testing.T) {
	isolateDirs(t)
	j := &Job{ID: "memory-order", Direction: "zh2en", Entries: []*Entry{{ID: 0, Src: "断路器"}}}
	s := getSettings()
	s.CloudAutoMem = false
	appendMemory([][2]string{{"断路器", "OLD BREAKER"}})
	for _, tr := range []string{"SWITCH", "CIRCUIT BREAKER"} {
		if _, err := applyManualEditsLocked(j, map[int]string{0: tr}, s); err != nil {
			t.Fatal(err)
		}
		if added, total := j.updateMemory(s); added != 1 || total != 1 {
			t.Fatalf("manual %s: %d/%d", tr, added, total)
		}
	}
	if added, total := j.updateMemory(s); added != 0 || total != 1 {
		t.Fatalf("duplicate: %d/%d", added, total)
	}
	appendMemory([][2]string{{"断路器", "AI REWRITE"}})
	g := getMemoryGlossaryCached()
	if got, _ := g.lookup("断路器", "zh2en"); got != "CIRCUIT BREAKER" {
		t.Fatalf("lost human correction: %s", got)
	}
	if _, ok := g.lookup("OLD BREAKER", "en2zh"); ok {
		t.Fatal("stale reverse lookup survived")
	}
	if _, ok := g.lookup("SWITCH", "en2zh"); ok {
		t.Fatal("previous correction still used in reverse")
	}
	for _, v := range []string{"WIRE 3×2", "Ø TERMINAL", "ÉLECTRIQUE", "INVERTER", "A±B"} {
		if looksLikeLang(v, "vi") {
			t.Errorf("not a Vietnamese marker: %q", v)
		}
	}
	if err := os.WriteFile(memPathFor("vi"), []byte("逆变器\tINVERTER\n断路器\tBộ ngắt mạch\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := getMemoryGlossaryFor("vi").lookup("逆变器", "zh2en"); ok {
		t.Fatal("old English term leaked into vi")
	}
	if v, ok := getMemoryGlossaryFor("vi").lookup("断路器", "zh2en"); !ok || v != "Bộ ngắt mạch" {
		t.Fatal("missing Vietnamese term")
	}
	appendMemoryFor("vi", [][2]string{{"逆变器", "INVERTER"}})
	appendMemory([][2]string{{"逆变器", "Bộ nghịch lưu"}})
	for _, lang := range []string{"", "vi"} {
		if _, ok := getMemoryGlossaryFor(lang).lookup("逆变器", "zh2en"); ok {
			t.Errorf("cross-language lookup: %s", lang)
		}
	}
	mix := newGlossary()
	mix.add("逆变器", "Bộ nghịch lưu", true)
	if _, ok := j.gloLookup(mix, "逆变器", "zh2en"); ok {
		t.Fatal("English job used a Vietnamese glossary")
	}
	if h := mix.hints([]string{"逆变器"}, "zh2en", 60); len(h) != 0 {
		t.Fatal("non-English term leaked into English reference hints")
	}
	if got := cleanResidualCJK("PV 逆变器", nil, mix, nil); strings.Contains(got, "nghịch") {
		t.Fatal("fallback inserted Vietnamese")
	}
}

func TestMemoryWriteFailureDoesNotIncreaseCount(t *testing.T) {
	isolateDirs(t)
	if err := os.MkdirAll(filepath.Join(dataDir, "memory.tsv"), 0700); err != nil {
		t.Fatal(err)
	}
	j := &Job{ID: "write-failure", Direction: "zh2en", Entries: []*Entry{{ID: 0, Src: "断路器", Dst: "BREAKER", DstCore: "BREAKER", Origin: "人工"}}}
	if added, _ := j.updateMemory(getSettings()); added != 0 || j.MemAdded != 0 {
		t.Fatal("failed write counted as saved")
	}
}

func TestLegacyMemoryAppendKeepsEncodingAndRows(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		isolateDirs(t)
		initial := []byte("电缆\tCABLE\t2025-01-01")
		if legacy {
			var err error
			initial, err = simplifiedchinese.GB18030.NewEncoder().Bytes(initial)
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(memPath(), initial, 0600); err != nil {
			t.Fatal(err)
		}
		n, err := storeMemoryPairs("", [][2]string{{"断路器", "BREAKER"}}, [][2]string{{"断路器", "OLD AI"}, {"开关", "SWITCH"}})
		if err != nil || n != 2 {
			t.Fatalf("saved %d, %v", n, err)
		}
		raw, err := os.ReadFile(memPath())
		if err != nil || !bytes.HasPrefix(raw, initial) {
			t.Fatalf("original bytes changed %v", err)
		}
		got := getMemoryGlossaryCached()
		for zh, want := range map[string]string{"电缆": "CABLE", "断路器": "BREAKER", "开关": "SWITCH"} {
			if v, _ := got.lookup(zh, "zh2en"); v != want {
				t.Errorf("legacy=%v %q: %s want %s", legacy, zh, v, want)
			}
		}
	}
}

func TestManualEditingLastPendingEntryLeavesAssistantQueue(t *testing.T) {
	for _, draft := range []string{"CIRCUIT BREAKER", ""} {
		j := &Job{Engine: "external", Status: "waiting_ai", Direction: "zh2en", Entries: []*Entry{{ID: 3, Src: "断路器"}}}
		if _, err := applyManualEditsLocked(j, map[int]string{3: "BREAKER"}, getSettings()); err != nil {
			t.Fatal(err)
		}
		if _, err := applyManualEditsLocked(j, map[int]string{3: draft}, getSettings()); err != nil {
			t.Fatal(err)
		}
		if j.Status != "waiting_finalize" || pendingCountLocked(j) != 0 {
			t.Errorf("assistant can still claim a manual edit: %s", j.Status)
		}
		if err := validateForWriteLocked(j); (draft == "") != (err != nil) {
			t.Errorf("wrong write validation %q: %v", draft, err)
		}
	}
}

func TestTranslationLanguageFlags(t *testing.T) {
	for _, tc := range []struct{ dir, src, dst, origin, flag string }{
		{"zh2en", "接线图", "接线图", "AI", "疑似未翻译"},
		{"zh2en", "接线图", "WIRING 图", "AI", "疑似未翻译"},
		{"zh2en", "接线图", "接线图", "人工", ""},
		{"zh2en", "逆变器", "Bộ nghịch lưu", "外部AI", "语种待核"},
		{"zh2vi", "逆变器", "INVERTER", "AI", "语种待核"},
		{"zh2vi", "逆变器", "Bộ nghịch lưu", "AI", ""},
		{"zh2ru", "断路器", "CIRCUIT BREAKER", "AI", "语种待核"},
		{"zh2ru", "控制器", "PLC", "AI", ""},
		{"zh2th", "监控系统", "SCADA", "AI", ""},
		{"en2zh", "CIRCUIT BREAKER", "CIRCUIT BREAKER", "AI", "疑似未翻译"},
		{"en2zh", "PLC", "PLC", "AI", ""},
	} {
		d, target := splitDirection(tc.dir)
		j := &Job{Direction: d, Target: target}
		e := &Entry{Src: tc.src}
		s := Settings{WidthWarn: 100, ReviewConf: 0.8}
		j.setTransWithSettings(e, tc.dst, tc.origin, 1, "", s)
		if e.Flags != tc.flag {
			t.Errorf("%s %q: got %q want %q", tc.dir, tc.dst, e.Flags, tc.flag)
		}
		if tc.flag != "" && len(j.issues(e, s)) == 0 {
			t.Errorf("unreviewed %s", tc.dst)
		}
	}
}

func TestRunMatchedAndEmptyWaitForReview(t *testing.T) {
	isolateDirs(t)
	isolateSettings(t)
	setMu.Lock()
	off := false
	settings.DesktopNotify = &off
	settings.BaseURL = ""
	settings.Model = ""
	setMu.Unlock()
	for _, j := range []*Job{
		{ID: "all-hit", Direction: "zh2en", Engine: "api", Entries: []*Entry{{ID: 0, Src: "端子", Dst: "TERMINAL", DstCore: "TERMINAL", Origin: "记忆库"}}},
		{ID: "external-hit", Direction: "zh2en", Engine: "external", Entries: []*Entry{{ID: 0, Src: "端子", Dst: "TERMINAL", Origin: "对照表"}}},
		{ID: "empty", Direction: "zh2en", Engine: "external"},
		{ID: "first-empty", Direction: "zh2en", Engine: "api", Files: []*FileTask{{Ents: 0}}, Entries: []*Entry{{ID: 0, Src: "端子", Dst: "TERMINAL", Origin: "人工"}}},
		{ID: "only-memory", Direction: "zh2en", Engine: "none", Entries: []*Entry{{ID: 0, Src: "端子"}}},
	} {
		j.Run(t.Context())
		got, err := loadJob(j.ID)
		if err != nil || got.Status != "waiting_finalize" || got.Err != "" {
			t.Fatalf("job %s: %v, %+v", j.ID, err, got)
		}
		if len(got.Entries) != len(j.Entries) {
			t.Fatalf("%s unexpectedly rebuilt", j.ID)
		}
	}
}

func TestOriginalTabsAreLayoutCodes(t *testing.T) {
	for _, tcase := range []struct{ raw, core, tr, want string }{
		{"\t保护柜", "保护柜", "Panel", "\tPanel"},
		{"保护柜\t", "保护柜", "Panel", "Panel\t"},
		{"保护\t动作", "保护⟦0⟧动作", "Protection⟦0⟧operated", "Protection\toperated"},
		{"\t继电器\t\t电源\t", "继电器⟦0⟧电源", "Relay⟦0⟧supply", "\tRelay\t\tsupply\t"},
	} {
		m := mask(tcase.raw)
		if m.Core != tcase.core {
			t.Fatalf("expected %q got %q", tcase.core, m.Core)
		}
		e := &Entry{Src: tcase.raw}
		(&Job{Direction: "zh2en"}).setTransWithSettings(e, tcase.tr, "人工", 1, "", Settings{})
		if e.Dst != tcase.want || hasFormatIssue(e) {
			t.Fatalf("%#v", e)
		}
	}
	for _, e := range []*Entry{
		{Src: "保护动作", Dst: "Protection\toperated"},
		{Src: "保护\t动作", Dst: "Protection operated"},
		{Src: "保护\t动作", Dst: "Protection\t\toperated"},
	} {
		if !hasFormatIssue(e) {
			t.Fatalf("accepted modified tab: %#v", e)
		}
	}
}

func TestElectricalTermsAndLinkedNumbers(t *testing.T) {
	for _, tc := range []struct{ src, dst, want string }{
		{"交流电源", "DC POWER SUPPLY", "参数变动"},
		{"220V 直流电源", "AC 220 V SUPPLY", "参数变动"},
		{"AC220V", "直流 220V", "参数变动"},
		{"直流屏 110 V", "110 VAC PANEL", "参数变动"},
		{"交流电源", "Nguồn điện một chiều", "参数变动"},
		{"直流电源", "Nguồn xoay chiều", "参数变动"},
		{"交流 220 V", "NGUỒN MỘT CHIỀU 220 V", "参数变动"},
		{"Alternating-current supply", "直流电源", "参数变动"},
		{"DC SUPPLY", "交流接触器电源", "参数变动"},
		{"DC 110 V", "110 V AC", "参数变动"},
		{"交流220V", "220 VAC", ""},
		{"直流 220V", "Nguồn điện một chiều 220 V", ""},
		{"交流 0.4 千伏", "400 VAC", ""},
		{"直流控制回路 24 V", "CONTROL CIRCUIT 24Vdc", ""},
		{"交流电源", "Nguồn điện xoay chiều", ""},
		{"ＡＣ２２０Ｖ", "交流 220 伏", ""},
		{"交流及直流回路", "DC AND AC CIRCUITS", ""},
		{"交直流电源", "AC/DC POWER SUPPLY", ""},
		{"交直流电源", "DC POWER SUPPLY", "参数待核"},
		{"AC 220 V / DC 110 V", "直流 110 V / 交流 220 V", ""},
		{"技术交流", "Technical exchange", ""},
		{"HVAC", "直流", ""},
		{"交流电源", "Van một chiều", ""},
		{`{\fSimSun;交流电源\P220V}`, `{\fSimSun;DC SUPPLY\P220 V}`, "参数变动"},
		{"变比 600/5", "RATIO 5/600", "参数变动"},
		{"电流互感器 600:5", "CT 5/600", "参数变动"},
		{"CT RATIO 600/5", "电流互感器变比 5∶600", "参数变动"},
		{"变比 600/5", "Tỷ số 600 : 5", ""},
		{"变比 600/5", "Tỷ số 5 : 600", "参数变动"},
		{"变比 600/5 和 400/1", "400:1 AND 600:5 RATIOS", ""},
		{"变比 0.4kV/100V", "RATIO 400 V / 100 V", ""},
		{"端子 401-1", "Terminal 1-401", "参数变动"},
		{"端子排 401-01", "Cầu đấu 401-1", "参数变动"},
		{"回路 401-1", "Mạch 1-401", "参数变动"},
		{"Circuit 401-1", "回路 1-401", "参数变动"},
		{"端子 401-1 和 502-2", "TERMINALS 502-2 AND 401-1", ""},
		{"端子 401-1、502-2", "TERMINALS 502-2,401-1", ""},
		{"端子截面 1.0-2.5 mm²", "TERMINAL SIZE 1-2.5 mm²", ""},
		{"端子图日期 2026-10-23", "Terminal drawing dated 23-10-2026", ""},
		{"回路 401－01", "CIRCUIT 401 - 01", ""},
		{"端子 XT 1-02", "TERMINAL XT1-02", ""},
		{"端子 XT1-02", "TERMINAL XT 1-02", ""},
		{"端子 XT 1-02", "TERMINAL K 1-02", "参数变动"},
		{"端子 XT-1-02", "TERMINAL XT-1-02", ""},
		{"端子 401-1", "TERMINAL 401 / 1", "参数待核"},
		{"回路 (2) [1]", "CIRCUIT [1] (2)", ""},
		{"站用电源≤230 V", "SUPPLY ≥230 V", "参数变动"},
		{"接地电阻≤4Ω", "RESISTANCE >=4 OHM", "参数变动"},
		{"额定电压 ≥ 0.4 kV", "RATED VOLTAGE <= 400 V", "参数变动"},
		{"接地电阻≤4Ω", "4 Ω ≥ R", "参数待核"},
		{"5≤温度≤20", "20≥TEMP≥5", "参数待核"},
		{"接地电阻≤4Ω", "Điện trở nối đất <= 4 Ω", ""},
		{"输出 10 V 20 A", "OUTPUT 20 A 10 V", ""},
		{"端子排", "Terminal block", ""},
		{"变比 600/5", "变比 600/5", ""},
	} {
		if got := parameterFlag(tc.src, tc.dst); got != tc.want {
			t.Errorf("%q -> %q: got %q want %q", tc.src, tc.dst, got, tc.want)
		}
	}
}

func TestElectricalManualDraftAndPaste(t *testing.T) {
	isolateDirs(t)
	j := &Job{ID: "test-electrical-guard", Engine: "paste", Direction: "zh2en", Status: "waiting_finalize",
		Entries: []*Entry{{ID: 0, Src: `交流电源\P端子 401-1`}}}
	s := getSettings()
	view, b, _, err := agentPlan(j)
	if err != nil || view.Pending != 1 {
		t.Fatal(err)
	}
	for _, tr := range []string{"DC POWER⟦0⟧TERMINAL 401-1", "AC POWER⟦0⟧TERMINAL 1-401"} {
		r, err := parseAgentResult([]byte(`{"batch":"` + b.Tag + `","items":[{"id":0,"t":"` + tr + `"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = prepareAgentEdits(j, b, r, s); err == nil || j.Entries[0].Dst != "" {
			t.Fatalf("invalid file reply survived: %q", tr)
		}
		if _, err = applyManualEditsLocked(j, map[int]string{0: tr}, s); err != nil {
			t.Fatal(err)
		}
		if err = validateForWriteLocked(j); err == nil || !strings.Contains(err.Error(), "参数变动") {
			t.Fatalf("invalid draft could generate DWG: %v", err)
		}
		if _, err = applyManualEditsLocked(j, map[int]string{0: ""}, s); err != nil {
			t.Fatal(err)
		}
	}
	for _, tr := range []string{`AC POWER\PTERMINAL 401-1`, j.Entries[0].Src} {
		if _, err = applyManualEditsLocked(j, map[int]string{0: tr}, s); err != nil {
			t.Fatal(err)
		}
		if err = validateForWriteLocked(j); err != nil || j.Entries[0].Dst != tr {
			t.Fatalf("should accept correction or original %q: %v", tr, err)
		}
	}
}
