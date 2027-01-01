package appui

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/core/signal"
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/icon/svg"
	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/platform/events"
	"github.com/golang-gui/goui/platform/graphics"
	"github.com/golang-gui/goui/platform/typography"
	"github.com/golang-gui/goui/style"
	"github.com/golang-gui/goui/ui"
	wui "github.com/golang-gui/goui/widgets/ui"

	"gramofon/internal/covers"
	"gramofon/internal/domain"
)

func brush(c color.Color) graphics.Color { return graphics.ColorOf(c) }

// in — одинаковые отступы со всех сторон.
func in(v float32) geometry.Insets { return geometry.Insets{Left: v, Top: v, Right: v, Bottom: v} }

// canvasWidget рисует содержимое кистью окна; перерисовывается, когда
// объявление меняется (Update вызывает RequestPaint).
type canvasWidget struct {
	gui.WidgetBase
	draw gui.DrawFunc
}

func (w *canvasWidget) Paint(p gui.Painter) {
	if size := w.Rect().Size; w.Visible() && w.draw != nil && size.Width > 0 && size.Height > 0 {
		w.draw(p, size)
	}
}

func (w *canvasWidget) Snapshot() gui.WidgetInfo {
	info := w.WidgetBase.Snapshot()
	info.Role = gui.RoleImage
	return info
}

// canvasView — рисуемая поверхность без собственного размера.
type canvasView struct {
	ui.ViewBase[canvasView]
	draw gui.DrawFunc
}

// canvas объявляет рисуемую область; размер задаётся модификаторами layout.
func canvas(drawFunc gui.DrawFunc) *canvasView {
	v := &canvasView{draw: drawFunc}
	v.Self = v
	return v
}

func (*canvasView) Mount(ui.BuildContext) gui.Widget    { return &canvasWidget{} }
func (*canvasView) Unmount(ui.BuildContext, gui.Widget) {}

func (v *canvasView) Update(_ ui.BuildContext, widget gui.Widget) {
	w := widget.(*canvasWidget)
	w.draw = v.draw
	w.RequestPaint()
}

// sliderWidget — полоса позиции: тонкая дорожка, заполнение до текущего
// значения и ручка на hover; клик или перетаскивание задают новое значение.
// Над полосой позиции может жить плавающий индикатор времени (label): чернильная
// пилюля над курсором показывает, на какое время попадёт перемотка.
type sliderWidget struct {
	gui.WidgetBase
	value    func() float64
	commit   func(float64)
	track    graphics.Color
	fill     graphics.Color
	hover    bool
	dragging bool
	preview  float64
	hoverX   float32              // курсор над полосой — для индикатора времени
	label    func(float64) string // nil — индикатора нет

	playing func() bool // пока играет, полоса перерисовывается каждый кадр
	stop    func()      // останавливает перерисовку при размонтировании

	// Текстовый макет индикатора: pango-макеты дороги, поэтому живут между
	// кадрами и пересоздаются только со сменой текста (раз в секунду хода).
	tipText   string
	tipLayout typography.TextLayout
}

const sliderInset = 8

func newSliderWidget() *sliderWidget {
	w := new(sliderWidget)
	w.SetCursor(gui.CursorPointing)
	fraction := func(x float32) float64 {
		width := w.Rect().Width - 2*sliderInset
		if width <= 0 {
			return 0
		}
		return min(max(float64((x-sliderInset)/width), 0), 1)
	}
	motion := gui.NewMotionEventController()
	motion.ConnectHover(func(hover bool) { w.hover = hover; w.RequestPaint() })
	// Позиция курсора — для плавающего индикатора: пересрисовка только когда
	// он уже виден (наведение или перетаскивание).
	motion.ConnectMotion(func(_ gui.EventContext, info gui.MotionInfo) {
		w.hover = true
		if (w.hover || w.dragging) && info.Position.X != w.hoverX {
			w.hoverX = info.Position.X
			w.RequestPaint()
		}
	})
	drag := gui.NewDragEventController()
	drag.SetThreshold(2)
	drag.ConnectBegin(func(_ gui.EventContext, info gui.DragInfo) {
		w.dragging, w.preview = true, fraction(info.Position.X)
		w.RequestPaint()
	})
	drag.ConnectUpdate(func(_ gui.EventContext, info gui.DragInfo) {
		w.preview = fraction(info.Position.X)
		w.RequestPaint()
	})
	drag.ConnectEnd(func(_ gui.EventContext, info gui.DragInfo) {
		w.dragging = false
		if w.commit != nil {
			w.commit(fraction(info.Position.X))
		}
	})
	drag.ConnectCanceled(func(gui.GestureCancelReason) { w.dragging = false; w.RequestPaint() })
	click := gui.NewClickEventController()
	click.ConnectClicked(func(ctx gui.EventContext, info gui.ClickInfo) {
		ctx.StopPropagation()
		if w.commit != nil {
			w.commit(fraction(info.Position.X))
		}
	})
	w.AddEventController(motion)
	w.AddEventController(drag)
	w.AddEventController(click)
	return w
}

func (w *sliderWidget) current() float64 {
	if w.dragging {
		return w.preview
	}
	if w.value != nil {
		return min(max(w.value(), 0), 1)
	}
	return 0
}

// dropLayout выпускает текстовый макет индикатора — при размонтировании и
// перед заменой; pango-макет обязан пережить свой контекст.
func (w *sliderWidget) dropLayout() {
	if w.tipLayout != nil {
		w.tipLayout.Destroy()
		w.tipLayout = nil
		w.tipText = ""
	}
}

// tipLayoutFor отдаёт макет для текста, пересоздавая его при смене текста.
// Стиль — у тоста: чернильная пилюля с текстом в цвет фона окна, 14-й кегль —
// индикатор читается тем же языком, что и короткие сообщения приложения.
func (w *sliderWidget) tipLayoutFor(text string) typography.TextLayout {
	if w.tipLayout != nil && w.tipText == text {
		return w.tipLayout
	}
	w.dropLayout()
	if gui.App == nil || gui.App.Typography() == nil {
		return nil
	}
	s := gui.ResolveStyle(stToastText, "", style.Normal)
	family, _ := s.FontFamily()
	size, _ := s.FontSize()
	foreground, _ := s.ForegroundColor()
	weight, _ := s.FontWeight()
	layout, err := gui.App.Typography().NewTextLayout(text, typography.TextFormat{
		Font:      typography.FontInfo{Family: family, Size: size, Weight: typography.FontWeight(weight)},
		WrapMode:  typography.WrapNone,
		TextColor: foreground,
	}, 200, 40)
	if err != nil {
		return nil
	}
	w.tipText, w.tipLayout = text, layout
	return w.tipLayout
}

func (w *sliderWidget) Paint(p gui.Painter) {
	size := w.Rect().Size
	v := w.current()
	active := w.hover || w.dragging
	h := float32(4)
	if active {
		h = 6
	}
	y := (size.Height - h) / 2
	x0, width := float32(sliderInset), size.Width-2*sliderInset
	p.FillRoundRect(geometry.Rect(x0, y, width, h), h/2, w.track)
	if v > 0 {
		p.FillRoundRect(geometry.Rect(x0, y, max(width*float32(v), h), h), h/2, w.fill)
	}
	// Доля под курсором: ручка и пузырь держатся её, пока полоса активна.
	hover := float64(fractionAt(w.hoverX, x0, width))
	if active {
		// Ручка следует за курсором у полосы позиции: иначе пузырь называет
		// одно время, а подсвеченная точка стоит на playhead — перемотка
		// «врёт по длине». Громкость (без подписи) держит ручку на значении.
		grip := v
		if w.label != nil && !w.dragging {
			grip = hover
		}
		p.FillEllipse(geometry.Point{X: x0 + width*float32(grip), Y: size.Height / 2}, 7, 7, w.fill)
	}
	// Плавающий индикатор времени: чернильная пилюля над курсором. При
	// перетаскивании показывает предпросмотр, при наведении — время под
	// курсором. Рисуется за пределами полосы — предки её не клипают.
	if w.label == nil || !active {
		return
	}
	fraction := hover
	if w.dragging {
		fraction = v
	}
	text := w.label(fraction)
	if text == "" {
		return
	}
	layout := w.tipLayoutFor(text)
	if layout == nil {
		return
	}
	tw, th := layout.MeasureSize()
	padX, padY := float32(10), float32(4)
	bw, bh := tw+2*padX, th+2*padY
	bx := x0 + width*float32(fraction) - bw/2
	bx = min(max(bx, x0), x0+width-bw) // не вылетает за края полосы
	by := -bh - 6
	pill := gui.ResolveStyle(stToast, "", style.Normal)
	if fill, ok := pill.BackgroundColor(); ok {
		p.FillRoundRect(geometry.Rect(bx, by, bw, bh), bh/2, graphics.ColorOf(fill))
	}
	p.DrawTextLayout(geometry.Point{X: bx + padX, Y: by + padY}, layout)
}

// fractionAt — доля 0…1 по координате курсора внутри полосы.
func fractionAt(x, x0, width float32) float32 {
	if width <= 0 {
		return 0
	}
	return min(max((x-x0)/width, 0), 1)
}

// sliderView объявляет полосу: value — доля 0…1, commit вызывается при отпускании.
type sliderView struct {
	ui.ViewBase[sliderView]
	app     *App
	value   func() float64
	commit  func(float64)
	playing func() bool // nil — статика; иначе полоса живёт, пока играет
	track   color.Color
	fill    color.Color
	label   func(float64) string // nil — без плавающего индикатора (громкость)
}

// slider — полоса в цветах темы: дорожка как hover, заполнение акцентом.
// playing включает живой ход: пока она истинна, полоса перерисовывается
// каждые sliderFrame, а value может extrapolировать время между событиями плеера.
// label, если задан, включает плавающий индикатор над курсором: время у
// полосы позиции. Аргумент — доля 0…1 (при перетаскивании — предпросмотр).
func (a *App) slider(value func() float64, commit func(float64), t Theme, playing func() bool,
	label ...func(float64) string) *sliderView {
	v := &sliderView{app: a, value: value, commit: commit, playing: playing, track: t.Hover, fill: t.Accent}
	if len(label) > 0 {
		v.label = label[0]
	}
	v.Self = v
	return v
}

func (*sliderView) Mount(ui.BuildContext) gui.Widget { return newSliderWidget() }

func (v *sliderView) Unmount(_ ui.BuildContext, widget gui.Widget) {
	w := widget.(*sliderWidget)
	if w.stop != nil {
		w.stop()
	}
	w.dropLayout()
}

func (v *sliderView) Update(_ ui.BuildContext, widget gui.Widget) {
	w := widget.(*sliderWidget)
	w.value, w.commit, w.track, w.fill, w.playing, w.label = v.value, v.commit, brush(v.track), brush(v.fill), v.playing, v.label
	if v.playing != nil && w.stop == nil {
		w.stop = v.app.repaint(w, sliderFrame, func() bool { return w.playing != nil && w.playing() })
	}
	w.RequestPaint()
}

// ---- Вуаль диалога ---------------------------------------------------------

// scrimWidget — затемнение под диалогом; щелчок по нему закрывает диалог.
// Прозрачность анимируется, поэтому рисуется вручную, а не стилем: alpha —
// доля чёрного, 0…1.
type scrimWidget struct {
	gui.WidgetBase
	alpha   func() float64
	onClick func()
}

func newScrimWidget() *scrimWidget {
	w := new(scrimWidget)
	click := gui.NewClickEventController()
	click.ConnectClicked(func(ctx gui.EventContext, _ gui.ClickInfo) {
		ctx.StopPropagation()
		if w.onClick != nil {
			w.onClick()
		}
	})
	w.AddEventController(click)
	return w
}

func (w *scrimWidget) Paint(p gui.Painter) {
	size := w.Rect().Size
	a := 0.0
	if w.alpha != nil {
		a = min(max(w.alpha(), 0), 1)
	}
	if size.Width > 0 && size.Height > 0 && a > 0 {
		p.FillRect(geometry.Rectangle{Size: size}, graphics.RGBA(0, 0, 0, uint8(a*255+.5)))
	}
}

// scrimView — вуаль с анимируемой прозрачностью.
type scrimView struct {
	ui.ViewBase[scrimView]
	alpha   func() float64
	onClick func()
}

func scrim(alpha func() float64, onClick func()) *scrimView {
	v := &scrimView{alpha: alpha, onClick: onClick}
	v.Self = v
	return v
}

func (*scrimView) Mount(ui.BuildContext) gui.Widget    { return newScrimWidget() }
func (*scrimView) Unmount(ui.BuildContext, gui.Widget) {}

func (v *scrimView) Update(_ ui.BuildContext, widget gui.Widget) {
	w := widget.(*scrimWidget)
	w.alpha, w.onClick = v.alpha, v.onClick
	w.RequestPaint()
}

// ---- Составные элементы «Волны» ------------------------------------------

// plainButton — кнопка приложения: щелчок мыши не забирает фокус, поэтому
// пробел после любого клика остаётся у плеера (см. focusGuard). С клавиатуры
// кнопка доступна через Tab и нажимается Enter или пробелом.
func plainButton() *ui.ButtonView { return ui.Button().FocusOnPointer(false) }

// rowButton — кнопка, содержимое которой занимает всю её ширину. Штатная
// кнопка центрирует содержимое, и строки колонки слева выстраивались
// лесенкой: у каждой своё расстояние от края. Здесь содержимое — строка со
// значком и текстом, прижатая влево замыкающей растяжкой.
type rowButtonView struct {
	ui.ViewBase[rowButtonView]
	child   ui.View
	onClick func()
	onHover func(bool) // курсор пришёл на строку или ушёл с неё
	padding geometry.Insets
}

// rowButtonState живёт в смонтированном виджете: объявление кнопки создаётся
// заново при каждой сборке, и замыкание клика должно видеть свежий обработчик.
type rowButtonState struct {
	onClick func()
	onHover func(bool)
	click   signal.Handle
	hover   signal.Handle
}

func rowButton() *rowButtonView {
	v := &rowButtonView{}
	v.Self = v
	return v
}

func (v *rowButtonView) Content(content ui.View) *rowButtonView {
	v.child = content
	return v
}

func (v *rowButtonView) OnClick(fn func()) *rowButtonView {
	v.onClick = fn
	return v
}

// OnHover — курсор над строкой: строка меню так сообщает бегущему тексту,
// что его читают, — наведением считается вся строка, включая значок.
func (v *rowButtonView) OnHover(fn func(bool)) *rowButtonView {
	v.onHover = fn
	return v
}

func (v *rowButtonView) Paddings(padding geometry.Insets) *rowButtonView {
	v.padding = padding
	return v
}

func (*rowButtonView) Mount(ctx ui.BuildContext) gui.Widget {
	b := gui.NewButton()
	b.SetLayoutManager(layout.NewFillLayout())
	st := &rowButtonState{}
	st.click = b.ConnectClicked(func() {
		if st.onClick != nil {
			st.onClick()
		}
	})
	motion := gui.NewMotionEventController()
	st.hover = motion.ConnectContainsHover(func(hover bool) {
		if st.onHover != nil {
			st.onHover(hover)
		}
	})
	b.AddEventController(motion)
	ctx.SetState(st)
	return b
}

func (v *rowButtonView) Update(ctx ui.BuildContext, widget gui.Widget) {
	b := widget.(*gui.Button)
	st := ctx.State().(*rowButtonState)
	st.onClick, st.onHover = v.onClick, v.onHover
	b.SetPadding(v.padding)
	ctx.UpdateChild(b, v.child)
}

func (*rowButtonView) Unmount(ctx ui.BuildContext, _ gui.Widget) {
	st, _ := ctx.State().(*rowButtonState)
	if st == nil {
		return
	}
	for _, handle := range []signal.Handle{st.click, st.hover} {
		if handle != nil {
			handle.Disconnect()
		}
	}
}

// iconButton — круглая кнопка с одним значком.
func (a *App) iconButton(source *svg.Source, size, box float32, style, label string, fn func()) *ui.ButtonView {
	return plainButton().Content(ui.Icon(source).Size(size).Style(style)).
		Style(stIconButton).Tooltip(label).Padding(0).
		MinSize(box, box).MaxSize(box, box).OnClick(fn)
}

// chip — пилюля-переключатель; выбранная — та же чёрная пилюля 6×17
// (button-pill-dark), как у кнопок; выбор подчёркивается заливкой, не весом.
func (a *App) chip(label string, selected bool, fn func()) ui.View {
	textStyle, pillStyle := stChipText, stChip
	if selected {
		textStyle, pillStyle = stChipOnText, stChipOn
	}
	return plainButton().Content(ui.Label(label).Style(textStyle)).
		Style(pillStyle).Paddings(geometry.Insets{Left: 17, Right: 17, Top: 6, Bottom: 6}).MinHeight(34).OnClick(fn)
}

// button — кнопка с текстом: основная — чёрная пилюля 6×17 вокруг 16-го
// кегля (button-pill-dark), вторичная — контурная той же формы.
func button(label string, primary bool, fn func()) ui.View {
	textStyle, boxStyle := stGhostText, stGhost
	if primary {
		textStyle, boxStyle = stOnAccent, stButton
	}
	return plainButton().Content(ui.Label(label).Style(textStyle)).
		Style(boxStyle).Paddings(geometry.Insets{Left: 17, Right: 17, Top: 6, Bottom: 6}).MinHeight(40).OnClick(fn)
}

// dropArg превращает действие без аргумента в обработчик отправки поля.
func dropArg(fn func()) func(string) { return func(string) { fn() } }

// inputField — поле ввода-пилюля со значком; текст живёт в state.
func inputField(icon *svg.Source, placeholder string, state *ui.State[string], submit func(string)) *ui.BoxView {
	return field(icon, placeholder, state, submit, false, nil)
}

// liveField — то же, но сообщающее о каждом изменении текста: поле поиска
// так ищет во время набора.
func liveField(icon *svg.Source, placeholder string, state *ui.State[string], submit func(string), onText func(string)) *ui.BoxView {
	return field(icon, placeholder, state, submit, false, onText)
}

// secretField — то же для паролей: символы скрыты.
func secretField(state *ui.State[string], submit func(string)) *ui.BoxView {
	return field(nil, "", state, submit, true, nil)
}

func field(icon *svg.Source, placeholder string, state *ui.State[string], submit func(string), obscured bool, onText func(string)) *ui.BoxView {
	items := make([]ui.View, 0, 2)
	if icon != nil {
		items = append(items, ui.Icon(icon).Size(18).Style(stIcon))
	}
	input := ui.TextInput().Placeholder(placeholder).BindText(state).Obscured(obscured).MainWeight(1).
		OnSubmit(func() {
			if submit != nil {
				submit(state.Peek())
			}
		})
	if onText != nil {
		// OnText заменяет запись текста в состояние, которую делает BindText.
		// Запись нельзя терять: по состоянию поле восстанавливает текст при
		// перестройке страницы и по нему работает Enter — иначе набранный текст
		// исчезал, как только поиск показывал результаты.
		input.OnText(func(text string) {
			state.Set(text)
			onText(text)
		})
	}
	items = append(items, input)
	return ui.HBox(items...).Spacing(12).CrossAlign(layout.CrossCenter).Style(stInput).
		Paddings(geometry.Insets{Left: 15, Right: 15, Top: 6, Bottom: 6}).MinHeight(44)
}

// eyebrow — фирменный заголовок раздела (section-eyebrow-lockup из DESIGN.md):
// оранжевая плашка-маркер вплотную к разреженной заглавной надписи в slate.
func eyebrow(title string) ui.View {
	return ui.HBox(
		ui.HBox().Style(stAccentBar).MinSize(8, 26).MaxSize(8, 26),
		ui.Label(strings.ToUpper(title)).Style(stH2),
	).Spacing(8).CrossAlign(layout.CrossCenter)
}

// section — заголовок раздела с действием справа.
func section(title string, trailing ...ui.View) ui.View {
	head := []ui.View{eyebrow(title), ui.HBox().MainWeight(1)}
	return ui.HBox(append(head, trailing...)...).Spacing(12).CrossAlign(layout.CrossCenter)
}

// cover — обложка трека заданного размера; когда настоящая обложка
// загрузится, coverRev изменится и все строки перерисуются. Маленьким
// обложкам (строки списка, панель плеера) берётся уменьшенная копия: у неё
// скругление заметное, а не три пикселя, как было бы у большой.
func (a *App) cover(t domain.Track, size float32) ui.View {
	a.coverRev.Get()
	img := a.covers.Get(t, a.coversChanged)
	if size <= covers.ThumbSide {
		img = a.covers.Small(t)
	}
	return ui.Image(img).ContentSize(size, size)
}

// coverEvery — как часто интерфейс узнаёт о новых обложках.
const coverEvery = 120 * time.Millisecond

// coversChanged приходит из потока обложек после каждой найденной. Странице
// достаточно узнавать об этом реже: на длинный список обложки приходят
// десятками в секунду, и перестраивать его под каждую значило бы перестраивать
// непрерывно. Первое напоминание ставит таймер, остальные ждут его.
func (a *App) coversChanged() {
	if !a.coversPending.CompareAndSwap(false, true) {
		return
	}
	time.AfterFunc(coverEvery, func() {
		a.coversPending.Store(false)
		if a.closed.Load() {
			return // окно уже закрыто
		}
		a.post(func() { a.coverRev.Set(a.coverRev.Peek() + 1) })
		// Обложка играющего трека — это файл для медиа-виджета ОС: когда
		// настоящая обложка загружается, файл подменяется и метаданные
		// переиздаются (иначе виджет остаётся с заглушкой).
		if s := a.status.Peek(); s.Track != nil {
			go a.refreshMediaArt(*s.Track)
		}
	})
}

// rowStyle — стиль строки списка: играющий трек тонирован красным.
func rowStyle(current bool) string {
	if current {
		return stRowCurrent
	}
	return stRow
}

// trackRow — строка трека: обложка, название, исполнитель, длительность,
// «сердце» и меню; клик по строке запускает playback через onPlay. У
// играющего трека — красная точка «прямо сейчас»: она стоит впереди
// длительности, а её красный — единственный в системе.
func (a *App) trackRow(t domain.Track, current bool, onPlay func()) ui.View {
	heart, heartStyle := a.icons.heart, stIcon
	if a.lib.IsLiked(t.ID) {
		heart, heartStyle = a.icons.heartFilled, stIconLiked
	}
	suffix := []ui.View{}
	if current {
		suffix = append(suffix, ui.HBox().Style(stLiveDot).MinSize(8, 8).MaxSize(8, 8))
	}
	suffix = append(suffix,
		ui.Label(formatDuration(t.Duration)).Style(stCaption),
		a.iconButton(heart, iconSize, 36, heartStyle, tr("В избранное"), func() { a.lib.ToggleLike(t) }),
		a.iconButton(a.icons.more, iconSize, 36, stIcon, tr("Ещё"), func() { a.openTrackMenu(t) }),
	)
	return rowMenu(wui.ListRow("").
		// Текстовый блок растянут на всю ширину строки: хвост (длительность,
		// кнопки) стоит у правого края и при коротком названии.
		Prefix(stretch(ui.HBox(a.cover(t, 44), a.trackText(t)).Spacing(12).CrossAlign(layout.CrossCenter))).
		Suffix(ui.HBox(suffix...).Spacing(2).CrossAlign(layout.CrossCenter)).
		Activatable(true).OnActivate(onPlay).FocusOnPointer(false). // фокус по клику — см. plainButton
		Paddings(geometry.Insets{Left: 8, Right: 6, Top: 4, Bottom: 4}).Spacing(12).Style(rowStyle(current)),
		func() { a.openTrackMenu(t) })
}

// rowMenuView оборачивает строку списка: правый щелчок по строке открывает
// меню трека, как кнопка «Ещё». Контроллер правой кнопки стоит на обёртке:
// щелчок по любой части строки — названию, обложке, просвету между кнопками —
// доходит до неё пузырём; свой левый контроллер строки правую кнопку не
// забирает. onHover, если задан, докладывает о курсоре над обёрткой — так
// строки и карточки сообщают бегущему тексту, что его читают.
type rowMenuView struct {
	ui.ViewBase[rowMenuView]
	child   ui.View
	open    func()
	onHover func(bool)
}

// rowMenu отдаёт строку в обёртку с меню по правой кнопке; onHover —
// необязательный доклад о наведении (nil — не нужен).
func rowMenu(child ui.View, open func(), onHover ...func(bool)) *rowMenuView {
	v := &rowMenuView{child: child, open: open}
	if len(onHover) > 0 {
		v.onHover = onHover[0]
	}
	v.Self = v
	return v
}

// rowMenuWidget — контейнер строки; переживает пересборки и хранит свежие
// обработчики (объявление создаётся заново при каждой сборке).
type rowMenuWidget struct {
	gui.WidgetBase
	open    func()
	onHover func(bool)
}

func (w *rowMenuWidget) SetChild(child gui.Widget) {
	for _, old := range w.Children() {
		if old != child {
			w.RemoveChild(old)
		}
	}
	if child != nil && child.Parent() != w {
		w.WidgetBase.AddChild(w, child)
	}
}

func (v *rowMenuView) Mount(ctx ui.BuildContext) gui.Widget {
	w := &rowMenuWidget{}
	w.SetLayoutManager(layout.NewFillLayout())
	click := gui.NewClickEventController()
	click.SetButton(events.PointerButtonRight)
	click.ConnectClicked(func(_ gui.EventContext, _ gui.ClickInfo) {
		if w.open != nil {
			w.open()
		}
	})
	w.AddEventController(click)
	// Наведение — Contains: под курсором обычно стоит содержимое обёртки.
	motion := gui.NewMotionEventController()
	motion.ConnectContainsHover(func(hover bool) {
		if w.onHover != nil {
			w.onHover(hover)
		}
	})
	w.AddEventController(motion)
	ctx.SetState(w) // сам виджет — цель, в которую сборка ставит строку
	return w
}

func (v *rowMenuView) Update(ctx ui.BuildContext, _ gui.Widget) {
	w := ctx.State().(*rowMenuWidget)
	w.open, w.onHover = v.open, v.onHover
	ctx.UpdateChild(w, v.child)
}

func (*rowMenuView) Unmount(ui.BuildContext, gui.Widget) {}

// trackText — название и исполнитель строки трека: по одной строке, длинные
// уезжают влево, пока курсор над текстом. Исполнитель мельче и приглушён —
// строка читается от названия.
func (a *App) trackText(t domain.Track) ui.View {
	return a.marquee(line(t.DisplayTitle(), stRowTitle), line(t.DisplayArtist(), stRowHint)).MainWeight(1)
}

// listStep — сколько строк списка собирается сразу; следующие добавляются,
// когда прокрутка подходит к концу списка, — или кнопкой «Показать ещё».
const listStep = 100

// moreEvery, moreAhead — как часто проверяется прокрутка и за сколько экранов
// до конца списка добавляются строки.
const (
	moreEvery = 250 * time.Millisecond
	moreAhead = 1.5
)

// trackList — вертикальный список строк треков. Длинный список показывается
// постранично: в подборках тысячи треков, и сборка такого списка занимает
// окно на сотни миллисекунд — а собирается он заново при каждом изменении
// индекса, медиатеки и обложек. Строка играющего трека подсвечена.
func (a *App) trackList(tracks []domain.Track) ui.View {
	a.libData.Get() // сердца строк зависят от «Любимого»
	current := a.current.Get()
	shown := min(len(tracks), a.shownCount())
	rows := make([]ui.View, 0, shown+1)
	for i, t := range tracks[:shown] {
		rows = append(rows, a.trackRow(t, t.ID == current, func() { a.playAll(tracks, i) }))
	}
	a.hidden, a.hiddenPage = len(tracks)-shown, a.pageKey()
	if a.hidden > 0 {
		more := button(tr("Показать ещё ")+count(min(a.hidden, listStep), tr("трек"), tr("трека"), tr("треков")), false, a.showMore)
		rows = append(rows, ui.HBox(ui.HBox().MainWeight(1), more, ui.HBox().MainWeight(1)).
			Paddings(geometry.Insets{Top: 12, Bottom: 12}))
		a.watchMore()
	}
	return ui.VBox(rows...).Spacing(2).CrossAlign(layout.CrossStretch)
}

// shownRows — сколько строк списка открыто на странице. Число относится
// к странице: другая начинается с первых listStep строк.
type shownRows struct {
	Page  string
	Count int
}

func (a *App) shownCount() int {
	s := a.shown.Get()
	if s.Page != a.pageKey() {
		return listStep
	}
	return s.Count
}

func (a *App) showMore() {
	a.shown.Set(shownRows{Page: a.pageKey(), Count: a.shownCount() + listStep})
}

// watchMore следит за прокруткой страницы, где остались скрытые строки:
// когда до конца списка — меньше moreAhead экранов, строки добавляются сами,
// и прокручивать список можно не прерываясь. События прокрутки у GOUI нет,
// поэтому смещение проверяется по таймеру; таймер живёт, пока есть что
// добавлять и открыта та же страница.
func (a *App) watchMore() {
	if a.moreWatch != nil {
		return
	}
	a.moreWatch = a.app.TickFunc(moreEvery, func() {
		sv, ok := a.app.FindWidget("main", pageScrollID+a.hiddenPage).(*gui.ScrollView)
		if !ok || a.pageKey() != a.hiddenPage {
			a.hidden = 0 // страница закрылась — строкам этой страницы больше не место
		}
		if a.hidden > 0 && nearEnd(sv) {
			a.showMore()
		}
		if a.hidden <= 0 {
			a.moreWatch.Stop()
			a.moreWatch = nil
		}
	})
}

// nearEnd сообщает, остался ли до конца содержимого прокрутки меньше
// moreAhead экранов.
func nearEnd(sv *gui.ScrollView) bool {
	view, content := sv.ScrollGeometry().Viewport, sv.Child().Rect()
	return content.Y+content.Height-view.Y-view.Height < view.Height*moreAhead
}

func formatDuration(d time.Duration) string {
	d = max(d, 0)
	minutes, seconds := int(d/time.Second)/60, int(d/time.Second)%60
	if minutes >= 60 {
		return fmt.Sprintf("%d:%02d:%02d", minutes/60, minutes%60, seconds)
	}
	return fmt.Sprintf("%d:%02d", minutes, seconds)
}

// count — число со словом в правильной форме: count(3, tr("трек"), tr("трека"), tr("треков")).
// У больших чисел разделены разряды: 35 612 треков.
func count(n int, one, few, many string) string {
	word := many
	if n%10 == 1 && n%100 != 11 {
		word = one
	} else if n%10 >= 2 && n%10 <= 4 && (n%100 < 12 || n%100 > 14) {
		word = few
	}
	digits := strconv.Itoa(n)
	if n >= 10000 {
		var grouped strings.Builder
		for i, r := range digits {
			if i > 0 && (len(digits)-i)%3 == 0 {
				grouped.WriteByte(' ')
			}
			grouped.WriteRune(r)
		}
		digits = grouped.String()
	}
	return digits + " " + word
}

// ---- Подгонка текста --------------------------------------------------------

// У подписи GOUI нет ни многоточия, ни предела строк: длинное название
// срезается краем карточки или колонки. fitText укорачивает текст так, чтобы
// он уложился в lines строк шириной width (ширина самого виджета), и ставит
// многоточие — по возможности на границе слова. Ширина знака оценена по
// шрифту «Волны» и чуть взята с запасом: заглавная занимает около wideEm em,
// строчная уже, у узких знаков — около половины.
const (
	wideEm = 0.82

	ptsWide, ptsLower, ptsNarrow = 8, 7, 4
	labelPad                     = 4 // поля подписи вокруг текста

	separators = " \t,;:([{·|-–—" // концы текста перед многоточием
)

func fitText(s string, width, size float32, lines int) string {
	per := linePoints(width, size)
	if wraps(s, per) <= lines {
		return s
	}
	// Самый длинный префикс, который вместе с многоточием укладывается в строки.
	// Тексты короткие, поэтому перебор по знакам дешевле, чем хитрить.
	at := 0
	for i := range s {
		if cut := strings.TrimRight(s[:i], separators); wraps(cut+"…", per) <= lines {
			at = i
		}
	}
	kept := strings.TrimRight(s[:at], separators)
	if kept == "" {
		return s // оставлять нечего — пусть срежет край
	}
	// Срез внутри слова выглядит неаккуратно: если слово началось недавно,
	// текст обрезается перед ним; длинное слово режется как есть.
	if midWord(s, at) {
		if sp := strings.LastIndexByte(kept, ' '); sp > 0 && sp*100 >= len(kept)*65 {
			if word := strings.TrimRight(kept[:sp], separators); word != "" {
				kept = word
			}
		}
	}
	return kept + "…"
}

// linePoints — сколько пунктов текста вмещает строка шириной width.
func linePoints(width, size float32) int {
	return int(float64(width-labelPad) / (wideEm * float64(size)) * ptsWide)
}

// wraps — на сколько строк ляжет текст при переносе по словам: слово, не
// влезшее в остаток строки, целиком переходит на следующую, слово длиннее
// строки режется по буквам. Так раскладывает текст и GOUI (WrapWordChar).
func wraps(s string, per int) int {
	words := strings.Fields(s)
	lines, used := 1, 0
	for i, w := range words {
		pts := textPoints(w)
		if i > 0 {
			pts += ptsNarrow // пробел перед словом
		}
		if used > 0 && used+pts > per {
			lines, used = lines+1, 0
			if i > 0 {
				pts -= ptsNarrow
			}
		}
		for used += pts; used > per; used -= per {
			lines++
		}
	}
	return lines
}

// midWord — заканчивается ли s в середине слова: после последнего знака идёт
// буква, а не пробел или разделитель.
func midWord(s string, at int) bool {
	r, _ := utf8.DecodeRuneInString(s[at:])
	return r != utf8.RuneError && !strings.ContainsRune(separators, r)
}

// textPoints — ширина текста в пунктах: восемь пунктов — широкая буква.
func textPoints(s string) int {
	total := 0
	for _, r := range s {
		total += runePoints(r)
	}
	return total
}

// runePoints — ширина знака в пунктах. Капительные буквы («ʟɪᴢᴀᴠᴇᴛ» —
// частая примета названий каналов) рисуются ростом со строчные и так же узки.
// narrow — узкие знаки: i, l, j, t, r, f, пробел и пунктуация.
const narrow = "iljtfr.,;:'\"()[]{}|/\\ "

// runePoints — ширина знака в пунктах. Проверка узких знаков идёт первой:
// i, l, t, r — тоже строчные буквы, но почти вдвое у́же остальных. Русская
// строчная в этом шрифте широкая почти как заглавная («Мы питбули» — по
// 10,5 px на букву при кегле 14), и капительные буквы («ʟɪᴢᴀᴠᴇᴛ» — частая
// примета названий каналов) широки так же: отдельных случаев им не нужно.
func runePoints(r rune) int {
	if strings.ContainsRune(narrow, r) {
		return ptsNarrow
	}
	switch {
	case unicode.IsUpper(r), unicode.IsDigit(r), unicode.Is(unicode.Cyrillic, r):
		return ptsWide
	case unicode.IsLower(r):
		return ptsLower
	}
	return ptsWide // остальные знаки — №, @, кавычки-ёлочки — широкие
}
