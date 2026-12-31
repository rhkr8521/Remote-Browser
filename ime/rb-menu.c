// Wine의 폴더 창(explorer.exe)에 붙어 파일의 오른쪽 클릭 메뉴에 "내 PC로 다운로드"를 넣는다. Wine은 메뉴에
// 항목을 더하는 Windows의 방법을 지원하지 않는다. 고른 파일을 C:\files\save에 복사하면 서버가 브라우저로 보낸다.
// rb-files.exe가 폴더 창에만 붙인다. 카카오톡에는 넣지 않는다.
#define COBJMACROS
#include <windows.h>
#include <shlobj.h>

#define ITEM 0x7a51
#define GET_BROWSER (WM_USER + 7) // CWM_GETISHELLBROWSER

static const wchar_t out[] = L"C:\\files\\save\\";
static HMENU menu;     // 우리 항목이 든, 지금 열린 메뉴
static wchar_t *files; // 그 메뉴를 열 때 골라 둔 파일

// 고른 파일의 경로를 널로 끊어 잇는다. 폴더는 뺀다.
static wchar_t *selected(HWND view) {
    HWND top = GetAncestor(view, GA_ROOT);
    IShellBrowser *b = NULL;
    for (HWND w = GetParent(view); w && !b; w = w == top ? NULL : GetParent(w)) b = (IShellBrowser *)SendMessageW(w, GET_BROWSER, 0, 0);
    IShellView *v = NULL;
    IDataObject *data = NULL;
    wchar_t *all = NULL;
    if (!b || FAILED(IShellBrowser_QueryActiveShellView(b, &v)) || !v) return NULL;
    if (SUCCEEDED(IShellView_GetItemObject(v, SVGIO_SELECTION, &IID_IDataObject, (void **)&data)) && data) {
        FORMATETC f = {CF_HDROP, NULL, DVASPECT_CONTENT, -1, TYMED_HGLOBAL};
        STGMEDIUM m;
        if (SUCCEEDED(IDataObject_GetData(data, &f, &m))) {
            HDROP drop = m.hGlobal;
            UINT n = DragQueryFileW(drop, ~0u, NULL, 0), size = 1, at = 0;
            for (UINT i = 0; i < n; i++) size += DragQueryFileW(drop, i, NULL, 0) + 1;
            all = HeapAlloc(GetProcessHeap(), HEAP_ZERO_MEMORY, size * sizeof *all);
            for (UINT i = 0; all && i < n; i++) {
                UINT len = DragQueryFileW(drop, i, all + at, size - at);
                DWORD a = GetFileAttributesW(all + at);
                if (len && a != INVALID_FILE_ATTRIBUTES && !(a & FILE_ATTRIBUTE_DIRECTORY)) at += len + 1;
                else all[at] = 0;
            }
            ReleaseStgMedium(&m);
            if (all && !at) {
                HeapFree(GetProcessHeap(), 0, all);
                all = NULL;
            }
        }
        IDataObject_Release(data);
    }
    IShellView_Release(v);
    return all;
}

// 서버는 다 복사한 파일만 보내야 하므로 .part로 만든 뒤 이름을 바꾼다. 큰 파일도 창이 멈추지 않게 따로 돈다.
static DWORD WINAPI copy(void *all) {
    static LONG count;
    for (wchar_t *p = all; *p; p += lstrlenW(p) + 1) {
        wchar_t part[MAX_PATH], name[MAX_PATH * 2];
        const wchar_t *base = wcsrchr(p, '\\'), *dot;
        base = base ? base + 1 : p;
        if (lstrlenW(base) >= MAX_PATH) continue;
        dot = wcsrchr(base, '.');
        if (!dot || dot == base) dot = base + lstrlenW(base);
        wsprintfW(part, L"%s%lu-%ld.part", out, GetCurrentProcessId(), InterlockedIncrement(&count));
        if (!CopyFileW(p, part, TRUE)) {
            DeleteFileW(part);
            continue;
        }
        BOOL ok = FALSE;
        for (int i = 1; i < 1000 && !ok; i++) {
            lstrcpyW(name, out);
            lstrcpynW(name + lstrlenW(name), base, dot - base + 1);
            if (i > 1) wsprintfW(name + lstrlenW(name), L" (%d)", i - 1);
            lstrcatW(name, dot);
            ok = MoveFileW(part, name);
            if (!ok && GetLastError() != ERROR_ALREADY_EXISTS && GetLastError() != ERROR_FILE_EXISTS) break;
        }
        if (!ok) DeleteFileW(part);
    }
    HeapFree(GetProcessHeap(), 0, all);
    return 0;
}

static BOOL is_view(HWND w) {
    wchar_t c[32];
    return GetClassNameW(w, c, 32) && !lstrcmpW(c, L"SHELLDLL_DefView");
}

__declspec(dllexport) LRESULT CALLBACK on_call(int code, WPARAM a, LPARAM b) {
    CWPSTRUCT *m = (CWPSTRUCT *)b;
    if (code == HC_ACTION && m->message == WM_INITMENUPOPUP && is_view(m->hwnd) && GetMenuState((HMENU)m->wParam, ITEM, MF_BYCOMMAND) == (UINT)-1) {
        if (files) HeapFree(GetProcessHeap(), 0, files);
        menu = NULL;
        files = selected(m->hwnd);
        if (files) {
            BOOL ko = PRIMARYLANGID(GetUserDefaultUILanguage()) == LANG_KOREAN;
            menu = (HMENU)m->wParam;
            InsertMenuW(menu, 0, MF_BYPOSITION | MF_STRING, ITEM, ko ? L"내 PC로 다운로드" : L"Download to my device");
            InsertMenuW(menu, 1, MF_BYPOSITION | MF_SEPARATOR, 0, NULL);
        }
    }
    return CallNextHookEx(NULL, code, a, b);
}

// 메뉴에서 우리 항목을 고르는 순간을 잡는다. 폴더 창은 모르는 항목 번호를 무시한다.
__declspec(dllexport) LRESULT CALLBACK on_menu(int code, WPARAM a, LPARAM b) {
    MSG *m = (MSG *)b;
    if (code == MSGF_MENU && files && menu && IsMenu(menu)) {
        BOOL pick = m->message == WM_KEYDOWN && m->wParam == VK_RETURN && GetMenuState(menu, ITEM, MF_BYCOMMAND) & MF_HILITE;
        if (m->message == WM_LBUTTONUP || m->message == WM_RBUTTONUP) pick = MenuItemFromPoint(NULL, menu, m->pt) == 0;
        if (pick) {
            HANDLE t = CreateThread(NULL, 0, copy, files, 0, NULL); // 목록은 copy가 지운다
            if (t) CloseHandle(t), files = NULL;
        }
    }
    return CallNextHookEx(NULL, code, a, b);
}

BOOL WINAPI DllMain(HINSTANCE h, DWORD why, void *x) {
    (void)h, (void)why, (void)x;
    return TRUE;
}
