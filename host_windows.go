//go:build windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// Use the process handle for both checks. Polling a connected assistant must
// neither start a console utility nor sample another process after PID reuse.
var queryProcessImage = winKernel.NewProc("QueryFullProcessImageNameW")

func processAlive(pid int) bool {
	if pid <= 0 || pid == os.Getpid() || uint64(pid) > 1<<32-1 {
		return false
	}
	const queryLimited = 0x1000
	const synchronize = 0x100000
	handle, err := syscall.OpenProcess(queryLimited|synchronize, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(handle)
	path := make([]uint16, 512)
	count := uint32(len(path))
	ok, _, callErr := queryProcessImage.Call(uintptr(handle), 0, uintptr(unsafe.Pointer(&path[0])), uintptr(unsafe.Pointer(&count)))
	if ok == 0 && callErr == syscall.ERROR_INSUFFICIENT_BUFFER {
		path = make([]uint16, 32768)
		count = uint32(len(path))
		ok, _, _ = queryProcessImage.Call(uintptr(handle), 0, uintptr(unsafe.Pointer(&path[0])), uintptr(unsafe.Pointer(&count)))
	}
	if ok == 0 || count == 0 || count >= uint32(len(path)) || !isCADTransImage(filepath.Base(syscall.UTF16ToString(path[:count]))) {
		return false
	}
	status, err := syscall.WaitForSingleObject(handle, 0)
	return err == nil && status == syscall.WAIT_TIMEOUT
}

var enumFontValue = syscall.NewLazyDLL("advapi32.dll").NewProc("RegEnumValueW")

// The font menu only needs value names. Skip reading font data and include
// per-user installs, which do not necessarily appear under Windows\Fonts.
func systemFontNames() []string {
	var names []string
	for _, parent := range []syscall.Handle{syscall.HKEY_LOCAL_MACHINE, syscall.HKEY_CURRENT_USER} {
		path, _ := syscall.UTF16PtrFromString(`SOFTWARE\Microsoft\Windows NT\CurrentVersion\Fonts`)
		var key syscall.Handle
		if syscall.RegOpenKeyEx(parent, path, 0, syscall.KEY_QUERY_VALUE, &key) != nil {
			continue
		}
		var name [16384]uint16
		for i := uintptr(0); i < 65536; i++ {
			n := uint32(len(name))
			code, _, _ := enumFontValue.Call(uintptr(key), i, uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&n)), 0, 0, 0, 0)
			if code != 0 {
				break
			}
			if n > 0 && n < uint32(len(name)) {
				names = append(names, syscall.UTF16ToString(name[:n]))
			}
		}
		syscall.RegCloseKey(key)
	}
	return names
}
