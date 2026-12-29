package appui

import (
	"image"
	"time"

	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/platform/graphics"
	"github.com/golang-gui/goui/ui"
)

// Стеклянная панель всплывающего окна. Фон под ней известен аналитически —
// ровный цвет и метаболлы, чьи центры живут в приложении (metaStart и размер
// окна). Поэтому «размытие под панелью» можно не делать фильтром: панель
// рисует поле капель в своих координатах окна (тех же центров, широкое мягкое
// гнездо) в низком разрешении и растягивает билинейно — получится ровно то,
// что было бы за стеклом, если бы его размыли. Поверх — плотный тон панели:
// итог непрозрачен, и текст читается.

const (
	glassScale  = 3             // во сколько раз буфер панели грубее панели
	glassTint   = 0.80          // доля тона панели поверх размытого фона
	glassEdge0  = 0.35          // широкое «размытое» гнездо капли
	glassEdge1  = 1.7
)

// glassRadius — скругление углов стеклянной панели, как у карточек.
var glassRadius = radii[stCard]

// glassPanelView объявляет стеклянную панель всплывающего окна.
type glassPanelView struct {
	ui.ViewBase[glassPanelView]
	app   *App
	t     Theme
	child ui.View
	scrim func() float64 // текущая прозрачность вуали — она затемняет и фон под стеклом
}

// glassPanel оборачивает содержимое всплывающего окна стеклом; scrim — вуаль,
// которая в этот момент затемняет фон под панелью.
func (a *App) glassPanel(t Theme, child ui.View, scrim func() float64) *glassPanelView {
	v := &glassPanelView{app: a, t: t, child: child, scrim: scrim}
	v.Self = v
	return v
}

// glassPanelWidget — панель: рамка без стиля, фон рисуется сама.
type glassPanelWidget struct {
	gui.WidgetBase
	app   *App
	t     Theme
	scrim func() float64
	tex   graphics.Image
	buf   *image.NRGBA
	stop  func() // таймер перерисовки; nil — анимация стоит
	on    bool   // метаболлы включены
}

func (w *glassPanelWidget) SetChild(child gui.Widget) {
	for _, old := range w.Children() {
		if old != child {
			w.RemoveChild(old)
		}
	}
	if child != nil && child.Parent() != w {
		w.WidgetBase.AddChild(w, child)
	}
}

func (v *glassPanelView) Mount(ctx ui.BuildContext) gui.Widget {
	w := &glassPanelWidget{app: v.app, t: v.t, scrim: v.scrim}
	w.SetLayoutManager(layout.NewFillLayout())
	on := v.app.settings.Get().MetaBalls
	if on {
		w.on = true
		w.stop = v.app.repaint(w, metaballsFrame, func() bool { return w.on })
	}
	ctx.SetState(w) // сам виджет — цель, в которую сборка ставит содержимое
	return w
}

func (v *glassPanelView) Update(ctx ui.BuildContext, widget gui.Widget) {
	w := widget.(*glassPanelWidget)
	w.t, w.scrim = v.t, v.scrim
	on := v.app.settings.Get().MetaBalls
	if on && w.stop == nil {
		w.on = true
		w.stop = v.app.repaint(w, metaballsFrame, func() bool { return w.on })
	}
	if !on && w.stop != nil {
		w.stop()
		w.stop = nil
	}
	w.on = on
	ctx.UpdateChild(w, v.child)
	w.RequestPaint()
}

func (v *glassPanelView) Unmount(_ ui.BuildContext, widget gui.Widget) {
	if w, ok := widget.(*glassPanelWidget); ok {
		if w.stop != nil {
			w.stop()
			w.stop = nil
		}
		if w.tex != nil {
			w.tex.Destroy()
			w.tex = nil
		}
	}
}

func (w *glassPanelWidget) Paint(p gui.Painter) {
	size := w.Rect().Size
	if size.Width <= 0 || size.Height <= 0 {
		return
	}
	// Кромка: рисуется под стеклом, по краю остаётся тонкая полоска.
	p.FillRoundRect(geometry.Rectangle{Size: size}, glassRadius,
		graphics.ColorOf(withAlpha(mix(w.t.Line, w.t.Accent, 0.35), 190)))
	lowW := max(int(size.Width/glassScale), 1)
	lowH := max(int(size.Height/glassScale), 1)
	if w.buf == nil || w.buf.Bounds().Dx() != lowW || w.buf.Bounds().Dy() != lowH {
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
			return
		}
	}
	scrimA := float32(0)
	if w.scrim != nil {
		scrimA = float32(w.scrim())
	}
	glassBackdrop(w.buf, w.t, time.Since(w.app.metaStart),
		geometry.Size{Width: w.app.metaW, Height: w.app.metaH},
		absOrigin(w), size, scrimA)
	if err := w.tex.Update(w.buf); err != nil {
		return
	}
	p.DrawImage(geometry.Rectangle{Size: size}, w.tex)
}

// absOrigin — левый верх виджета в координатах окна: сумма смещений всех
// предков (обход от самого виджета до корня).
func absOrigin(w gui.Widget) geometry.Point {
	var p geometry.Point
	for v := w; v != nil; v = v.Parent() {
		r := v.Rect()
		p.X += r.X
		p.Y += r.Y
	}
	return p
}

// glassBackdrop заполняет буфер панели размытым фоном: тон панели поверх
// капель тех же позиций окна, затемнённых вуалью. origin — левый верх панели
// в координатах окна; углы скруглены (вне скругления пиксели прозрачны).
func glassBackdrop(buf *image.NRGBA, t Theme, elapsed time.Duration, win geometry.Size,
	origin geometry.Point, size geometry.Size, scrimA float32) {
	bounds := buf.Bounds()
	lowW, lowH := bounds.Dx(), bounds.Dy()
	scale := size.Width / float32(lowW)
	centers := metaballCenters(elapsed, win.Width, win.Height)
	radii := [metaballsCount]float32{}
	for i := range radii {
		radii[i] = (0.16 - 0.012*float32(i)) * min(win.Width, win.Height)
	}
	palette := [][3]float32{
		accentF(t.Accent),
		accentF(mix(t.Accent, t.BG, 0.45)),
		accentF(mix(t.Accent, t.Text, 0.22)),
	}
	bg := accentF(t.BG)
	tint := accentF(t.Panel)
	dim := (1 - scrimA) * 0.85 // вуаль затемняет фон под стеклом
	rr := glassRadius / scale
	for py := 0; py < lowH; py++ {
		for px := 0; px < lowW; px++ {
			i := buf.PixOffset(px, py)
			lx := (float32(px) + 0.5) * scale
			ly := (float32(py) + 0.5) * scale
			wx, wy := origin.X+lx, origin.Y+ly
			if !inRoundRect(lx, ly, size.Width, size.Height, rr) {
				buf.Pix[i+3] = 0 // вне скругления панель прозрачна
				continue
			}
			field := float32(0)
			wr, wg, wb, wsum := float32(0), float32(0), float32(0), float32(0)
			for bi := range centers {
				c := centers[bi]
				dx, dy := wx-c.X, wy-c.Y
				d2 := dx*dx + dy*dy
				r2 := radii[bi] * radii[bi]
				f := r2 / (d2 + r2*0.02)
				field += f
				col := palette[bi%len(palette)]
				wr += col[0] * f
				wg += col[1] * f
				wb += col[2] * f
				wsum += f
			}
			// Размытая капля: широкое мягкое гнездо — стекло мутнее фона.
			blob := smooth(glassEdge0, glassEdge1, field) * (1 - scrimA*0.5)
			backR, backG, backB := bg[0]*dim, bg[1]*dim, bg[2]*dim
			if blob > 0 && wsum > 0 {
				k := blob * 0.85
				backR += (wr/wsum - backR) * k
				backG += (wg/wsum - backG) * k
				backB += (wb/wsum - backB) * k
			}
			// Плотный тон панели поверх размытого фона: текст читается.
			buf.Pix[i+0] = byte(clamp01(tint[0]*glassTint + backR*(1-glassTint)) * 255)
			buf.Pix[i+1] = byte(clamp01(tint[1]*glassTint + backG*(1-glassTint)) * 255)
			buf.Pix[i+2] = byte(clamp01(tint[2]*glassTint + backB*(1-glassTint)) * 255)
			buf.Pix[i+3] = 255
		}
	}
}

// inRoundRect — точка внутри скруглённого прямоугольника 0…w×0…h.
func inRoundRect(x, y, w, h, r float32) bool {
	if x < 0 || y < 0 || x > w || y > h {
		return false
	}
	cx := min(max(x, r), w-r)
	cy := min(max(y, r), h-r)
	dx, dy := x-cx, y-cy
	return dx*dx+dy*dy <= r*r
}
