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

// Живой фон за содержимым окна: выбранная в настройках анимация (метаболлы,
// жизнь, портал, плазма, сфера) рисуется в буфер низкого разрешения и
// растягивается билинейно — отсюда «полуразмытость» без настоящих фильтров.
//
// Рисование идёт поверх ровного фона окна и под оболочкой; карточки, панель
// плеера и поля остаются непрозрачными, поэтому эффект виден в «бумаге»
// страницы и колонки и не мешает чтению. Стеклянные панели сэмплируют тот же
// буфер (App.metaBuf) — блюр под стеклом совпадает с фоном пиксель в пиксель.

const (
	// backgroundFrame — шаг анимации: 30 кадров в секунду. Медленно ползущие
	// стили на 21 кадре дёргались шагом в полградуса; 30 — плавность без
	// заметной цены. Поколение жизни реже (lifeFrame).
	backgroundFrame = 33 * time.Millisecond
	metaballsCount  = 6 // капель, как в референсе shadcn
	// metaballsScale — во сколько раз поле грубее экрана: 248×164 пикселей
	// поля на окно 1240×820. Мельче — ступеньки края не видны, дороже — CPU.
	metaballsScale = 5
	// metaballsEdge — где поле рождает каплю и где она уже плотная: между —
	// широкий мягкий край (около семи пикселей поля), он же прячет ступеньки
	// грубой сетки; «шейки» при сближении образуются сами: поля суммируются.
	metaballsEdge0 = 0.8
	metaballsEdge1 = 1.4
)

// backgroundView объявляет фон. Виджет стоит в дереве всегда: условные дети
// ломают согласование; при выключенной настройке таймер не идёт и рисовка
// пустая.
type backgroundView struct {
	ui.ViewBase[backgroundView]
	app *App
	t   Theme
}

func (a *App) background(t Theme) *backgroundView {
	v := &backgroundView{app: a, t: t}
	v.Self = v
	return v
}

// backgroundWidget — рисованная поверхность с живой текстурой: кадр стиля
// рисуется в буфер низкого разрешения и заливается в текстуру (Update до
// DrawImage — контракт graphics.Image).
type backgroundWidget struct {
	gui.WidgetBase
	app   *App
	t     Theme
	style string           // текущий стиль; bgFlat — ровный фон, рисовки нет
	st    *backgroundState // состояние стиля (жизнь, портал); nil — не нужен
	tex   graphics.Image
	buf   *image.NRGBA
	stop  func() // таймер анимации; nil — анимация стоит
	on    bool   // включён ли живой фон
}

func (v *backgroundView) Mount(_ ui.BuildContext) gui.Widget {
	return &backgroundWidget{app: v.app}
}

func (v *backgroundView) Update(_ ui.BuildContext, widget gui.Widget) {
	w := widget.(*backgroundWidget)
	w.t = v.t
	w.style = v.app.bgStyle()
	on := w.style != bgFlat
	if on && w.stop == nil && w.app.metaStart.IsZero() {
		w.app.metaStart = time.Now() // общий отсчёт времени и для стекла панелей
	}
	w.on = on
	if on && w.stop == nil {
		w.stop = v.app.repaint(w, backgroundFrame, func() bool { return w.on })
	}
	if !on && w.stop != nil {
		w.stop()
		w.stop = nil
	}
	w.RequestPaint()
}

func (v *backgroundView) Unmount(_ ui.BuildContext, widget gui.Widget) {
	w := widget.(*backgroundWidget)
	if w.stop != nil {
		w.stop()
		w.stop = nil
	}
	if w.tex != nil {
		w.tex.Destroy()
		w.tex = nil
	}
}

func (w *backgroundWidget) Paint(p gui.Painter) {
	size := w.Rect().Size
	if !w.on || size.Width <= 0 || size.Height <= 0 {
		return
	}
	if w.app.metaStart.IsZero() {
		w.app.metaStart = time.Now()
	}
	// Размер и общий отсчёт времени — и стеклу панелей: фон в панели рисуется
	// на тех же позициях окна, что и здесь. Буфер публикуется до рисовки:
	// стекло может собраться раньше первого кадра фона.
	w.app.metaW, w.app.metaH = size.Width, size.Height
	scale := bgScale(w.style)
	lowW := max(int(size.Width/scale), 1)
	lowH := max(int(size.Height/scale), 1)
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
	w.app.metaBuf, w.app.metaScale = w.buf, scale
	st := w.bgStateFor(w.style, size)
	elapsed := time.Since(w.app.metaStart)
	switch w.style {
	case bgMeta:
		drawMetaballs(w.buf, w.t, elapsed, size)
	case bgLife:
		if now := time.Now(); now.Sub(st.lifeLast) >= lifeFrame {
			st.lifeLast = now
			st.gen++
			lifeStep(st.life, st.lifeW, st.lifeH)
			lifeRadiate(st.life, st.gen) // поле не вымирает в пепел
		}
		// Плавность: тепло клеток ведётся на КАЖДОМ кадре — новорожденные
		// разгораются, умершие гаснут постепенно, поколения не «щёлкают».
		for i := range st.life {
			c := &st.life[i]
			if c.alive {
				c.heat += (1 - c.heat) * 0.3
			} else if c.heat > 0.01 {
				c.heat *= 0.93 // послесвечение тает около полусекунды
			}
		}
		clear(w.buf.Pix)
		drawLife(w.buf, w.t, st)
	case bgPortal:
		clear(w.buf.Pix)
		drawPortal(w.buf, w.t, elapsed)
	case bgPlasma:
		drawPlasma(w.buf, w.t, elapsed)
	case bgSphere:
		clear(w.buf.Pix)
		drawSphere(w.buf, w.t, elapsed)
	}
	if err := w.tex.Update(w.buf); err != nil {
		return
	}
	p.DrawImage(geometry.Rectangle{Size: size}, w.tex)
}

// bgStyle — выбранный в настройках стиль фона: неизвестное значение — ровный.
func (a *App) bgStyle() string {
	return bgStyleOf(a.settings.Get().Background)
}

// metaballCenters — позиции капель: медленные лиссажу-петли, у каждой свой
// период и фаза; детерминированно от времени, поэтому кадры согласованы.
func metaballCenters(t time.Duration, w, h float32) [metaballsCount]geometry.Point {
	var out [metaballsCount]geometry.Point
	s := t.Seconds()
	spreadX, spreadY := w/3.4, h/3.4 // капли гуляют почти по всему окну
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
		radii[i] = (0.18 - 0.013*float32(i)) * min(size.Width, size.Height)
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
