package appui

import (
	"image"
	"image/color"
	"testing"
)

func TestCircleCrop(t *testing.T) {
	src := image.NewUniform(color.NRGBA{R: 200, G: 50, B: 25, A: 255})
	got := circleCrop(src, 64)

	if got.Bounds() != image.Rect(0, 0, 64, 64) {
		t.Fatalf("размер %v, want 64x64", got.Bounds())
	}
	if r, _, _, a := got.At(32, 32).RGBA(); a != 0xffff || r != 200<<8|200 {
		t.Errorf("центр круга: r=%#x alpha=%#x, want непрозрачный красный 200", r, a)
	}
	for _, p := range [][2]int{{0, 0}, {63, 0}, {0, 63}, {63, 63}} {
		if _, _, _, a := got.At(p[0], p[1]).RGBA(); a != 0 {
			t.Errorf("угол %v должен быть прозрачным, alpha=%#x", p, a)
		}
	}
	// Край круга сглажен: заметная часть пикселей полупрозрачна.
	soft := 0
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			if _, _, _, a := got.At(x, y).RGBA(); a != 0 && a != 0xffff {
				soft++
			}
		}
	}
	if soft < 40 {
		t.Errorf("сглаженных пикселей на краю %d, want заметно больше", soft)
	}
}
