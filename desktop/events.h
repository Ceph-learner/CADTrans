#pragma once
#include <windows.h>
#include <wrl/client.h>
#ifdef __MINGW32__
#undef __uuidof // MinGW omits attributes. Clang can use the original SDK GUIDs.
#undef MIDL_INTERFACE
#define MIDL_INTERFACE(x) struct __declspec(uuid(x))
#endif
#include <WebView2.h>
#include <utility>

// MinGW provides ComPtr but not WRL::Callback. Deduce the exact Invoke
// signature from the SDK so a handler cannot accidentally use another ABI.
template<class Interface, class F, class... Args>
class Event final : public Interface {
    LONG count = 1;
    F function;
public:
    explicit Event(F&& f) : function(std::move(f)) {}
    HRESULT STDMETHODCALLTYPE QueryInterface(REFIID iid, void** out) override {
        if (!out) return E_POINTER;
        *out = nullptr;
        if (!IsEqualIID(iid, IID_IUnknown) && !IsEqualIID(iid, __uuidof(Interface)))
            return E_NOINTERFACE;
        *out = static_cast<Interface*>(this);
        AddRef();
        return S_OK;
    }
    ULONG STDMETHODCALLTYPE AddRef() override { return InterlockedIncrement(&count); }
    ULONG STDMETHODCALLTYPE Release() override {
        LONG remaining = InterlockedDecrement(&count);
        if (!remaining) delete this;
        return remaining;
    }
    HRESULT STDMETHODCALLTYPE Invoke(Args... args) override { return function(args...); }
};

template<class Interface, class F, class... Args>
Microsoft::WRL::ComPtr<Interface> wrap(HRESULT (STDMETHODCALLTYPE Interface::*)(Args...), F f) {
    Microsoft::WRL::ComPtr<Interface> p;
    p.Attach(new Event<Interface, F, Args...>(std::move(f)));
    return p;
}

template<class Interface, class F>
Microsoft::WRL::ComPtr<Interface> callback(F f) {
    return wrap(&Interface::Invoke, std::move(f));
}
