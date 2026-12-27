package appui

import (
	"image"
	"testing"
	"time"

	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/platform/graphics"
)

// Капли дрейфуют по окну: центры внутри поля с запасом, кадры детерминированы.
func TestMetaballCenters(t *testing.T) {
	w, h := float32(1240), float32(700)
	a := metaballCenters(7*time.Second, w, h)
	b := metaballCenters(7*time.Second, w, h)
	for i, c := range a {
		if c != b[i] {
			t.Fatalf("кадр %d не детерминирован: %v против %v", i, c, b[i])
		}
		if c.X < 0 || c.X > w || c.Y < 0 || c.Y > h {
			t.Fatalf("капля %d вылезла за окно: %v", i, c)
		}
	}
	// Через минуту капли уплыли заметно, но остались в окне.
	c := metaballCenters(67*time.Second, w, h)
	moved := 0
	for i, p := range c {
		if p != a[i] {
			moved++
		}
		if p.X < 0 || p.X > w || p.Y < 0 || p.Y > h {
			t.Fatalf("капля %d через минуту вылезла за окно: %v", i, p)
		}
	}
	if moved == 0 {
		t.Error("за минуту капли не сдвинулись")
	}
}

// Поле: у центра капли — плотная, вдалеке — прозрачный пиксель.
func TestDrawMetaballs(t *testing.T) {
	th := BuildTheme(false, "#FA9000")
	w, h := float32(1240), float32(700)
	lowW, lowH := int(w/metaballsScale), int(h/metaballsScale)
	buf := image.NewNRGBA(image.Rect(0, 0, lowW, lowH))
	drawMetaballs(buf, th, 3*time.Second, geometry.Size{Width: w, Height: h})

	centers := metaballCenters(3*time.Second, w, h)
	center := centers[0]
	px := int(center.X / metaballsScale)
	py := int(center.Y / metaballsScale)
	i := buf.PixOffset(px, py)
	// Капли нарочно полупрозрачные: максимум — 0.34 (светлая тема).
	if buf.Pix[i+3] < 84 || buf.Pix[i+3] > 88 {
		t.Fatalf("в центре капли альфа %d, хочу около 86", buf.Pix[i+3])
	}
	// Цвет прямой (не премультиплицированный): в центре капли заметная доля
	// оранжевого акцента независимо от альфы.
	if buf.Pix[i+0] < 120 {
		t.Fatalf("красный канал в центре капли %d, хочу заметный", buf.Pix[i+0])
	}
	// Дальний угол: все капли далеко, поле ниже порога.
	corner := buf.PixOffset(0, 0)
	if buf.Pix[corner+3] != 0 {
		t.Fatalf("в углу альфа %d, хочу прозрачный пиксель", buf.Pix[corner+3])
	}
}

// Пороговые функции: smoothstep и ограничение.
func TestSmooth(t *testing.T) {
	if smooth(0.9, 1.3, 0.9) != 0 || smooth(0.9, 1.3, 1.3) != 1 {
		t.Error("smooth на границах должен давать 0 и 1")
	}
	if got := smooth(0.9, 1.3, 1.1); got <= 0 || got >= 1 {
		t.Errorf("smooth между границами: %v", got)
	}
	if clamp01(-1) != 0 || clamp01(2) != 1 || clamp01(0.5) != 0.5 {
		t.Error("clamp01: за пределами 0…1 и внутри")
	}
}

// Текстура Painter: буфер принимается как источник (контракт NewImage/Update
// проверен интеграционно; здесь — что буфер валидный image для текстуры).
func TestMetaballsBufferIsImage(t *testing.T) {
	buf := image.NewRGBA(image.Rect(0, 0, 8, 4))
	var img image.Image = buf
	bmp, ok := graphics.ToBitmap(img, graphics.PixelFormatRGBA)
	if !ok || bmp.Width != 8 || bmp.Height != 4 {
		t.Fatalf("буфер не конвертируется в битмап: ok=%v %dx%d", ok, bmp.Width, bmp.Height)
	}
	if len(bmp.Pixels) != 8*4*4 {
		t.Fatalf("битмап %d байт, хочу %d", len(bmp.Pixels), 8*4*4)
	}
}
