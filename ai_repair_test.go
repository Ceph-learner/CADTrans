package main

import "testing"

// Character-encoding regressions using synthetic dimensions, counts and labels.
func TestRepairMojibakeExamples(t *testing.T) {
	cases := []struct{ in, want string }{
		{"110 kV Test Relay \ufffd\ufffd2", "110 kV Test Relay \u00d72"},
		{"10 kV Test Switch \ufffd\ufffd12", "10 kV Test Switch \u00d712"},
		{"Test Panel 800 \ufffd\ufffd 2100", "Test Panel 800 \u00d7 2100"},
		{"Inspection Window, 600 \ufffd\ufffd 400",
			"Inspection Window, 600 \u00d7 400"},
		{"show \ufffd\ufffdname\ufffd\ufffd and \ufffd\ufffdtype.\ufffd\ufffd",
			"show \u201cname\u201d and \u201ctype.\u201d"},
		{"a \ufffd\ufffd\ufffd b", "a \u2014 b"},
		// 数字和字母之间单个 U+FFFD 表示丢失的连接符。
		{"Diagram for Test Groups 5\ufffdC7",
			"Diagram for Test Groups 5-C7"},
		{"Areas 1\ufffdC4", "Areas 1-C4"},
		{"5\ufffd7", "5-7"},
		// 两侧不全是 ASCII 字母/数字时不修复，避免误伤
		{"汉字\ufffd夹", "汉字\ufffd夹"},
		{"结尾\ufffd", "结尾\ufffd"},
		// 正常文本不得被误改
		{"10 * 20 与 2\u00d73", "10 * 20 与 2\u00d73"},
		{"纯文本无问题", "纯文本无问题"},
	}
	for _, c := range cases {
		got := repairMojibake(c.in)
		if got != c.want {
			t.Errorf("repairMojibake(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// 占位符 ⟦n⟧ 被 AI 写成 ?n? / [n] / <n> 等变体时，unmask 仍应正确还原格式码。
func TestUnmaskAIBrokenPlaceholders(t *testing.T) {
	cases := []struct{ src, mt, want string }{
		{"故\\P障", "Fault?0?", "Fault\\P"},
		{"{\\fSimHei|b0|i0|c134|p2;手动\\PMANU",
			"\\fSimHei|b0|i0|c134|p2;Manual ?0?MANU",
			"{\\fSimHei|b0|i0|c134|p2;Manual \\PMANU"},
	}
	for _, c := range cases {
		m := mask(c.src)
		got, ok := unmask(m, c.mt)
		if got != c.want {
			t.Errorf("unmask(%q) = %q, want %q", c.mt, got, c.want)
		}
		if !ok {
			t.Errorf("unmask(%q) ok=false（占位符未全部命中）", c.mt)
		}
	}
}

func TestNormalizePhVariants(t *testing.T) {
	m := mask(`甲\P乙\P丙\P丁\P戊\P己\P庚`)
	cases := []struct{ in, want string }{
		{"Fault?0?", "Fault⟦0⟧"},
		{"Manual ?0?MANU", "Manual ⟦0⟧MANU"},
		{"a[1]b", "a⟦1⟧b"},
		{"a<2>b", "a⟦2⟧b"},
		{"a(3)b", "a⟦3⟧b"},
		{"a{4}b", "a⟦4⟧b"},
		// 正常括号内容不得被误判为占位符
		{"正常文本 [备注] 与 (见注) 与 <A>", "正常文本 [备注] 与 (见注) 与 <A>"},
		{"保留 ⟦5⟧ 不变", "保留 ⟦5⟧ 不变"},
		{"ratio 3:1 and 50%", "ratio 3:1 and 50%"},
	}
	for _, c := range cases {
		if got := normalizePh(m, c.in); got != c.want {
			t.Errorf("normalizePh(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
