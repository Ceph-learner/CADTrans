// Win32 regression checks for the recycle gate. This test never invokes
// IFileOperation. Set TEMP to a private scratch location for the fixtures.
#include <windows.h>
#include <shlobj.h>
#include <versionhelpers.h>

static bool denyRecycle, noCOM, oldWindows;
static DWORD policy(RESTRICTIONS rule) {
    return rule == REST_BITBUCKNUKEONDELETE && denyRecycle;
}
static HRESULT initialize(LPVOID pv, DWORD mode) {
    if (noCOM) return E_FAIL;
    return CoInitializeEx(pv,mode);
}
#define SHRestricted policy
#define IsWindows8OrGreater() (!oldWindows)
#define CoInitializeEx initialize
#include "../desktop/recycle.h"
#undef CoInitializeEx
#undef IsWindows8OrGreater
#undef SHRestricted
#include <cstdio>
#include <cstdlib>

using namespace cadtrans_recycle;

static void check(bool pass, const char* what) {
    if (!pass) {
        std::fprintf(stderr,"FAIL: %s (last Win32 error %lu)\n",what,GetLastError());
        std::exit(1);
    }
}

static void writeSample(const std::wstring& path, DWORD mode) {
    Handle file;
    file.h = CreateFileW(path.c_str(),FILE_APPEND_DATA,0,nullptr,mode,FILE_ATTRIBUTE_NORMAL,nullptr);
    DWORD bytes = 0;
    check(file.h != INVALID_HANDLE_VALUE && WriteFile(file.h,"mock",4,&bytes,nullptr) && bytes == 4,
          "write sample");
}

static ComPtr<IShellItem> shellItem(const std::wstring& path) {
    ComPtr<IShellItem> item;
    check(SUCCEEDED(SHCreateItemFromParsingName(path.c_str(),nullptr,IID_IShellItem,
          reinterpret_cast<void**>(item.GetAddressOf()))), "resolve fixture path");
    return item;
}

static ComPtr<Sink> pending(const std::wstring& path, bool olderChangeTime = false) {
    Handle dir;
    BY_HANDLE_FILE_INFORMATION id{};
    Inventory files;
    constexpr wchar_t names[] = L"sample.txt\0";
    check(folder(path,dir,id) == ok && parse(names,ARRAYSIZE(names),files) &&
          contents(path,files,false) == ok, "prepare single-file inventory");
    // A real equal-size rewrite can land in the same timestamp tick.
    // Supply a deterministic earlier snapshot to test the comparison.
    if (olderChangeTime) --files.begin()->second.change;
    ComPtr<Sink> sink;
    sink.Attach(new Sink(path,id,std::move(files)));
    return sink;
}

static void exercise(const std::wstring& path) {
    auto valid = [](const wchar_t* names, UINT size) {
        Inventory files;
        return parse(names,size,files);
    };
    check(valid(L"",1) && !valid(nullptr,0) && !valid(L"x",2) && !valid(L"x\0x\0",5) &&
          !valid(L"..\0",4) && !valid(L"a:b\0",5) && !valid(L"a/b\0",5), "bounded inventory");
    const auto name = path + L"\\sample.txt";
    writeSample(name,CREATE_NEW);
    // The fixture is always non-empty. These calls use only the probe,
    // invalid inventory or injected failure, never a valid delete request.
    check(RecycleCADTransFolder(path.c_str(),nullptr,0) == ok, "read-only probe");
    oldWindows = true;
    check(RecycleCADTransFolder(path.c_str(),nullptr,0) == unavailable, "unsupported Windows");
    oldWindows = false;
    denyRecycle = true;
    check(RecycleCADTransFolder(path.c_str(),nullptr,0) == unavailable, "recycling disabled");
    denyRecycle = false;
    noCOM = true;
    check(RecycleCADTransFolder(path.c_str(),L"",1) == unavailable, "COM failure");
    noCOM = false;
    for (DWORD attr : {FILE_ATTRIBUTE_READONLY, FILE_ATTRIBUTE_SYSTEM, FILE_ATTRIBUTE_HIDDEN}) {
        const DWORD oldDir = GetFileAttributesW(path.c_str());
        check(SetFileAttributesW(path.c_str(),oldDir | attr) &&
              RecycleCADTransFolder(path.c_str(),nullptr,0) == unavailable &&
              SetFileAttributesW(path.c_str(),oldDir), "protected directory");
        auto sink = pending(path);
        const DWORD oldFile = GetFileAttributesW(name.c_str());
        check(SetFileAttributesW(name.c_str(),oldFile | attr) &&
              FAILED(sink->PreDeleteItem(TSF_DELETE_RECYCLE_IF_POSSIBLE,shellItem(path).Get())) &&
              sink->outcome == changed && SetFileAttributesW(name.c_str(),oldFile), "protected file");
    }
    auto item = shellItem(path);
    constexpr DWORD recycle = TSF_DELETE_RECYCLE_IF_POSSIBLE;
    {
        auto sink = pending(path);
        denyRecycle = true;
        check(FAILED(sink->PreDeleteItem(recycle,item.Get())) && sink->outcome == unavailable,
              "policy changed after validation");
        denyRecycle = false;
    }
    {
        auto sink = pending(path);
        check(FAILED(sink->PreDeleteItem(0,item.Get())) &&
              FAILED(sink->PreDeleteItem(recycle,item.Get())), "block permanent delete and retry");
    }
    {
        auto sink = pending(path);
        check(FAILED(sink->PreDeleteItem(recycle,shellItem(name).Get())) &&
              sink->outcome == changed, "reject other target");
    }
    {
        auto sink = pending(path);
        check(SUCCEEDED(sink->PreDeleteItem(recycle,item.Get())), "valid folder reached preflight");
        check(FAILED(sink->PostDeleteItem(recycle,item.Get(),S_OK,nullptr)) &&
              sink->outcome == uncertain, "success without recycle receipt");
    }
    {
        auto sink = pending(path);
        check(SUCCEEDED(sink->PreDeleteItem(recycle,item.Get())) &&
              FAILED(sink->PostDeleteItem(recycle,item.Get(),E_FAIL,item.Get())) &&
              sink->outcome != ok, "failed shell operation");
    }
    {
        auto sink = pending(path);
        Handle reader;
        reader.h = CreateFileW(name.c_str(),GENERIC_READ,FILE_SHARE_READ | FILE_SHARE_WRITE |
                              FILE_SHARE_DELETE,nullptr,OPEN_EXISTING,0,nullptr);
        check(reader.h != INVALID_HANDLE_VALUE && FAILED(sink->PreDeleteItem(recycle,item.Get())) &&
              sink->outcome == busy, "reader appeared after validation");
    }
    {
        auto sink = pending(path,true);
        check(FAILED(sink->PreDeleteItem(recycle,item.Get())) && sink->outcome == changed,
              "change time mismatch with equal size and last-write time");
    }
    {
        auto sink = pending(path);
        writeSample(name,OPEN_EXISTING);
        check(FAILED(sink->PreDeleteItem(recycle,item.Get())) && sink->outcome == changed,
              "file changed before shell operation");
    }
    {
        auto sink = pending(path);
        writeSample(path + L"\\extra.txt",CREATE_NEW);
        check(FAILED(sink->PreDeleteItem(recycle,item.Get())) && sink->outcome == changed,
              "foreign file appeared before shell operation");
    }
    check(GetFileAttributesW(name.c_str()) != INVALID_FILE_ATTRIBUTES &&
          GetFileAttributesW((path+L"\\extra.txt").c_str()) != INVALID_FILE_ATTRIBUTES, "samples preserved");
}

int wmain() {
    check(SUCCEEDED(CoInitializeEx(nullptr,COINIT_APARTMENTTHREADED)), "STA");
    wchar_t temp[MAX_PATH]{}, suffix[40]{};
    GUID id{};
    DWORD n = GetTempPathW(ARRAYSIZE(temp),temp);
    check(n && n < ARRAYSIZE(temp) && SUCCEEDED(CoCreateGuid(&id)) &&
          StringFromGUID2(id,suffix,ARRAYSIZE(suffix)), "unique fixture");
    std::wstring path = std::wstring(temp) + L"CADTrans-check-recycle-" + suffix;
    check(CreateDirectoryW(path.c_str(),nullptr), "new directory");
    exercise(path);
    CoUninitialize();
    check(SUCCEEDED(CoInitializeEx(nullptr,COINIT_MULTITHREADED)), "MTA caller");
    check(RecycleCADTransFolder(path.c_str(),L"",1) == changed, "independent shell STA");
    CoUninitialize();
    std::printf("PASS: policy, attributes, STA, MTA, inventory, refusal, receipt (no shell deletes)\n");
    return 0;
}
