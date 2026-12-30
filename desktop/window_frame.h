#pragma once

#include <windows.h>
#include <windowsx.h>
#include <string_view>
#include <dwmapi.h>

// A distinct one-pixel perimeter, independent of the wider resize target.
// DWM owns the antialiased corners and shadow whenever the OS supports it.
// Never install an HRGN over a DWM-rounded window: it disables system rounding.
class WindowFrame {
    bool dark = false, focused = false, contrast = false;
    bool nativeCorners = false, regionSet = false;
    bool extended = false, systemStroke = false;
    int regionW = 0, regionH = 0, regionRadius = 0;
    int lastZoom = -1;

    COLORREF outline() const {
        if (contrast) return GetSysColor(COLOR_WINDOWTEXT);
        if (dark) return focused ? RGB(113,110,124) : RGB(83,80,93);
        return focused ? RGB(162,160,170) : RGB(193,191,200);
    }

    void border(HWND hwnd) {
        const COLORREF color = IsZoomed(hwnd) ? DWMWA_COLOR_NONE : outline();
        systemStroke = nativeCorners && SUCCEEDED(
            DwmSetWindowAttribute(hwnd, DWMWA_BORDER_COLOR, &color, sizeof color));
        InvalidateRect(hwnd, nullptr, TRUE);
    }

    void shape(HWND hwnd, UINT dpi, bool zoomed) {
        if (nativeCorners || zoomed) {
            if (regionSet) {
                regionSet = false;
                if (!SetWindowRgn(hwnd, nullptr, TRUE)) regionSet = true;
            }
            return;
        }
        // Windows 10 / no corner API. Use a physical window region so that
        // pixels outside the curve also pass mouse input to windows below.
        RECT r{};
        if (!GetWindowRect(hwnd, &r)) return;
        const int w = r.right - r.left, h = r.bottom - r.top;
        const int radius = MulDiv(8, dpi, 96);
        if (w < radius * 2 || h < radius * 2) return;
        if (regionSet && regionW == w && regionH == h && regionRadius == radius) return;
        HRGN mask = CreateRoundRectRgn(0, 0, w + 1, h + 1, 2 * radius, 2 * radius);
        if (!mask) return;
        // SetWindowRgn can synchronously re-enter WM_SIZE. Cache first.
        regionW = w;
        regionH = h;
        regionRadius = radius;
        regionSet = true;
        if (!SetWindowRgn(hwnd, mask, TRUE)) {
            regionSet = false;
            DeleteObject(mask); // otherwise USER owns it
        }
    }

public:
    // Keep the whole resize target (including the corners) even when the
    // web content comes right up to the single-pixel system border.
    static LRESULT hitTest(HWND window, UINT dpi, LPARAM position) {
        RECT r{};
        if (IsZoomed(window) || !GetWindowRect(window, &r)) return HTCLIENT;
        const POINT p{GET_X_LPARAM(position), GET_Y_LPARAM(position)};
        if (!PtInRect(&r, p)) return HTNOWHERE;
        const int edge = MulDiv(5, dpi, 96), corner = MulDiv(12, dpi, 96);
        const bool left = p.x < r.left + edge, right = p.x >= r.right - edge;
        const bool top = p.y < r.top + edge, bottom = p.y >= r.bottom - edge;
        if (top || bottom) {
            if (p.x < r.left + corner) return top ? HTTOPLEFT : HTBOTTOMLEFT;
            if (p.x >= r.right - corner) return top ? HTTOPRIGHT : HTBOTTOMRIGHT;
            return top ? HTTOP : HTBOTTOM;
        }
        if (left || right) {
            if (p.y < r.top + corner) return left ? HTTOPLEFT : HTTOPRIGHT;
            if (p.y >= r.bottom - corner) return left ? HTBOTTOMLEFT : HTBOTTOMRIGHT;
            return left ? HTLEFT : HTRIGHT;
        }
        return HTCLIENT;
    }

    static int grip(std::wstring_view dir) {
        static constexpr struct { std::wstring_view name; int hit; } areas[] = {
            {L"n",HTTOP}, {L"s",HTBOTTOM}, {L"w",HTLEFT}, {L"e",HTRIGHT},
            {L"nw",HTTOPLEFT}, {L"ne",HTTOPRIGHT}, {L"sw",HTBOTTOMLEFT}, {L"se",HTBOTTOMRIGHT}
        };
        for (const auto& area : areas) if (dir == area.name) return area.hit;
        return HTNOWHERE;
    }

    // An HWND-hosted WebView can receive the pointer before its parent.
    // Only the eight fixed directions and a live primary press can resize.
    // Queue the modal move/size loop outside the WebView message callback.
    static void beginDrag(HWND window, int hit) {
        if (hit == HTNOWHERE || !IsWindowEnabled(window) || !IsWindowVisible(window) ||
            IsIconic(window) || IsZoomed(window)) return;
        const int key = GetSystemMetrics(SM_SWAPBUTTON) ? VK_RBUTTON : VK_LBUTTON;
        POINT cursor{};
        if (GetAsyncKeyState(key) >= 0 || !GetCursorPos(&cursor)) return;
        ReleaseCapture();
        PostMessageW(window, WM_NCLBUTTONDOWN, hit, MAKELPARAM(cursor.x, cursor.y));
    }

    void refresh(HWND hwnd, UINT dpi) {
        HIGHCONTRASTW hc{sizeof hc};
        contrast = SystemParametersInfoW(SPI_GETHIGHCONTRAST, sizeof hc, &hc, 0)
                   && (hc.dwFlags & HCF_HIGHCONTRASTON);
        const DWM_WINDOW_CORNER_PREFERENCE preference = DWMWCP_ROUND;
        nativeCorners = SUCCEEDED(DwmSetWindowAttribute(hwnd, DWMWA_WINDOW_CORNER_PREFERENCE,
                                                         &preference, sizeof preference));
        lastZoom = -1;
        resize(hwnd, dpi);
    }

    void resize(HWND hwnd, UINT dpi) {
        if (!hwnd || IsIconic(hwnd)) return;
        const bool zoomed = !!IsZoomed(hwnd);
        shape(hwnd, dpi, zoomed);
        if (lastZoom == int(zoomed)) return;
        lastZoom = int(zoomed);
        // Restore the system shadow for a borderless WS_OVERLAPPEDWINDOW.
        // This is a compositor margin, not extra padding in the web page.
        const int outer = nativeCorners && !zoomed ? 1 : 0;
        const MARGINS margins{outer, outer, outer, outer};
        extended = SUCCEEDED(DwmExtendFrameIntoClientArea(hwnd, &margins)) && outer != 0;
        border(hwnd);
    }

    void activate(HWND hwnd, bool value) {
        if (focused == value) return;
        focused = value;
        border(hwnd);
    }

    void theme(HWND hwnd, bool value) {
        dark = value;
        const BOOL enabled = dark;
        DwmSetWindowAttribute(hwnd, DWMWA_USE_IMMERSIVE_DARK_MODE, &enabled, sizeof enabled);
        border(hwnd);
    }

    void repaint(HWND hwnd) const {
        PAINTSTRUCT ps{};
        if (HDC dc = BeginPaint(hwnd, &ps)) {
            if (!IsRectEmpty(&ps.rcPaint)) paint(hwnd, dc);
            EndPaint(hwnd, &ps);
        }
    }

    void paint(HWND hwnd, HDC dc) const {
        RECT r{};
        if (!GetClientRect(hwnd, &r)) return;
        HBRUSH brush = static_cast<HBRUSH>(GetStockObject(DC_BRUSH));
        const COLORREF paper = contrast ? GetSysColor(COLOR_WINDOW)
                                        : (dark ? RGB(29,26,35) : RGB(255,255,255));
        const COLORREF old = SetDCBrushColor(dc, paper);
        FillRect(dc, &r, brush);
        if (!IsZoomed(hwnd)) {
            // In the extended glass margin black is transparent. Leave the
            // system stroke unobstructed: painting its color a second time
            // with a zero-alpha GDI brush adds the RGB values and clips white.
            if (extended && systemStroke) {
                FrameRect(dc, &r, static_cast<HBRUSH>(GetStockObject(BLACK_BRUSH)));
                SetDCBrushColor(dc, old);
                return;
            }
            SetDCBrushColor(dc, outline());
            if (regionSet) {
                HRGN ring = CreateRectRgn(0,0,0,0);
                if (ring && GetWindowRgn(hwnd, ring) != ERROR)
                    FrameRgn(dc, ring, brush, 1, 1);
                else
                    FrameRect(dc, &r, brush);
                if (ring) DeleteObject(ring);
            } else {
                FrameRect(dc, &r, brush);
            }
        }
        SetDCBrushColor(dc, old);
    }
};
