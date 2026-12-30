//go:build windows

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
)

func TestDesktopNativeSelections(t *testing.T) {
	want := []string{`D:\一次 设备 & 二次\端子排 %12%.dwg`, `E:\另一个目录\中文 (1).dwg`}
	var buf []uint16
	for _, p := range want {
		x, err := syscall.UTF16FromString(p)
		if err != nil {
			t.Fatal(err)
		}
		buf = append(buf, x...)
	}
	got, err := selectedPaths(append(buf, 0x7f), int32(len(buf)))
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
	if got, err = selectedPaths(buf, 0); err != nil || len(got) != 0 {
		t.Fatal("cancel", got, err)
	}
	for _, n := range []int32{-2, -1, int32(len(buf) - 1), int32(len(buf) + 2)} {
		if got, err = selectedPaths(buf, n); err == nil || len(got) != 0 {
			t.Fatalf("accepted truncated native selection n=%d", n)
		}
	}
	bad, _ := syscall.UTF16FromString("relative.dwg")
	if _, err = selectedPaths(bad, int32(len(bad))); err == nil {
		t.Fatal("accepted relative path")
	}
}

func TestWindowsProcessIdentityAndFonts(t *testing.T) {
	for _, pid := range []int{-1, 0, os.Getpid(), int(^uint(0) >> 1)} {
		if processAlive(pid) {
			t.Fatalf("invalid or own pid %d", pid)
		}
	}
	if !isCADTransImage(filepath.Base(os.Args[0])) {
		t.Fatal("test process has no matching identity")
	}
	names := systemFontNames()
	if len(names) == 0 {
		t.Skip("no registered fonts on this host")
	}
	for _, name := range names {
		if strings.ContainsRune(name, '\x00') || name == "" {
			t.Fatal("invalid font name")
		}
	}
	t.Logf("%d registered font names", len(names))
}

func BenchmarkWindowsProcessProbe(b *testing.B) {
	pid := os.Getppid()
	for b.Loop() {
		processAlive(pid)
	}
}

func BenchmarkWindowsFontCatalog(b *testing.B) {
	for b.Loop() {
		systemFontNames()
	}
}
