// Standalone Win32 regression test. See docs/DEVELOPMENT.md for the build command.
// Never switch the input desktop or send messages to any other application.
#include <windows.h>
#include <dwmapi.h>
#include <imm.h>
#include <cstdio>
#include <cstdlib>
#include <initializer_list>

static void check(bool ok, const char* what) {
    if (!ok) {
        std::fprintf(stderr, "FAIL: %s (last Win32 error %lu)\n", what, GetLastError());
        std::exit(1);
    }
}

// Exercise both branches on the same machine. Keep all other Windows APIs real.
static bool forceRegion, hasCorners, hasStroke, hasGlass;
static COLORREF requested;
static HRESULT attribute(HWND w, DWORD k, LPCVOID value, DWORD size) {
    const bool corner = k == DWMWA_WINDOW_CORNER_PREFERENCE;
    const bool border = k == DWMWA_BORDER_COLOR;
    HRESULT hr = forceRegion && (corner || border) ? E_INVALIDARG
                                                  : DwmSetWindowAttribute(w, k, value, size);
    if (corner) {
        check(*static_cast<const DWM_WINDOW_CORNER_PREFERENCE*>(value) == DWMWCP_ROUND,
              "request regular rounded corners");
        hasCorners = SUCCEEDED(hr);
    }
    if (border) {
        requested = *static_cast<const COLORREF*>(value);
        hasStroke = SUCCEEDED(hr);
    }
    return hr;
}
static HRESULT extend(HWND w, const MARGINS* m) {
    int px = hasCorners && !IsZoomed(w) ? 1 : 0;
    check(m->cxLeftWidth == px && m->cxRightWidth == px &&
          m->cyTopHeight == px && m->cyBottomHeight == px, "uniform compositor margins");
    HRESULT hr = DwmExtendFrameIntoClientArea(w, m);
    hasGlass = px && SUCCEEDED(hr);
    return hr;
}
#define DwmSetWindowAttribute attribute
#define DwmExtendFrameIntoClientArea extend
#include "../desktop/window_frame.h"
#include "../desktop/window_placement.h"
#undef DwmExtendFrameIntoClientArea
#undef DwmSetWindowAttribute

static WindowFrame frame;
static UINT dpi;
static HWND owned, content;
static unsigned repaints;
static LRESULT CALLBACK dispatch(HWND w, UINT msg, WPARAM a, LPARAM b) {
    switch (msg) {
    case WM_NCCALCSIZE: return 0;
    case WM_NCHITTEST: return WindowFrame::hitTest(w, dpi, b);
    case WM_PAINT: ++repaints; frame.repaint(w); return 0;
    case WM_ERASEBKGND: frame.paint(w, reinterpret_cast<HDC>(a)); return 1;
    case WM_SIZE:
        if (w == owned && !IsIconic(w)) {
            frame.resize(w, dpi);
            RECT r{};
            if (content && desktopPlacement::viewport(w,r))
                check(MoveWindow(content, r.left, r.top, r.right-r.left, r.bottom-r.top, TRUE),
                      "resize child");
        }
        return 0;
    }
    return DefWindowProcW(w, msg, a, b);
}

// Use a real WS_CHILD. Painting a memory DC alone cannot detect a stale
// strip exposed between the compositor stroke and the WebView after a resize.
static void coverage() {
    RECT box{}, page{}, screen{};
    check(GetClientRect(owned,&box) && GetWindowRect(content,&page) && GetWindowRect(owned,&screen),
          "visible viewport");
    MapWindowPoints(nullptr, owned, reinterpret_cast<POINT*>(&page), 2);
    const int edge = IsZoomed(owned) ? 0 : 1;
    check(page.left == edge && page.top == edge && page.right == box.right-edge &&
          page.bottom == box.bottom-edge, "every inner pixel belongs to the child");
    const int width=screen.right-screen.left, height=screen.bottom-screen.top;
    const int band=MulDiv(5,dpi,96), corner=MulDiv(12,dpi,96);
    const auto hit = [&](int x, int y, int expected) {
        const LPARAM pt=MAKELPARAM(screen.left+x,screen.top+y);
        check(SendMessageW(owned, WM_NCHITTEST, 0, pt) == (edge ? expected : HTCLIENT),
              "eight resize directions, no resize while maximized");
    };
    for (int i : {0, band-1}) {
        hit(i,height/2,HTLEFT); hit(width-1-i,height/2,HTRIGHT);
        hit(width/2,i,HTTOP); hit(width/2,height-1-i,HTBOTTOM);
        hit(i,corner-1,HTTOPLEFT); hit(width-1-i,corner-1,HTTOPRIGHT);
        hit(corner-1,height-1-i,HTBOTTOMLEFT); hit(width-corner,height-1-i,HTBOTTOMRIGHT);
    }
    hit(band,band,HTCLIENT); hit(width-1-band,height-1-band,HTCLIENT);
    if (edge) {
        const unsigned before = repaints;
        RECT strip{box.right-1,box.bottom/3,box.right,box.bottom*2/3};
        check(RedrawWindow(owned, &strip, nullptr, RDW_INVALIDATE | RDW_NOERASE |
                           RDW_UPDATENOW | RDW_NOCHILDREN), "damage without background erase");
        check(repaints > before && !GetUpdateRect(owned,nullptr,FALSE), "perimeter repainted");
    }
}

static void geometry() {
    coverage();
    HRGN r = CreateRectRgn(0, 0, 0, 0);
    check(r != nullptr, "region allocation");
    int kind = GetWindowRgn(owned, r);
    if (hasCorners || IsZoomed(owned)) {
        check(kind == ERROR, "no custom region on DWM or maximized window");
    } else {
        RECT box{};
        check(GetWindowRect(owned, &box), "window bounds");
        const int w = box.right - box.left, h = box.bottom - box.top;
        check(kind == COMPLEXREGION, "rounded region");
        check(!PtInRegion(r, 0, 0) && !PtInRegion(r, w-1, 0) &&
              !PtInRegion(r, 0, h-1) && !PtInRegion(r, w-1, h-1), "all corners clipped");
        check(PtInRegion(r, 0, h/2) && PtInRegion(r, w-1, h/2) &&
              PtInRegion(r, w/2, 0) && PtInRegion(r, w/2, h-1), "all edges preserved");
        check(!PtInRegion(r, w, h/2) && !PtInRegion(r, w/2, h), "no extra pixels");
        int radius = MulDiv(8, dpi, 96);
        HRGN scaled = CreateRoundRectRgn(0, 0, w+1, h+1, 2*radius, 2*radius);
        check(scaled && EqualRgn(r, scaled), "DPI-scaled corners");
        DeleteObject(scaled);
    }
    DeleteObject(r);
}

static void paint(bool dark, bool active) {
    frame.theme(owned, dark);
    frame.activate(owned, active);
    HIGHCONTRASTW hc{sizeof hc};
    bool hcOn = SystemParametersInfoW(SPI_GETHIGHCONTRAST, sizeof hc, &hc, 0) &&
                (hc.dwFlags & HCF_HIGHCONTRASTON);
    COLORREF color = dark ? (active ? RGB(113,110,124) : RGB(83,80,93))
                          : (active ? RGB(162,160,170) : RGB(193,191,200));
    if (hcOn) color = GetSysColor(COLOR_WINDOWTEXT);
    COLORREF paper = hcOn ? GetSysColor(COLOR_WINDOW)
                          : (dark ? RGB(29,26,35) : RGB(255,255,255));
    if (hasCorners && hasStroke)
        check(requested == (IsZoomed(owned) ? DWMWA_COLOR_NONE : color), "system stroke color");

    RECT r{};
    check(GetClientRect(owned, &r), "client bounds");
    HDC screen = GetDC(owned), dc = CreateCompatibleDC(screen);
    HBITMAP bm = CreateCompatibleBitmap(screen, r.right, r.bottom);
    check(dc && bm, "paint surface");
    auto old = SelectObject(dc, bm);
    SendMessageW(owned, WM_ERASEBKGND, reinterpret_cast<WPARAM>(dc), 0);
    // The outer pixel must stay transparent black under a system-drawn stroke.
    // A second colored GDI stroke makes the final composite turn white.
    COLORREF edge = IsZoomed(owned) ? paper : (hasGlass && hasStroke ? RGB(0,0,0) : color);
    LONG x = r.right/2, y = r.bottom/2;
    check(GetPixel(dc, 0, y) == edge && GetPixel(dc, r.right-1, y) == edge &&
          GetPixel(dc, x, 0) == edge && GetPixel(dc, x, r.bottom-1) == edge, "four edge colors");
    check(GetPixel(dc, 1, y) == paper && GetPixel(dc, r.right-2, y) == paper &&
          GetPixel(dc, x, 1) == paper && GetPixel(dc, x, r.bottom-2) == paper, "single-pixel outline");
    SelectObject(dc, old);
    DeleteObject(bm);
    DeleteDC(dc);
    ReleaseDC(owned, screen);
}

static void placement() {
    using namespace desktopPlacement;
    // Artificial portrait, negative and staggered work areas; no display changes.
    const RECT displays[] = {{-1920, -320, 0, 720}, {0, 0, 2560, 1380},
                             {384, -2160, 1464, -240}, {2560, 0, 3584, 691}};
    const auto inside = [](const RECT& r, const RECT& a) {
        return r.left >= a.left && r.top >= a.top && r.right <= a.right && r.bottom <= a.bottom &&
               r.left < r.right && r.top < r.bottom;
    };
    check(WindowFrame::grip(L"n") == HTTOP && WindowFrame::grip(L"e") == HTRIGHT &&
          WindowFrame::grip(L"s") == HTBOTTOM && WindowFrame::grip(L"w") == HTLEFT &&
          WindowFrame::grip(L"ne") == HTTOPRIGHT && WindowFrame::grip(L"nw") == HTTOPLEFT &&
          WindowFrame::grip(L"se") == HTBOTTOMRIGHT && WindowFrame::grip(L"sw") == HTBOTTOMLEFT &&
          WindowFrame::grip(L"move") == HTNOWHERE && WindowFrame::grip(L"e ") == HTNOWHERE &&
          WindowFrame::grip(L"") == HTNOWHERE, "web resize grip allowlist");
    unsigned tested = 0;
    for (const auto& work : displays) {
        for (UINT scale : {96, 120, 144, 192}) {
            auto main = initial(work, scale);
            const POINT start{work.left+10,work.top+10};
            const auto panelBox=panel(work,start,304,254,scale);
            check(panelBox.left == start.x-1 && panelBox.top == start.y-1 &&
                  panelBox.right == start.x+MulDiv(304,scale,96)+1 &&
                  panelBox.bottom == start.y+MulDiv(254,scale,96)+1, "panel content origin and size");
            check(inside(main,work) && usableTitle(main,work,scale),"main visible at startup");
            auto min = minimum(work,MulDiv(780,scale,96),MulDiv(510,scale,96));
            check(main.right-main.left >= min.x && main.bottom-main.top >= min.y,"minimum fits on a short screen");
            check(std::abs((main.left-work.left)-(work.right-main.right))<=1 &&
                  std::abs((main.top-work.top)-(work.bottom-main.bottom))<=1,"start on selected display");
            RECT almost{work.left-800,work.top+14,work.left+113,work.top+450};
            check(!usableTitle(almost,work,scale),"controller sliver must not count as accessible title");
            auto restored=fit(work,{almost.left,almost.top},913,436);
            check(inside(restored,work) && usableTitle(restored,work,scale),"lost window brought back");
            RECT low{work.left,work.bottom-4,work.left+590,work.bottom+310};
            check(!usableTitle(low,work,scale),"tiny vertical overlap");
            for (UINT source : {96,120,144,192}) {
                for (int offset : {9,225,451}) {
                    const POINT drop{work.right-91,work.top+150};
                    const POINT css{MulDiv(MulDiv(offset,source,96),96,source),20};
                    const auto corner=grabbedCorner(drop,css.x,css.y,scale);
                    check(corner.x+MulDiv(offset,scale,96)==drop.x &&
                          corner.y+MulDiv(20,scale,96)==drop.y,"keep pointer on title after a DPI switch");
                    auto box = panel(work,corner,490,322,scale);
                    check(inside(box,work) && usableTitle(box,work,scale),"drop on selected display");
                    auto large = panel(work,{work.left-1700,work.top-940},8192,8192,scale);
                    check(EqualRect(&work,&large),"oversize panel fits a smaller work area");
                    ++tested;
                }
            }
        }
    }
    std::printf("PASS: %u simulated panel placements across four monitor layouts and four DPIs\n",tested);
}

int main() {
    placement();
    wchar_t name[64]{};
    swprintf_s(name, L"CADTransFrame-%lu", GetCurrentProcessId());
    HDESK previous = GetThreadDesktop(GetCurrentThreadId());
    HDESK desk = CreateDesktopW(name, nullptr, nullptr, 0, GENERIC_ALL, nullptr);
    check(previous && desk && SetThreadDesktop(desk), "dedicated test desktop");
    // Keep the input method and its helper thread out of this synthetic test.
    // Only affects the current test thread. The app uses normal IME support.
    ImmDisableIME(GetCurrentThreadId());
    SetThreadDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2);
    WNDCLASSW cls{};
    cls.hInstance = GetModuleHandleW(nullptr);
    cls.lpfnWndProc = dispatch;
    cls.lpszClassName = name;
    check(RegisterClassW(&cls), "register test window");
    for (bool fallback : {false, true}) {
        forceRegion = fallback;
        hasCorners = hasGlass = hasStroke = false;
        dpi = 120;
        frame = WindowFrame{};
        owned = CreateWindowExW(WS_EX_APPWINDOW, name, name, WS_OVERLAPPEDWINDOW | WS_CLIPCHILDREN,
                                80, 100, 450, 320, nullptr, nullptr, cls.hInstance, nullptr);
        check(owned != nullptr, "create test window");
        RECT viewport{};
        check(desktopPlacement::viewport(owned,viewport), "initial viewport");
        content = CreateWindowExW(0, L"STATIC", L"", WS_CHILD | WS_VISIBLE | SS_BLACKRECT,
                                  viewport.left, viewport.top, viewport.right-viewport.left,
                                  viewport.bottom-viewport.top, owned, nullptr, cls.hInstance, nullptr);
        check(content != nullptr, "create child surface");
        frame.refresh(owned, dpi);
        ShowWindow(owned, SW_SHOWNOACTIVATE);
        geometry();
        for (bool dark : {false, true})
            for (bool active : {true, false}) paint(dark, active);
        for (UINT scale : {96, 120, 144, 192}) {
            dpi = scale;
            frame.resize(owned, dpi);
            geometry();
            GdiFlush();
            DWORD count = GetGuiResources(GetCurrentProcess(), GR_GDIOBJECTS);
            for (int i = 0; i < 32; ++i) {
                check(SetWindowPos(owned, nullptr, 0, 0, 410+(i%2 ? i : 32-i), 300+(i%2 ? i : 32-i),
                                   SWP_NOZORDER | SWP_NOACTIVATE | SWP_NOMOVE), "resize");
                geometry();
                paint(i % 2 != 0, i % 3 == 0);
            }
            GdiFlush();
            DWORD after = GetGuiResources(GetCurrentProcess(), GR_GDIOBJECTS);
            std::printf("path=%s, dpi=%u, GDI %lu -> %lu\n", hasCorners ? "DWM" : "region", dpi, count, after);
            check(after <= count+2, "no per-resize GDI leak");
            ShowWindow(owned, SW_MINIMIZE);
            check(IsIconic(owned), "minimized");
            ShowWindow(owned, SW_RESTORE);
            geometry();
            ShowWindow(owned, SW_MAXIMIZE);
            check(IsZoomed(owned) && !hasGlass, "maximized, no margin");
            geometry();
            paint(false, true);
            ShowWindow(owned, SW_RESTORE);
            check(!IsZoomed(owned), "restored");
            geometry();
            paint(true, false);
        }
        check(DestroyWindow(owned), "destroy window");
        owned = content = nullptr;
    }
    check(UnregisterClassW(name, cls.hInstance), "unregister test window");
    check(SetThreadDesktop(previous) && CloseDesktop(desk), "release desktop");
    std::printf("PASS window frame, child coverage, resize, restore and %u paint events\n", repaints);
}
