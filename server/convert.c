// rbconvert: BGRx 화면을 I420/NV12로 바꾸면서 필요하면 줄이는 GStreamer 요소.
// 기본 videoscale+videoconvert는 1440p에서 프레임당 15ms가 걸려 libyuv로 대신한다.
#include "gst.h"
#include <gst/video/gstvideofilter.h>
#include <libyuv.h>

typedef struct { GstVideoFilter parent; guint8 *tmp; gsize size; } RbConvert;
typedef struct { GstVideoFilterClass parent; } RbConvertClass;
G_DEFINE_TYPE(RbConvert, rb_convert, GST_TYPE_VIDEO_FILTER)

static GstStaticPadTemplate sink_t = GST_STATIC_PAD_TEMPLATE("sink", GST_PAD_SINK, GST_PAD_ALWAYS,
    GST_STATIC_CAPS(GST_VIDEO_CAPS_MAKE("BGRx")));
static GstStaticPadTemplate src_t = GST_STATIC_PAD_TEMPLATE("src", GST_PAD_SRC, GST_PAD_ALWAYS,
    GST_STATIC_CAPS(GST_VIDEO_CAPS_MAKE("{ I420, NV12 }")));

// 크기와 형식은 뒤따르는 caps가 정하고, 프레임 속도만 그대로 넘긴다.
static GstCaps *transform_caps(GstBaseTransform *t, GstPadDirection dir, GstCaps *caps, GstCaps *filter) {
    GstCaps *out = gst_static_pad_template_get_caps(dir == GST_PAD_SINK ? &src_t : &sink_t);
    const GValue *fps = gst_caps_get_size(caps) ? gst_structure_get_value(gst_caps_get_structure(caps, 0), "framerate") : NULL;
    if (fps) {
        out = gst_caps_make_writable(out);
        gst_caps_set_value(out, "framerate", fps);
    }
    if (filter) {
        GstCaps *both = gst_caps_intersect_full(filter, out, GST_CAPS_INTERSECT_FIRST);
        gst_caps_unref(out);
        out = both;
    }
    return out;
}

static GstFlowReturn transform_frame(GstVideoFilter *f, GstVideoFrame *in, GstVideoFrame *out) {
    RbConvert *c = (RbConvert *)f;
    const guint8 *src = GST_VIDEO_FRAME_PLANE_DATA(in, 0);
    int ss = GST_VIDEO_FRAME_PLANE_STRIDE(in, 0), w = GST_VIDEO_FRAME_WIDTH(in), h = GST_VIDEO_FRAME_HEIGHT(in);
    int ow = GST_VIDEO_FRAME_WIDTH(out), oh = GST_VIDEO_FRAME_HEIGHT(out);
    gboolean nv12 = GST_VIDEO_FRAME_FORMAT(out) == GST_VIDEO_FORMAT_NV12;
    guint8 *d[3]; int s[3];
    for (int i = 0; i < (nv12 ? 2 : 3); i++) {
        d[i] = GST_VIDEO_FRAME_PLANE_DATA(out, i);
        s[i] = GST_VIDEO_FRAME_PLANE_STRIDE(out, i);
    }
    if (w == ow && h == oh)
        return (nv12 ? ARGBToNV12(src, ss, d[0], s[0], d[1], s[1], w, h)
                     : ARGBToI420(src, ss, d[0], s[0], d[1], s[1], d[2], s[2], w, h)) ? GST_FLOW_ERROR : GST_FLOW_OK;

    int cw = (w + 1) / 2, ch = (h + 1) / 2, ocw = (ow + 1) / 2, och = (oh + 1) / 2;
    gsize full = (gsize)w * h + 2 * (gsize)cw * ch, need = full + 2 * (gsize)ocw * och;
    if (c->size < need) {
        g_free(c->tmp);
        c->tmp = g_malloc(need);
        c->size = need;
    }
    guint8 *y = c->tmp, *u = y + (gsize)w * h, *v = u + (gsize)cw * ch;
    if (ARGBToI420(src, ss, y, w, u, cw, v, cw, w, h)) return GST_FLOW_ERROR;
    if (!nv12)
        return I420Scale(y, w, u, cw, v, cw, w, h, d[0], s[0], d[1], s[1], d[2], s[2], ow, oh, kFilterBox) ? GST_FLOW_ERROR : GST_FLOW_OK;
    guint8 *ou = c->tmp + full, *ov = ou + (gsize)ocw * och;
    if (I420Scale(y, w, u, cw, v, cw, w, h, d[0], s[0], ou, ocw, ov, ocw, ow, oh, kFilterBox)) return GST_FLOW_ERROR;
    MergeUVPlane(ou, ocw, ov, ocw, d[1], s[1], ocw, och);
    return GST_FLOW_OK;
}

static void finalize(GObject *o) {
    g_free(((RbConvert *)o)->tmp);
    G_OBJECT_CLASS(rb_convert_parent_class)->finalize(o);
}

static void rb_convert_init(RbConvert *c) {}

static void rb_convert_class_init(RbConvertClass *k) {
    GstElementClass *e = GST_ELEMENT_CLASS(k);
    G_OBJECT_CLASS(k)->finalize = finalize;
    gst_element_class_add_static_pad_template(e, &sink_t);
    gst_element_class_add_static_pad_template(e, &src_t);
    gst_element_class_set_static_metadata(e, "Screen converter", "Filter/Converter/Video", "BGRx to YUV with libyuv", "remote-browser");
    GST_BASE_TRANSFORM_CLASS(k)->transform_caps = transform_caps;
    GST_BASE_TRANSFORM_CLASS(k)->passthrough_on_same_caps = FALSE;
    GST_VIDEO_FILTER_CLASS(k)->transform_frame = transform_frame;
}

void convert_register(void) { gst_element_register(NULL, "rbconvert", GST_RANK_NONE, rb_convert_get_type()); }
