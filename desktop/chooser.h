#pragma once
#include <atomic>
#include <shobjidl.h>
#include <wrl/client.h>

// The controller belongs to the WebView STA. The synchronous picker has its
// own apartment on the calling HTTP thread. Only an HWND crosses threads.
namespace {
std::atomic<HWND> pickOwner{nullptr};

int pickLocalShellItems(HWND owner, UINT kind, wchar_t* out, UINT capacity) {
    using Microsoft::WRL::ComPtr;
    ComPtr<IFileOpenDialog> dialog;
    if (FAILED(CoCreateInstance(CLSID_FileOpenDialog, nullptr, CLSCTX_INPROC_SERVER,
                                 IID_IFileOpenDialog, reinterpret_cast<void**>(dialog.GetAddressOf())))) return -1;
    DWORD flags = 0;
    if (FAILED(dialog->GetOptions(&flags))) return -1;
    flags |= FOS_FORCEFILESYSTEM | FOS_PATHMUSTEXIST | FOS_NOCHANGEDIR | FOS_DONTADDTORECENT;
    if (kind == 2) {
        flags |= FOS_PICKFOLDERS;
        dialog->SetTitle(L"选择文件夹");
    } else {
        flags |= FOS_FILEMUSTEXIST | FOS_ALLOWMULTISELECT;
        const COMDLG_FILTERSPEC drawing[] = {{L"DWG 图纸", L"*.dwg"}};
        const COMDLG_FILTERSPEC glossary[] = {
            {L"对照表与术语手册", L"*.xlsx;*.xlsm;*.csv;*.tsv;*.txt;*.md;*.markdown"},
            {L"Markdown 术语", L"*.md;*.markdown"},
            {L"Excel 表格", L"*.xlsx;*.xlsm"},
            {L"所有文件", L"*.*"}
        };
        if (FAILED(kind == 1 ? dialog->SetFileTypes(ARRAYSIZE(glossary), glossary)
                             : dialog->SetFileTypes(ARRAYSIZE(drawing), drawing))) return -1;
        dialog->SetTitle(kind == 1 ? L"选择术语表" : L"选择 DWG 图纸");
    }
    if (FAILED(dialog->SetOptions(flags))) return -1;
    HRESULT hr = dialog->Show(owner);
    if (hr == HRESULT_FROM_WIN32(ERROR_CANCELLED)) return 0;
    if (FAILED(hr)) return -1;

    ComPtr<IShellItemArray> files;
    DWORD count = 0;
    if (FAILED(dialog->GetResults(&files)) || !files || FAILED(files->GetCount(&count))) return -1;
    UINT used = 0;
    for (DWORD i = 0; i < count; ++i) {
        ComPtr<IShellItem> item;
        LPWSTR path = nullptr;
        if (FAILED(files->GetItemAt(i, &item)) || !item ||
            FAILED(item->GetDisplayName(SIGDN_FILESYSPATH, &path)) || !path) return -1;
        const size_t chars = wcslen(path) + 1;
        if (chars > capacity - used) {
            CoTaskMemFree(path);
            return -2; // never return a partial selection
        }
        memcpy(out + used, path, chars * sizeof(wchar_t));
        CoTaskMemFree(path);
        used += static_cast<UINT>(chars);
    }
    return static_cast<int>(used);
}
} // namespace

extern "C" __declspec(dllexport) int WINAPI PickCADTransFiles(UINT kind, wchar_t* out, UINT capacity) {
    HWND owner = pickOwner.load();
    DWORD pid = 0;
    if (!owner || !out || kind > 2 || !GetWindowThreadProcessId(owner, &pid) ||
        pid != GetCurrentProcessId()) return -1;
    if (FAILED(CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED | COINIT_DISABLE_OLE1DDE))) return -1;
    auto dpi = SetThreadDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2);
    int result = pickLocalShellItems(owner, kind, out, capacity);
    if (dpi) SetThreadDpiAwarenessContext(dpi);
    CoUninitialize();
    return result;
}
