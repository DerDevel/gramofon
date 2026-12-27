package appui

import (
	"time"

	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/ui"
)

// Бегущая строка: название, не поместившееся в ряд, не переносится на вторую
// строку и не режется многоточием — оно уезжает влево, пока курсор стоит над
// рядом, и возвращается на место, когда курсор уходит. Строки меню и списков
// остаются одной высоты при любой длине названия.
//
// Окно строки — виджет без рисовки со своей раскладкой: каждая строка текста
// мерится целиком, без предела ширины, и ставится со сдвигом; за краями окна
// её срезает обычная обрезка виджетов (ребёнок рисуется только внутри
// прямоугольника родителя). gui.ScrollView для этого не годится: его
// контроллер колеса забрал бы прокрутку у списка под ним.
const (
	marqueeSpeed = 40.0                   // пикселей в секунду
	marqueeDelay = 450 * time.Millisecond // курсор пришёл — текст сначала читается с начала
	marqueeHold  = 900 * time.Millisecond // дошли до конца — текст стоит и возвращается
	// marqueeGap — наложение строк окна. Отрицательное: у подписей GOUI
	// просторный межстрочный интервал (строка 16-го кегля — 30 px), и без
	// сдвига название и пояснение читаются как два абзаца.
	marqueeGap = -2.0
)

// marqueeLine — строка текста в окне: текст и имя стиля подписи.
type marqueeLine struct {
	text, style string
}

// line — строка бегущего текста: a.marquee(line(label, stMenuText), line(hint, stMenuHint)).
func line(text, style string) marqueeLine { return marqueeLine{text: text, style: style} }

// marqueeView — окно из одной или нескольких строк. Число строк в окне
// постоянно, пустая строка не занимает места: условные дети ломают согласование
// дерева. MainWeight(1) отдаёт окну оставшуюся ширину ряда.
type marqueeView struct {
	ui.ViewBase[marqueeView]
	app   *App
	lines []marqueeLine
	byRow bool // наведение сообщает ряд-кнопка (см. setHover), а не само окно
	st    *marqueeState
}

// marquee объявляет окно бегущей строки. В строке списка окно само замечает
// курсор над текстом.
func (a *App) marquee(lines ...marqueeLine) *marqueeView {
	v := &marqueeView{app: a, lines: lines}
	v.Self = v
	return v
}

// ofRow — окно в ряду-кнопке: наведением считается курсор над любой частью
// ряда, включая значок, и ряд сам сообщает о нём (OnHover(text.setHover)).
func (v *marqueeView) ofRow() *marqueeView {
	v.byRow = true
	return v
}

func (v *marqueeView) setHover(hover bool) {
	if v.st != nil {
		v.st.setHover(hover)
	}
}

// marqueeWidget — окно бегущей строки: рамка без рисовки со своей раскладкой.
// gui.LinearBox для этого не годится: его SetLayoutManager принимает только
// штатную линейную раскладку и молча игнорирует чужую.
type marqueeWidget struct {
	gui.WidgetBase
	lay *marqueeLayout
}

// ClipAll — подпись рисуется за пределами окна (она уезжает влево целиком),
// поэтому окно обязано клипать и себя, и всех потомков по своему
// распределению: без этого длинное название заливало бы соседние кнопки ряда.
func (w *marqueeWidget) ClipMode() gui.ClipMode { return gui.ClipAll }

func newMarqueeWidget() *marqueeWidget {
	w := &marqueeWidget{lay: &marqueeLayout{}}
	w.SetLayoutManager(w.lay)
	return w
}

func (w *marqueeWidget) AddChild(child gui.Widget) { w.WidgetBase.AddChild(w, child) }

// marqueeState живёт в смонтированном окне: раскладка со сдвигом и флаг
// «курсор над строкой». Объявление создаётся заново при каждой сборке ряда, а
// состояние переживает пересборку — иначе наведённая строка переставала бы
// ехать при каждом обновлении списка.
type marqueeState struct {
	app   *App
	box   *marqueeWidget
	lay   *marqueeLayout
	hover bool
	since time.Time // когда курсор пришёл: с этого отсчитываются паузы и ход
}

func (v *marqueeView) Mount(ctx ui.BuildContext) gui.Widget {
	box := newMarqueeWidget()
	st := &marqueeState{app: v.app, box: box, lay: box.lay}
	if !v.byRow {
		// Contains, а не Target: под курсором стоит сама подпись, а окно — её
		// родитель; ему приходит «курсор внутри».
		motion := gui.NewMotionEventController()
		motion.ConnectContainsHover(func(hover bool) { st.setHover(hover) })
		box.AddEventController(motion)
	}
	v.st = st
	ctx.SetState(st)
	return box
}

func (v *marqueeView) Update(ctx ui.BuildContext, _ gui.Widget) {
	st := ctx.State().(*marqueeState)
	v.st = st
	st.lay.blank = st.lay.blank[:0]
	children := make([]ui.View, 0, len(v.lines))
	for _, l := range v.lines {
		st.lay.blank = append(st.lay.blank, l.text == "")
		children = append(children, ui.Label(l.text).Style(l.style).WrapMode(gui.WrapNone))
	}
	ctx.UpdateChildren(st.box, children)
}

func (v *marqueeView) Unmount(ctx ui.BuildContext, _ gui.Widget) {
	v.app.marqueeRelease(ctx.State().(*marqueeState))
}

func (st *marqueeState) setHover(hover bool) {
	if st.hover == hover {
		return
	}
	st.hover, st.since = hover, time.Now()
	if hover {
		st.app.marqueeEngage(st)
		return
	}
	st.app.marqueeRelease(st)
	if st.lay.scroll(0) {
		st.box.RequestLayout()
	}
}

// advance — один шаг движущихся строк: пауза в начале, ход, выдержка в
// конце, возврат. Короткая строка останавливается раньше длинной: сдвиг
// ограничен её собственной не поместившейся частью.
func (st *marqueeState) advance() {
	travel := st.lay.travel()
	if !st.hover || travel <= 0 {
		// Текст помещается — ехать нечему. Флаг снимается, чтобы после смены
		// текста на более длинное новое наведение запустило строку заново.
		st.hover = false
		st.app.marqueeRelease(st)
		if st.lay.scroll(0) {
			st.box.RequestLayout()
		}
		return
	}
	offset, done := marqueeOffset(time.Since(st.since), travel)
	if done {
		st.since = time.Now() // цикл окончен — текст снова читается с начала
	}
	if st.lay.scroll(offset) {
		st.box.RequestLayout()
	}
}

// marqueeOffset — сдвиг через t после наведения: пауза в начале, ход, выдержка
// в конце; done — цикл окончен, текст возвращается к началу.
func marqueeOffset(t time.Duration, travel float32) (offset float32, done bool) {
	run := time.Duration(travel / marqueeSpeed * float32(time.Second))
	switch {
	case t < marqueeDelay:
	case t < marqueeDelay+run:
		offset = marqueeSpeed * float32(t-marqueeDelay) / float32(time.Second)
	case t < marqueeDelay+run+marqueeHold:
		offset = travel
	default:
		done = true
	}
	return offset, done
}

// marqueeEngage включает строку в число движущихся: один таймер на
// приложение ведёт все строки, над которыми стоит курсор.
func (a *App) marqueeEngage(st *marqueeState) {
	if a.marqueeActive == nil {
		a.marqueeActive = map[*marqueeState]struct{}{}
	}
	a.marqueeActive[st] = struct{}{}
	if a.marqueeTimer == nil {
		a.marqueeTimer = a.app.TickFunc(frame, func() {
			for st := range a.marqueeActive {
				st.advance()
			}
		})
	}
}

// marqueeRelease исключает строку; когда движущихся не осталось, таймер гаснет.
func (a *App) marqueeRelease(st *marqueeState) {
	delete(a.marqueeActive, st)
	if len(a.marqueeActive) == 0 && a.marqueeTimer != nil {
		a.marqueeTimer.Stop()
		a.marqueeTimer = nil
	}
}

// marqueeLayout — раскладка окна: строки мерятся без предела ширины и ставятся
// со сдвигом влево; ширина окна — та, что отвёл ряд.
type marqueeLayout struct {
	blank  []bool // пустые строки: не занимают места
	sizes  []geometry.Size
	offset float32
	view   float32 // ширина окна из последней раскладки
}

// measure — размеры строк целиком и окно по содержимому.
func (l *marqueeLayout) measure(children []layout.Child) geometry.Size {
	sizes := make([]geometry.Size, len(children))
	size := geometry.Size{}
	for i, child := range children {
		if i < len(l.blank) && l.blank[i] {
			continue
		}
		sizes[i] = child.Measure(layout.Unbounded()).Size
		size.Width = max(size.Width, sizes[i].Width)
		if size.Height > 0 {
			size.Height += marqueeGap
		}
		size.Height += sizes[i].Height
	}
	l.sizes = sizes
	return size
}

func (l *marqueeLayout) Measure(children []layout.Child, c layout.Constraint) layout.Measurement {
	size := l.measure(children)
	// Без предела (первый проход линейной раскладки) — ширина по содержимому;
	// иначе окно занимает всё, что ему отвели, и курсор над пустотой справа
	// от короткого названия тоже считается наведением.
	if c.Max.Width < layout.Inf {
		size.Width = c.Max.Width
	}
	return layout.Measured(c.Clamp(size))
}

func (l *marqueeLayout) Arrange(children []layout.Child, rect geometry.Rectangle) {
	if len(l.sizes) != len(children) {
		l.measure(children)
	}
	l.view = rect.Width
	y := rect.Y
	for i, child := range children {
		if i < len(l.blank) && l.blank[i] {
			child.Arrange(geometry.Rectangle{Pos: geometry.Point{X: rect.X, Y: y}})
			continue
		}
		size := l.sizes[i]
		// Сдвиг ограничен не поместившейся частью самой строки: короткая
		// останавливается раньше и не уезжает целиком.
		shift := min(l.offset, max(0, size.Width-rect.Width))
		child.Arrange(geometry.Rectangle{Pos: geometry.Point{X: rect.X - shift, Y: y}, Size: size})
		y += size.Height + marqueeGap
	}
}

// travel — насколько далеко уходит самая длинная строка.
func (l *marqueeLayout) travel() float32 {
	travel := float32(0)
	for i, size := range l.sizes {
		if i < len(l.blank) && l.blank[i] {
			continue
		}
		travel = max(travel, size.Width-l.view)
	}
	return travel
}

// scroll задаёт сдвиг и сообщает, изменился ли он.
func (l *marqueeLayout) scroll(offset float32) bool {
	if l.offset == offset {
		return false
	}
	l.offset = offset
	return true
}

// ---- Растяжка слота строки --------------------------------------------------

// stretchView отдаёт ребёнку всю ширину, которую отвели родителю, даже когда
// родитель мерит его свободно (Loose): строка списка мерит слоты по
// содержимому, и текстовый блок обнимал короткое название — хвост строки
// (длительность, кнопки) прижимался к концу названия вместо правого края.
type stretchView struct {
	ui.ViewBase[stretchView]
	child ui.View
}

// stretch растягивает единственного ребёнка на отведённую ширину.
func stretch(child ui.View) *stretchView {
	v := &stretchView{child: child}
	v.Self = v
	return v
}

type stretchWidget struct {
	gui.WidgetBase
}

func (w *stretchWidget) SetChild(child gui.Widget) {
	for _, old := range w.Children() {
		if old != child {
			w.RemoveChild(old)
		}
	}
	if child != nil && child.Parent() != w {
		w.WidgetBase.AddChild(w, child)
	}
}

type stretchLayout struct{}

func (stretchLayout) Measure(children []layout.Child, c layout.Constraint) layout.Measurement {
	if len(children) == 0 || c.Max.Width >= layout.Inf {
		return layout.Measured(c.Clamp(geometry.Size{}))
	}
	width := geometry.Size{Width: c.Max.Width}
	return children[0].Measure(layout.Constraint{Min: width, Max: geometry.Size{Width: width.Width, Height: c.Max.Height}}).Constrain(c)
}

func (stretchLayout) Arrange(children []layout.Child, rect geometry.Rectangle) {
	if len(children) > 0 {
		children[0].Arrange(rect)
	}
}

func (*stretchView) Mount(ctx ui.BuildContext) gui.Widget {
	w := &stretchWidget{}
	w.SetLayoutManager(stretchLayout{})
	ctx.SetState(w)
	return w
}

func (v *stretchView) Update(ctx ui.BuildContext, _ gui.Widget) {
	ctx.UpdateChild(ctx.State().(*stretchWidget), v.child)
}

func (*stretchView) Unmount(ui.BuildContext, gui.Widget) {}
