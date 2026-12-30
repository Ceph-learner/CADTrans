#pragma once

#include <algorithm>
#include <string>
#include <cwchar>
#include <windowsx.h>
#include "events.h"
#include "window_frame.h"
#include "window_placement.h"

// An owned top-level window, not a second application. The original page
// keeps all job and editor state. Only its DOM subtree travels to this view.
// No JS bridge, remote page or arbitrary WebView messages are accepted here.
class PanelWindow {
    template<typename T> using Ptr = Microsoft::WRL::ComPtr<T>;
    static constexpr wchar_t Class[] = L"CADTrans.Desktop.Panel";
    static constexpr UINT Retire = WM_APP + 64;
    static constexpr UINT Deadline = 1;
    HWND owner = nullptr, hwnd = nullptr;
    UINT dpi = 96;
    int minW = 260, minH = 190, lastZoom = -1;
    bool active = false, dark = false, opening = false, retired = false;
    bool tracking = false, presented = false;
    std::wstring id, page;
    WindowFrame frame;
    Ptr<ICoreWebView2Environment> env;
    Ptr<ICoreWebView2> mainView, view;
    Ptr<ICoreWebView2_19> memory;
    Ptr<ICoreWebView2Controller> controller;
    Ptr<ICoreWebView2NewWindowRequestedEventArgs> request;
    Ptr<ICoreWebView2Deferral> deferral;
    void (*openExternal)(LPCWSTR,BOOL) = nullptr;

    int px(int v) const { return MulDiv(v, dpi, 96); }
    void send(const wchar_t* event) const {
        if (mainView && !id.empty()) mainView->PostWebMessageAsString((std::wstring(event)+L" "+id).c_str());
    }
    void complete() {
        auto d = deferral;
        deferral.Reset();
        request.Reset();
        if (d) d->Complete();
    }
    void fail() {
        if (retired || id.empty()) return;
        retired = true;
        send(L"panel-failed");
        complete();
        if (hwnd) PostMessageW(hwnd, Retire, 0, 0);
        else close();
    }

    static LRESULT CALLBACK dispatch(HWND h, UINT msg, WPARAM w, LPARAM l) {
        if (msg == WM_NCCREATE) {
            auto* cs = reinterpret_cast<CREATESTRUCTW*>(l);
            SetWindowLongPtrW(h, GWLP_USERDATA, reinterpret_cast<LONG_PTR>(cs->lpCreateParams));
        }
        auto* self = reinterpret_cast<PanelWindow*>(GetWindowLongPtrW(h, GWLP_USERDATA));
        if (!self) return DefWindowProcW(h,msg,w,l);
        return self->message(h,msg,w,l);
    }
    void fit() {
        if (!controller || !hwnd || IsIconic(hwnd)) return;
        RECT r{};
        const bool maximized = IsZoomed(hwnd);
        if (desktopPlacement::viewport(hwnd, r)) controller->put_Bounds(r);
        if (active && lastZoom != int(maximized)) {
            lastZoom = maximized;
            send(maximized ? L"panel-max" : L"panel-normal");
        }
    }
    void relocate(POINT corner, HMONITOR monitor, int w, int h) {
        RECT area{};
        if (desktopPlacement::workArea(monitor,area))
            desktopPlacement::place(hwnd,desktopPlacement::panel(area,corner,w,h,dpi));
    }
    LRESULT message(HWND h, UINT msg, WPARAM w, LPARAM l) {
        switch (msg) {
        case WM_NCCALCSIZE:
            if (w && IsZoomed(h)) {
                auto* sz = reinterpret_cast<NCCALCSIZE_PARAMS*>(l);
                desktopPlacement::workArea(MonitorFromWindow(h,MONITOR_DEFAULTTONEAREST),sz->rgrc[0]);
            }
            return 0;
        case WM_NCHITTEST: return WindowFrame::hitTest(h, dpi, l);
        case WM_GETMINMAXINFO: {
            auto* size = reinterpret_cast<MINMAXINFO*>(l);
            RECT a{};
            constexpr LONG padding = 2 * desktopPlacement::stroke;
            if (desktopPlacement::workArea(MonitorFromWindow(h,MONITOR_DEFAULTTONEAREST),a))
                size->ptMinTrackSize = desktopPlacement::minimum(a,px(minW)+padding,px(minH)+padding);
            return 0;
        }
        case WM_DPICHANGED: {
            dpi = HIWORD(w);
            const RECT& r = *reinterpret_cast<RECT*>(l);
            SetWindowPos(h,nullptr,r.left,r.top,r.right-r.left,r.bottom-r.top,SWP_NOZORDER|SWP_NOACTIVATE);
            frame.refresh(h,dpi); fit();
            if (active && !tracking) PostMessageW(h,desktopPlacement::Recheck,0,0);
            return 0;
        }
        case WM_ENTERSIZEMOVE: tracking=true; break;
        case WM_EXITSIZEMOVE:
            tracking=false;
            if (active) desktopPlacement::recover(h,dpi);
            break;
        case WM_DISPLAYCHANGE:
            if (active) PostMessageW(h,desktopPlacement::Recheck,0,0);
            break;
        case desktopPlacement::Recheck:
            if (active && !tracking) desktopPlacement::recover(h,dpi,true);
            return 0;
        case WM_THEMECHANGED: case WM_SYSCOLORCHANGE: case WM_SETTINGCHANGE: case WM_DWMCOMPOSITIONCHANGED:
            if (active && msg==WM_SETTINGCHANGE && w==SPI_SETWORKAREA)
                PostMessageW(h,desktopPlacement::Recheck,0,0);
            frame.refresh(h,dpi); break;
        case WM_ACTIVATE: frame.activate(h,LOWORD(w)!=WA_INACTIVE); break;
        case WM_PAINT: frame.repaint(h); return 0;
        case WM_ERASEBKGND: frame.paint(h,reinterpret_cast<HDC>(w)); return 1;
        case WM_SIZE: frame.resize(h,dpi); fit(); return 0;
        case WM_MOVE: if (controller) controller->NotifyParentWindowPositionChanged(); break;
        case WM_SETFOCUS:
            if (controller && active) controller->MoveFocus(COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC);
            return 0;
        case WM_CLOSE:
            // Return the live nodes to the owner before closing WebView2.
            // The page also enforces the normal save/busy guards.
            if (IsWindowEnabled(h)) send(L"panel-dismiss");
            return 0;
        case WM_TIMER: if (w == Deadline && !active) fail(); return 0;
        case Retire: close(); return 0;
        }
        return DefWindowProcW(h,msg,w,l);
    }

    bool configure(ICoreWebView2Controller* control, const std::wstring& uid) {
        controller = control;
        if (FAILED(control->get_CoreWebView2(&view)) || !view) return false;
        control->put_IsVisible(FALSE);
        view->QueryInterface(__uuidof(ICoreWebView2_19),reinterpret_cast<void**>(memory.GetAddressOf()));
        Ptr<ICoreWebView2Settings> settings;
        if (FAILED(view->get_Settings(&settings))) return false;
        settings->put_AreDevToolsEnabled(FALSE);
        settings->put_IsStatusBarEnabled(FALSE);
        settings->put_AreHostObjectsAllowed(FALSE);
        settings->put_IsWebMessageEnabled(FALSE);
        settings->put_IsZoomControlEnabled(FALSE);
        Ptr<ICoreWebView2Settings9> drag;
        if (SUCCEEDED(settings->QueryInterface(__uuidof(ICoreWebView2Settings9),
                                              reinterpret_cast<void**>(drag.GetAddressOf()))))
            drag->put_IsNonClientRegionSupportEnabled(TRUE);
        Ptr<ICoreWebView2Settings3> keys;
        if (SUCCEEDED(settings->QueryInterface(__uuidof(ICoreWebView2Settings3),
                                              reinterpret_cast<void**>(keys.GetAddressOf()))))
            keys->put_AreBrowserAcceleratorKeysEnabled(FALSE);
        EventRegistrationToken cookie{};
        if (FAILED(view->add_NavigationStarting(callback<ICoreWebView2NavigationStartingEventHandler>(
            [this,uid](ICoreWebView2*,ICoreWebView2NavigationStartingEventArgs* a) -> HRESULT {
                LPWSTR uri = nullptr; BOOL user = FALSE;
                a->get_Uri(&uri); a->get_IsUserInitiated(&user);
                if (uid == id && opening && uri && page == uri) opening = false;
                else {
                    a->put_Cancel(TRUE);
                    if (uid == id && openExternal) openExternal(uri,user);
                }
                CoTaskMemFree(uri);
                return S_OK;
            }).Get(),&cookie))) return false;
        if (FAILED(view->add_NewWindowRequested(callback<ICoreWebView2NewWindowRequestedEventHandler>(
            [this,uid](ICoreWebView2*,ICoreWebView2NewWindowRequestedEventArgs* a) -> HRESULT {
                a->put_Handled(TRUE);
                LPWSTR uri = nullptr; BOOL user = FALSE;
                a->get_Uri(&uri); a->get_IsUserInitiated(&user);
                if (uid == id && openExternal) openExternal(uri,user);
                CoTaskMemFree(uri);
                return S_OK;
            }).Get(),&cookie))) return false;
        if (FAILED(view->add_ProcessFailed(callback<ICoreWebView2ProcessFailedEventHandler>(
            [this,uid](ICoreWebView2*,ICoreWebView2ProcessFailedEventArgs* a) -> HRESULT {
                COREWEBVIEW2_PROCESS_FAILED_KIND kind{};
                if (uid == id && SUCCEEDED(a->get_ProcessFailedKind(&kind)) &&
                    (kind == COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED ||
                     kind == COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED)) fail();
                return S_OK;
            }).Get(),&cookie))) return false;
        if (FAILED(view->add_WindowCloseRequested(callback<ICoreWebView2WindowCloseRequestedEventHandler>(
            [this,uid](ICoreWebView2*,IUnknown*) -> HRESULT {
                if (uid == id) send(L"panel-dismiss");
                return S_OK;
            }).Get(),&cookie))) return false;
        fit();
        // The view must be new, in the same environment, with no navigation
        // issued before NewWindowRequested hands it to the opener.
        return request && SUCCEEDED(request->put_NewWindow(view.Get()));
    }

public:
    bool init(HWND parent,ICoreWebView2Environment* environment,ICoreWebView2* primary,
              void (*external)(LPCWSTR,BOOL)) {
        owner=parent; env=environment; mainView=primary; openExternal=external;
        WNDCLASSW cls{};
        cls.hInstance=GetModuleHandleW(nullptr);
        cls.lpszClassName=Class;
        cls.lpfnWndProc=dispatch;
        cls.hCursor=LoadCursorW(nullptr,IDC_ARROW);
        return env && mainView && !!RegisterClassW(&cls);
    }
    void setDark(bool value) {
        dark=value;
        if (hwnd) frame.theme(hwnd,dark);
    }
    bool open(ICoreWebView2NewWindowRequestedEventArgs* a, const std::wstring& origin, LPCWSTR uri) {
        const auto prefix=origin+L"/_panel?id=";
        if (!uri || wcsncmp(uri,prefix.c_str(),prefix.size())) return false;
        const std::wstring ticket=uri+prefix.size();
        if (ticket.size()!=16 || ticket.find_first_not_of(L"0123456789abcdef")!=std::wstring::npos) return false;
        if (!id.empty() || !env || !mainView || FAILED(a->GetDeferral(&deferral)) || !deferral) return false;
        request=a; id=ticket; page=uri; opening=true; retired=false;
        frame=WindowFrame{}; dpi=GetDpiForWindow(owner); minW=260; minH=190;
        RECT r{}; GetWindowRect(owner,&r);
        hwnd=CreateWindowExW(WS_EX_TOOLWINDOW,Class,L"CADTrans · 图纸翻译",
            (WS_OVERLAPPEDWINDOW & ~WS_MINIMIZEBOX) | WS_CLIPCHILDREN,
            r.left+px(12),r.top+px(12),px(520),px(390),owner,nullptr,GetModuleHandleW(nullptr),this);
        if (!hwnd) { fail(); return true; }
        dpi=GetDpiForWindow(hwnd);
        frame.refresh(hwnd,dpi); frame.theme(hwnd,dark);
        SetTimer(hwnd,Deadline,8000,nullptr);
        auto created=callback<ICoreWebView2CreateCoreWebView2ControllerCompletedHandler>(
            [this,ticket](HRESULT status,ICoreWebView2Controller* c) -> HRESULT {
                if (ticket!=id || retired || !request) { if (c) c->Close(); return S_OK; }
                if (FAILED(status) || !c || !configure(c,ticket)) fail();
                else complete();
                return S_OK;
            });
        if (FAILED(env->CreateCoreWebView2Controller(hwnd,created.Get()))) fail();
        return true;
    }
    bool showing() const { return active && hwnd && !retired; }
    void visible(bool show) {
        if (!showing()) return;
        if (presented == show && !!IsWindowVisible(hwnd) == show) return;
        if (controller && SUCCEEDED(controller->put_IsVisible(show))) presented = show;
        if (memory) memory->put_MemoryUsageTargetLevel(show ?
            COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL_NORMAL : COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL_LOW);
        ShowWindow(hwnd,show ? SW_SHOWNA : SW_HIDE);
    }
    void focus() {
        if (!showing() || !IsWindowVisible(owner) || IsIconic(owner)) return;
        if (!IsWindowVisible(hwnd)) visible(true);
        desktopPlacement::recover(hwnd,dpi);
        HWND target = IsWindowEnabled(hwnd)?hwnd:GetLastActivePopup(hwnd);
        if (target) SetForegroundWindow(target);
        if (controller && target == hwnd) controller->MoveFocus(COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC);
    }
    void close() {
        active=false; retired=true; opening=false; lastZoom=-1; tracking=false; presented=false;
        id.clear(); page.clear();
        complete();
        if (pickOwner.load()==hwnd) pickOwner.store(owner);
        if (controller) controller->Close();
        memory.Reset(); view.Reset(); controller.Reset();
        if (hwnd) {
            HWND previous=hwnd;
            hwnd=nullptr;
            DestroyWindow(previous);
        }
    }
    void release() {
        close();
        env.Reset(); mainView.Reset();
        UnregisterClassW(Class,GetModuleHandleW(nullptr));
    }
    void command(const std::wstring& raw) {
        if (id.empty() || !hwnd || raw.size()>180) return;
        const auto space=raw.find(L' ');
        if (space==std::wstring::npos || raw.compare(space+1,id.size(),id)!=0) return;
        const std::wstring op=raw.substr(0,space);
        const wchar_t* pos=raw.c_str()+space+1+id.size();
        if (*pos && *pos!=L' ') return;
        auto number=[&pos](int& v) {
            if (*pos!=L' ') return false;
            wchar_t* last=nullptr;
            long value=std::wcstol(pos+1,&last,10);
            if (pos+1==last || (*last && *last!=L' ') || value < -1000000 || value > 1000000) return false;
            pos=last; v=static_cast<int>(value); return true;
        };
        if (op==L"panel-close") {
            if (!retired) { retired=true; PostMessageW(hwnd,Retire,0,0); }
            return;
        }
        if (retired || !controller) return;
        if (op==L"panel-show" || op==L"panel-size") {
            int x=0,y=0,w=0,h=0,mw=0,mh=0;
            const bool first=op==L"panel-show";
            if (first && (active || !number(x) || !number(y))) return;
            if (!number(w) || !number(h) || !number(mw) || !number(mh) || mw<240 || mw>1600 || mh<150 || mh>1200 ||
                w<1 || w>16384 || h<1 || h>16384) return;
            minW=mw; minH=mh; w=std::max(mw,w); h=std::max(mh,h);
            POINT p{},target{};
            HMONITOR destination=nullptr;
            if (first) {
                UINT d=GetDpiForWindow(owner);
                const LONG inset = desktopPlacement::inset(owner);
                p={MulDiv(x,d,96)+inset,MulDiv(y,d,96)+inset};
                ClientToScreen(owner,&p);
                target={p.x+MulDiv(w,d,192),p.y+MulDiv(20,d,96)};
                // When a user drags the far edge of a wide title across the
                // monitor seam, follow the release point, not the panel centre.
                int dropX=0,dropY=0;
                const bool dragged=number(dropX) && number(dropY);
                if (dragged) {
                    target={MulDiv(dropX,d,96)+inset,MulDiv(dropY,d,96)+inset};
                    ClientToScreen(owner,&target);
                }
                // Move the hidden window first. Per-monitor DPI can change
                // on this call, before we compute the final physical bounds.
                RECT display{};
                destination=MonitorFromPoint(target,MONITOR_DEFAULTTONEAREST);
                if (desktopPlacement::workArea(destination,display))
                    SetWindowPos(hwnd,nullptr,display.left+12,display.top+12,px(360),px(260),SWP_NOACTIVATE|SWP_NOZORDER);
                dpi=GetDpiForWindow(hwnd);
                if (dragged) p=desktopPlacement::grabbedCorner(target,dropX-x,dropY-y,dpi);
            } else {
                if (!active) return;
                if (IsZoomed(hwnd)) ShowWindow(hwnd,SW_RESTORE);
                RECT r{}; GetWindowRect(hwnd,&r);
                const LONG inset = desktopPlacement::inset(hwnd);
                p={r.left+inset,r.top+inset};
                destination=MonitorFromWindow(hwnd,MONITOR_DEFAULTTONEAREST);
            }
            relocate(p,destination,w,h); fit();
            if (first) {
                KillTimer(hwnd,Deadline);
                active=true; pickOwner.store(hwnd);
                visible(IsWindowVisible(owner) && !IsIconic(owner));
                fit(); focus();
            }
        } else if (op==L"panel-focus") focus();
        else if (op==L"panel-zoom" && active) ShowWindow(hwnd,IsZoomed(hwnd)?SW_RESTORE:SW_MAXIMIZE);
        else if (op==L"panel-drag" && active) {
            const std::wstring_view dir = *pos ? pos+1 : L"";
            WindowFrame::beginDrag(hwnd, dir == L"move" ? HTCAPTION : WindowFrame::grip(dir));
        }
    }
};
