//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

// The shell operation is also available to a bundled "serve" process. It
// doesn't require a desktop window or the WebView2 loader. Keep the verified
// module loaded like runDesktop, even if the GUI later closes.
var recycleProc = sync.OnceValue(func() uintptr {
	exe, err := os.Executable()
	if err != nil {
		return 0
	}
	path := filepath.Join(filepath.Dir(exe), "CADTrans.Desktop.dll")
	file, err := desktopLibrary(path, desktopBuildHash)
	if err != nil {
		return 0
	}
	defer file.Close()
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0
	}
	const systemOnly = 0x800 // LOAD_LIBRARY_SEARCH_SYSTEM32
	module, _, _ := winKernel.NewProc("LoadLibraryExW").Call(uintptr(unsafe.Pointer(name)), 0, systemOnly)
	if module == 0 {
		return 0
	}
	proc, err := syscall.GetProcAddress(syscall.Handle(module), "RecycleCADTransFolder")
	if err != nil {
		_ = syscall.FreeLibrary(syscall.Handle(module))
		return 0
	}
	return proc
})

func canRecycleFolder(path string) bool {
	return recycleRequest(path, nil) == 0
}

// A nil buffer is a read-only probe. An explicit empty inventory contains
// one NUL and can only match a directory that is still empty.
func recycleRequest(path string, inventory []uint16) uintptr {
	if !documentPath(path) || len(filepath.VolumeName(path)) != 2 || filepath.Dir(path) == path {
		return 1
	}
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 1
	}
	proc := recycleProc()
	if proc == 0 {
		return 1
	}
	result, _, _ := syscall.SyscallN(proc, uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(unsafe.SliceData(inventory))), uintptr(len(inventory)))
	runtime.KeepAlive(inventory)
	return result
}

func recycleFolder(path string, names []string) error {
	invalid := errors.New("成果目录或文件清单已变化，请刷新后重试")
	var buffer []uint16
	for _, name := range names {
		if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." ||
			!documentPath(filepath.Join(path, name)) {
			return invalid
		}
		word, err := syscall.UTF16FromString(name)
		if err != nil || uint64(len(buffer))+uint64(len(word))+1 > 0xffffffff {
			return invalid
		}
		buffer = append(buffer, word...)
	}
	// Codes mirror the native results in desktop/recycle.h. No other
	// operation may take the place of a rejected shell request.
	switch recycleRequest(path, append(buffer, 0)) {
	case 0:
		return nil
	case 1:
		return errors.New("当前位置无法使用 Windows 回收站，请保留成果并手动处理")
	case 2:
		return invalid
	case 3:
		return errors.New("成果文件正被占用或没有权限。请先保存并关闭图纸和表格，再重试")
	case 4:
		return errors.New("Windows 未能将成果目录移至回收站，请检查文件占用、权限和回收站设置")
	default:
		return errors.New("无法确认回收结果，请先核对原目录和 Windows 回收站")
	}
}
