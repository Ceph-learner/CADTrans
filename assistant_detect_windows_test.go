//go:build windows

package main

import "testing"

// Pure matching only. The test never queries live registry entries.
func TestAssistantWorkBuddyDoubaoWindowsProductCodes(t *testing.T) {
	for _, row := range []struct{ key, display, want string }{
		{"BFD312E9-1019-4F57-9F44-F86246833B50", "", "workbuddy"},
		{"{BFD312E9-1019-4F57-9F44-F86246833B50}}_is1", "", "workbuddy"},
		{"c02c88cb-5dae-4330-aec1-572cfd048a59", "", "workbuddy ai"},
		{"Doubao", "", "doubao"},
		{"Doubao", "豆包输入法", "豆包输入法"},
		{"BFD312E9-1019-4F57-9F44-F86246833B50", "WorkBuddy Code CN (User)", "workbuddy code cn"},
		{"BFD312E9-1019-4F57-9F44-F86246833B50-extra", "", ""},
		{"DoubaoIME", "", ""},
		{"WorkBuddy", "", ""},
	} {
		if got := assistantUninstallName(row.key, row.display); got != row.want {
			t.Errorf("product %q (%q) = %q, want %q", row.key, row.display, got, row.want)
		}
	}
}

func TestAssistantDeepSeekHarnessProductCode(t *testing.T) {
	const product = "1bf39983-50d0-5fe0-9ef4-cece76f67c5e"
	for _, tc := range []struct{ key, name, want string }{
		{product, "", "deepseek harness"},
		{product, "DeepSeek", "deepseek"},
		{product + "-helper", "", ""},
	} {
		if got := assistantUninstallName(tc.key, tc.name); got != tc.want {
			t.Fatalf("Windows product %q resolved as %q, want %q", tc.key, got, tc.want)
		}
	}
}
