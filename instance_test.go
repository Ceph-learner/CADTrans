package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestIsCADTransImage 回归：instance.json 里的旧 PID 被系统复用给别的程序
// （实测为 updater.exe）时，不能把它当成存活的 CADTrans 实例。
func TestIsCADTransImage(t *testing.T) {
	cases := map[string]bool{
		"CADTrans.exe":        true,
		"cadtrans.exe":        true,
		"CADTrans-v1.0.5.exe": true,
		"updater.exe":         false,
		"svchost.exe":         false,
		"":                    false,
		"   ":                 false,
	}
	for name, want := range cases {
		if got := isCADTransImage(name); got != want {
			t.Errorf("isCADTransImage(%q) = %v, want %v", name, got, want)
		}
	}
	// 用户把 exe 改成任意名字时，与当前进程同名也要认。
	if exe, err := os.Executable(); err == nil {
		if !isCADTransImage(filepath.Base(exe)) {
			t.Errorf("当前 exe 名 %q 应被识别为 CADTrans", filepath.Base(exe))
		}
	}
}
