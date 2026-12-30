//go:build windows

package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// Both hashes are injected by installer/build.ps1. An unbundled development
// build retains the browser path. Do not search PATH for either library.
var desktopBuildHash, loaderBuildHash string
var desktopPicker atomic.Uintptr
var winKernel = syscall.NewLazyDLL("kernel32.dll")
var winCreateEvent = winKernel.NewProc("CreateEventW")
var winSignal = winKernel.NewProc("SetEvent")
var restoreDesktop syscall.Handle

// Reserve the data directory before initDirs writes instance.json. A second
// double-click, even while WebView2 is starting, signals the existing window.
func desktopInstance() (bool, func(), error) {
	if desktopBuildHash == "" {
		return false, func() {}, nil
	}
	dir := installedDataDir()
	if !installedMode() {
		exe, err := os.Executable()
		if err != nil {
			return false, nil, err
		}
		dir = filepath.Join(filepath.Dir(exe), "CADTrans_data")
	}
	hash := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(dir))))
	name, _ := syscall.UTF16PtrFromString(fmt.Sprintf("Local\\CADTrans.Window.v1.%x", hash[:16]))
	h, _, e := winCreateEvent.Call(0, 0, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return false, nil, fmt.Errorf("无法登记窗口，请重新打开软件。%w", e)
	}
	closeEvent := func() { _ = syscall.CloseHandle(syscall.Handle(h)) }
	if e == syscall.ERROR_ALREADY_EXISTS {
		defer closeEvent()
		if ok, _, err := winSignal.Call(h); ok == 0 {
			return false, nil, fmt.Errorf("无法唤回窗口。%w", err)
		}
		return true, nil, nil
	}
	restoreDesktop = syscall.Handle(h)
	return false, closeEvent, nil
}

// Hold read-only handles across verification and library use so a concurrent
// replace/write cannot swap in a different file between the two operations.
func desktopLibrary(path, expected string) (*os.File, error) {
	if len(expected) != sha256.Size*2 {
		return nil, fmt.Errorf("未提供桌面组件校验值")
	}
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), path)
	sha := sha256.New()
	if _, err = io.Copy(sha, f); err != nil || !strings.EqualFold(fmt.Sprintf("%x", sha.Sum(nil)), expected) {
		_ = f.Close()
		return nil, fmt.Errorf("桌面组件校验失败，请重新安装。")
	}
	return f, nil
}

// One synchronous native call owns the STA, controller, tray and Win32
// message loop. Shutdown travels through an event, never a WebView callback
// into Go. The runtime is optional on older or managed Windows machines.
func runDesktop(url string, stop uintptr) int {
	exe, err := os.Executable()
	if err != nil {
		return 1
	}
	dir := filepath.Dir(exe)
	dll, loader := filepath.Join(dir, "CADTrans.Desktop.dll"), filepath.Join(dir, "WebView2Loader.dll")
	for path, hash := range map[string]string{dll: desktopBuildHash, loader: loaderBuildHash} {
		f, err := desktopLibrary(path, hash)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer f.Close()
	}
	// A separate, regenerable browser profile is not a part of a user's
	// portable export, translation memory, history or drawing directory.
	profile := filepath.Join(filepath.Dir(installedDataDir()), "WebView2")
	if !installedMode() {
		profile = filepath.Join(dataDir, "WebView2")
	}
	u, e1 := syscall.UTF16PtrFromString(url)
	p, e2 := syscall.UTF16PtrFromString(profile)
	l, e3 := syscall.UTF16PtrFromString(loader)
	d, e4 := syscall.UTF16PtrFromString(dll)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || !filepath.IsAbs(profile) {
		return 1
	}
	const systemOnly = 0x800 // LOAD_LIBRARY_SEARCH_SYSTEM32
	module, _, _ := winKernel.NewProc("LoadLibraryExW").Call(uintptr(unsafe.Pointer(d)), 0, systemOnly)
	if module == 0 {
		return 1
	}
	// WebView2 can finish callbacks asynchronously after Close. Keep this
	// small verified library loaded until process termination.
	run, err := syscall.GetProcAddress(syscall.Handle(module), "RunCADTransDesktop")
	if err != nil {
		return 1
	}
	pick, err := syscall.GetProcAddress(syscall.Handle(module), "PickCADTransFiles")
	if err == nil {
		desktopPicker.Store(pick)
		defer desktopPicker.Store(0)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	result, _, _ := syscall.SyscallN(run, uintptr(unsafe.Pointer(u)), uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(l)), uintptr(restoreDesktop), stop)
	return int(result)
}

func startDesktop(url string, browser func(), tryStop func() bool) func() {
	stop, _, _ := winCreateEvent.Call(0, 1, 0, 0)
	if stop == 0 || restoreDesktop == 0 {
		if stop != 0 {
			_ = syscall.CloseHandle(syscall.Handle(stop))
		}
		browser()
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		desktopURL, stopRecovery := startReviewRecovery(url)
		code := runDesktop(desktopURL, stop)
		stopRecovery()
		if code == 0 || code == 2 && tryStop() {
			return
		}
		if status, _ := syscall.WaitForSingleObject(syscall.Handle(stop), 0); status == syscall.WAIT_OBJECT_0 {
			return
		}
		// Missing runtime, unsupported WebView2 or a stopped renderer.
		browser()
		events := [2]uintptr{stop, uintptr(restoreDesktop)}
		wait := winKernel.NewProc("WaitForMultipleObjects")
		for {
			idx, _, _ := wait.Call(2, uintptr(unsafe.Pointer(&events[0])), 0, 0xffffffff)
			if idx != 1 {
				return
			}
			go openURL(url)
		}
	}()
	return func() {
		winSignal.Call(stop)
		select {
		case <-done:
			_ = syscall.CloseHandle(syscall.Handle(stop))
		case <-time.After(5 * time.Second): // The HTTP server has already drained.
		}
	}
}
