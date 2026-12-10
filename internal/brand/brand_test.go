package brand

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestIcon(t *testing.T) {
	for _, size := range IconSizes {
		img, ok := Icon(size).(*image.RGBA)
		if !ok {
			t.Fatalf("%d: Icon вернул %T", size, img)
		}
		// В маленьких значках чистых цветов почти нет — всё смешано сглаживанием.
		near := func(c, want color.NRGBA) bool { return dist(c, want) < map[bool]int{true: 48, false: 12}[size < 48] }
		orange, white := 0, 0
		for y := range size {
			for x := range size {
				c := pixel(img, x, y)
				switch {
				case near(c, accent):
					orange++
				case near(c, mark):
					white++
				}
			}
		}
		total := size * size
		// logo-block: оранжевый лист и белый знак видны на любом размере,
		// угол скруглён.
		if orange < total/2 || white == 0 {
			t.Errorf("%d: оранжевого %d, белого %d пикселей — значок не читается", size, orange, white)
		}
		if c := pixel(img, 0, 0); c.A != 0 {
			t.Errorf("%d: угол %v, ожидалась прозрачность", size, c)
		}
	}
}

// TestIconPoints — в большом значке ключевые точки точно нужного цвета.
func TestIconPoints(t *testing.T) {
	const size = 256
	img := Icon(size).(*image.RGBA)
	for name, p := range map[string]struct {
		x, y int
		want color.NRGBA
	}{
		"фон":         {size / 2, size / 10, accent},
		"фон снизу":   {size / 2, size * 9 / 10, accent},
		"знак":        {size * 514 / 1000, size / 2, mark},
		"правый угол": {size * 87 / 100, size / 2, accent},
	} {
		if got := pixel(img, p.x, p.y); dist(got, p.want) > 12 {
			t.Errorf("%s: %v, ожидался %v", name, got, p.want)
		}
	}
}

// TestPlayGeometry — треугольник воспроизведения занимает своё место:
// целиком внутри описанной окружности playR, носик на ней (сколько оставили
// скруглением), левые вершины — на половине радиуса влево, сверху и снизу
// — поровну.
func TestPlayGeometry(t *testing.T) {
	const s = 256
	cx, cy, r, rc := (0.5+playShift)*s, 0.5*s, playR*s, playRound*s
	const sin60 = 0.8660254
	var minX, maxX, minY, maxY float64 = 1e9, -1e9, 1e9, -1e9
	for _, p := range sampled(play(s)) {
		minX, maxX, minY, maxY = min(minX, p.x), max(maxX, p.x), min(minY, p.y), max(maxY, p.y)
		if d := math.Hypot(p.x-cx, p.y-cy); d > r+0.01 {
			t.Fatalf("точка (%.2f, %.2f) вышла за описанную окружность: %.2f > %.2f", p.x, p.y, d, r)
		}
	}
	for _, c := range []struct {
		name string
		got  float64
		want float64
	}{
		{"носик", maxX, cx + r - rc},                  // у вершины в 60° дуга ближе всего подходит к ней на радиус скругления
		{"левый край", minX, cx - r/2},                // левая сторона вертикальна — дуга касается её
		{"верх", minY, cy - r*sin60 + rc*(2*sin60-1)}, // сверху и снизу дуга не доходит до вершины
		{"низ", maxY, cy + r*sin60 - rc*(2*sin60-1)},
	} {
		if d := c.got - c.want; d < -0.05 || d > 0.05 {
			t.Errorf("%s: %.2f, ожидалось %.2f", c.name, c.got, c.want)
		}
	}
}

func TestIconSVG(t *testing.T) {
	svg := IconSVG()
	for _, want := range []string{"<svg", "</svg>", "<rect", "<path", "#FA9000", "#FFFFFF"} {
		if !bytes.Contains(svg, []byte(want)) {
			t.Errorf("в SVG нет %q", want)
		}
	}
	// logo-block без слоёв: ни градиентов, ни наложений, ни следов «Волны».
	for _, unwanted := range []string{"Gradient", "opacity", "<circle", "FFC91A", "1B1D26"} {
		if bytes.Contains(svg, []byte(unwanted)) {
			t.Errorf("в SVG есть %q", unwanted)
		}
	}
}

func pixel(img *image.RGBA, x, y int) color.NRGBA {
	// RGBA хранит premultiplied-цвет; для непрозрачных точек, которые мы
	// проверяем, это то же самое, что обычный.
	c := img.RGBAAt(x, y)
	if c.A == 0 {
		return color.NRGBA{}
	}
	return color.NRGBA{
		R: uint8(uint32(c.R) * 255 / uint32(c.A)), G: uint8(uint32(c.G) * 255 / uint32(c.A)),
		B: uint8(uint32(c.B) * 255 / uint32(c.A)), A: c.A,
	}
}

func dist(a, b color.NRGBA) int {
	d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
	return max(d(a.R, b.R), d(a.G, b.G), d(a.B, b.B))
}

// TestIconPreview — не проверка, а удобство: складывает значки разных размеров
// и SVG в /tmp/gramofon-icon-preview, чтобы посмотреть глазами. Работает
// только с GRAMOFON_ICON_PREVIEW=1 — в обычном прогоне пропускается.
func TestIconPreview(t *testing.T) {
	if os.Getenv("GRAMOFON_ICON_PREVIEW") == "" {
		t.Skip("установите GRAMOFON_ICON_PREVIEW=1, чтобы записать значки")
	}
	const dir = "/tmp/gramofon-icon-preview"
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // фиксированный путь для разработки
		t.Fatal(err)
	}
	files := map[string][]byte{"icon.svg": IconSVG()}
	for _, size := range IconSizes {
		data, err := IconPNG(size)
		if err != nil {
			t.Fatal(err)
		}
		files[fmt.Sprintf("icon-%d.png", size)] = data
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil { //nolint:gosec // фиксированный путь для разработки
			t.Fatal(err)
		}
	}
	t.Log("значки записаны в ", dir)
}
