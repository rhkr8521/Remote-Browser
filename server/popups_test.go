package main

import (
	"slices"
	"testing"

	"github.com/jezek/xgb/xproto"
)

func picture(alpha ...string) ([]byte, int, int) {
	w, h := len(alpha[0]), len(alpha)
	px := make([]byte, w*h*4)
	for y, row := range alpha {
		for x, c := range row {
			px[(y*w+x)*4+3] = map[rune]byte{'.': 0, 's': 40, 'h': 120, '#': 255}[c]
		}
	}
	return px, w, h
}

func TestPopupShape(t *testing.T) {
	px, w, h := picture(
		"ssssssss",
		"ss####ss",
		"s######s",
		"s######s",
		"ssssssss")
	rows, solid := opaque(px, w, h)
	if !solid {
		t.Error("a drawn popup must count as solid")
	}
	want := []xproto.Rectangle{{X: 2, Y: 1, Width: 4, Height: 1}, {X: 1, Y: 2, Width: 6, Height: 2}}
	if got := rectangles(rows); !slices.Equal(got, want) {
		t.Errorf("shape %v, want %v", got, want)
	}
	edge := []xproto.Rectangle{{X: 1, Y: 0, Width: 6, Height: 1}, {X: 0, Y: 1, Width: 8, Height: 4}}
	if got := rectangles(ring(rows, w)); !slices.Equal(got, edge) {
		t.Errorf("border %v, want %v", got, edge)
	}
}

func TestPopupNotDrawnYet(t *testing.T) {
	px, w, h := picture("....", "....")
	if rows, _ := opaque(px, w, h); rows != nil {
		t.Error("an empty picture must not get a shape")
	}
	if rows, _ := opaque(px, w, h+1); rows != nil {
		t.Error("a short picture must be ignored")
	}
}

func TestPopupFadingIn(t *testing.T) {
	px, w, h := picture("....", ".hh.", "....")
	rows, solid := opaque(px, w, h)
	if solid {
		t.Error("a fading popup must not count as solid")
	}
	if got := rectangles(rows); !slices.Equal(got, []xproto.Rectangle{{X: 1, Y: 1, Width: 2, Height: 1}}) {
		t.Errorf("fading popup got %v", got)
	}
}
