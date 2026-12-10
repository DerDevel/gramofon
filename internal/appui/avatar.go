package appui

import (
	"image"
	"image/color"
)

// circleCrop вырезает из картинки вписанный круг: вне круга прозрачно, край
// сглажен. Так аватар остаётся круглым на любом фоне и в любой теме — GOUI
// не умеет обрезать картинки по форме.
func circleCrop(src image.Image, size int) *image.RGBA {
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	origin := image.Pt(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2)
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	scale, half := float64(side)/float64(size), float64(side)/2
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			// Четыре пробы на пиксель: попавшие в круг задают цвет, их доля — прозрачность.
			var r, g, bl, a uint32
			hits := 0
			for _, dx := range [...]float64{0.25, 0.75} {
				for _, dy := range [...]float64{0.25, 0.75} {
					fx, fy := (float64(x)+dx)*scale-half, (float64(y)+dy)*scale-half
					if fx*fx+fy*fy > half*half {
						continue
					}
					pr, pg, pb, pa := src.At(origin.X+int(fx+half), origin.Y+int(fy+half)).RGBA()
					r, g, bl, a = r+pr>>8, g+pg>>8, bl+pb>>8, a+pa>>8
					hits++
				}
			}
			if hits == 0 {
				continue
			}
			// Цвета из RGBA() уже умножены на прозрачность — остаётся доля круга.
			r, g, bl, a = r/uint32(hits), g/uint32(hits), bl/uint32(hits), a/uint32(hits)
			cover := uint32(hits) * 255 / 4
			out.SetRGBA(x, y, color.RGBA{
				uint8(r * cover / 255), uint8(g * cover / 255), uint8(bl * cover / 255), uint8(a * cover / 255),
			})
		}
	}
	return out
}
