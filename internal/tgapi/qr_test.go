package tgapi

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"rsc.io/qr"
)

func TestQRPicture(t *testing.T) {
	code, err := qr.Encode("tg://login?token=ZGVtbw", qr.M)
	if err != nil {
		t.Fatal(err)
	}
	img := qrPicture(code)
	// По четыре модуля поля с каждой стороны — quiet-зона для камеры.
	size := (code.Size + 8) * qrModule
	if img.Bounds() != image.Rect(0, 0, size, size) {
		t.Fatalf("размер %v, want %dx%d", img.Bounds(), size, size)
	}
	white, _, _, _ := color.White.RGBA()
	black, _, _, _ := color.Black.RGBA()
	for _, p := range [][2]int{{0, 0}, {size - 1, 0}, {0, size - 1}, {size / 2, 0}} {
		if r, g, b, _ := img.At(p[0], p[1]).RGBA(); r != white || g != white || b != white {
			t.Errorf("поле в %v не белое", p)
		}
	}
	// Центр верхнего левого поискового узора — чёрный.
	if r, g, b, _ := img.At((4+3)*qrModule+qrModule/2, (4+3)*qrModule+qrModule/2).RGBA(); r != black || g != black || b != black {
		t.Error("поисковый узор не чёрный")
	}
	// GRAMOFON_QR_PREVIEW задаёт путь к PNG с кодом — так картинку можно
	// проверить настоящим декодером.
	if path := os.Getenv("GRAMOFON_QR_PREVIEW"); path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(path) //nolint:gosec // путь задаётся переменной окружения для разработки
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
}
