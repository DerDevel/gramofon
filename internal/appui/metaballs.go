package appui

import (
	"image"
	"image/color"
	"math"
	"time"

	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/platform/graphics"
	"github.com/golang-gui/goui/ui"
)

// Фон-«метаболлы» за содержимым окна: полупрозрачные капли цвета акцента
// медленно дрейфуют и при сближении сливаются через «шейку». Поле считается
// по низкому разрешению, а на экран растягивается билинейно — отсюда
// «полуразмытость»: края капель мягкие без настоящей фильтрации.
//
// Рисование идёт поверх ровного фона окна и под оболочкой; карточки, панель
// плеера и поля остаются непрозрачными, поэтому эффект виден в «бумаге»
// страницы и колонки и не мешает чтению.

const (
	// metaballsFrame — шаг анимации: 15 кадров в секунду. Капли ползут
	// медленно, и глазу большего не нужно; каждый сэкономленный кадр —
	// проценты процессора на слабых машинах.
	metaballsFrame = 47 * time.Millisecond
	metaballsCount = 6 // капель, как в референсе shadcn
	// metaballsScale — во сколько раз поле грубее экрана: 248×140 пикселей
	// поля на окно 1240×700. Мельче — ступеньки края не видны, дороже — CPU.
	metaballsScale = 5
	// metaballsEdge — где поле рождает каплю и где она уже плотная: между —
	// широкий мягкий край (около семи пикселей поля), он же прячет ступеньки
	// грубой сетки; «шейки» при сближении образуются сами: поля суммируются.
	metaballsEdge0 = 0.8
	metaballsEdge1 = 1.4
)

// metaballsView объявляет фон. Виджет стоит в дереве всегда: условные дети
// ломают согласование; при выключенной настройке таймер не идёт и рисовка
// пустая.
type metaballsView struct {
	ui.ViewBase[metaballsView]
	app *App
	t   Theme
}

func (a *App) metaballs(t Theme) *metaballsView {
	v := &metaballsView{app: a, t: t}
	v.Self = v
	return v
}

// metaballsWidget — рисованная поверхность с живой текстурой: поле
// перерисовывается в буфер низкого разрешения и заливается в текстуру кадра
// (Update до DrawImage — контракт graphics.Image).
type metaballsWidget struct {
	gui.WidgetBase
	app   *App
	t     Theme
	tex   graphics.Image
	buf   *image.NRGBA
	stop  func() // таймер анимации; nil — анимация стоит
	on    bool   // включена ли настройка
}

func (v *metaballsView) Mount(_ ui.BuildContext) gui.Widget {
	return &metaballsWidget{app: v.app}
}

func (v *metaballsView) Update(_ ui.BuildContext, widget gui.Widget) {
	w := widget.(*metaballsWidget)
	w.t = v.t
	on := v.app.settings.Get().MetaBalls
	if on && w.stop == nil && w.app.metaStart.IsZero() {
		w.app.metaStart = time.Now() // общий отсчёт времени и для стекла панелей
	}
	w.on = on
	if on && w.stop == nil {
		w.stop = v.app.repaint(w, metaballsFrame, func() bool { return w.on })
	}
	if !on && w.stop != nil {
		w.stop()
		w.stop = nil
	}
	w.RequestPaint()
}

func (v *metaballsView) Unmount(_ ui.BuildContext, widget gui.Widget) {
	w := widget.(*metaballsWidget)
	if w.stop != nil {
		w.stop()
		w.stop = nil
	}
	if w.tex != nil {
		w.tex.Destroy()
		w.tex = nil
	}
}

func (w *metaballsWidget) Paint(p gui.Painter) {
	size := w.Rect().Size
	if !w.on || size.Width <= 0 || size.Height <= 0 {
		return
	}
	// Размер и общий отсчёт времени — и стеклу панелей: капли в панели
	// рисуются на тех же позициях окна, что и здесь.
	w.app.metaW, w.app.metaH = size.Width, size.Height
	lowW := max(int(size.Width/metaballsScale), 1)
	lowH := max(int(size.Height/metaballsScale), 1)
	if w.buf == nil || w.buf.Bounds().Dx() != lowW || w.buf.Bounds().Dy() != lowH {
		// NRGBA — прямой (не премультиплицированный) альфа-канал: конвейер
		// DrawImage трактует битмап как straight, и премноженный цвет давал
		// тёмную каёмку вокруг капель.
		w.buf = image.NewNRGBA(image.Rect(0, 0, lowW, lowH))
		if w.tex != nil {
			w.tex.Destroy()
			w.tex = nil
		}
	}
	if w.tex == nil {
		if tex, err := p.NewImage(w.buf); err == nil {
			w.tex = tex
		} else {
			return // текстуру не дали — кадр пропускаем, попробуем в следующий
		}
	}
	drawMetaballs(w.buf, w.t, time.Since(w.app.metaStart), size)
	if err := w.tex.Update(w.buf); err != nil {
		return
	}
	p.DrawImage(geometry.Rectangle{Size: size}, w.tex)
}

// metaballCenters — позиции капель: медленные лиссажу-петли, у каждой свой
// период и фаза; детерминированно от времени, поэтому кадры согласованы.
func metaballCenters(t time.Duration, w, h float32) [metaballsCount]geometry.Point {
	var out [metaballsCount]geometry.Point
	s := t.Seconds()
	spreadX, spreadY := w/4, h/4
	cx, cy := w/2, h/2
	for i := range out {
		a1 := 0.9 + 0.13*float64(i)
		a2 := 1.3 - 0.11*float64(i)
		ph := float64(i) * 1.05
		out[i] = geometry.Point{
			X: cx + float32(spreadX)*float32(math.Sin(s*a1+ph)),
			Y: cy + float32(spreadY)*float32(math.Sin(s*a2+ph*1.7)),
		}
	}
	return out
}

// drawMetaballs заполняет буфер полем: суммарная плотность капель вокруг
// пикселя порогом превращается в каплю с мягким краем, цвет — среднее
// по вкладам капель, альфа — не выше приглушённой: фон не должен спорить
// с текстом.
func drawMetaballs(buf *image.NRGBA, t Theme, elapsed time.Duration, size geometry.Size) {
	bounds := buf.Bounds()
	lowW, lowH := bounds.Dx(), bounds.Dy()
	centers := metaballCenters(elapsed, size.Width, size.Height)
	scale := float32(size.Width) / float32(lowW)
	// Радиусы капель — доля меньшей стороны; вес точки = r²/d².
	radii := [metaballsCount]float32{}
	for i := range radii {
		radii[i] = (0.16 - 0.012*float32(i)) * min(size.Width, size.Height)
	}
	// Палитра из акцента: сам акцент, приглушённый к фону и высветленный —
	// на светлой теме читается пастелью, на тёмной — глубоким свечением.
	palette := [][3]float32{
		accentF(t.Accent),
		accentF(mix(t.Accent, t.BG, 0.45)),
		accentF(mix(t.Accent, t.Text, 0.22)),
	}
	maxAlpha := float32(0.34)
	if t.Dark {
		maxAlpha = 0.30
	}
	bg := accentF(t.BG)
	for py := 0; py < lowH; py++ {
		for px := 0; px < lowW; px++ {
			x := (float32(px) + 0.5) * scale
			y := (float32(py) + 0.5) * scale
			field := float32(0)
			wr, wg, wb, wsum := float32(0), float32(0), float32(0), float32(0)
			for i := range centers {
				c := centers[i]
				dx, dy := x-c.X, y-c.Y
				d2 := dx*dx + dy*dy
				r2 := radii[i] * radii[i]
				f := r2 / (d2 + r2*0.02) // добавка к знаменателю — от деления на ноль
				field += f
				col := palette[i%len(palette)]
				wr += col[0] * f
				wg += col[1] * f
				wb += col[2] * f
				wsum += f
			}
			i := buf.PixOffset(px, py)
			a := smooth(metaballsEdge0, metaballsEdge1, field) * maxAlpha
			if a <= 0.002 {
				buf.Pix[i+3] = 0 // прозрачный пиксель: фон окна виден насквозь
				continue
			}
			// Цвет капли — среднее по вкладам; от ровного фона примешивается
			// четверть, чтобы края «полуразмыто» гасли, а не звенели. Цвет
			// прямой (не премультиплицированный) — альфа несёт прозрачность.
			rr := wr/wsum*0.78 + bg[0]*0.22
			gg := wg/wsum*0.78 + bg[1]*0.22
			bb := wb/wsum*0.78 + bg[2]*0.22
			buf.Pix[i+0] = byte(clamp01(rr) * 255)
			buf.Pix[i+1] = byte(clamp01(gg) * 255)
			buf.Pix[i+2] = byte(clamp01(bb) * 255)
			buf.Pix[i+3] = byte(clamp01(a) * 255)
		}
	}
}

// smooth — плавный переход 0…1 между edge0 и edge1 (smoothstep).
func smooth(edge0, edge1, x float32) float32 {
	t := clamp01((x - edge0) / (edge1 - edge0))
	return t * t * (3 - 2*t)
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// accentF — цвет в долях единицы.
func accentF(c color.Color) [3]float32 {
	r, g, b, _ := c.RGBA()
	return [3]float32{float32(r) / 65535, float32(g) / 65535, float32(b) / 65535}
}
