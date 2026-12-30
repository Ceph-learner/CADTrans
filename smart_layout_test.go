package main

import (
	"strconv"
	"strings"
	"testing"
)

func TestSmartLayoutKeepsCompleteText(t *testing.T) {
	cases := []struct {
		src, dst string
		single   bool
		mode     string
	}{
		{"逆变器", "Inverter", false, "smart"},
		{"保护装置", "Relay protection equipment", false, "smart:"},
		{"图签", "Relay protection equipment", true, "smart-single"},
		{"额定电压", "220 kV", false, "smart"},
		{"电源", "24 VDC", false, "smart"},
		{"直流", "DC 110 V", false, "smart"},
		{"功率", "1.25 MWp", false, "smart"},
		{"截面", "3 × 2.5 mm²", false, "smart"},
		{"路径", `D:\Power\Panel01`, true, "smart-single"},
		{"路径", `\\Server\PV\Panel`, true, "smart-single"},
		{"回路", "(KM 12 - 3)", false, "smart"},
		{"端子", "XT1:15/XT2:14-3", false, "smart"},
		{"回路", "THIẾT BỊ bảo vệ", false, "smart:"},
		{"说明", `{\fTimes New Roman|b0;Main plant}\PControl`, false, "smart"},
		{`逆\P变\P器`, "PV Inverter", false, "smart"},
		{"字段", `%<\\AcVar FILENAME >% Drawing`, false, "smart"},
	}
	for _, c := range cases {
		dst, w, h, mode := smartLayoutText(c.src, c.dst, c.single)
		if dst != c.dst || w != 1 || h != 1 || (!strings.HasPrefix(mode, c.mode) || c.mode == "smart" && mode != "smart") {
			t.Errorf("smart %q => (%q,%g,%g,%q), want complete text, original size, mode %s", c.dst, dst, w, h, mode, c.mode)
		}
	}
}

func TestSmartBreakRespectsEngineeringTerms(t *testing.T) {
	for _, s := range []string{"Supply 220 kV", "Control power 24 VDC", "Circuit (KM 12) auxiliary contact", "No. 3 outgoing feeder", "Cable 3 × 2.5 mm²", "Relay  protection panel"} {
		cut := smartWordBreak(s)
		parts := strings.Split(s, " ")
		if cut <= 0 || cut >= len(parts) {
			t.Errorf("%q invalid split %d", s, cut)
			continue
		}
		rendered := strings.Join(parts[:cut], " ") + "|" + strings.Join(parts[cut:], " ")
		for _, invalid := range []string{"220|kV", "24|VDC", "KM|12", "No.|3", "3|×", "×|2.5", "2.5|mm²", "| ", " |"} {
			if strings.Contains(rendered, invalid) {
				t.Errorf("split inside a protected value: %q", rendered)
			}
		}
		dst, _, _, mode := smartLayoutText("说明", s, false)
		if dst != s || mode != "smart:"+strconv.Itoa(cut) {
			t.Errorf("lost layout hint or changed text: %q, %q", dst, mode)
		}
	}
}

func TestSmartElectricalGroups(t *testing.T) {
	for _, group := range []string{
		"24 V DC", "110 kV AC", "4 mA DC", "24 V DC / 220 V AC",
		"IEC 61850", "GB/T 12345", "RS 485", "-QF 01", "XT 01", "XT 10:42", "IP 65",
		"1.5 sq.mm", "100 Mbps", "1 Gbit/s", "9.6 kbaud",
	} {
		if k := smartWordBreak(group); k != 0 {
			t.Errorf("split %q at space %d", group, k)
		}
	}
	for _, c := range []struct{ text, group string }{
		{"Auxiliary 230 V AC power supply", "230 V AC"},
		{"Protection relay IEC 61850 GOOSE input", "IEC 61850"},
		{"Terminal XT 10:42 signal", "XT 10:42"},
		{"RS 485 interface", "RS 485"},
		{"Ethernet 100 Mbps", "100 Mbps"},
		{"直流电源 24 V DC", "24 V DC"},
		{"Nguồn 24 V DC dự phòng", "24 V DC"},
		{"Tiếp điểm QF 01", "QF 01"},
	} {
		k := smartWordBreak(c.text)
		w := strings.Split(c.text, " ")
		if k <= 0 || k >= len(w) || !(strings.Contains(strings.Join(w[:k], " "), c.group) ||
			strings.Contains(strings.Join(w[k:], " "), c.group)) {
			t.Errorf("missing break or split %q inside %q at space %d", c.group, c.text, k)
		}
	}
	for _, text := range []string{"Circuit 2", "Room 12", "IP address", "A DC supply", "10 kV 50 Hz", "THIẾT BỊ bảo vệ"} {
		if smartWordBreak(text) == 0 {
			t.Errorf("overly restrictive: %q", text)
		}
	}
}

func TestSmartLayoutExplicitParagraphs(t *testing.T) {
	if dst, _, _, mode := smartLayoutText("说明", "first\r\nsecond\nthird", false); dst != `first\Psecond\Pthird` || mode != "smart" {
		t.Errorf("unexpected MTEXT: %q %q", dst, mode)
	}
	if dst, _, _, mode := smartLayoutText("说明", "first\\Psecond\nthird", true); dst != "first second third" || mode != "smart-single" {
		t.Errorf("unexpected TEXT: %q %q", dst, mode)
	}
}

func TestSmartBothDirections(t *testing.T) {
	if activeSchemesEnZh(Settings{})[0].ID != "smart" || activeSchemes(Settings{})[0].ID != "smart" {
		t.Fatal("smart must be the first choice in both directions")
	}
	for _, phrase := range []string{"电压互感器保护装置", "逆变器控制电源", "断路器跳闸回路", "高压侧电流互感器接线图"} {
		raw, w, h, mode := smartLayoutText("Test", phrase, false)
		lines := smartHanLines(phrase)
		if raw != phrase || w != 1 || h != 1 || lines == "" || mode != "smart:H"+encodeRepl(lines) ||
			strings.ReplaceAll(lines, `\P`, "") != phrase || !sameTranslatedText(phrase, lines) {
			t.Errorf("unsafe or missing break hint %s -> %q (%q)", phrase, lines, mode)
		}
		for _, term := range []string{"互感器", "保护装置", "逆变器", "控制电源", "断路器", "跳闸回路", "电流互感器", "接线图"} {
			if strings.Contains(phrase, term) && !strings.Contains(lines, term) {
				t.Errorf("split %s in %s", term, lines)
			}
		}
	}
	for _, s := range []string{`\pxi-2;中文\P说明`, `D:\Power`, `\\P`, `%<test>%`} {
		if got := unbreakZh(s); got != s {
			t.Errorf("changed formatted text %q", got)
		}
	}
	if sameTranslatedText("高压开关柜控制电源", "高压开关柜控制电压") {
		t.Fatal("accepted changed words")
	}
}
