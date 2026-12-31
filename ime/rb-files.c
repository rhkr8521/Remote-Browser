// Wine으로 실행하는 앱(카카오톡)의 파일 도우미. 앱이 Windows의 파일 선택 창을 띄우면 그 창을 감추고
// 서버에 알린다. 서버는 사용자의 브라우저에서 파일을 받아 경로를 돌려주고, 도우미가 창에 대신 넣는다.
// 앱은 건드리지 않고 Wine의 창만 다룬다. 폴더를 고르는 창과 모르는 모양의 창은 그대로 둔다.
//   보냄  open<탭>여러 개면 1<탭>확장자들 | save<탭>이름 | cancel
//   받음  ok<탭>경로[<탭>경로...] | none(취소) | here(원래 창에서 고르기)
#include <windows.h>
#include <commctrl.h>

#define MAX_LINE (1 << 20)
#define ANSWER (WM_APP + 1)

enum { NAME_OLD = 1148, NAME_NEW = 1152, TYPES = 1136 }; // Wine 파일 선택 창의 부품 번호

static HWND dialog; // 서버의 답을 기다리는 창
static HWND done;   // 처리했거나 사용자에게 다시 보여 준 창

static void send_line(const wchar_t *s) {
    static char out[4096];
    DWORD n = WideCharToMultiByte(CP_UTF8, 0, s, -1, out, sizeof out - 1, NULL, NULL);
    if (!n) return;
    out[n - 1] = '\n';
    WriteFile(GetStdHandle(STD_OUTPUT_HANDLE), out, n, &n, NULL);
}

// 멈춘 앱을 끝없이 기다리지 않는다.
static LRESULT ask(HWND w, UINT m, WPARAM a, LPARAM b) {
    DWORD_PTR r = 0;
    SendMessageTimeoutW(w, m, a, b, SMTO_ABORTIFHUNG, 3000, &r);
    return r;
}

static HWND name_box(HWND d) {
    HWND w = GetDlgItem(d, NAME_OLD);
    if (!w) return FindWindowExW(d, NULL, L"idlg_container_pane", NULL) ? GetDlgItem(d, NAME_NEW) : NULL;
    HWND combo = FindWindowExW(w, NULL, L"ComboBox", NULL), edit = combo ? FindWindowExW(combo, NULL, L"Edit", NULL) : NULL;
    return edit;
}

static BOOL CALLBACK find_list(HWND w, LPARAM out) {
    wchar_t c[32];
    if (!GetClassNameW(w, c, 32) || lstrcmpW(c, L"SysListView32")) return TRUE;
    *(HWND *)out = w;
    return FALSE;
}

static HWND file_list(HWND d) {
    HWND list = NULL;
    EnumChildWindows(d, find_list, (LPARAM)&list);
    return list;
}

static BOOL CALLBACK find_dialog(HWND w, LPARAM out) {
    wchar_t c[16];
    if (w == done || !IsWindowVisible(w) || !GetClassNameW(w, c, 16) || lstrcmpW(c, L"#32770")) return TRUE;
    HWND types = GetDlgItem(w, TYPES);
    if (!types || !GetDlgItem(w, IDOK) || !name_box(w) || !file_list(w)) return TRUE;
    // 폴더를 고르는 창에는 파일 형식이 보이지 않는다.
    if (!(GetWindowLongW(types, GWL_STYLE) & WS_VISIBLE)) return TRUE;
    *(HWND *)out = w;
    return FALSE;
}

static BOOL has(const wchar_t *s, const wchar_t *what) {
    int n = lstrlenW(what);
    for (; *s; s++)
        if (CompareStringW(LOCALE_INVARIANT, NORM_IGNORECASE, s, min(n, lstrlenW(s)), what, n) == CSTR_EQUAL) return TRUE;
    return FALSE;
}

// 형식 이름에 "(*.png;*.jpg)"처럼 적혀 있으면 확장자만 뽑는다. 모르면 빈 값이라 모든 파일을 고를 수 있다.
static void extensions(const wchar_t *s, wchar_t *out, int size) {
    int n = 0;
    for (; *s; s++) {
        if (s[0] != '*' || s[1] != '.') continue;
        if (s[2] == '*') { n = 0; break; }
        if (n && n < size - 1) out[n++] = ',';
        for (s++; (*s == '.' || IsCharAlphaNumericW(*s)) && n < size - 1; s++) out[n++] = *s;
        if (!*s) break;
        s--;
    }
    out[n] = 0;
}

static void look(void) {
    static wchar_t text[1024], line[1100];
    if (dialog) {
        if (IsWindow(dialog)) {
            if (IsWindowVisible(dialog)) ShowWindowAsync(dialog, SW_HIDE); // 창을 만드는 중에 감추면 다시 나타난다
            return;
        }
        dialog = NULL; // 앱이 스스로 닫았다
        send_line(L"cancel");
    }
    if (done && !IsWindow(done)) done = NULL;
    HWND d = NULL;
    EnumWindows(find_dialog, (LPARAM)&d);
    if (!d) return;
    dialog = d;
    ShowWindowAsync(d, SW_HIDE);
    wchar_t ok[32] = L"";
    ask(GetDlgItem(d, IDOK), WM_GETTEXT, 32, (LPARAM)ok);
    text[0] = 0;
    ask(name_box(d), WM_GETTEXT, 1024, (LPARAM)text);
    if (text[0] || has(ok, L"저장") || has(ok, L"Save")) {
        const wchar_t *name = text;
        for (wchar_t *p = text; *p; p++) {
            if (*p == '\\' || *p == '/') name = p + 1;
            if (*p < ' ') *p = '_';
        }
        lstrcpyW(line, L"save\t");
        lstrcatW(line, name);
    } else {
        BOOL one = GetWindowLongW(file_list(d), GWL_STYLE) & LVS_SINGLESEL;
        lstrcpyW(line, one ? L"open\t0\t" : L"open\t1\t");
        ask(GetDlgItem(d, TYPES), WM_GETTEXT, 1024, (LPARAM)text);
        extensions(text, line + lstrlenW(line), 1000);
    }
    send_line(line);
}

static void press(HWND d, int id) { PostMessageW(d, WM_COMMAND, id, (LPARAM)GetDlgItem(d, id)); }

static BOOL gone(HWND d, int ms) {
    for (; IsWindow(d); ms -= 20) {
        if (ms <= 0) return FALSE;
        Sleep(20);
    }
    return TRUE;
}

// 주고받는 폴더의 리눅스 경로를 Windows 경로로 바꾼다. 길어지지 않으므로 그 자리에서 고친다.
static void to_windows(wchar_t *p) {
    static const wchar_t drive[] = L"C:\\files";
    static wchar_t root[512];
    int skip = GetEnvironmentVariableW(L"RB_FILES", root, 512), len = lstrlenW(drive);
    wchar_t *out = p;
    for (BOOL start = TRUE; *p; start = *p++ == '\t') {
        if (start && skip >= len && !wcsncmp(p, root, skip)) {
            CopyMemory(out, drive, len * sizeof *out);
            out += len;
            p += skip;
        }
        *out++ = *p == '/' ? '\\' : *p;
    }
    *out = 0;
}

// 여러 개를 고를 때는 한 폴더에 있는 이름만 받는다. 먼저 그 폴더로 옮긴 뒤 이름을 넣는다.
static BOOL fill(HWND d, wchar_t *paths) {
    HWND box = name_box(d);
    int count = 1, len = lstrlenW(paths);
    to_windows(paths);
    for (wchar_t *p = paths; *p; p++) count += *p == '\t';
    wchar_t *text = HeapAlloc(GetProcessHeap(), HEAP_ZERO_MEMORY, (len + 4 * count + 8) * sizeof *text), *end = text;
    if (!text) return FALSE;
    if (count == 1) {
        lstrcpyW(text, paths);
    } else {
        wchar_t *p = paths, *name = paths;
        for (; *p != '\t'; p++)
            if (*p == '\\') name = p;
        int dir = name - paths;
        CopyMemory(text, paths, dir * sizeof *text);
        ask(box, WM_SETTEXT, 0, (LPARAM)text);
        press(d, IDOK);
        // 형식에 맞지 않는 파일은 목록에 나오지 않으므로 오래 기다리지는 않는다.
        for (int i = 0; i < 60 && ask(file_list(d), LVM_GETITEMCOUNT, 0, 0) != count; i++) Sleep(25);
        for (p = paths; *p; p += *p == '\t') {
            wchar_t *from = p + dir + 1;
            while (*p && *p != '\t') p++;
            *end++ = '"';
            CopyMemory(end, from, (p - from) * sizeof *end);
            end += p - from;
            *end++ = '"';
            *end++ = ' ';
        }
        end[-1] = 0;
    }
    ask(box, WM_SETTEXT, 0, (LPARAM)text);
    HeapFree(GetProcessHeap(), 0, text);
    press(d, IDOK);
    return gone(d, 5000);
}

static void answer(char *line) {
    HWND d = dialog;
    if (!d || !IsWindow(d)) return; // 다음 look()이 알린다
    BOOL ok = TRUE;
    if (!strncmp(line, "ok\t", 3)) {
        int n = MultiByteToWideChar(CP_UTF8, 0, line + 3, -1, NULL, 0);
        wchar_t *w = HeapAlloc(GetProcessHeap(), 0, n * sizeof *w);
        ok = w && MultiByteToWideChar(CP_UTF8, 0, line + 3, -1, w, n) && fill(d, w);
        if (w) HeapFree(GetProcessHeap(), 0, w);
    } else if (!strcmp(line, "none")) {
        press(d, IDCANCEL);
        ok = gone(d, 5000);
    } else {
        ok = FALSE;
    }
    dialog = NULL;
    if (ok) return;
    done = d; // 넣지 못했으면 사용자가 직접 고를 수 있게 보여 준다
    ShowWindowAsync(d, SW_SHOW);
    SetForegroundWindow(d);
}

static DWORD WINAPI reader(void *thread) {
    HANDLE in = GetStdHandle(STD_INPUT_HANDLE);
    char *line = HeapAlloc(GetProcessHeap(), 0, MAX_LINE), buf[4096];
    int len = 0;
    DWORD n;
    while (line && ReadFile(in, buf, sizeof buf, &n, NULL) && n) {
        for (DWORD i = 0; i < n; i++) {
            if (buf[i] != '\n') {
                if (len < MAX_LINE - 1) line[len++] = buf[i];
                continue;
            }
            char *copy = HeapAlloc(GetProcessHeap(), HEAP_ZERO_MEMORY, len + 1);
            if (copy) CopyMemory(copy, line, len);
            if (!copy || !PostThreadMessageW((DWORD)(DWORD_PTR)thread, ANSWER, 0, (LPARAM)copy)) break;
            len = 0;
        }
    }
    PostThreadMessageW((DWORD)(DWORD_PTR)thread, WM_QUIT, 0, 0);
    return 0;
}

// Wine의 폴더 창이 뜨면 오른쪽 클릭 메뉴에 다운로드를 넣는 rb-menu.dll을 붙인다. 카카오톡 안에서 열린
// 파일 선택 창도 같은 부품을 쓰므로, 프로그램이 explorer.exe인지 확인한다.
static void attach(HWND w) {
    static HWND seen[32];
    static HMODULE dll;
    static int next;
    wchar_t c[32], path[MAX_PATH];
    DWORD pid, tid, n = MAX_PATH;
    if (!GetClassNameW(w, c, 32) || lstrcmpW(c, L"SHELLDLL_DefView")) return;
    for (int i = 0; i < 32; i++)
        if (seen[i] == w) return;
    tid = GetWindowThreadProcessId(w, &pid);
    HANDLE p = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, FALSE, pid);
    BOOL ok = p && QueryFullProcessImageNameW(p, 0, path, &n);
    if (p) CloseHandle(p);
    wchar_t *name = ok ? wcsrchr(path, '\\') : NULL;
    if (!name || lstrcmpiW(name + 1, L"explorer.exe")) return;
    if (!dll) dll = LoadLibraryW(L"rb-menu.dll");
    if (!dll) return;
    seen[next++ % 32] = w;
    SetWindowsHookExW(WH_CALLWNDPROC, (HOOKPROC)GetProcAddress(dll, "on_call"), dll, tid);
    SetWindowsHookExW(WH_MSGFILTER, (HOOKPROC)GetProcAddress(dll, "on_menu"), dll, tid);
}

static void CALLBACK shown(HWINEVENTHOOK h, DWORD e, HWND w, LONG object, LONG child, DWORD t, DWORD ms) {
    if (object == OBJID_WINDOW && w) attach(w);
    if (object == OBJID_WINDOW && w && !GetWindowLongPtrW(w, GWLP_ID)) look();
}

int main(void) {
    MSG m;
    PeekMessageW(&m, NULL, 0, 0, PM_NOREMOVE); // 메시지 줄을 만든다
    CreateThread(NULL, 0, reader, (void *)(DWORD_PTR)GetCurrentThreadId(), 0, NULL);
    SetWinEventHook(EVENT_OBJECT_SHOW, EVENT_OBJECT_SHOW, NULL, shown, 0, 0, WINEVENT_OUTOFCONTEXT | WINEVENT_SKIPOWNPROCESS);
    SetTimer(NULL, 0, 200, NULL); // 알림을 놓쳤거나 창이 스스로 닫혔는지 확인한다
    while (GetMessageW(&m, NULL, 0, 0) > 0) {
        if (m.message == WM_TIMER) look();
        else if (m.message == ANSWER) {
            answer((char *)m.lParam);
            HeapFree(GetProcessHeap(), 0, (void *)m.lParam);
        } else DispatchMessageW(&m);
    }
    if (dialog && IsWindow(dialog)) ShowWindowAsync(dialog, SW_SHOW); // 서버와 끊기면 원래 창을 돌려준다
    return 0;
}
