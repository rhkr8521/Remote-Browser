#include "gst.h"
#include <gst/gst.h>
#include <gst/app/gstappsink.h>
#include <gst/video/video.h>
#include <string.h>

struct Pipe {
    GstElement *pipeline, *sink, *enc;
};

void pipe_init(void) { gst_init(NULL, NULL); }

int pipe_has_element(const char *name) {
    GstElementFactory *f = gst_element_factory_find(name);
    if (!f) return 0;
    gst_object_unref(f);
    return 1;
}

Pipe *pipe_new(const char *desc, char **err) {
    GError *e = NULL;
    GstElement *pl = gst_parse_launch(desc, &e);
    if (e) {
        *err = strdup(e->message);
        g_error_free(e);
        if (pl) gst_object_unref(pl);
        return NULL;
    }
    Pipe *p = g_new0(Pipe, 1);
    p->pipeline = pl;
    p->sink = gst_bin_get_by_name(GST_BIN(pl), "sink");
    p->enc = gst_bin_get_by_name(GST_BIN(pl), "enc");

    // 영상과 음성이 같은 시계를 쓰게 해야 립싱크가 맞는다.
    GstClock *clock = gst_system_clock_obtain();
    gst_pipeline_use_clock(GST_PIPELINE(pl), clock);
    gst_object_unref(clock);

    if (gst_element_set_state(pl, GST_STATE_PLAYING) == GST_STATE_CHANGE_FAILURE) {
        *err = pipe_error(p);
        if (!*err) *err = strdup("pipeline failed to start");
        pipe_free(p);
        return NULL;
    }
    return p;
}

int pipe_pull(Pipe *p, int timeout_ms, void **data, size_t *size, uint64_t *time_ns) {
    GstSample *s = gst_app_sink_try_pull_sample(GST_APP_SINK(p->sink), (guint64)timeout_ms * GST_MSECOND);
    if (!s) {
        if (gst_app_sink_is_eos(GST_APP_SINK(p->sink))) return -1;
        GstBus *bus = gst_element_get_bus(p->pipeline);
        gboolean failed = gst_bus_have_pending(bus) &&
            ({ GstMessage *m = gst_bus_peek(bus); gboolean r = FALSE;
               while (m && GST_MESSAGE_TYPE(m) != GST_MESSAGE_ERROR) {
                   gst_message_unref(m);
                   GstMessage *d = gst_bus_pop(bus);
                   if (d) gst_message_unref(d);
                   m = gst_bus_peek(bus);
               }
               if (m) { r = TRUE; gst_message_unref(m); }
               r; });
        gst_object_unref(bus);
        return failed ? -1 : 0;
    }
    GstBuffer *b = gst_sample_get_buffer(s);
    *size = gst_buffer_get_size(b);
    *data = malloc(*size);
    gst_buffer_extract(b, 0, *data, *size);
    guint64 pts = GST_BUFFER_PTS_IS_VALID(b) ? GST_BUFFER_PTS(b) : 0;
    // 인코더가 PTS에 큰 오프셋을 더하는 경우가 있어 running time으로 변환한다.
    GstSegment *seg = gst_sample_get_segment(s);
    guint64 rt = gst_segment_to_running_time(seg, GST_FORMAT_TIME, pts);
    if (rt == GST_CLOCK_TIME_NONE) rt = pts;
    *time_ns = rt + gst_element_get_base_time(p->pipeline);
    gst_sample_unref(s);
    return 1;
}

void pipe_set_int(Pipe *p, const char *prop, int value) {
    if (p->enc && g_object_class_find_property(G_OBJECT_GET_CLASS(p->enc), prop)) {
        char buf[32];
        g_snprintf(buf, sizeof buf, "%d", value);
        gst_util_set_object_arg(G_OBJECT(p->enc), prop, buf);
    }
}

void pipe_keyframe(Pipe *p) {
    gst_element_send_event(p->sink,
        gst_video_event_new_upstream_force_key_unit(GST_CLOCK_TIME_NONE, TRUE, 0));
}

char *pipe_error(Pipe *p) {
    GstBus *bus = gst_element_get_bus(p->pipeline);
    GstMessage *m = gst_bus_pop_filtered(bus, GST_MESSAGE_ERROR);
    gst_object_unref(bus);
    if (!m) return NULL;
    GError *e = NULL;
    gst_message_parse_error(m, &e, NULL);
    char *out = strdup(e->message);
    g_error_free(e);
    gst_message_unref(m);
    return out;
}

void pipe_free(Pipe *p) {
    if (!p) return;
    gst_element_set_state(p->pipeline, GST_STATE_NULL);
    if (p->sink) gst_object_unref(p->sink);
    if (p->enc) gst_object_unref(p->enc);
    gst_object_unref(p->pipeline);
    g_free(p);
}
