//go:build windows

package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

// No reg.exe, WMI, PowerShell, shell resolution or command execution. In
// particular Win32_Product is unsuitable for a read-only discovery pass.
var assistantDriveType = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDriveTypeW")

func assistantLocalDrive(p string) bool {
	vol := filepath.VolumeName(p)
	if len(vol) != 2 || vol[1] != ':' {
		return false
	}
	root, err := syscall.UTF16PtrFromString(vol + `\`)
	if err != nil {
		return false
	}
	kind, _, _ := assistantDriveType.Call(uintptr(unsafe.Pointer(root)))
	return kind == 3 || kind == 6 // DRIVE_FIXED, DRIVE_RAMDISK; never a remote drive
}

func isRedirectedFile(st os.FileInfo) bool {
	if st.Mode()&os.ModeSymlink != 0 {
		return true
	}
	info, ok := st.Sys().(*syscall.Win32FileAttributeData)
	return ok && info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func assistantSystemProfile(home string) bool {
	if home == "" {
		return false
	}
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer token.Close()
	actual, err := token.GetUserProfileDirectory()
	return err == nil && strings.EqualFold(filepath.Clean(actual), home)
}

func openAssistantKey(parent syscall.Handle, name string, access uint32) (syscall.Handle, bool) {
	key, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, false
	}
	var handle syscall.Handle
	err = syscall.RegOpenKeyEx(parent, key, 0, access, &handle)
	return handle, err == nil
}

func assistantRegString(key syscall.Handle, name string) string {
	value, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return ""
	}
	var raw [4096]byte
	var kind uint32
	size := uint32(len(raw))
	if syscall.RegQueryValueEx(key, value, nil, &kind, &raw[0], &size) != nil ||
		(kind != syscall.REG_SZ && kind != syscall.REG_EXPAND_SZ) || size < 2 || size > uint32(len(raw)) || size%2 != 0 {
		return ""
	}
	utf := make([]uint16, size/2)
	for i := range utf {
		utf[i] = binary.LittleEndian.Uint16(raw[2*i:])
	}
	return syscall.UTF16ToString(utf)
}

// A display name always wins, including an unknown name such as 豆包输入法.
// For nameless uninstall entries allow only exact product codes published
// in microsoft/winget-pkgs. These are discovery hints, never write targets.
func assistantUninstallName(product, display string) string {
	if name := assistantNameKey(display); name != "" {
		return name
	}
	switch strings.ToUpper(product) {
	case "BFD312E9-1019-4F57-9F44-F86246833B50", "{BFD312E9-1019-4F57-9F44-F86246833B50}}_IS1":
		return "workbuddy"
	case "C02C88CB-5DAE-4330-AEC1-572CFD048A59":
		return "workbuddy ai"
	case "DOUBAO":
		return "doubao"
	case "1BF39983-50D0-5FE0-9EF4-CECE76F67C5E":
		return "deepseek harness"
	}
	return ""
}

func readAssistantUninstall(root syscall.Handle, view uint32, known map[string]bool, results map[string]bool) {
	const path = `Software\Microsoft\Windows\CurrentVersion\Uninstall`
	parent, ok := openAssistantKey(root, path, syscall.KEY_ENUMERATE_SUB_KEYS|view)
	if !ok {
		return
	}
	defer syscall.RegCloseKey(parent)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var buf [512]uint16
	for i := uint32(0); i < 4096; i++ {
		n := uint32(len(buf))
		if err := syscall.RegEnumKeyEx(parent, i, &buf[0], &n, nil, nil, nil, nil); err != nil {
			break
		}
		product := syscall.UTF16ToString(buf[:n])
		sub, ok := openAssistantKey(parent, product, syscall.KEY_QUERY_VALUE|view)
		if !ok {
			continue
		}
		name := assistantUninstallName(product, assistantRegString(sub, "DisplayName"))
		syscall.RegCloseKey(sub)
		if known[name] {
			results[name] = true
		}
	}
}

// An MSIX install may have neither an uninstall entry nor a normal exe
// alias. Query a known family only. Do not walk WindowsApps, inspect other
// accounts, read package contents, or treat a stale AppData folder as proof.
var getAssistantPackages = syscall.NewLazyDLL("kernel32.dll").NewProc("GetPackagesByPackageFamily")

const codexPackageFamily = "OpenAI.Codex_2p2nqsd0c76g0"

func hasAssistantPackage(family string) bool {
	if family == "" || getAssistantPackages.Find() != nil {
		return false
	}
	name, err := syscall.UTF16PtrFromString(family)
	if err != nil {
		return false
	}
	var count, length uint32
	// The size query alone returns a count for the current Windows account.
	rc, _, _ := getAssistantPackages.Call(uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(&count)), 0, uintptr(unsafe.Pointer(&length)), 0)
	return rc == uintptr(syscall.ERROR_INSUFFICIENT_BUFFER) && count > 0 && length > 0
}

// Read only known App Paths default values and match DisplayName exactly.
// Registry values can suggest a tutorial but will never choose a write target.
func assistantRegistrations(specs []assistantSpec) assistantRegistration {
	r := assistantRegistration{displayNames: map[string]bool{}, appPaths: map[string]string{}}
	known, exes := map[string]bool{}, map[string]bool{}
	for _, a := range specs {
		known[assistantNameKey(a.name)] = true
		for _, alias := range a.names {
			known[assistantNameKey(alias)] = true
		}
		for _, p := range a.programs {
			exes[strings.ToLower(filepath.Base(p))] = true
		}
	}
	if known["codex"] && hasAssistantPackage(codexPackageFamily) {
		r.packages = map[string]bool{"codex": true}
	}
	const appPaths = `Software\Microsoft\Windows\CurrentVersion\App Paths\`
	for _, root := range []syscall.Handle{syscall.HKEY_CURRENT_USER, syscall.HKEY_LOCAL_MACHINE} {
		for _, view := range []uint32{syscall.KEY_WOW64_64KEY, syscall.KEY_WOW64_32KEY} {
			for exe := range exes {
				if r.appPaths[exe] != "" {
					continue
				}
				key, ok := openAssistantKey(root, appPaths+exe, syscall.KEY_QUERY_VALUE|view)
				if !ok {
					continue
				}
				p := cleanAssistantPath(assistantRegString(key, ""))
				syscall.RegCloseKey(key)
				if p != "" && strings.EqualFold(filepath.Base(p), exe) && assistantFile(p) {
					r.appPaths[exe] = p
				}
			}
			readAssistantUninstall(root, view, known, r.displayNames)
		}
	}
	return r
}
