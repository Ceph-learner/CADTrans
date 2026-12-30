#pragma once
#include <windows.h>
#include <shellapi.h>
#include <shobjidl.h>
#include <shlobj.h>
#include <versionhelpers.h>
#include <wrl/client.h>
#include <map>
#include <string>
#include <thread>
#include <utility>

// Recycle only one *directory*. No per-file fallback, no wildcard shell
// operation and no alternative delete API. The Go layer owns the task,
// digest and publication checks. The sink verifies the filesystem again
// at the last point before the shell starts work.
namespace cadtrans_recycle {
using Microsoft::WRL::ComPtr;
enum Result { ok, unavailable, changed, busy, failed, uncertain };

// FOFX_RECYCLEONDELETE is defined only from Windows 8. A policy forcing
// immediate deletion must veto both the preview and the shell callback.
inline bool recycleAllowed() {
    return IsWindows8OrGreater() && SHRestricted(REST_BITBUCKNUKEONDELETE) == 0;
}

constexpr DWORD unsafeAttrs = FILE_ATTRIBUTE_REPARSE_POINT | FILE_ATTRIBUTE_SYSTEM |
                              FILE_ATTRIBUTE_DEVICE | FILE_ATTRIBUTE_OFFLINE |
                              FILE_ATTRIBUTE_READONLY | FILE_ATTRIBUTE_HIDDEN;

struct Handle {
    HANDLE h = INVALID_HANDLE_VALUE;
    ~Handle() { if (h != INVALID_HANDLE_VALUE) CloseHandle(h); }
    Handle() = default;
    Handle(const Handle&) = delete;
    Handle& operator=(const Handle&) = delete;
};

inline bool equal(const std::wstring& a, const wchar_t* b) {
    return b && CompareStringOrdinal(a.c_str(), -1, b, -1, TRUE) == CSTR_EQUAL;
}

inline bool sameObject(const BY_HANDLE_FILE_INFORMATION& a, const BY_HANDLE_FILE_INFORMATION& b) {
    return a.dwVolumeSerialNumber == b.dwVolumeSerialNumber &&
           a.nFileIndexHigh == b.nFileIndexHigh && a.nFileIndexLow == b.nFileIndexLow;
}

inline bool regularName(const std::wstring& s) {
    if (s.empty() || s.size() > 255 || s.back() == L'.' || s.back() == L' ' ||
        s.find_first_of(L"\\/:*?\"<>|") != std::wstring::npos) return false;
    for (wchar_t c : s) if (c < 32) return false;
    return true;
}

// Only direct drive paths. Check each ancestor as well as the final handle
// so junctions, DOS aliases, mounted volumes and network redirects fail closed.
inline Result folder(const std::wstring& path, Handle& dir, BY_HANDLE_FILE_INFORMATION& info) {
    if (path.size() <= 3 || path.size() + 3 > MAX_PATH || path[1] != L':' || path[2] != L'\\' ||
        !((path[0] >= L'A' && path[0] <= L'Z') || (path[0] >= L'a' && path[0] <= L'z')))
        return unavailable;
    if (!recycleAllowed() || GetDriveTypeW(path.substr(0,3).c_str()) != DRIVE_FIXED) return unavailable;
    for (size_t i = 3;;) {
        size_t end = path.find(L'\\', i);
        if (!regularName(path.substr(i, end-i))) return unavailable;
        DWORD attr = GetFileAttributesW(path.substr(0,end).c_str());
        if (attr == INVALID_FILE_ATTRIBUTES || !(attr & FILE_ATTRIBUTE_DIRECTORY) ||
            (attr & (FILE_ATTRIBUTE_REPARSE_POINT | FILE_ATTRIBUTE_OFFLINE))) return unavailable;
        if (end == std::wstring::npos) break;
        i = end+1;
    }
    dir.h = CreateFileW(path.c_str(), FILE_READ_ATTRIBUTES | FILE_LIST_DIRECTORY | DELETE,
                        FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
                        nullptr, OPEN_EXISTING, FILE_FLAG_BACKUP_SEMANTICS | FILE_FLAG_OPEN_REPARSE_POINT, nullptr);
    if (dir.h == INVALID_HANDLE_VALUE) return busy;
    wchar_t actual[MAX_PATH+4];
    DWORD n = GetFinalPathNameByHandleW(dir.h,actual,ARRAYSIZE(actual),FILE_NAME_NORMALIZED | VOLUME_NAME_DOS);
    if (!n || n >= ARRAYSIZE(actual) || !equal(L"\\\\?\\" + path,actual) ||
        !GetFileInformationByHandle(dir.h,&info) || !(info.dwFileAttributes & FILE_ATTRIBUTE_DIRECTORY) ||
        (info.dwFileAttributes & unsafeAttrs) ||
        !(info.nFileIndexLow || info.nFileIndexHigh)) return unavailable;
    return ok;
}

struct FileStamp {
    BY_HANDLE_FILE_INFORMATION id{};
    LONGLONG change = 0;
};
using Inventory = std::map<std::wstring,FileStamp>;
inline bool parse(const wchar_t* list, UINT length, Inventory& allowed) {
    if (!list || !length || list[length-1] != 0) return false;
    const wchar_t* end = list+length-1;
    while (list < end) {
        const wchar_t* nul = wmemchr(list,0,end-list);
        if (!nul) return false;
        std::wstring name(list,nul);
        if (!regularName(name) || !allowed.try_emplace(name).second) return false;
        list = nul+1;
    }
    return true;
}

struct Search {
    HANDLE h;
    ~Search() { if (h != INVALID_HANDLE_VALUE) FindClose(h); }
};

inline Result contents(const std::wstring& path, Inventory& allowed, bool recheck) {
    WIN32_FIND_DATAW data{};
    Search entries{FindFirstFileW((path+L"\\*").c_str(),&data)};
    if (entries.h == INVALID_HANDLE_VALUE) return changed;
    size_t matched = 0;
    do {
        const wchar_t* name = data.cFileName;
        if (!wcscmp(name,L".") || !wcscmp(name,L"..")) continue;
        const auto it = allowed.find(name);
        constexpr DWORD unsafe = FILE_ATTRIBUTE_DIRECTORY | unsafeAttrs;
        if (it == allowed.end() || (data.dwFileAttributes & unsafe)) return changed;
        const auto file = path + L"\\" + name;
        if (file.size() >= MAX_PATH) return unavailable;
        // Exclusive open tests readers as well as writers. Close it before
        // the shell rename: even a delete-sharing child can block a parent move.
        Handle held;
        held.h = CreateFileW(file.c_str(),GENERIC_READ | DELETE,0,nullptr,OPEN_EXISTING,
                             FILE_FLAG_OPEN_REPARSE_POINT,nullptr);
        if (held.h == INVALID_HANDLE_VALUE) return busy;
        BY_HANDLE_FILE_INFORMATION now{};
        if (GetFileType(held.h) != FILE_TYPE_DISK || !GetFileInformationByHandle(held.h,&now) ||
            now.nNumberOfLinks != 1 || (now.dwFileAttributes & unsafe) ||
            !(now.nFileIndexLow || now.nFileIndexHigh)) return changed;
        // Metadata change time also catches a same-size rewrite whose
        // last-write time was subsequently restored.
        FILE_BASIC_INFO basic{};
        if (!GetFileInformationByHandleEx(held.h,FileBasicInfo,&basic,sizeof(basic))) return unavailable;
        auto& first = it->second.id;
        if (recheck && (!sameObject(first,now) || it->second.change != basic.ChangeTime.QuadPart ||
                        first.dwFileAttributes != now.dwFileAttributes || first.nFileSizeLow != now.nFileSizeLow ||
                        first.nFileSizeHigh != now.nFileSizeHigh ||
                        CompareFileTime(&first.ftLastWriteTime,&now.ftLastWriteTime))) return changed;
        if (recheck) {
            allowed.erase(it);
        } else {
            if (first.nNumberOfLinks != 0) return changed;
            first = now;
            it->second.change = basic.ChangeTime.QuadPart;
            ++matched;
        }
    } while (FindNextFileW(entries.h,&data));
    if (GetLastError() != ERROR_NO_MORE_FILES) return changed;
    return (recheck ? allowed.empty() : matched == allowed.size()) ? ok : changed;
}

class Sink final : public IFileOperationProgressSink {
    LONG refs = 1;
    const std::wstring path;
    const BY_HANDLE_FILE_INFORMATION original;
    Inventory allowed;
    bool requested = false, approved = false;
public:
    Result outcome = failed;
    Sink(const std::wstring& p, const BY_HANDLE_FILE_INFORMATION& id, Inventory&& files)
        : path(p), original(id), allowed(std::move(files)) {}

    HRESULT STDMETHODCALLTYPE QueryInterface(REFIID iid, void** out) override {
        if (!out) return E_POINTER;
        *out = nullptr;
        if (iid != IID_IUnknown && iid != IID_IFileOperationProgressSink) return E_NOINTERFACE;
        *out = static_cast<IFileOperationProgressSink*>(this);
        AddRef();
        return S_OK;
    }
    ULONG STDMETHODCALLTYPE AddRef() override { return InterlockedIncrement(&refs); }
    ULONG STDMETHODCALLTYPE Release() override {
        auto n = InterlockedDecrement(&refs);
        if (!n) delete this;
        return n;
    }

    HRESULT STDMETHODCALLTYPE PreDeleteItem(DWORD flags, IShellItem* item) override {
        if (requested) {
            approved = false;
            if (outcome == ok) outcome = uncertain;
            return E_ABORT;
        }
        requested = true;
        if (!item || !(flags & TSF_DELETE_RECYCLE_IF_POSSIBLE)) {
            outcome = unavailable;
            return E_ABORT;
        }
        try {
            LPWSTR actual = nullptr;
            HRESULT hr = item->GetDisplayName(SIGDN_FILESYSPATH,&actual);
            bool same = SUCCEEDED(hr) && equal(path,actual);
            CoTaskMemFree(actual);
            if (!same) { outcome = changed; return E_ABORT; }
            Handle dir;
            BY_HANDLE_FILE_INFORMATION current{};
            Result check = folder(path,dir,current);
            if (check == ok && !sameObject(original,current)) check = changed;
            if (check == ok) check = contents(path,allowed,true);
            // Catch directory changes during enumeration, including an insertion
            // just behind the directory cursor.
            if (check == ok && (!GetFileInformationByHandle(dir.h,&current) ||
                CompareFileTime(&current.ftLastWriteTime,&original.ftLastWriteTime))) check = changed;
            if (check != ok) { outcome = check; return E_ABORT; }
            approved = true;
            return S_OK;
        } catch (...) { return E_ABORT; }
    }
    HRESULT STDMETHODCALLTYPE PostDeleteItem(DWORD, IShellItem*, HRESULT result, IShellItem* recycled) override {
        if (!approved) {
            if (outcome == ok) outcome = uncertain;
            return E_ABORT;
        }
        approved = false;
        // A successful HRESULT alone is not a receipt. Require the shell's
        // non-null item representing this directory in the Recycle Bin.
        if (SUCCEEDED(result) && recycled) outcome = ok;
        else outcome = FAILED(result) ? failed : uncertain;
        return outcome == ok ? S_OK : E_ABORT;
    }
    HRESULT STDMETHODCALLTYPE StartOperations() override { return S_OK; }
    HRESULT STDMETHODCALLTYPE FinishOperations(HRESULT) override { return S_OK; }
    HRESULT STDMETHODCALLTYPE UpdateProgress(UINT,UINT) override { return S_OK; }
    HRESULT STDMETHODCALLTYPE ResetTimer() override { return S_OK; }
    HRESULT STDMETHODCALLTYPE PauseTimer() override { return S_OK; }
    HRESULT STDMETHODCALLTYPE ResumeTimer() override { return S_OK; }
    HRESULT STDMETHODCALLTYPE PreRenameItem(DWORD,IShellItem*,LPCWSTR) override { return E_ABORT; }
    HRESULT STDMETHODCALLTYPE PostRenameItem(DWORD,IShellItem*,LPCWSTR,HRESULT,IShellItem*) override { return E_ABORT; }
    HRESULT STDMETHODCALLTYPE PreMoveItem(DWORD,IShellItem*,IShellItem*,LPCWSTR) override { return E_ABORT; }
    HRESULT STDMETHODCALLTYPE PostMoveItem(DWORD,IShellItem*,IShellItem*,LPCWSTR,HRESULT,IShellItem*) override { return E_ABORT; }
    HRESULT STDMETHODCALLTYPE PreCopyItem(DWORD,IShellItem*,IShellItem*,LPCWSTR) override { return E_ABORT; }
    HRESULT STDMETHODCALLTYPE PostCopyItem(DWORD,IShellItem*,IShellItem*,LPCWSTR,HRESULT,IShellItem*) override { return E_ABORT; }
    HRESULT STDMETHODCALLTYPE PreNewItem(DWORD,IShellItem*,LPCWSTR) override { return E_ABORT; }
    HRESULT STDMETHODCALLTYPE PostNewItem(DWORD,IShellItem*,LPCWSTR,LPCWSTR,DWORD,HRESULT,IShellItem*) override { return E_ABORT; }
};

inline Result run(const std::wstring& path, const wchar_t* names, UINT length) {
    Handle dir;
    BY_HANDLE_FILE_INFORMATION id{};
    Result state = folder(path,dir,id);
    if (state != ok || (!names && !length)) return state;
    Inventory files;
    if (!parse(names,length,files)) return changed;
    state = contents(path,files,false);
    if (state != ok) return state;
    ComPtr<IFileOperation> operation;
    ComPtr<IShellItem> target;
    if (FAILED(CoCreateInstance(CLSID_FileOperation,nullptr,CLSCTX_INPROC_SERVER,IID_IFileOperation,
            reinterpret_cast<void**>(operation.GetAddressOf()))) ||
        FAILED(SHCreateItemFromParsingName(path.c_str(),nullptr,IID_IShellItem,
            reinterpret_cast<void**>(target.GetAddressOf())))) return unavailable;
    constexpr DWORD options = FOF_ALLOWUNDO | FOFX_RECYCLEONDELETE | FOF_NO_UI | FOFX_EARLYFAILURE |
                              FOF_NO_CONNECTED_ELEMENTS | FOF_NORECURSEREPARSE | FOF_NORECURSION;
    if (FAILED(operation->SetOperationFlags(options))) return unavailable;
    ComPtr<Sink> sink;
    sink.Attach(new Sink(path,id,std::move(files)));
    DWORD cookie = 0;
    if (FAILED(operation->Advise(sink.Get(),&cookie))) return unavailable;
    HRESULT hr = operation->DeleteItem(target.Get(),nullptr);
    BOOL aborted = TRUE;
    if (SUCCEEDED(hr)) {
        hr = operation->PerformOperations();
        if (FAILED(operation->GetAnyOperationsAborted(&aborted))) aborted = TRUE;
    }
    operation->Unadvise(cookie);
    if (sink->outcome != ok) return sink->outcome;
    if (FAILED(hr) || aborted || GetFileAttributesW(path.c_str()) != INVALID_FILE_ATTRIBUTES) return uncertain;
    DWORD err = GetLastError();
    return err == ERROR_FILE_NOT_FOUND || err == ERROR_PATH_NOT_FOUND ? ok : uncertain;
}
} // namespace cadtrans_recycle

// A Go HTTP worker may already belong to a different COM apartment. Give
// the shell its own STA and join it before returning any Go-owned buffer.
// A failed startup cannot queue an operation. Never retry a deletion.
extern "C" __declspec(dllexport) int WINAPI RecycleCADTransFolder(
    LPCWSTR path, LPCWSTR names, UINT length) {
    using namespace cadtrans_recycle;
    if (!path || (!names && length)) return unavailable;
    try {
        if (!names) return run(path,nullptr,0);
        Result result = unavailable;
        std::thread worker([&] {
            if (FAILED(CoInitializeEx(nullptr,COINIT_APARTMENTTHREADED | COINIT_DISABLE_OLE1DDE))) return;
            result = failed;
            try { result = run(path,names,length); } catch (...) {}
            CoUninitialize();
        });
        worker.join();
        return result;
    } catch (...) { return unavailable; }
}
