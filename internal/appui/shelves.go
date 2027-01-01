package appui

import (
	"slices"

	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/icon/svg"
	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/platform/events"
	"github.com/golang-gui/goui/ui"

	"gramofon/internal/domain"
	"gramofon/internal/search"
)

// Полки главной — горизонтальные ленты под общим заголовком, как в
// стриминговых сервисах: «Слушали недавно», «Любимое», «Новинки», а дальше
// карточки исполнителей, настроений и каналов. Все карточки — в одном стиле
// «Волна»: обложка или значок в кружке цвета акцента, название и пояснение.

// Размеры карточек полок. Кегли текста здесь потому, что по ним текст
// подгоняется под число строк (fitText): в стиле и в подгонке — одни числа.
const (
	shelfSide             = 156                                  // ширина карточки трека
	cardPad               = 6                                    // поля карточки — как у кнопки по умолчанию
	coverSide             = shelfSide - 2*cardPad                // сторона обложки: иначе она шире поля и срезана справа
	cardText              = 70                                   // высота текста карточки: две строки названия и строка пояснения
	shelfRows             = 2*cardPad + coverSide + 8 + cardText // высота карточки трека целиком, с полями
	cardWidth, cardHeight = 188, 164                             // карточка выбора: настроение или канал — с запасом на две строки названия
	tileShelf             = 14                                   // столько карточек умещается на полке

	cardTitleSize, cardTextSize, selectTitleSize, railTextSize = 14, 12, 14, 14
)

// savedSource — «Избранное» Telegram: первый источник индекса музыки.
var savedSource = domain.Source{Kind: domain.SourceSaved, Title: "Избранное"}

// mood — подборка по настроению: слова, по которым треки находятся в индексе
// (search.Index.Any — по началу слова в названии, исполнителе или канале).
type mood struct {
	Name  string
	Icon  string // значок карточки и страницы — по имени из iconBodies
	Words []string
}

var moods = []mood{
	{"В дороге", "navigation", []string{"дорог", "шосс", "авто", "машин", "за рул", "поезд", "road", "driv", "highway", "trav"}},
	{"Вечеринка", "disc", []string{"dance", "клуб", "party", "вечерин", "дискотек", "танц", "хит", "hit"}},
	{"Для сна", "moon", []string{"sleep", "сна", "сну", "сном", "снов", "ночи", "lullab", "колыбельн", "ambient", "асмр", "расслаб", "спокойн", "dream"}},
	{"Тренировка", "dumbbell", []string{"workout", "fitness", "трен", "спорт", "gym", "энерг", "заряд", "бег", "motiv"}},
	{"Чилл", "coffee", []string{"chill", "lofi", "lo-fi", "lounge", "downtempo", "relax", "релакс", "уют"}},
	{"Рок", "flame", []string{"рок", "rock", "metal", "метал", "панк", "punk", "grunge"}},
	{"Поп", "sparkle", []string{"поп", "pop", "инди", "indie"}},
	{"Хип-хоп", "mic", []string{"хип", "hip", "hop", "рэп", "rap", "trap", "биты"}},
	{"Электроника", "radio", []string{"электрон", "electro", "house", "techno", "техно", "trance", "dubstep", "drum", "synth", "dj"}},
	{"Джаз и блюз", "note", []string{"джаз", "jazz", "блюз", "blues", "soul", "соул", "funk", "фанк"}},
	{"Классика", "piano", []string{"классик", "оркестр", "фортепиан", "piano", "скрипк", "виолонч", "симфон", "сонат"}},
	{"Саундтреки", "film", []string{"саундтрек", "soundtrack", "ost", "фильм", "movie"}},
	{"Шансон", "guitar", []string{"шансон", "chanson", "гитар", "дворов"}},
	{"Ретро", "rewind", []string{"ретро", "retro", "80-е", "90-е", "2000-е", "ностальг", "ссср"}},
}

// homeIndex — что главная берёт из индекса музыки. Пересчитывается в фоне по
// мере выкачки: обходить индекс в потоке интерфейса нельзя.
type homeIndex struct {
	Artists  []search.Artist
	Moods    []moodCount
	Channels []search.SourceStat
	Count    int // треков в индексе
}

// moodCount — настроение (по порядку в moods) и сколько треков ему соответствует.
type moodCount struct {
	Index, Count int
}

// summarize снимает с индекса данные для главной.
func summarize(x *search.Index) homeIndex {
	groups := make([][]string, len(moods))
	for i, m := range moods {
		groups[i] = m.Words
	}
	d := homeIndex{Artists: x.Artists(tileShelf), Count: x.Count()}
	for i, n := range x.Counts(groups) {
		if n > 0 {
			d.Moods = append(d.Moods, moodCount{Index: i, Count: n})
		}
	}
	for _, s := range x.Stats() {
		if s.Source.Kind != domain.SourceSaved && s.Count > 0 {
			d.Channels = append(d.Channels, s)
		}
	}
	return d
}

// ---- Карточки и плитки -----------------------------------------------------

// trackCards — карточки треков для полки. На полке видны первые limit, но
// клик играет ВЕСЬ ряд с этого трека — очередь совпадает с разделом целиком,
// а не с видимой полкой (для разделов, собираемых лениво, — через play).
func (a *App) trackCards(tracks []domain.Track, limit int) []ui.View {
	return a.trackCardsPlay(tracks, limit, func(i int) { a.playAll(tracks, i) })
}

// trackCardsPlay — то же, но очередь на клик собирает play (номер карточки
// в показанном ряду совпадает с её позицией в разделе).
func (a *App) trackCardsPlay(tracks []domain.Track, limit int, play func(i int)) []ui.View {
	visible := tracks[:min(len(tracks), limit)]
	cards := make([]ui.View, len(visible))
	for i, t := range visible {
		i := i
		cards[i] = a.trackCard(t, func() { play(i) })
	}
	return cards
}

// revealView — пилюля «играть» на обложке карточки: живёт в дереве постоянно
// (условные дети ломают согласование), а наведение переключает видимость
// ребёнка на уровне виджета — без пересборки. Состояние курсора хранится В
// виджете и объявление восстанавливается из него: пересборка страницы под
// курсором (приехавшая обложка, новый трек в «Недавних») переприменяет
// модификаторы объявления и без этого гасила бы пилюлю, хотя курсор на месте.
// У пилюли размер задан жёстко, поэтому скрытая она не схлопывается и угол
// обложки не прыгает.
type revealView struct {
	ui.ViewBase[revealView]
	app   *App
	child *ui.BoxView // пилюля: свой тип — объявлению нужна Visible(hover)
	box   *revealWidget
}

// reveal объявляет проявляющийся по наведению элемент.
func reveal(app *App, child *ui.BoxView) *revealView {
	v := &revealView{app: app, child: child}
	v.Self = v
	return v
}

// setHover зовёт ряд-кнопка: курсор пришёл на карточку или ушёл с неё.
func (v *revealView) setHover(on bool) {
	if v.box == nil || v.box.hover == on {
		return
	}
	v.box.hover = on
	if kids := v.box.Children(); len(kids) > 0 {
		kids[0].SetVisible(on)
		kids[0].RequestPaint()
	}
}

type revealWidget struct {
	gui.WidgetBase
	hover bool // курсор на карточке; переживает пересборки
}

func (w *revealWidget) SetChild(child gui.Widget) {
	for _, old := range w.Children() {
		if old != child {
			w.RemoveChild(old)
		}
	}
	if child != nil && child.Parent() != w {
		w.WidgetBase.AddChild(w, child)
	}
}

func (v *revealView) Mount(ctx ui.BuildContext) gui.Widget {
	w := &revealWidget{}
	w.SetLayoutManager(layout.NewFillLayout())
	ctx.SetState(w)
	v.box = w
	return w
}

func (v *revealView) Update(ctx ui.BuildContext, _ gui.Widget) {
	w := ctx.State().(*revealWidget)
	if v.box != w {
		v.box = w
	}
	ctx.UpdateChild(w, v.child.Visible(w.hover))
}

func (v *revealView) Unmount(ui.BuildContext, gui.Widget) {
	v.box = nil
}

// trackCard — карточка трека на полке: обложка, название и исполнитель
// бегущими строками (наведение на карточку листает длинное), клик играет
// полку с этого места, правый щелчок открывает меню трека. При наведении на
// обложке проявляется чёрная пилюля «играть» — как в лучших плеерах: карточка
// сама говорит, что клик запускает музыку.
func (a *App) trackCard(t domain.Track, play func()) ui.View {
	const text = shelfSide - 2*cardPad
	text_ := a.marquee(line(t.DisplayTitle(), stCardTitle), line(t.DisplayArtist(), stCardText)).ofRow()
	lines := ui.VBox(text_, ui.VBox().MainWeight(1)).
		CrossAlign(layout.CrossStretch).MinHeight(cardText).MaxHeight(cardText)
	// Пилюля скрыта в объявлении (Visible(false) переприменяется при каждой
	// пересборке — курсор над карточкой во время пересборки просто проявит её
	// следующим наведением); жёсткий размер держит угол обложки на месте.
	// Наведение переключает видимость уже на уровне виджета (setHover).
	pill := reveal(a, ui.HBox(ui.Icon(a.icons.play).Size(iconSize).Style(stPillIcon)).
		Style(stPlay).MainAlign(layout.MainCenter).CrossAlign(layout.CrossCenter).
		MinSize(36, 36).MaxSize(36, 36).Visible(false))
	art := ui.Overlay(a.cover(t, coverSide),
		ui.OverlayItem(pill).OnPosition(func(available, size geometry.Size, pos *geometry.Point) {
			pos.X = available.Width - size.Width - 8
			pos.Y = available.Height - size.Height - 8
		}))
	card := plainButton().Content(ui.VBox(art, lines).Spacing(8).CrossAlign(layout.CrossStretch)).
		Style(stShelfCard).MinWidth(shelfSide).MaxWidth(shelfSide).OnClick(play)
	// Наведение на карточку целиком (значок, обложка, поля) листает строки
	// и проявляет пилюлю.
	return rowMenu(card, func() { a.openTrackMenu(t) }, func(on bool) {
		text_.setHover(on)
		pill.setHover(on)
	})
}

// coverCard — карточка с обложкой: сверху обложка, под ней название и
// пояснение — исполнитель у трека, число треков у исполнителя. Название
// занимает до двух строк, пояснение — одну (без переноса: вторая строка
// вылезла бы из карточки), и при любой длине оба стоят на одном месте:
// карточки полки выровнены и по тексту тоже.
func (a *App) coverCard(cover domain.Track, title, caption string, fn func()) ui.View {
	const text = shelfSide - 2*cardPad
	lines := ui.VBox(
		ui.Label(fitText(title, text, cardTitleSize, 2)).Style(stCardTitle).WrapMode(gui.WrapWordChar).Tooltip(title),
		ui.VBox().MainWeight(1), // пояснение прижато к низу, на одной высоте с соседями
		ui.Label(fitText(caption, text, cardTextSize, 1)).Style(stCardText).Tooltip(caption),
		// Блок текста растянут на ширину карточки: иначе он сжимается до самой
		// короткой строки, и название переносится раньше, чем ему не хватит места.
	).CrossAlign(layout.CrossStretch).MinHeight(cardText).MaxHeight(cardText)
	return plainButton().Content(ui.VBox(a.cover(cover, coverSide), lines).Spacing(8).CrossAlign(layout.CrossStretch)).
		Style(stShelfCard).MinWidth(shelfSide).MaxWidth(shelfSide).OnClick(fn)
}

// selectCard — карточка выбора: настроение или канал. Она такая же, как
// остальные карточки «Волны» — светлая, с мягкой тенью, — а отличает её
// значок в кружке цвета акцента. Название занимает до двух строк, длинное
// получает многоточие.
func selectCard(icon *svg.Source, title, caption string, fn func()) ui.View {
	const text = cardWidth - 32
	lines := []ui.View{ui.Label(fitText(title, text, selectTitleSize, 2)).Style(stSelectTitle).WrapMode(gui.WrapWordChar).Tooltip(title)}
	if caption != "" {
		lines = append(lines, ui.Label(fitText(caption, text, cardTextSize, 1)).Style(stCardText).Tooltip(caption))
	}
	badge := ui.HBox(ui.Icon(icon).Size(20).Style(stAvatarIcon)).Style(stAvatar).
		MainAlign(layout.MainCenter).CrossAlign(layout.CrossCenter).MinSize(40, 40)
	// Кнопка измеряет содержимое без ограничения по ширине, а потом обрезает
	// лишнее краем; предел ширины заставляет название переноситься, а не резаться.
	card := plainButton().Content(ui.VBox(
		badge,
		ui.VBox(lines...).Spacing(2).CrossAlign(layout.CrossStretch),
	).Spacing(8).MainAlign(layout.MainSpaceBetween).MaxWidth(cardWidth-32)).
		Style(stSelectCard).Paddings(in(16)).MinSize(cardWidth, cardHeight).MaxSize(cardWidth, cardHeight).OnClick(fn)
	return card
}

// shelf — полка: заголовок с действием справа и лента, которая прокручивается
// в сторону. height — высота карточки ленты целиком; сверху добавляются поля
// ряда, чтобы низ карточки не срезался.
// Полоса прокрутки скрыта: на ширину окна она выглядела бы разделительной
// чертой, а о прокрутке говорит обрезанная краем карточка.
func (a *App) shelf(title string, cards []ui.View, height float32, trailing ...ui.View) ui.View {
	row := ui.HBox(cards...).Spacing(12).CrossAlign(layout.CrossStart).
		Paddings(geometry.Insets{Top: 4, Bottom: 6})
	return ui.VBox(
		section(title, trailing...),
		a.shelfScroller(row).MainWeight(0).
			MinHeight(height+10).MaxHeight(height+10),
	).Spacing(8).CrossAlign(layout.CrossStretch)
}

// wheelNotch — на сколько пикселей сдвигается лента за «строку» колеса.
const wheelNotch = 52

// shelfScroll — лента полки с колесом как в стриминговых сервисах: оборот
// колеса над полкой двигает её вбок; докрутив полку до края, колесо листает
// страницу; горизонтальный тачпад и наклон колеса двигают только полку.
// Встроенная обработка GOUI забирала колесо над полкой целиком и при чисто
// вертикальном обороте никуда его не листала.
type shelfScroll struct {
	ui.ViewBase[shelfScroll]
	app   *App
	child ui.View
}

func (a *App) shelfScroller(child ui.View) *shelfScroll {
	v := &shelfScroll{app: a, child: child}
	v.Self = v
	return v
}

func (v *shelfScroll) Mount(ui.BuildContext) gui.Widget {
	sv := gui.NewScrollView()
	wheel := gui.NewWheelEventController()
	wheel.SetPhase(gui.PhaseCapture) // раньше встроенной обработки колеса
	wheel.ConnectScroll(func(ctx gui.EventContext, e gui.WheelInfo) { v.wheel(ctx, e, sv) })
	sv.AddEventController(wheel)

	// Перетаскивание: полка следует за нажатой мышью (или наоборот, по
	// настройке направления). Режим читается на каждое событие — переключение
	// в настройках действует на все полки сразу, без пересборки страниц.
	drag := gui.NewDragEventController()
	// Фаза Capture: предок должен увидеть сдвиг раньше карточки-потомка,
	// иначе клик-жест карточки перехватывает движение первым.
	drag.SetPhase(gui.PhaseCapture)
	// Порог жеста — 8 px: без него драг заявляет нажатие сразу и убивает
	// клики по карточкам; с порогом клик остаётся кликом, а драг включается
	// после сдвига.
	drag.SetThreshold(8)
	var anchor, sign float32
	drag.ConnectBegin(func(_ gui.EventContext, info gui.DragInfo) {
		s := v.app.settings.Get()
		if !s.ShelfDrag {
			drag.Reset()
			return
		}
		sign = -1 // естественное: лента следует за рукой
		if s.ShelfDragInvert {
			sign = 1 // как полоса прокрутки
		}
		anchor = sv.ScrollX() - sign*info.Position.X
	})
	drag.ConnectUpdate(func(_ gui.EventContext, info gui.DragInfo) {
		s := v.app.settings.Get()
		if !s.ShelfDrag {
			return
		}
		sv.SetScrollX(anchor + sign*info.Position.X)
	})
	sv.AddEventController(drag)
	return sv
}

func (*shelfScroll) Unmount(ui.BuildContext, gui.Widget) {}

func (v *shelfScroll) Update(ctx ui.BuildContext, widget gui.Widget) {
	sv := widget.(*gui.ScrollView)
	sv.SetDirection(gui.ScrollHorizontal)
	sv.SetHScrollBarOptions(gui.ScrollBarOptions{Policy: gui.ScrollBarHidden})
	sv.SetVScrollBarOptions(gui.ScrollBarOptions{Policy: gui.ScrollBarHidden})
	ctx.UpdateChild(sv, v.child)
}

// wheel листает полку и, когда та дошла до края, — страницу. step — цена
// деления дельты: у колеса она в «строках», у тачпада сразу в пикселях.
// В режиме перетаскивания колесо над полкой крутит страницу, а полку двигают
// нажатием (см. Mount).
func (v *shelfScroll) wheel(ctx gui.EventContext, e gui.WheelInfo, sv *gui.ScrollView) {
	dx := e.DeltaX
	if e.Modifiers&events.ModifierShift != 0 {
		dx, e.DeltaY = e.DeltaY, 0 // Shift+колесо — всегда вбок
	}
	if dx == 0 && e.DeltaY == 0 {
		return
	}
	step := float32(1)
	if e.Mode == events.WheelDeltaLine {
		step = wheelNotch
	}
	if v.app.settings.Get().ShelfDrag {
		// Полку двигают перетаскиванием: колесо листает страницу.
		if page := v.app.pageScroll(); page != nil {
			page.SetScrollY(page.ScrollY() + e.DeltaY*step)
		}
		ctx.StopPropagation()
		return
	}
	if span := spanX(sv); span > 1 {
		if dx != 0 { // горизонтальное намерение: только полка
			sv.SetScrollX(sv.ScrollX() + dx*step)
			ctx.StopPropagation()
			return
		}
		before := sv.ScrollX()
		sv.SetScrollX(before + e.DeltaY*step)
		if sv.ScrollX() != before { // полка докрутилась не до конца
			ctx.StopPropagation()
			return
		}
	}
	// Полке некуда или больше некуда двигаться — колесо листает страницу.
	if page := v.app.pageScroll(); page != nil {
		page.SetScrollY(page.ScrollY() + e.DeltaY*step)
	}
	ctx.StopPropagation()
}

// spanX — на сколько лента шире своего окна; 0, если прокручивать некуда.
func spanX(sv *gui.ScrollView) float32 {
	child := sv.Child()
	if child == nil {
		return 0
	}
	return child.Rect().Width - sv.ScrollGeometry().Viewport.Width
}

// pgTile — «обложка» страницы списка: квадрат в цвете акцента со значком,
// какой бы список ни был открыт.
func (a *App) pgTile(pg Page) ui.View {
	return ui.HBox(ui.Icon(a.pgIcon(pg)).Size(40).Style(stLogo)).Style(stPageTile).MainAlign(layout.MainCenter).
		CrossAlign(layout.CrossCenter).MinSize(112, 112).MaxSize(112, 112)
}

// moodIndex — номер настроения в списке; -1, если такого нет.
func moodIndex(name string) int {
	return slices.IndexFunc(moods, func(m mood) bool { return m.Name == name })
}
