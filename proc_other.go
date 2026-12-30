//go:build !windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func hideWindow(c *exec.Cmd)  {}
func openPath(p string) error { return exec.Command("xdg-open", p).Start() }

// decodeProcOutput 在非 Windows 平台没有 ANSI 代码页回退问题，但仍需保证：UTF-16LE（带 BOM）
// 能正确解码、且返回值永远是合法 UTF-8。这样调用方无需关心平台差异。
func decodeProcOutput(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
		u := make([]uint16, 0, (len(b)-2)/2)
		for i := 2; i+1 < len(b); i += 2 {
			u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
		}
		return decodeUTF16(u)
	}
	// 非法字节替换为 U+FFFD，绝不返回非法 UTF-8
	return strings.ToValidUTF8(string(b), "\uFFFD")
}

// resolveWinPath 是 Windows 专用路径规整。非 Windows 下 server.go 的
// /api/open、/api/download 白名单校验也会调用，这里给等价实现
// （TrimSpace + Clean + Abs），避免交叉编译失败。
func finalReferencePath(path string) string { p, _ := filepath.EvalSymlinks(path); return p }

func resolveWinPath(p string) string {
	p = filepath.FromSlash(strings.TrimSpace(p))
	if abs, err := filepath.Abs(p); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(p)
}
func openFolderSelect(p string) error {
	if st, err := os.Stat(p); err != nil {
		return err
	} else if !st.IsDir() {
		return openPath(filepath.Dir(p))
	}
	return openPath(p)
}
func openURL(u string) { fmt.Println("请在浏览器打开:", u) }
func pickDialog(_ context.Context, _ string) ([]string, error) {
	return nil, fmt.Errorf("请从浏览器选择文件")
}
func notifyWindows(title, message string) {}

func processAlive(pid int) bool {
	if pid <= 0 || pid == os.Getpid() {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil || p == nil {
		return false
	}
	defer p.Release()
	return p.Signal(syscall.Signal(0)) == nil
}

func systemFontNames() []string { return nil }
