package main

import (
	"strings"
	"testing"
)

func TestElectricalExplicitConnections(t *testing.T) {
	for _, tc := range []struct{ src, dst, want string }{
		{"控制电源（+）", "CONTROL POWER (-)", "参数变动"},
		{"合闸回路（－）", "CLOSING CIRCUIT (+)", "参数变动"},
		{"控制电源（−）", "Nguồn điều khiển [+]", "参数变动"},
		{"DC SUPPLY [ + ]", "直流电源（－）", "参数变动"},
		{"Nguồn điện (-)", "电源（＋）", "参数变动"},
		{`{\fSimSun;控制电源\P(+) }`, `{\fSimSun;Control power\P(-) }`, "参数变动"},
		{"直流电源 +110V", "DC SUPPLY -110 V", "参数变动"},
		{"DC-110V", "直流电源 +0.11 kV", "参数变动"},
		{"+KM 合闸正电源", "-KM CLOSING POWER", "参数变动"},
		{"控制电源（+）", "CONTROL POWER (+)", ""},
		{"合闸回路（−）", "Mạch đóng [-]", ""},
		{"控制电源（+）", "POSITIVE CONTROL POWER", ""},
		{"电源（+）/（-）", "POWER (-) / (+)", ""},
		{"直流电源 +110V / -110V", "DC -110 V / +110 V", ""},
		{"直流电源 +110V/-110V", "DC -110V/+110V", ""},
		{"直流电源 -110V", "DC-110 V SUPPLY", ""},
		{"±110V 直流电源", "DC SUPPLY ±110 V", ""},
		{"(+）列表标题", "(-) List heading", ""},
		{"(+) 电源列表", "(-) Power list", ""},
		{"(+) TERMINAL LIST", "(-) 端子清单", ""},
		{"-KM 设备列表", "+KM Equipment list", ""},
		{"电源 AC 220 V / DC 110 V", "DC 220 V / AC 110 V", "参数变动"},
		{"交流220V，直流110V", "110 VAC / 220 VDC", "参数变动"},
		{"交流电源 0.22 千伏 / 直流电源 110 伏", "DC220V / AC110V", "参数变动"},
		{"220VAC / 110VDC", "Nguồn một chiều 220 V / nguồn xoay chiều 110 V", "参数变动"},
		{"AC 220V 50Hz / DC 110V", "DC 220 V / AC 110 V 50 Hz", "参数变动"},
		{"电源 AC 220 V / DC 110 V", "110 VDC / 220 VAC", ""},
		{"交流电源 0.22 千伏 / 直流电源 110 伏", "DC110V / AC220V", ""},
		{"交流 0,4 kV / 直流 24 V", "24 V DC / 400 V AC", ""},
		{"交流 220V，直流 110V", "Nguồn một chiều 110 V / nguồn xoay chiều 220 V", ""},
		{"AC 220 V / DC 220 V", "DC 220 V / AC 220 V", ""},
		{"AC/DC 220 V", "交直流 220 伏", ""},
		{"AC/DC 220 V / DC/AC 110 V", "DC/AC 220 V / AC/DC 110 V", ""},
		{"交直流 220 V / 直交流 110 V", "直交流 220 V / 交直流 110 V", ""},
		{"交直流电源 220 V、110 V", "AC/DC POWER 110 V, 220 V", ""},
		{"交直流电源 AC 220 V / DC 110 V", "AC/DC SUPPLY DC 220 V / AC 110 V", "参数变动"},
		{"AC 220 V / AC 110 V", "AC 110 V / AC 220 V", ""},
		{"端子号 01", "TERMINAL NO. 1", "参数变动"},
		{"端子编号：００４", "Cầu đấu số 04", "参数变动"},
		{"端子号（01）", "TERMINAL (1)", "参数变动"},
		{"TERMINAL #01", "端子号 1", "参数变动"},
		{"TERMINAL NO. 01", "端子 1", "参数变动"},
		{"Cầu đấu số 02", "端子号 2", "参数变动"},
		{"01 号端子", "TERMINAL 1", "参数变动"},
		{"端子号 01", "TERMINAL 01", ""},
		{"端子号 01", "01", ""},
		{"设备序号 01", "EQUIPMENT NO. 1", ""},
		{"端子数量 01", "NUMBER OF TERMINALS 1", ""},
		{"01 个端子", "1 TERMINAL", ""},
		{"端子截面 01.0 mm²", "TERMINAL SIZE 1 mm²", ""},
		{"端子号清单 01", "TERMINAL NUMBER LIST 1", ""},
		{"01. 端子号", "1. TERMINAL NO.", ""},
		{"端子号日期 2026-01-03", "TERMINAL NO. DATE 3-1-2026", ""},
	} {
		if got := parameterFlag(tc.src, tc.dst); got != tc.want {
			t.Errorf("%q -> %q: got %q want %q", tc.src, tc.dst, got, tc.want)
		}
	}
}

func TestElectricalConnectionWriteGate(t *testing.T) {
	isolateDirs(t)
	s := getSettings()
	for _, tc := range []struct{ src, wrong, correct string }{
		{"控制电源（+）", "CONTROL POWER (-)", "CONTROL POWER (+)"},
		{"交流220V / 直流110V", "DC 220 V / AC 110 V", "DC 110 V / AC 220 V"},
		{"端子号 01", "TERMINAL NO. 1", "TERMINAL NO. 01"},
	} {
		e := &Entry{ID: 2, Src: tc.src}
		j := &Job{Engine: "paste", Direction: "zh2en", Status: "waiting_finalize", Entries: []*Entry{e}}
		_, batch, _, err := agentPlan(j)
		if err != nil {
			t.Fatal(err)
		}
		reply, err := parseAgentResult([]byte(`{"batch":"` + batch.Tag + `","items":[{"id":2,"t":"` + tc.wrong + `"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := prepareAgentEdits(j, batch, reply, s); err == nil || !strings.Contains(err.Error(), "参数变动") || e.Dst != "" {
			t.Errorf("unsafe assistant reply %q: %v", tc.wrong, err)
		}
		reply.Items[0].Text = tc.correct
		if edits, err := prepareAgentEdits(j, batch, reply, s); err != nil || edits[e].Dst != tc.correct {
			t.Errorf("valid correction %q rejected: %v", tc.correct, err)
		}
		if _, err := applyManualEditsLocked(j, map[int]string{2: tc.wrong}, s); err != nil {
			t.Fatal(err)
		}
		if err := validateForWriteLocked(j); err == nil || !strings.Contains(err.Error(), "参数变动") {
			t.Errorf("unsafe draft %q -> %q: %v", tc.src, tc.wrong, err)
		}
		if _, err := applyManualEditsLocked(j, map[int]string{2: tc.src}, s); err != nil {
			t.Fatal(err)
		}
		if err := validateForWriteLocked(j); err != nil {
			t.Errorf("explicit original refused: %v", err)
		}
	}
}
