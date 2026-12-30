// CADTrans desktop host. The UI remains the same audited, embedded web app.
// There is one host per process. All COM and HWND operations run on its STA.
#include "events.h"
#include <windowsx.h>
#include <shellapi.h>
#include <shobjidl.h>
#include "window_frame.h"
#include "window_placement.h"
#include <algorithm>
#include <string>
#include "chooser.h"
#include "panel_window.h"
#include "recycle.h"

using Microsoft::WRL::ComPtr;

namespace {
constexpr wchar_t ClassName[] = L"CADTrans.Desktop.Window";
constexpr wchar_t Title[] = L"CADTrans · 图纸翻译";
constexpr UINT TrayEvent = WM_APP + 42;
constexpr UINT TimedStart = 1, RetryTray = 2, TimedExit = 3;
constexpr UINT OpenMenu = 100, ExitMenu = 101;
constexpr UINT SystemExit = 0x1320; // SC_ command IDs reserve the low four bits.

struct Window {
    HWND hwnd = nullptr;
    HICON big = nullptr, small = nullptr;
    UINT shellReady = 0, dpi = 96;
    NOTIFYICONDATAW tray{};
    WindowFrame frame;
    PanelWindow panel;
    bool canFloat = false;
    bool hasTray = false, notified = false, started = false;
    bool finished = false, exiting = false, ready = false;
    bool savingMemory = false, tracking = false;
    int lastMax = -1, lastTray = -1;
    int result = 0;
    std::wstring entry, origin;
    ComPtr<ICoreWebView2Controller> controller;
    ComPtr<ICoreWebView2> view;
    ComPtr<ICoreWebView2_19> memory;

    int px(int dip) const { return MulDiv(dip, dpi, 96); }
    void end(int code) { finished = true; result = code; }

    void icons() {
        auto load = [](int w, int h) {
            return static_cast<HICON>(LoadImageW(GetModuleHandleW(nullptr), MAKEINTRESOURCEW(1),
                    IMAGE_ICON, w, h, LR_DEFAULTCOLOR));
        };
        HICON previousBig = big, previousSmall = small;
        big = load(GetSystemMetricsForDpi(SM_CXICON, dpi), GetSystemMetricsForDpi(SM_CYICON, dpi));
        small = load(GetSystemMetricsForDpi(SM_CXSMICON, dpi), GetSystemMetricsForDpi(SM_CYSMICON, dpi));
        SendMessageW(hwnd, WM_SETICON, ICON_BIG, reinterpret_cast<LPARAM>(big));
        SendMessageW(hwnd, WM_SETICON, ICON_SMALL, reinterpret_cast<LPARAM>(small));
        if (hasTray) {
            tray.uFlags = NIF_ICON;
            tray.hIcon = small;
            Shell_NotifyIconW(NIM_MODIFY, &tray);
        }
        if (previousBig) DestroyIcon(previousBig);
        if (previousSmall) DestroyIcon(previousSmall);
    }

    void addTray() {
        tray = {};
        tray.cbSize = sizeof tray;
        tray.hWnd = hwnd;
        tray.uID = 1;
        tray.uFlags = NIF_MESSAGE | NIF_ICON | NIF_TIP | NIF_SHOWTIP;
        tray.uCallbackMessage = TrayEvent;
        tray.hIcon = small;
        wcscpy_s(tray.szTip, L"CADTrans 图纸翻译 · 单击打开，右键退出");
        if (small && Shell_NotifyIconW(NIM_ADD, &tray)) {
            tray.uVersion = NOTIFYICON_VERSION_4;
            hasTray = !!Shell_NotifyIconW(NIM_SETVERSION, &tray);
            if (!hasTray) Shell_NotifyIconW(NIM_DELETE, &tray);
        }
        if (hasTray) KillTimer(hwnd, RetryTray);
        else {
            // A disabled notification area must never strand a hidden window.
            if (started && !IsWindowVisible(hwnd)) ShowWindow(hwnd, SW_SHOWMINNOACTIVE);
            SetTimer(hwnd, RetryTray, 15000, nullptr);
        }
        report();
    }

    void report() {
        if (!view || !ready) return;
        int zoomed = IsZoomed(hwnd) ? 1 : 0;
        if (lastMax != zoomed) {
            view->PostWebMessageAsString(zoomed ? L"maximized" : L"normal");
            lastMax = zoomed;
        }
        if (lastTray != int(hasTray)) {
            view->PostWebMessageAsString(hasTray ? L"tray" : L"no-tray");
            lastTray = int(hasTray);
        }
    }

    void bounds() {
        if (!controller || !hwnd || IsIconic(hwnd)) return;
        RECT rc{};
        if (desktopPlacement::viewport(hwnd, rc)) controller->put_Bounds(rc);
    }

    void visibility(bool visible) {
        if (!controller) return;
        controller->put_IsVisible(visible);
        panel.visible(visible);
        // Lower the working set without suspending any in-flight form saves,
        // connector handoffs or translations. The Go service stays active.
        if (memory && savingMemory == visible) {
            if (SUCCEEDED(memory->put_MemoryUsageTargetLevel(visible ?
                    COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL_NORMAL :
                    COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL_LOW)))
                savingMemory = !visible;
        }
    }

    void reveal() {
        if (!started) return;
        ShowWindow(hwnd, IsIconic(hwnd) ? SW_RESTORE : SW_SHOW);
        desktopPlacement::recover(hwnd,dpi);
        // Restoring a hidden (not minimized) HWND need not send WM_SIZE.
        // Restore both controllers even if a detached child takes focus.
        const bool shown = !IsIconic(hwnd) && IsWindowVisible(hwnd);
        visibility(shown);
        if (panel.showing()) { panel.focus(); return; }
        if (!IsWindowEnabled(hwnd)) {
            HWND popup = GetLastActivePopup(hwnd);
            if (popup && popup != hwnd) SetForegroundWindow(popup);
            return;
        }
        if (!IsIconic(hwnd) && IsWindowVisible(hwnd) && !SetForegroundWindow(hwnd)) {
            FLASHWINFO hint{sizeof(FLASHWINFO), hwnd, FLASHW_TRAY, 3, 0};
            FlashWindowEx(&hint);
        }
        if (controller && shown) controller->MoveFocus(COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC);
    }

    void hide() {
        if (!hasTray) addTray();
        if (!hasTray) {
            ShowWindow(hwnd, SW_MINIMIZE);
            return;
        }
        visibility(false);
        ShowWindow(hwnd, SW_HIDE);
        if (!notified && !IsIconic(hwnd)) {
            auto tip = tray;
            tip.uFlags = NIF_INFO;
            tip.dwInfoFlags = NIIF_NONE | NIIF_NOSOUND;
            wcscpy_s(tip.szInfoTitle, L"图纸翻译已收进托盘");
            wcscpy_s(tip.szInfo, L"单击图标恢复窗口，右键可以退出软件。");
            notified = !!Shell_NotifyIconW(NIM_MODIFY, &tip);
        }
    }

    void requestExit() {
        if (exiting) return;
        // Stay hidden for a clean exit. The page asks us to reveal only
        // when it needs the user to save a draft or wait for a job.
        exiting = true;
        SetTimer(hwnd, TimedExit, 5000, nullptr);
        if (ready && view) view->PostWebMessageAsString(L"exit");
    }

    void trayMenu(LPARAM coords) {
        POINT p{GET_X_LPARAM(coords), GET_Y_LPARAM(coords)};
        if (p.x == -1 && p.y == -1) GetCursorPos(&p);
        HMENU menu = CreatePopupMenu();
        if (!menu) return;
        AppendMenuW(menu, MF_STRING, OpenMenu, L"打开图纸翻译(&O)");
        SetMenuDefaultItem(menu, OpenMenu, FALSE);
        AppendMenuW(menu, MF_SEPARATOR, 0, nullptr);
        AppendMenuW(menu, MF_STRING, ExitMenu, L"退出软件(&X)");
        SetForegroundWindow(hwnd);
        UINT cmd = TrackPopupMenu(menu, TPM_RETURNCMD | TPM_BOTTOMALIGN | TPM_LEFTALIGN |
                                 TPM_RIGHTBUTTON, p.x, p.y, 0, hwnd, nullptr);
        DestroyMenu(menu);
        PostMessageW(hwnd, WM_NULL, 0, 0);
        if (cmd == OpenMenu) reveal();
        else if (cmd == ExitMenu) requestExit();
    }

    // Only the local workspace may post native window commands.
    bool local(LPCWSTR uri) const {
        if (!uri || origin.empty()) return false;
        std::wstring url(uri);
        const auto suffix = url.find_first_of(L"?#");
        if (suffix != std::wstring::npos) url.resize(suffix);
        return url == origin + L"/" || url == origin + L"/index.html";
    }

    void command(LPCWSTR raw) {
        if (!raw || finished) return;
        std::wstring verb(raw);
        if (verb == L"ready") {
            ready = true;
            lastMax = lastTray = -1;
            KillTimer(hwnd, TimedStart);
            if (!started) {
                started = true;
                addTray();
                bounds();
                reveal();
            }
            report();
            if (canFloat) view->PostWebMessageAsString(L"panel-enabled");
        } else if (verb.compare(0,6,L"panel-") == 0) panel.command(verb);
        else if (verb == L"attention") reveal();
        else if (verb == L"exit-ack") {
            KillTimer(hwnd, TimedExit);
            exiting = false;
        } else if (verb == L"dark" || verb == L"light") {
            frame.theme(hwnd, verb == L"dark");
            panel.setDark(verb == L"dark");
        }
        else if (verb == L"close") PostMessageW(hwnd, WM_CLOSE, 0, 0);
        else if (verb == L"minimize") ShowWindow(hwnd, SW_MINIMIZE);
        else if (verb == L"maximize") ShowWindow(hwnd, IsZoomed(hwnd) ? SW_RESTORE : SW_MAXIMIZE);
        else if (verb == L"drag") WindowFrame::beginDrag(hwnd, HTCAPTION);
        else if (verb.compare(0, 7, L"resize ") == 0 && verb.size() <= 9)
            WindowFrame::beginDrag(hwnd, WindowFrame::grip(std::wstring_view(verb).substr(7)));
    }

    LRESULT message(HWND window, UINT msg, WPARAM w, LPARAM l) {
        if (shellReady && msg == shellReady) {
            hasTray = false;
            if (started) addTray();
            return 0;
        }
        switch (msg) {
        case WM_NCCALCSIZE:
            if (w && IsZoomed(window)) {
                MONITORINFO m{sizeof m};
                if (GetMonitorInfoW(MonitorFromWindow(window, MONITOR_DEFAULTTONEAREST), &m))
                    reinterpret_cast<NCCALCSIZE_PARAMS*>(l)->rgrc[0] = m.rcWork;
            }
            return 0;
        case WM_NCHITTEST: return WindowFrame::hitTest(window, dpi, l);
        case WM_GETMINMAXINFO: {
            auto *info = reinterpret_cast<MINMAXINFO*>(l);
            RECT area{};
            if (desktopPlacement::workArea(MonitorFromWindow(window,MONITOR_DEFAULTTONEAREST),area))
                info->ptMinTrackSize = desktopPlacement::minimum(area,px(780),px(510));
            return 0;
        }
        case WM_DPICHANGED: {
            dpi = HIWORD(w);
            const RECT& r = *reinterpret_cast<RECT*>(l);
            SetWindowPos(window, nullptr, r.left, r.top, r.right-r.left, r.bottom-r.top, SWP_NOZORDER | SWP_NOACTIVATE);
            frame.resize(window, dpi); icons(); bounds();
            if (hwnd && !tracking) PostMessageW(window,desktopPlacement::Recheck,0,0);
            return 0;
        }
        case WM_ENTERSIZEMOVE: tracking=true; break;
        case WM_EXITSIZEMOVE:
            tracking=false;
            desktopPlacement::recover(window,dpi);
            break;
        case WM_DISPLAYCHANGE:
            PostMessageW(window,desktopPlacement::Recheck,0,0);
            break;
        case desktopPlacement::Recheck:
            if (!tracking) desktopPlacement::recover(window,dpi,true);
            return 0;
        case WM_ACTIVATE:
            if (hwnd) frame.activate(window, LOWORD(w) != WA_INACTIVE);
            break;
        case WM_THEMECHANGED:
        case WM_SYSCOLORCHANGE:
        case WM_SETTINGCHANGE:
        case WM_DWMCOMPOSITIONCHANGED:
            if (msg == WM_SETTINGCHANGE && w == SPI_SETWORKAREA)
                PostMessageW(window,desktopPlacement::Recheck,0,0);
            if (hwnd) frame.refresh(window, dpi);
            break;
        case WM_PAINT: frame.repaint(window); return 0;
        case WM_ERASEBKGND:
            frame.paint(window, reinterpret_cast<HDC>(w));
            return 1;
        case WM_SIZE:
            frame.resize(hwnd, dpi);
            bounds();
            if (controller) {
                visibility(w != SIZE_MINIMIZED && IsWindowVisible(window));
                if (w != SIZE_MINIMIZED) report();
            }
            return 0;
        case WM_MOVE:
            if (controller) controller->NotifyParentWindowPositionChanged();
            break;
        case WM_SETFOCUS:
            if (controller && !IsIconic(window)) controller->MoveFocus(COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC);
            return 0;
        case WM_SYSCOMMAND:
            if ((w & 0xfff0) == SystemExit) { requestExit(); return 0; }
            break;
        case WM_CLOSE: if (IsWindowEnabled(window)) hide(); else reveal(); return 0;
        case WM_QUERYENDSESSION: return TRUE;
        case WM_ENDSESSION: if (w) end(0); return 0;
        case WM_TIMER:
            if (w == TimedStart) end(1);
            if (w == RetryTray && !hasTray) addTray();
            if (w == TimedExit) {
                KillTimer(hwnd, TimedExit);
                exiting = false;
                reveal();
                if (MessageBoxW(hwnd, L"界面没有响应。未保存的修改可能丢失，仍要尝试退出吗？",
                                Title, MB_YESNO | MB_ICONWARNING | MB_DEFBUTTON2) == IDYES) end(2);
            }
            return 0;
        case TrayEvent:
            switch (LOWORD(l)) {
            case NIN_SELECT: case NIN_KEYSELECT: case NIN_BALLOONUSERCLICK: case WM_LBUTTONDBLCLK:
                reveal(); break;
            case WM_CONTEXTMENU: trayMenu(static_cast<LPARAM>(w)); break;
            }
            return 0;
        }
        return DefWindowProcW(window, msg, w, l);
    }


    static void external(LPCWSTR url, BOOL user) {
        // Neither arbitrary schemes nor text from a drawing reaches a shell.
        if (!user || !url || wcsncmp(url, L"https://", 8) ||
            wcspbrk(url, L"\" \r\n\t") || wcslen(url) > 4096) return;
        ShellExecuteW(nullptr, L"open", url, nullptr, nullptr, SW_SHOWNORMAL);
    }

    HRESULT connect(ICoreWebView2Controller* control, ICoreWebView2Environment* env) {
        controller = control;
        bounds();
        if (FAILED(control->get_CoreWebView2(&view)) || !view) return E_FAIL;
        canFloat = panel.init(hwnd, env, view.Get(), &Window::external);
        view->QueryInterface(__uuidof(ICoreWebView2_19), reinterpret_cast<void**>(memory.GetAddressOf()));
        ComPtr<ICoreWebView2Settings> settings;
        if (FAILED(view->get_Settings(&settings))) return E_FAIL;
        settings->put_AreDevToolsEnabled(FALSE);
        settings->put_IsStatusBarEnabled(FALSE);
        settings->put_AreHostObjectsAllowed(FALSE);
        settings->put_IsWebMessageEnabled(TRUE);
        settings->put_IsZoomControlEnabled(FALSE);
        ComPtr<ICoreWebView2Settings9> drag;
        if (SUCCEEDED(settings->QueryInterface(__uuidof(ICoreWebView2Settings9),
                                             reinterpret_cast<void**>(drag.GetAddressOf()))))
            drag->put_IsNonClientRegionSupportEnabled(TRUE);

        EventRegistrationToken cookie{};
        HRESULT hr = view->add_NavigationStarting(
            callback<ICoreWebView2NavigationStartingEventHandler>(
            [this](ICoreWebView2*, ICoreWebView2NavigationStartingEventArgs* a) -> HRESULT {
                LPWSTR url = nullptr; BOOL user = FALSE;
                a->get_Uri(&url); a->get_IsUserInitiated(&user);
                if (!local(url)) {
                    a->put_Cancel(TRUE);
                    external(url, user);
                } else {
                    panel.close();
                    ready = false;
                    SetTimer(hwnd, TimedStart, 30000, nullptr);
                }
                CoTaskMemFree(url);
                return S_OK;
            }).Get(), &cookie);
        if (FAILED(hr)) return hr;

        hr = view->add_NewWindowRequested(callback<ICoreWebView2NewWindowRequestedEventHandler>(
            [this](ICoreWebView2*, ICoreWebView2NewWindowRequestedEventArgs* a) -> HRESULT {
                a->put_Handled(TRUE);
                LPWSTR url = nullptr; BOOL user = FALSE;
                a->get_Uri(&url); a->get_IsUserInitiated(&user);
                if (!canFloat || !ready || !panel.open(a,origin,url)) external(url,user);
                CoTaskMemFree(url);
                return S_OK;
            }).Get(), &cookie);
        if (FAILED(hr)) return hr;

        hr = view->add_WebMessageReceived(callback<ICoreWebView2WebMessageReceivedEventHandler>(
            [this](ICoreWebView2*, ICoreWebView2WebMessageReceivedEventArgs* a) -> HRESULT {
                LPWSTR url = nullptr, text = nullptr;
                if (SUCCEEDED(a->get_Source(&url)) && local(url) &&
                    SUCCEEDED(a->TryGetWebMessageAsString(&text))) command(text);
                CoTaskMemFree(text);
                CoTaskMemFree(url);
                return S_OK;
            }).Get(), &cookie);
        if (FAILED(hr)) return hr;

        view->add_ProcessFailed(callback<ICoreWebView2ProcessFailedEventHandler>(
            [this](ICoreWebView2*, ICoreWebView2ProcessFailedEventArgs* a) -> HRESULT {
                COREWEBVIEW2_PROCESS_FAILED_KIND kind{};
                if (SUCCEEDED(a->get_ProcessFailedKind(&kind)) &&
                    (kind == COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED ||
                     kind == COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED))
                    end(1);
                return S_OK;
            }).Get(), &cookie);

        return view->Navigate(entry.c_str());
    }

    HRESULT boot(LPCWSTR userData, LPCWSTR loaderPath) {
        HMODULE loader = LoadLibraryExW(loaderPath, nullptr, LOAD_LIBRARY_SEARCH_SYSTEM32);
        if (!loader) return E_FAIL;
        auto create = reinterpret_cast<decltype(&CreateCoreWebView2EnvironmentWithOptions)>(
            GetProcAddress(loader, "CreateCoreWebView2EnvironmentWithOptions"));
        if (!create) return E_FAIL;
        if (!GetEnvironmentVariableW(L"WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", nullptr, 0))
            SetEnvironmentVariableW(L"WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", L"--disk-cache-size=33554432");
        return create(nullptr, userData, nullptr,
            callback<ICoreWebView2CreateCoreWebView2EnvironmentCompletedHandler>(
            [this](HRESULT status, ICoreWebView2Environment* env) -> HRESULT {
                if (finished) return S_OK;
                if (FAILED(status) || !env) { end(1); return S_OK; }
                auto created = callback<ICoreWebView2CreateCoreWebView2ControllerCompletedHandler>(
                    [this, environment = ComPtr<ICoreWebView2Environment>(env)](HRESULT status, ICoreWebView2Controller* control) -> HRESULT {
                        if (finished) return S_OK;
                        if (FAILED(status) || !control || FAILED(connect(control,environment.Get()))) end(1);
                        return S_OK;
                    });
                if (FAILED(env->CreateCoreWebView2Controller(hwnd, created.Get()))) end(1);
                return S_OK;
            }).Get());
    }

    bool createWindow(WNDPROC dispatch) {
        shellReady = RegisterWindowMessageW(L"TaskbarCreated");
        WNDCLASSW cls{};
        cls.hInstance = GetModuleHandleW(nullptr);
        cls.lpszClassName = ClassName;
        cls.lpfnWndProc = dispatch;
        cls.hCursor = LoadCursorW(nullptr, IDC_ARROW);
        if (!RegisterClassW(&cls)) return false;
        POINT pt{};
        GetCursorPos(&pt);
        MONITORINFO monitor{sizeof monitor};
        if (!GetMonitorInfoW(MonitorFromPoint(pt, MONITOR_DEFAULTTOPRIMARY), &monitor)) return false;
        const RECT r = monitor.rcWork;
        dpi = GetDpiForSystem();
        const RECT initial = desktopPlacement::initial(r,dpi);
        hwnd = CreateWindowExW(WS_EX_APPWINDOW, ClassName, Title,
            WS_OVERLAPPEDWINDOW | WS_CLIPCHILDREN,
            initial.left, initial.top, initial.right-initial.left, initial.bottom-initial.top,
            nullptr, nullptr, cls.hInstance, nullptr);
        if (!hwnd) return false;
        UINT actual = GetDpiForWindow(hwnd);
        if (actual && actual!=dpi) {
            dpi=actual;
            desktopPlacement::place(hwnd,desktopPlacement::initial(r,dpi));
        }
        frame.refresh(hwnd, dpi);
        icons();
        // Alt+Space also offers a clear way to exit when Explorer is unavailable.
        if (HMENU system = GetSystemMenu(hwnd, FALSE)) {
            AppendMenuW(system, MF_SEPARATOR, 0, nullptr);
            AppendMenuW(system, MF_STRING, SystemExit, L"退出图纸翻译(&X)");
        }
        SetWindowPos(hwnd, nullptr, 0, 0, 0, 0, SWP_FRAMECHANGED | SWP_NOSIZE |
                     SWP_NOMOVE | SWP_NOZORDER | SWP_NOACTIVATE);
        SetTimer(hwnd, TimedStart, 30000, nullptr);
        return true;
    }

    void pump(HANDLE activate, HANDLE stop) {
        HANDLE events[] = {stop, activate};
        while (!finished) {
            DWORD i = MsgWaitForMultipleObjectsEx(2, events, INFINITE, QS_ALLINPUT, MWMO_INPUTAVAILABLE);
            if (i == WAIT_OBJECT_0) { end(0); break; }
            if (i == WAIT_OBJECT_0 + 1) reveal();
            if (i == WAIT_FAILED) { end(1); break; }
            MSG m{};
            for (int n = 0; n < 100 && !finished && PeekMessageW(&m, nullptr, 0, 0, PM_REMOVE); ++n) {
                if (m.message == WM_QUIT) { end(2); break; }
                TranslateMessage(&m);
                DispatchMessageW(&m);
            }
        }
    }

    void close() {
        finished = true;
        if (hasTray) Shell_NotifyIconW(NIM_DELETE, &tray);
        panel.release();
        if (controller) controller->Close();
        memory.Reset();
        view.Reset();
        controller.Reset();
        if (hwnd) DestroyWindow(hwnd);
        if (small) DestroyIcon(small);
        if (big) DestroyIcon(big);
        UnregisterClassW(ClassName, GetModuleHandleW(nullptr));
    }
};

Window app;

LRESULT CALLBACK dispatch(HWND window, UINT msg, WPARAM w, LPARAM l) {
    return app.message(window, msg, w, l);
}
} // namespace

// Returns 0 for normal Go server shutdown, 1 for browser fallback, or 2 for
// an unresponsive view after confirmation (Go checks running jobs again).
extern "C" __declspec(dllexport) int WINAPI RunCADTransDesktop(
    LPCWSTR url, LPCWSTR profile, LPCWSTR loader, HANDLE activate, HANDLE stop) {
    if (!url || !profile || !loader || !activate || !stop) return 1;
    app.entry = url;
    auto path = app.entry.find(L"/?token=");
    if (path == std::wstring::npos || app.entry.find(L"http://127.0.0.1:") != 0) return 1;
    app.origin = app.entry.substr(0, path);
    if (FAILED(CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED))) return 1;
    auto previous = SetThreadDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2);
    SetCurrentProcessExplicitAppUserModelID(L"CADTrans.Desktop");
    if (!app.createWindow(dispatch) || FAILED(app.boot(profile, loader))) app.end(1);
    else {
        pickOwner.store(app.hwnd);
        app.pump(activate, stop);
        pickOwner.store(nullptr);
    }
    app.close();
    if (previous) SetThreadDpiAwarenessContext(previous);
    CoUninitialize();
    return app.result;
}
