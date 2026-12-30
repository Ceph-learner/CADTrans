//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func hideWindow(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

// decodeProcOutput 把外部进程（尤其是 powershell）的输出字节转成合法 UTF-8。
//
// 背景：CADTrans 是 GUI 程序，没有控制台。此时 powershell 的 stdout 会回退到
// 系统 ANSI 代码页（简体中文 Windows 上是 GBK/936），而不是 UTF-8。若直接
// string(out)，中文字符就变成非法 UTF-8 字节，经 encoding/json 编码后表现为
// 一串 U+FFFD（界面上就是「鐠у┍」一类乱码）。这里按如下顺序判定：
//  1. 先按 UTF-16LE 识别（BOM 或大量 NUL 交错）；
//  2. 已经是合法 UTF-8 → 原样返回；
//  3. 否则按 GB18030 解码（GBK 超集，兼容简体中文 ANSI 输出）；
//  4. 仍失败则逐字节替换，保证不产生非法 UTF-8。
func decodeProcOutput(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	// 1. UTF-16LE
	if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
		u := make([]uint16, 0, (len(b)-2)/2)
		for i := 2; i+1 < len(b); i += 2 {
			u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
		}
		return decodeUTF16(u)
	}
	// 2. 合法 UTF-8 直接返回
	if utf8.Valid(b) {
		return string(b)
	}
	// 3. GB18030（GBK 超集）
	if s, err := simplifiedchinese.GB18030.NewDecoder().String(string(b)); err == nil && utf8.ValidString(s) {
		return s
	}
	// 4. 兜底：替换非法字节
	return strings.ToValidUTF8(string(b), "\uFFFD")
}

func resolveWinPath(p string) string {
	p = strings.TrimSpace(p)
	p = filepath.FromSlash(p)
	if abs, err := filepath.Abs(p); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(p)
}

var getFinalPathName = winKernel.NewProc("GetFinalPathNameByHandleW")

// Resolve existing local documents by handle. EvalSymlinks may report a
// missing path on an NTFS junction even when the file exists and is in use.
func finalReferencePath(path string) string {
	if len(path) > 248 && len(filepath.VolumeName(path)) == 2 {
		path = `\\?\` + filepath.Clean(path)
	}
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	h, err := syscall.CreateFile(p, 0, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return ""
	}
	defer syscall.CloseHandle(h)
	buf := make([]uint16, 512)
	for {
		n, _, _ := getFinalPathName.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
		if n == 0 || n > 32768 {
			return ""
		}
		if n < uintptr(len(buf)) {
			path = syscall.UTF16ToString(buf[:n])
			if strings.HasPrefix(path, `\\?\UNC\`) {
				return `\\` + strings.TrimPrefix(path, `\\?\UNC\`)
			}
			return strings.TrimPrefix(path, `\\?\`)
		}
		buf = make([]uint16, n+1)
	}
}

func winQuoteArg(p string) string {
	// CommandLineToArgvW treats \" inside quotes as a literal quote; double trailing backslash before closing quote
	if strings.HasSuffix(p, `\`) {
		p += `\`
	}
	return `"` + p + `"`
}

func openPath(p string) error {
	clean := resolveWinPath(p)
	st, err := os.Stat(clean)
	if err != nil {
		return fmt.Errorf("找不到文件或目录: %s", clean)
	}
	if st.IsDir() {
		cmd := exec.Command("explorer.exe")
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CmdLine: `explorer.exe ` + winQuoteArg(clean),
		}
		return cmd.Start()
	}
	ext := strings.ToLower(filepath.Ext(clean))
	if ext == ".md" || ext == ".markdown" || ext == ".txt" || ext == ".tsv" || ext == ".log" {
		// Windows 默认常未关联 .md/.tsv/.log，直接用记事本打开可避免弹出“找不到应用程序”
		return exec.Command("notepad.exe", clean).Start()
	}
	// The file name is a single Shell parameter, never a cmd.exe expression.
	// In particular %, &, spaces and Chinese characters remain literal.
	if !userDocument(clean) {
		return fmt.Errorf("请在文件夹中查看这种类型的文件")
	}
	name, err := syscall.UTF16PtrFromString(clean)
	if err != nil {
		return err
	}
	verb, _ := syscall.UTF16PtrFromString("open")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ole := syscall.NewLazyDLL("ole32.dll")
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 6)
	if int32(hr) >= 0 {
		defer ole.NewProc("CoUninitialize").Call()
	}
	result, _, _ := syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW").Call(
		0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(name)), 0, 0, 1)
	if result <= 32 {
		return fmt.Errorf("无法打开文件，请检查关联程序或在文件夹中定位")
	}
	return nil
}

func openFolderSelect(p string) error {
	clean := resolveWinPath(p)
	st, err := os.Stat(clean)
	if err != nil {
		return fmt.Errorf("文件或文件夹不存在，可能已移动。请刷新后再试")
	}
	if !st.IsDir() {
		// 关键：必须用 SysProcAttr.CmdLine 保持 /select, 在引号外部，否则路径含空格或特殊字符时 explorer 会报错“找不到应用程序”
		cmd := exec.Command("explorer.exe")
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CmdLine: `explorer.exe /select,` + winQuoteArg(clean),
		}
		return cmd.Start()
	}
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: `explorer.exe ` + winQuoteArg(clean),
	}
	return cmd.Start()
}

func openURL(u string) {
	// 优先用 Edge 的 app 模式（像独立软件窗口），没有就用默认浏览器
	for _, e := range []string{
		filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(os.Getenv("ProgramFiles"), `Microsoft\Edge\Application\msedge.exe`),
	} {
		if _, err := os.Stat(e); err == nil {
			if exec.Command(e, "--app="+u, "--window-size=1280,860").Start() == nil {
				return
			}
		}
	}
	exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
}

// The packaged desktop talks to the modern Shell dialog in-process. Only the
// separate browser/development server needs the older WinForms fallback.
func pickDialog(ctx context.Context, kind string) ([]string, error) {
	if pick := desktopPicker.Load(); pick != 0 {
		var mode uintptr
		if kind == "glossary" {
			mode = 1
		} else if kind == "folder" {
			mode = 2
		}
		buf := make([]uint16, 512*1024)
		n, _, _ := syscall.SyscallN(pick, mode, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		return selectedPaths(buf, int32(n))
	}
	ps := `[Console]::OutputEncoding=[Text.Encoding]::UTF8;Add-Type -AssemblyName System.Windows.Forms;` +
		`$o=New-Object System.Windows.Forms.Form;$o.TopMost=$true;`
	switch kind {
	case "folder":
		ps += `$d=New-Object System.Windows.Forms.FolderBrowserDialog;if($d.ShowDialog($o) -eq 'OK'){$d.SelectedPath}`
	default:
		filter := "DWG 图纸|*.dwg"
		if kind == "glossary" {
			filter = "对照表与术语手册|*.xlsx;*.xlsm;*.csv;*.tsv;*.txt;*.md;*.markdown|Markdown 术语|*.md;*.markdown|Excel 表格|*.xlsx;*.xlsm|所有文件|*.*"
		}
		ps += `$d=New-Object System.Windows.Forms.OpenFileDialog;$d.Multiselect=$true;$d.Filter='` + filter +
			`';if($d.ShowDialog($o) -eq 'OK'){$d.FileNames}`
	}
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-STA", "-ExecutionPolicy", "Bypass", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("无法启动文件选择器。请直接拖入图纸，或粘贴文件夹路径")
	}
	var r []string
	// 选择对话框返回的文件路径常含中文，必须按系统 ANSI/UTF-8 正确解码
	for _, l := range strings.Split(decodeProcOutput(out), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			r = append(r, l)
		}
	}
	return r, nil
}

func selectedPaths(buf []uint16, n int32) ([]string, error) {
	if n == -2 {
		return nil, fmt.Errorf("选择的文件太多，请分次添加或选文件夹扫描")
	}
	if n < 0 || int(n) > len(buf) || n > 0 && buf[n-1] != 0 {
		return nil, fmt.Errorf("无法打开系统选择器。请直接拖入文件，或粘贴文件夹路径")
	}
	var paths []string
	start := 0
	for i, u := range buf[:n] {
		if u != 0 {
			continue
		}
		path := syscall.UTF16ToString(buf[start:i])
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("未读到所选文件的完整路径，请重新选择")
		}
		paths = append(paths, path)
		start = i + 1
	}
	return paths, nil
}

// notifyWindows 发送 Windows 桌面原生 Toast 通知与声音提示（可在设置中关闭）
func notifyWindows(title, message string) {
	setMu.Lock()
	muted := settings.DesktopNotify != nil && !*settings.DesktopNotify
	setMu.Unlock()
	if muted {
		return
	}
	go func() {
		cleanTitle := strings.ReplaceAll(title, "'", "''")
		cleanMsg := strings.ReplaceAll(message, "'", "''")
		ps := `[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null; ` +
			`$template = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02); ` +
			`$textNodes = $template.GetElementsByTagName('text'); ` +
			`$textNodes.Item(0).AppendChild($template.CreateTextNode('` + cleanTitle + `')) > $null; ` +
			`$textNodes.Item(1).AppendChild($template.CreateTextNode('` + cleanMsg + `')) > $null; ` +
			`$notifier = [Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('CADTrans'); ` +
			`$notification = [Windows.UI.Notifications.ToastNotification]::new($template); ` +
			`$notifier.Show($notification); [System.Media.SystemSounds]::Asterisk.Play();`
		cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", ps)
		hideWindow(cmd)
		_ = cmd.Run()
	}()
}
