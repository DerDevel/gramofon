// Package brand — имя и значок приложения в одном месте: окно, launcher
// и значки рабочего стола берут их отсюда.
package brand

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"

	"golang.org/x/image/vector"
)

// AppName — имя приложения в интерфейсе и на рабочем столе.
const AppName = "Граммофон"

// AppID — идентификатор приложения: класс окна, основа имён launcher'а
// и значков. StartupWMClass в .desktop-файле должен совпадать с ним.
const AppID = "org.gramofon.Gramofon"

// Version — версия приложения: подпись в окне и отчёт Telegram об активной
// сессии (там видно, с какого приложения выполнен вход).
const Version = "0.12.0"

// Значок — logo-block из DESIGN.md в чистом виде: сплошной оранжевый
// квадрат-подпись с белым знаком воспроизведения. Без градиентов, теней и
// лишних слоёв: читается и в 16 пикселей. Геометрия задана в долях стороны —
// одна и та же для растровых значков (Icon) и векторного (IconSVG).
const (
	corner = 0.22 // радиус скругления фона

	playR     = 0.19  // радиус окружности, описанной около треугольника
	playShift = 0.016 // треугольник стоит чуть правее центра: иначе кажется смещённым влево
	playRound = 0.035 // скругление углов треугольника
)

var (
	accent = hex(0xFA9000) // Jazeera Orange — весь фон значка
	mark   = hex(0xFFFFFF) // знак — цвет «on-primary» блока подписи
)

func hex(v uint32) color.NRGBA {
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}
}

// IconSizes — размеры растровых значков для каталогов hicolor.
var IconSizes = []int{16, 24, 32, 48, 64, 128, 256}

// Icon рисует значок size×size.
func Icon(size int) image.Image {
	s := float32(size)
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	paint(dst, solid(accent), func(r *vector.Rasterizer) { roundRect(r, s, corner*s) })
	paint(dst, solid(mark), outline(play(float64(size))))
	return dst
}

// IconPNG — значок в PNG.
func IconPNG(size int) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, Icon(size)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// IconSVG — тот же значок вектором: для hicolor/scalable и любого размера
// без ступенек.
func IconSVG() []byte {
	const u = 256 // единицы viewBox
	css := func(c color.NRGBA) string { return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B) }
	var b bytes.Buffer
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d">`+"\n", u, u, u, u)
	fmt.Fprintf(&b, `  <rect width="%d" height="%d" rx="%.1f" fill="%s"/>`+"\n", u, u, corner*u, css(accent))
	fmt.Fprintf(&b, `  <path d="%s" fill="%s"/>`+"\n", playPath(u), css(mark))
	b.WriteString("</svg>\n")
	return b.Bytes()
}

// paint заливает фигуру цветом: путь становится маской.
func paint(dst *image.RGBA, src image.Image, path func(*vector.Rasterizer)) {
	var r vector.Rasterizer
	r.Reset(dst.Bounds().Dx(), dst.Bounds().Dy())
	path(&r)
	mask := image.NewAlpha(dst.Bounds())
	r.Draw(mask, mask.Bounds(), image.White, image.Point{})
	draw.DrawMask(dst, dst.Bounds(), src, image.Point{}, mask, image.Point{}, draw.Over)
}

func solid(c color.Color) image.Image { return image.NewUniform(c) }

// Длина рукояток кубической кривой, дающей четверть окружности.
const arcK = 0.55228475

func roundRect(r *vector.Rasterizer, s, rad float32) {
	r.MoveTo(rad, 0)
	r.LineTo(s-rad, 0)
	r.CubeTo(s-rad+arcK*rad, 0, s, rad-arcK*rad, s, rad)
	r.LineTo(s, s-rad)
	r.CubeTo(s, s-rad+arcK*rad, s-rad+arcK*rad, s, s-rad, s)
	r.LineTo(rad, s)
	r.CubeTo(rad-arcK*rad, s, 0, s-rad+arcK*rad, 0, s-rad)
	r.LineTo(0, rad)
	r.CubeTo(0, rad-arcK*rad, rad-arcK*rad, 0, rad, 0)
}

func circle(r *vector.Rasterizer, cx, cy, rad float32) {
	r.MoveTo(cx+rad, cy)
	r.CubeTo(cx+rad, cy+arcK*rad, cx+arcK*rad, cy+rad, cx, cy+rad)
	r.CubeTo(cx-arcK*rad, cy+rad, cx-rad, cy+arcK*rad, cx-rad, cy)
	r.CubeTo(cx-rad, cy-arcK*rad, cx-arcK*rad, cy-rad, cx, cy-rad)
	r.CubeTo(cx+arcK*rad, cy-rad, cx+rad, cy-arcK*rad, cx+rad, cy)
}

type point struct{ x, y float64 }

// bend — скруглённый угол: дуга радиуса r с центром at от точки from до to.
type bend struct {
	from, to, at point
	r            float64
}

// play — треугольник воспроизведения со скруглёнными углами для значка
// со стороной s: по одному скруглённому углу на вершину.
func play(s float64) []bend {
	cx, cy, r := (0.5+playShift)*s, 0.5*s, playR*s
	// Вершины — по часовой стрелке в экранных координатах (ось Y вниз):
	// так каждая дуга идёт в положительном направлении угла.
	const sin60 = 0.8660254
	verts := []point{{cx + r, cy}, {cx - r/2, cy + r*sin60}, {cx - r/2, cy - r*sin60}}
	return rounded(verts, playRound*s)
}

// unit — единичный вектор.
func unit(dx, dy float64) point {
	l := math.Hypot(dx, dy)
	return point{dx / l, dy / l}
}

// rounded заменяет каждый угол многоугольника дугой радиуса r.
func rounded(v []point, r float64) []bend {
	out := make([]bend, 0, len(v))
	for i, p := range v {
		prev, next := v[(i+len(v)-1)%len(v)], v[(i+1)%len(v)]
		e1, e2 := unit(prev.x-p.x, prev.y-p.y), unit(next.x-p.x, next.y-p.y)
		theta := math.Acos(min(max(e1.x*e2.x+e1.y*e2.y, -1), 1)) // угол многоугольника
		t := r / math.Tan(theta/2)
		bis := unit(e1.x+e2.x, e1.y+e2.y)
		out = append(out, bend{
			from: point{p.x + e1.x*t, p.y + e1.y*t},
			to:   point{p.x + e2.x*t, p.y + e2.y*t},
			at:   point{p.x + bis.x*r/math.Sin(theta/2), p.y + bis.y*r/math.Sin(theta/2)},
			r:    r,
		})
	}
	return out
}

// sampled — контур со скруглёнными углами точками: каждая дуга короче
// развёрнутого угла, поэтому хватает нескольких шагов.
func sampled(bends []bend) []point {
	const steps = 8
	var pts []point
	for _, b := range bends {
		a1 := math.Atan2(b.from.y-b.at.y, b.from.x-b.at.x)
		d := math.Atan2(b.to.y-b.at.y, b.to.x-b.at.x) - a1
		for d > math.Pi {
			d -= 2 * math.Pi
		}
		for d < -math.Pi {
			d += 2 * math.Pi
		}
		for k := range steps + 1 {
			a := a1 + d*float64(k)/steps
			pts = append(pts, point{b.at.x + b.r*math.Cos(a), b.at.y + b.r*math.Sin(a)})
		}
	}
	return pts
}

func outline(bends []bend) func(*vector.Rasterizer) {
	pts := sampled(bends)
	return func(r *vector.Rasterizer) {
		r.MoveTo(float32(pts[0].x), float32(pts[0].y))
		for _, p := range pts[1:] {
			r.LineTo(float32(p.x), float32(p.y))
		}
		r.ClosePath()
	}
}

// playPath — тот же треугольник командами SVG: дуги настоящие, а не
// приближённые отрезками.
func playPath(s float64) string {
	bends := play(s)
	var b bytes.Buffer
	fmt.Fprintf(&b, "M%.2f %.2f", bends[0].from.x, bends[0].from.y)
	for i, c := range bends {
		fmt.Fprintf(&b, "A%.2f %.2f 0 0 1 %.2f %.2f", c.r, c.r, c.to.x, c.to.y)
		next := bends[(i+1)%len(bends)].from
		fmt.Fprintf(&b, "L%.2f %.2f", next.x, next.y)
	}
	b.WriteString("Z")
	return b.String()
}
