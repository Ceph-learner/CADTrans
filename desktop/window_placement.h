#pragma once

#include <algorithm>
#include <windows.h>

// Work areas and HWND positions are physical screen coordinates (possibly
// negative). Sizes requested by the WebView are in logical CSS pixels.
namespace desktopPlacement {
constexpr UINT Recheck = WM_APP + 65;

// One physical pixel belongs to the compositor (or the fallback GDI outline).
// The resize target extends into the page without leaving a visible gutter.
constexpr LONG stroke = 1;
inline LONG inset(HWND window) { return IsZoomed(window) ? 0 : stroke; }

inline bool viewport(HWND window, RECT& r) {
    if (!GetClientRect(window, &r)) return false;
    const LONG edge = inset(window);
    InflateRect(&r, -edge, -edge);
    return r.right > r.left && r.bottom > r.top;
}

inline bool workArea(HMONITOR monitor, RECT& work) {
    MONITORINFO info{sizeof info};
    if (!monitor || !GetMonitorInfoW(monitor, &info)) return false;
    work = info.rcWork;
    return work.left < work.right && work.top < work.bottom;
}

inline POINT minimum(const RECT& area, LONG w, LONG h) {
    return {std::min(w, area.right-area.left), std::min(h, area.bottom-area.top)};
}

inline RECT fit(const RECT& area, POINT corner, LONG width, LONG height) {
    const POINT size = minimum(area, std::max(1L,width), std::max(1L,height));
    const LONG x = std::clamp(corner.x, area.left, area.right-size.x);
    const LONG y = std::clamp(corner.y, area.top, area.bottom-size.y);
    return {x, y, x+size.x, y+size.y};
}

inline RECT initial(const RECT& area, UINT dpi) {
    const LONG gap = MulDiv(20,dpi,96);
    const LONG width = std::min<LONG>(area.right-area.left,
        std::clamp<LONG>(area.right-area.left-gap, MulDiv(780,dpi,96), MulDiv(1240,dpi,96)));
    const LONG height = std::min<LONG>(area.bottom-area.top,
        std::clamp<LONG>(area.bottom-area.top-gap, MulDiv(510,dpi,96), MulDiv(836,dpi,96)));
    const POINT p{area.left+(area.right-area.left-width)/2,area.top+(area.bottom-area.top-height)/2};
    return fit(area,p,width,height);
}

inline POINT grabbedCorner(POINT drop, int grabX, int grabY, UINT dpi) {
    // Convert the title grab offset on the destination, not the main display.
    return {drop.x-MulDiv(grabX,dpi,96), drop.y-MulDiv(grabY,dpi,96)};
}

inline RECT panel(const RECT& area, POINT content, int width, int height, UINT dpi) {
    const LONG edge = stroke;
    return fit(area,{content.x-edge,content.y-edge},
               MulDiv(width,dpi,96)+2*edge, MulDiv(height,dpi,96)+2*edge);
}

inline void place(HWND window, const RECT& r) {
    SetWindowPos(window,nullptr,r.left,r.top,r.right-r.left,r.bottom-r.top,
                 SWP_NOZORDER | SWP_NOACTIVATE | SWP_NOOWNERZORDER);
}

inline RECT titleBand(const RECT& box, UINT dpi) {
    return {box.left,box.top,box.right,std::min<LONG>(box.bottom,box.top+MulDiv(42,dpi,96))};
}

inline bool usableTitle(const RECT& box, const RECT& area, UINT dpi) {
    RECT title=titleBand(box,dpi), visible{};
    if (!IntersectRect(&visible,&title,&area)) return false;
    // A few pixels, or only the controls on the far right, are not a
    // draggable title. Leave room for the controls plus a grab area.
    return visible.right-visible.left >= std::min<LONG>(box.right-box.left,MulDiv(236,dpi,96)) &&
           visible.bottom-visible.top >= std::min<LONG>(title.bottom-title.top,MulDiv(28,dpi,96));
}

inline bool inWorkArea(LONG x, LONG y) {
    POINT p{x,y};
    RECT area{};
    return workArea(MonitorFromPoint(p,MONITOR_DEFAULTTONULL),area) && PtInRect(&area,p);
}

inline void recover(HWND window, UINT dpi, bool layoutChanged = false) {
    if (!window || IsIconic(window) || IsZoomed(window)) return;
    RECT r{}, area{};
    if (!GetWindowRect(window,&r) || r.right <= r.left || r.bottom <= r.top) return;
    RECT title=titleBand(r,dpi);
    if (workArea(MonitorFromRect(&title,MONITOR_DEFAULTTONULL),area) && usableTitle(r,area,dpi)) {
        // Respect intentional placement across valid monitors. After display
        // removal or taskbar changes also check the bottom actions and edges.
        if (!layoutChanged || (inWorkArea(r.left,r.top) && inWorkArea(r.right-1,r.top) &&
                inWorkArea(r.left,r.bottom-1) && inWorkArea(r.right-1,r.bottom-1))) return;
    }
    if (!workArea(MonitorFromWindow(window,MONITOR_DEFAULTTONEAREST),area)) return;
    RECT fixed = fit(area,{r.left,r.top},r.right-r.left,r.bottom-r.top);
    if (!EqualRect(&fixed,&r)) place(window,fixed);
}
} // namespace desktopPlacement
