// Wine으로 실행하는 앱(카카오톡)의 입력 도우미. Wine에는 GTK 입력기(im-rb.c)가 들어가지 않으므로,
// 같은 명령을 표준 입력으로 받아 지금 쓰는 창에 유니코드 글자를 직접 넣는다.
//   p<글자>: 조합 중. 앞서 넣은 조합 글자를 지우고 다시 넣는다   c<글자>: 조합 끝
//   v<글자>: 클립보드에 넣는다(줄바꿈은 \x01). Wine은 밖에서 바뀐 클립보드를 늦게 알아채기 때문이다
#include <windows.h>

#define MAX 2048             // 한 번에 치는 글자
#define MAX_LINE (4 << 20)   // 한 번에 붙여 넣는 바이트

static wchar_t half[MAX]; // 넣어 둔 조합 중인 글자
static int half_len;

static void key(INPUT *in, int *n, WORD vk, WORD ch) {
    for (int up = 0; up < 2; up++) {
        INPUT *i = &in[(*n)++];
        ZeroMemory(i, sizeof *i);
        i->type = INPUT_KEYBOARD;
        i->ki.wVk = vk;
        i->ki.wScan = ch;
        i->ki.dwFlags = (ch ? KEYEVENTF_UNICODE : 0) | (up ? KEYEVENTF_KEYUP : 0);
    }
}

static void replace(const wchar_t *s, int len) {
    static INPUT in[MAX * 4];
    int n = 0, same = 0;
    while (same < len && same < half_len && s[same] == half[same]) same++;
    for (int i = same; i < half_len; i++)
        if (!IS_LOW_SURROGATE(half[i])) key(in, &n, VK_BACK, 0);
    for (int i = same; i < len; i++) key(in, &n, 0, s[i]);
    if (n) SendInput(n, in, sizeof *in);
    CopyMemory(half, s, len * sizeof *s);
    half_len = len;
}

static void set_clipboard(const char *s, int len) {
    int w = MultiByteToWideChar(CP_UTF8, 0, s, len, NULL, 0), n = 0;
    wchar_t *t = HeapAlloc(GetProcessHeap(), 0, (w + 1) * sizeof *t);
    HGLOBAL mem = GlobalAlloc(GMEM_MOVEABLE, (2 * w + 1) * sizeof *t);
    // 주인 창은 바로 없앤다. 남겨 두면 다른 프로그램이 복사할 때 이 창의 답을 기다린다.
    HWND owner = CreateWindowW(L"STATIC", NULL, 0, 0, 0, 0, 0, HWND_MESSAGE, NULL, NULL, NULL);
    if (t && mem) {
        wchar_t *to = GlobalLock(mem);
        MultiByteToWideChar(CP_UTF8, 0, s, len, t, w);
        for (int i = 0; i < w; i++) {
            if (t[i] == 1) to[n++] = '\r';
            to[n++] = t[i] == 1 ? '\n' : t[i];
        }
        to[n] = 0;
        GlobalUnlock(mem);
        for (int i = 0; i < 20 && !OpenClipboard(owner); i++) Sleep(20); // 다른 프로그램이 쓰는 중
        if (GetOpenClipboardWindow() == owner) {
            EmptyClipboard();
            if (SetClipboardData(CF_UNICODETEXT, mem)) mem = NULL; // 이제 Windows의 것이다
            CloseClipboard();
        }
    }
    if (mem) GlobalFree(mem);
    if (t) HeapFree(GetProcessHeap(), 0, t);
    DestroyWindow(owner);
}

static void handle(const char *line, int len) {
    static wchar_t s[MAX];
    if (line[0] == 'v') {
        set_clipboard(line + 1, len - 1);
        return;
    }
    replace(s, len > 1 ? MultiByteToWideChar(CP_UTF8, 0, line + 1, len - 1, s, MAX) : 0);
    if (line[0] == 'c') half_len = 0;
}

int main(void) {
    HANDLE in = GetStdHandle(STD_INPUT_HANDLE), out = GetStdHandle(STD_OUTPUT_HANDLE);
    static char line[MAX_LINE], buf[4096];
    int len = 0;
    DWORD n, done;
    WriteFile(out, "f", 1, &done, NULL); // 입력창에 있는지는 알 수 없어 늘 받는다
    while (ReadFile(in, buf, sizeof buf, &n, NULL) && n) {
        for (DWORD i = 0; i < n; i++) {
            if (buf[i] != '\n') {
                if (len < MAX_LINE) line[len++] = buf[i];
                continue;
            }
            if (len) handle(line, len);
            len = 0;
            WriteFile(out, "k", 1, &done, NULL);
        }
    }
    return 0;
}
