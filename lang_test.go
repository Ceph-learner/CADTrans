package main

import (
	"strings"
	"testing"
)

func TestSplitDirection(t *testing.T) {
	cases := []struct{ in, dir, target string }{
		{"zh2vi", "zh2en", "vi"},
		{"ZH2TH", "zh2en", "th"},
		{"zh2en", "zh2en", ""},
		{"en2zh", "en2zh", ""},
		{"auto", "auto", ""},
		{"", "", ""},
		{"zh2xx", "zh2xx", ""},
	}
	for _, c := range cases {
		d, tg := splitDirection(c.in)
		if d != c.dir || tg != c.target {
			t.Errorf("splitDirection(%q) = %q,%q want %q,%q", c.in, d, tg, c.dir, c.target)
		}
	}
	if validDirection("zh2xx") || validDirection("fr2zh") {
		t.Error("unknown direction must be rejected")
	}
	if !validDirection("zh2ru") || !validDirection("auto") || !validDirection("") {
		t.Error("known direction rejected")
	}
}

func TestJobTargetHelpers(t *testing.T) {
	j := &Job{Direction: "zh2en", Target: "vi"}
	if !j.foreign() || j.aiDir() != "zh2vi" || j.target().Suffix != "_VI" {
		t.Fatalf("vi job: foreign=%v aiDir=%s suffix=%s", j.foreign(), j.aiDir(), j.target().Suffix)
	}
	old := &Job{Direction: "zh2en"}
	if old.foreign() || old.aiDir() != "zh2en" || old.target().Suffix != "_EN" {
		t.Fatal("old English job behaviour changed")
	}
	en := &Job{Direction: "en2zh", Target: "vi"}
	if en.foreign() || en.aiDir() != "en2zh" {
		t.Fatal("en2zh must ignore target")
	}
	if dirLabel("zh2en", "vi") != "中译越南语" || dirLabel("zh2en", "") != "中译英" || dirLabel("en2zh", "vi") != "英译中" {
		t.Fatal("dirLabel")
	}
}

func TestIsLangOutputName(t *testing.T) {
	yes := []string{"a_EN.dwg", "a_en.dwg", "a_VI.dwg", "图_VI_字宽压缩版.dwg", "x_EN(2).dwg", "b_ZH_智能合行版.dwg", "c_TH_自然折行版(3).dwg", "d_RU.DWG", "a_EN (2).dwg", "a_EN_智能排版.dwg", "a_EN_无标记.dwg", "b_ZH_待复核 (7).dwg", "c_VI_自然折行版_待复核 (2)_无标记 (3).DWG", "a_en (2)_无标记.dwg"}
	no := []string{"plan_id_2.dwg", "a.dwg", "site_es_layout.dwg", "电气二次.dwg", "a_EN.dxf", "xxx_id.dwg", "plan_es.dwg", "a_pt.dwg", "b_EN_校对稿.dwg", "site_id (2).dwg", "a_EN (1)说明.dwg"}
	for _, n := range yes {
		if !isLangOutputName(n) {
			t.Errorf("%s should be output", n)
		}
	}
	for _, n := range no {
		if isLangOutputName(n) {
			t.Errorf("%s should not be output", n)
		}
	}
}

func TestForeignPromptAndRule(t *testing.T) {
	p := sysPrompt("zh2vi", false, "", false)
	if !strings.Contains(p, "Chinese to Vietnamese") || strings.Contains(p, "Chinese to English") || !strings.Contains(p, "tone marks") {
		t.Fatalf("vi prompt wrong:\n%s", p)
	}
	if strings.Contains(sysPrompt("zh2en", false, "", false), "Vietnamese") {
		t.Fatal("English prompt changed")
	}
	j := &Job{Direction: "zh2en", Target: "th"}
	if r := j.translateRule(); !strings.Contains(r, "泰语") || !strings.Contains(r, "不要译成英语") {
		t.Fatalf("th rule: %s", r)
	}
	if r := (&Job{Direction: "zh2en"}).translateRule(); !strings.Contains(r, "英语") {
		t.Fatalf("en rule: %s", r)
	}
}

func TestMemoryPerLanguage(t *testing.T) {
	old := dataDir
	dataDir = t.TempDir()
	defer func() { dataDir = old }()
	appendMemoryFor("vi", [][2]string{{"逆变器", "Bộ nghịch lưu"}})
	appendMemoryFor("ru", [][2]string{{"断路器", "Автоматический выключатель"}})
	appendMemory([][2]string{{"汇流箱", "COMBINER BOX"}})
	if v, ok := getMemoryGlossaryFor("vi").lookup("逆变器", "zh2en"); !ok || v != "Bộ nghịch lưu" {
		t.Fatalf("vi memory: %q %v", v, ok)
	}
	if _, ok := getMemoryGlossaryCached().lookup("逆变器", "zh2en"); ok {
		t.Fatal("vi term leaked into English memory")
	}
	if _, ok := getMemoryGlossaryFor("vi").lookup("汇流箱", "zh2en"); ok {
		t.Fatal("English term leaked into vi memory")
	}
	if _, ok := getMemoryGlossaryFor("ru").lookup("断路器", "zh2en"); !ok {
		t.Fatal("Cyrillic term rejected by isTerminology")
	}
}

func TestGloLookupForeign(t *testing.T) {
	g := newGlossary()
	g.add("逆变器", "INVERTER", true)
	g.add("汇流箱", "Hộp kết hợp", true)
	g.finish()
	vi := &Job{Direction: "zh2en", Target: "vi"}
	if _, ok := vi.gloLookup(g, "逆变器", "zh2en"); ok {
		t.Fatal("English glossary value must not be filled into a Vietnamese job")
	}
	if v, ok := vi.gloLookup(g, "汇流箱", "zh2en"); !ok || v != "Hộp kết hợp" {
		t.Fatal("Vietnamese glossary value should be used")
	}
	en := &Job{Direction: "zh2en"}
	if v, ok := en.gloLookup(g, "逆变器", "zh2en"); !ok || v != "INVERTER" {
		t.Fatal("English job lookup changed")
	}
}

func TestStripFontCodes(t *testing.T) {
	in := `{\fSimSun|b0|i0|c134;Bộ nghịch lưu}\P{\Fgbenor;A}`
	if got := stripFontCodes(in); got != `{Bộ nghịch lưu}\P{A}` {
		t.Fatalf("got %q", got)
	}
}
