package appui

import (
	"image"

	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/platform/graphics"
	"github.com/golang-gui/goui/ui"
)

// Стеклянная панель всплывающего окна. Живой фон рисуется в общий буфер
// низкого разрешения (App.metaBuf — тот же, что на экране за панелью).
// Панель сэмплирует этот буфер билинейно с шагом в ячейку буфера —
// получается ровно то, что было бы за стеклом, если бы его размыли, — и
// накрывает плотным тоном панели: итог непрозрачен, и текст читается.
// Работает для любого стиля фона (метаболлы, жизнь, портал, плазма, сфера).

const (
	glassScale = 3    // во сколько раз буфер панели грубее панели
	glassTint  = 0.80 // доля тона панели поверх размытого фона
)

// glassRadius — скругление углов стеклянной панели: крупнее, у карточек,
// чтобы окно читалось «плавающим», а не вросшим в фон.
const glassRadius = 24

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
	on    bool   // живой фон включён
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
	if on := v.app.bgStyle() != bgFlat; on {
		w.on = true
		w.stop = v.app.repaint(w, backgroundFrame, func() bool { return w.on })
	}
	ctx.SetState(w) // сам виджет — цель, в которую сборка ставит содержимое
	return w
}

func (v *glassPanelView) Update(ctx ui.BuildContext, widget gui.Widget) {
	w := widget.(*glassPanelWidget)
	w.t, w.scrim = v.t, v.scrim
	on := v.app.bgStyle() != bgFlat
	if on && w.stop == nil {
		w.on = true
		w.stop = v.app.repaint(w, backgroundFrame, func() bool { return w.on })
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
	// Кромка: рисуется под стеклом, по краю остаётся тонкая полоска — маска
	// картинки на два пикселя уже радиуса кромки.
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
	meta, metaScale := w.app.metaBuf, w.app.metaScale
	glassBackdrop(w.buf, w.t, meta, metaScale, absOrigin(w), size, scrimA)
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

// glassBackdrop заполняет буфер панели размытым фоном: девять билинейных
// сэмплов общего буфера живого фона (шаг — в ячейку буфера, Premultiplied
// усреднение без тёмных ореолов), сэмпл кладётся на ровный фон, затемнённый
// вуалью, поверх — плотный тон панели. origin — левый верх панели
// в координатах окна; углы скруглены (вне скругления пиксели прозрачны).
// Буфер фона может ещё не существовать (панель открылась раньше первого
// кадра) — тогда под тоном просто ровный фон.
func glassBackdrop(buf *image.NRGBA, t Theme, meta *image.NRGBA, metaScale float32,
	origin geometry.Point, size geometry.Size, scrimA float32) {
	bounds := buf.Bounds()
	lowW, lowH := bounds.Dx(), bounds.Dy()
	scale := size.Width / float32(lowW)
	bg := accentF(t.BG)
	tint := accentF(t.Panel)
	dim := (1 - scrimA) * 0.85 // вуаль затемняет фон под стеклом
	rr := (glassRadius - 2) / scale
	mw, mh := 0, 0
	if meta != nil {
		mw, mh = meta.Bounds().Dx(), meta.Bounds().Dy()
	}
	for py := 0; py < lowH; py++ {
		for px := 0; px < lowW; px++ {
			i := buf.PixOffset(px, py)
			lx := (float32(px) + 0.5) * scale
			ly := (float32(py) + 0.5) * scale
			if !inRoundRect(lx, ly, size.Width, size.Height, rr) {
				buf.Pix[i+3] = 0 // вне скругления панель прозрачна
				continue
			}
			// Размытый фон: сетка 3×3 сэмплов с шагом в ячейку буфера.
			var pmR, pmG, pmB, pa float32
			if meta != nil && mw > 0 && mh > 0 {
				for dy := float32(-1); dy <= 1; dy++ {
					for dx := float32(-1); dx <= 1; dx++ {
						r, g, b, a := sampleMeta(meta, mw, mh, metaScale, origin.X+lx+dx*metaScale, origin.Y+ly+dy*metaScale)
						pmR += r
						pmG += g
						pmB += b
						pa += a
					}
				}
				pmR, pmG, pmB, pa = pmR/9, pmG/9, pmB/9, pa/9
			}
			// Сэмпл поверх ровного фона: цвет прямой = премульт/альфа,
			// композит с BG считается в премультиплицированной форме.
			backR, backG, backB := bg[0]*dim, bg[1]*dim, bg[2]*dim
			if pa > 1.0/255 {
				// pmR уже «цвет×альфа», поэтому композит — без деления.
				backR = dim * (bg[0]*(1-pa) + pmR)
				backG = dim * (bg[1]*(1-pa) + pmG)
				backB = dim * (bg[2]*(1-pa) + pmB)
			}
			// Плотный тон панели поверх размытого фона: текст читается.
			buf.Pix[i+0] = byte(clamp01(tint[0]*glassTint+backR*(1-glassTint)) * 255)
			buf.Pix[i+1] = byte(clamp01(tint[1]*glassTint+backG*(1-glassTint)) * 255)
			buf.Pix[i+2] = byte(clamp01(tint[2]*glassTint+backB*(1-glassTint)) * 255)
			buf.Pix[i+3] = 255
		}
	}
}

// sampleMeta — билинейный сэмпл буфера фона в точке окна (wx, wy); возвращает
// премультиплицированные каналы и альфу — усреднение без тёмных ореолов.
func sampleMeta(meta *image.NRGBA, mw, mh int, metaScale float32, wx, wy float32) (float32, float32, float32, float32) {
	fx := wx/metaScale - 0.5
	fy := wy/metaScale - 0.5
	x0 := max(int(fx), 0)
	y0 := max(int(fy), 0)
	x0, y0 = min(x0, mw-1), min(y0, mh-1)
	fx -= float32(x0)
	fy -= float32(y0)
	x1, y1 := min(x0+1, mw-1), min(y0+1, mh-1)
	// Прямой альфа-буфер переводится в премультиплицированный на лету.
	s := func(x, y int) (float32, float32, float32, float32) {
		i := meta.PixOffset(x, y)
		a := float32(meta.Pix[i+3]) / 255
		return float32(meta.Pix[i+0]) / 255 * a, float32(meta.Pix[i+1]) / 255 * a,
			float32(meta.Pix[i+2]) / 255 * a, a
	}
	r00, g00, b00, a00 := s(x0, y0)
	r10, g10, b10, a10 := s(x1, y0)
	r01, g01, b01, a01 := s(x0, y1)
	r11, g11, b11, a11 := s(x1, y1)
	lerp := func(a, b, k float32) float32 { return a + (b-a)*k }
	return lerp(lerp(r00, r10, fx), lerp(r01, r11, fx), fy),
		lerp(lerp(g00, g10, fx), lerp(g01, g11, fx), fy),
		lerp(lerp(b00, b10, fx), lerp(b01, b11, fx), fy),
		lerp(lerp(a00, a10, fx), lerp(a01, a11, fx), fy)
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
