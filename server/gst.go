package main

/*
#cgo pkg-config: gstreamer-1.0 gstreamer-app-1.0 gstreamer-video-1.0
#cgo LDFLAGS: -lyuv
#include <stdlib.h>
#include "gst.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

type Pipeline struct{ p *C.Pipe }

type Frame struct {
	Data []byte
	Time uint64 // 단조 시계 기준 캡처 시각(ns)
}

var errPipelineEnded = errors.New("pipeline ended")

func gstInit() { C.pipe_init() }

func skipSame(on bool) {
	v := C.int(0)
	if on {
		v = 1
	}
	C.skip_enable(v)
}
func screenChanged()       { C.skip_dirty() }
func skippedFrames() int64 { return int64(C.skip_count()) }

func gstHas(element string) bool {
	n := C.CString(element)
	defer C.free(unsafe.Pointer(n))
	return C.pipe_has_element(n) != 0
}

func NewPipeline(desc string) (*Pipeline, error) {
	d := C.CString(desc)
	defer C.free(unsafe.Pointer(d))
	var cerr *C.char
	p := C.pipe_new(d, &cerr)
	if p == nil {
		defer C.free(unsafe.Pointer(cerr))
		return nil, errors.New(C.GoString(cerr))
	}
	return &Pipeline{p}, nil
}

// Pull은 다음 프레임을 돌려준다. 시간 안에 프레임이 없으면 (nil, nil)이다.
func (p *Pipeline) Pull(timeoutMs int) (*Frame, error) {
	var data unsafe.Pointer
	var size C.size_t
	var t C.uint64_t
	switch C.pipe_pull(p.p, C.int(timeoutMs), &data, &size, &t) {
	case 1:
		defer C.free(data)
		return &Frame{C.GoBytes(data, C.int(size)), uint64(t)}, nil
	case 0:
		return nil, nil
	}
	if e := C.pipe_error(p.p); e != nil {
		defer C.free(unsafe.Pointer(e))
		return nil, errors.New(C.GoString(e))
	}
	return nil, errPipelineEnded
}

func (p *Pipeline) SetInt(prop string, v int) {
	c := C.CString(prop)
	defer C.free(unsafe.Pointer(c))
	C.pipe_set_int(p.p, c, C.int(v))
}

func (p *Pipeline) Keyframe() { C.pipe_keyframe(p.p) }
func (p *Pipeline) Close()    { C.pipe_free(p.p); p.p = nil }
