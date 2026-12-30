//go:build windows

package main

import (
	"os"
	"syscall"
)

// Release builds use the GUI subsystem so Explorer never allocates a console.
// Explicit CLI commands can reuse the calling terminal. Never allocate a new
// console or replace any pipe supplied by a connector, PowerShell or Setup.
func attachParentConsole() {
	if cmdMode == "mcp" || cmdMode == "setup-check" || cmdMode == "import-portable" || cmdMode == "find-portable" {
		return
	}
	missing := func(f *os.File) bool { return f == nil || f.Fd() == 0 || f.Fd() == ^uintptr(0) }
	if !missing(os.Stdout) || !missing(os.Stderr) {
		return
	}
	if r, _, _ := winKernel.NewProc("AttachConsole").Call(0xffffffff); r == 0 {
		return
	}
	for id, f := range map[int]**os.File{syscall.STD_INPUT_HANDLE: &os.Stdin, syscall.STD_OUTPUT_HANDLE: &os.Stdout, syscall.STD_ERROR_HANDLE: &os.Stderr} {
		if !missing(*f) {
			continue
		}
		if h, err := syscall.GetStdHandle(id); err == nil && h != 0 && h != syscall.InvalidHandle {
			*f = os.NewFile(uintptr(h), "console")
		}
	}
}
