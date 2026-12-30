// 원격 브라우저용 GTK 입력기. 사용자의 컴퓨터에서 조합 중인 글자를 서버가 소켓으로 보내면
// Chrome과 Claude의 입력창 안에 바로 보여 준다. 일반 키 입력은 GTK 기본 입력기가 처리한다.
//
// 서버 → 입력기: "p글자\n" 조합 중, "c글자\n" 확정 (둘 다 처리한 뒤 "k\n"으로 답한다)
// 입력기 → 서버: "f\n" 입력창에 포커스, "b\n" 포커스 잃음
#include <gio/gio.h>
#include <gio/gunixsocketaddress.h>
#include <gtk/gtk.h>
#include <gtk/gtkimmodule.h>
#include <string.h>

typedef struct { GtkIMContextSimple parent; char *preedit; } RbContext;
typedef struct { GtkIMContextSimpleClass parent; } RbContextClass;

G_DEFINE_DYNAMIC_TYPE(RbContext, rb_context, GTK_TYPE_IM_CONTEXT_SIMPLE)

static RbContext *focused;
static GSocket *sock;
static GString *inbox;

static void tell(const char *s) {
    if (sock) g_socket_send(sock, s, strlen(s), NULL, NULL);
}

static void set_preedit(RbContext *c, const char *s) {
    gboolean was = c->preedit && *c->preedit, now = *s != 0;
    if (!was && !now) return;
    char *old = c->preedit;
    c->preedit = g_strdup(s);
    g_free(old);
    g_object_ref(c);
    if (!was) g_signal_emit_by_name(c, "preedit-start");
    g_signal_emit_by_name(c, "preedit-changed");
    if (!now) g_signal_emit_by_name(c, "preedit-end");
    g_object_unref(c);
}

static void handle(const char *line) {
    if (focused && g_utf8_validate(line, -1, NULL)) {
        RbContext *c = g_object_ref(focused);
        if (line[0] == 'p') set_preedit(c, line + 1);
        if (line[0] == 'c') {
            // 확정을 먼저 보내야 조합 중이던 글자가 그 자리에서 바뀐다.
            if (line[1]) g_signal_emit_by_name(c, "commit", line + 1);
            set_preedit(c, "");
        }
        g_object_unref(c);
    }
    tell("k\n");
}

static gboolean on_data(GSocket *s, GIOCondition cond, gpointer unused) {
    char buf[4096];
    gssize n = g_socket_receive(s, buf, sizeof buf, NULL, NULL);
    if (n <= 0) {
        g_clear_object(&sock);
        if (focused) set_preedit(focused, "");
        return G_SOURCE_REMOVE;
    }
    g_string_append_len(inbox, buf, n);
    char *end;
    while ((end = memchr(inbox->str, '\n', inbox->len))) {
        char *line = g_strndup(inbox->str, end - inbox->str);
        g_string_erase(inbox, 0, end - inbox->str + 1);
        handle(line);
        g_free(line);
    }
    return G_SOURCE_CONTINUE;
}

static void dial(void) {
    const char *path = g_getenv("RB_IM_SOCKET");
    if (sock || !path || !*path) return;
    GSocket *s = g_socket_new(G_SOCKET_FAMILY_UNIX, G_SOCKET_TYPE_STREAM, 0, NULL);
    if (!s) return;
    GSocketAddress *a = g_unix_socket_address_new(path);
    gboolean ok = g_socket_connect(s, a, NULL, NULL);
    g_object_unref(a);
    if (!ok) { g_object_unref(s); return; }
    g_socket_set_blocking(s, FALSE);
    sock = s;
    if (!inbox) inbox = g_string_new(NULL);
    g_string_truncate(inbox, 0);
    GSource *src = g_socket_create_source(s, G_IO_IN | G_IO_HUP, NULL);
    // 먼저 온 키 입력을 처리한 뒤에 조합 글자를 처리해야 순서가 맞는다.
    g_source_set_priority(src, G_PRIORITY_HIGH_IDLE + 10);
    g_source_set_callback(src, G_SOURCE_FUNC(on_data), NULL, NULL);
    g_source_attach(src, NULL);
    g_source_unref(src);
}

static void focus_in(GtkIMContext *ctx) {
    GtkIMContextClass *up = GTK_IM_CONTEXT_CLASS(rb_context_parent_class);
    if (up->focus_in) up->focus_in(ctx); // GtkIMContextSimple은 비워 둔다
    focused = (RbContext *)ctx;
    dial();
    tell("f\n");
}

static void leave(RbContext *c) {
    if (focused != c) return;
    focused = NULL;
    tell("b\n");
}

static void focus_out(GtkIMContext *ctx) {
    RbContext *c = (RbContext *)ctx;
    leave(c);
    set_preedit(c, "");
    GtkIMContextClass *up = GTK_IM_CONTEXT_CLASS(rb_context_parent_class);
    if (up->focus_out) up->focus_out(ctx);
}

static void reset(GtkIMContext *ctx) {
    set_preedit((RbContext *)ctx, "");
    GTK_IM_CONTEXT_CLASS(rb_context_parent_class)->reset(ctx);
}

static void get_preedit(GtkIMContext *ctx, gchar **str, PangoAttrList **attrs, gint *cursor) {
    RbContext *c = (RbContext *)ctx;
    if (!c->preedit || !*c->preedit) {
        GTK_IM_CONTEXT_CLASS(rb_context_parent_class)->get_preedit_string(ctx, str, attrs, cursor);
        return;
    }
    if (str) *str = g_strdup(c->preedit);
    if (cursor) *cursor = g_utf8_strlen(c->preedit, -1);
    if (attrs) {
        *attrs = pango_attr_list_new();
        PangoAttribute *u = pango_attr_underline_new(PANGO_UNDERLINE_SINGLE);
        u->start_index = 0;
        u->end_index = strlen(c->preedit);
        pango_attr_list_insert(*attrs, u);
    }
}

static void finalize(GObject *o) {
    RbContext *c = (RbContext *)o;
    leave(c);
    g_free(c->preedit);
    G_OBJECT_CLASS(rb_context_parent_class)->finalize(o);
}

static void rb_context_init(RbContext *c) {}
static void rb_context_class_finalize(RbContextClass *k) {}
static void rb_context_class_init(RbContextClass *k) {
    GtkIMContextClass *im = GTK_IM_CONTEXT_CLASS(k);
    im->focus_in = focus_in;
    im->focus_out = focus_out;
    im->reset = reset;
    im->get_preedit_string = get_preedit;
    G_OBJECT_CLASS(k)->finalize = finalize;
}

static const GtkIMContextInfo info = {"rb", "Remote Browser", "remote-browser", "", ""};
static const GtkIMContextInfo *infos[] = {&info};

G_MODULE_EXPORT void im_module_init(GTypeModule *m) {
    g_type_module_use(m); // 소켓 콜백이 남아 있으므로 내려가지 않게 한다
    rb_context_register_type(m);
}
G_MODULE_EXPORT void im_module_exit(void) {}
G_MODULE_EXPORT void im_module_list(const GtkIMContextInfo ***list, int *n) { *list = infos; *n = 1; }
G_MODULE_EXPORT GtkIMContext *im_module_create(const gchar *id) {
    return strcmp(id, "rb") ? NULL : g_object_new(rb_context_get_type(), NULL);
}
