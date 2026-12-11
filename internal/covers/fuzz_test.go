package covers

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// Фаззинг разбора обложек: картинка приходит из Telegram и из тегов файлов
// недоверенных каналов. decode — тот же путь, что и в работе (разбор,
// масштабирование до 256, скругление углов).
func FuzzCoverDecode(f *testing.F) {
	var seed bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 30), G: uint8(y * 30), A: 255})
		}
	}
	if png.Encode(&seed, img) == nil {
		f.Add(seed.Bytes())
	}
	f.Add([]byte("\x89PNG\r\n\x1a\n"))
	f.Add([]byte("\xff\xd8\xff")) // JPEG
	f.Add([]byte("GIF89a"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if img := decode(data); img != nil {
			if b := img.Bounds(); b.Dx() <= 0 || b.Dy() <= 0 {
				t.Fatalf("decode отдал пустую картинку %v", b)
			}
		}
	})
}
