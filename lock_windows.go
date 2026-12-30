//go:build windows

package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

func agentSingleLink(f *os.File) bool {
	var info syscall.ByHandleFileInformation
	return syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info) == nil && info.NumberOfLinks == 1
}

func protectedOutput(st os.FileInfo) bool {
	info, ok := st.Sys().(*syscall.Win32FileAttributeData)
	const offline = 0x1000 // FILE_ATTRIBUTE_OFFLINE
	const skip = syscall.FILE_ATTRIBUTE_READONLY | syscall.FILE_ATTRIBUTE_SYSTEM | syscall.FILE_ATTRIBUTE_HIDDEN | offline
	return !ok || info.FileAttributes&skip != 0
}

// Ask for delete access without changing the file. A sharing violation
// (including an open CAD or Excel document) must fail before any cleanup.
func canRemoveFile(path string) bool {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	const deleteAccess = 0x10000
	h, err := syscall.CreateFile(p, deleteAccess, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return false
	}
	_ = syscall.CloseHandle(h)
	return true
}

func exclusiveLock(path string) (func(), error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return func() { _ = syscall.CloseHandle(h) }, nil
}

func registerRunningProgram() (func(), error) {
	if !installedMode() {
		return func() {}, nil
	}
	// The handle stays open until process exit; Setup checks for presence only.
	p, _ := syscall.UTF16PtrFromString("Local\\CADTrans.Installed.Session.v1")
	h, _, e := syscall.NewLazyDLL("kernel32.dll").NewProc("CreateMutexW").Call(0, 0, uintptr(unsafe.Pointer(p)))
	if h == 0 {
		return nil, fmt.Errorf("无法登记运行状态: %w", e)
	}
	return func() { _ = syscall.CloseHandle(syscall.Handle(h)) }, nil
}
func startupError(message string) {
	a, _ := syscall.UTF16PtrFromString(message)
	t, _ := syscall.UTF16PtrFromString("CADTrans 图纸翻译")
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(t)), 16)
}
