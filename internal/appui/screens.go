package appui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/icon/svg"
	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/ui"

	"gramofon/internal/brand"
	"gramofon/internal/covers"
	"gramofon/internal/domain"
	"gramofon/internal/hotkeys"
	"gramofon/internal/player"
	"gramofon/internal/settings"
	"gramofon/internal/update"
)

// screenView выбирает экран по вкладке.
func (a *App) screenView() ui.View {
	switch a.screen.Get().Tab {
	case TabSearch:
		return a.searchView()
	case TabLibrary:
		return a.libraryView()
	case TabSettings:
		return a.settingsView()
	default:
		return a.homeView()
	}
}

func page(rows ...ui.View) ui.View {
	return ui.VBox(rows...).Spacing(24).CrossAlign(layout.CrossStretch).Paddings(in(24))
}

// homeView — приветствие и полки подборок: что слушали, что любят, что нового
// в «Избранном» и каналах, а дальше плитки исполнителей, настроений и самих
// каналов. Пока в индексе нет музыки, вместо полок — пояснение, что она
// собирается.
func (a *App) homeView() ui.View {
	auth := a.auth.Get()
	data := a.homeData.Get()

	// Приветствие по времени суток, как в лучших плеерах; у аккаунта без
	// имени — только @имя, к нему не обращаются.
	name := ""
	if fields := strings.Fields(auth.Name); auth.Step == AuthDone && len(fields) > 0 && !strings.HasPrefix(fields[0], "@") {
		name = fields[0]
	}
	rows := []ui.View{ui.Label(dayGreeting(name)).Style(stGreeting)}
	if auth.Step != AuthDone {
		// Компактная плашка вместо широкой карточки: сообщение и вход —
		// одна строка, главную не забивает серый прямоугольник.
		rows = append(rows, ui.HBox(
			ui.Icon(a.icons.sparkle).Size(iconSize).Style(stIcon),
			// MainWeight отдаёт надписи оставшуюся ширину — иначе она не переносится.
			ui.Label(tr("Без входа в Telegram доступна только демо-музыка")).Style(stSmall).WrapMode(gui.WrapWordChar).MainWeight(1),
			button(tr("Войти"), true, func() { a.openTab(TabLogin) }),
		).Spacing(16).CrossAlign(layout.CrossCenter).Style(stBanner).
			Paddings(geometry.Insets{Left: 20, Right: 12, Top: 10, Bottom: 10}))
	}

	x := a.atIndex()
	a.libData.Get() // «Слушали недавно» и «Любимое» — из медиатеки
	recent, liked, saved := a.lib.Recent(), a.lib.Liked(), x.Shelf(savedSource)
	if len(recent)+len(liked)+len(saved)+data.Count == 0 {
		rows = append(rows, a.emptyState(a.icons.note, tr("Собираем музыку"),
			tr("Граммофон приносит музыку из «Избранного» и публичных каналов — обычно это занимает около минуты. Подборки появятся сами.")))
		return page(rows...)
	}
	if len(recent) > 0 {
		rows = append(rows, a.shelf(tr("Слушали недавно"), a.trackCards(recent, 20), shelfRows,
			smallButton(tr("Открыть"), func() { a.openPage(Page{Kind: PageRecent}) })))
	}
	if len(liked) > 0 {
		rows = append(rows, a.shelf(tr("Любимое"), a.trackCards(liked, 20), shelfRows,
			smallButton(tr("Открыть"), func() { a.openPage(Page{Kind: PageLiked}) })))
	}
	if len(saved) > 0 {
		rows = append(rows, a.shelf(tr("Из избранного в Telegram"), a.trackCards(saved, 20), shelfRows,
			smallButton(tr("Открыть"), func() { a.openPage(Page{Kind: PageSource, Source: savedSource}) })))
	}
	if latest := x.Latest(20); len(latest) > 0 {
		rows = append(rows, a.shelf(tr("Новинки"), a.trackCardsPlay(latest, 20, func(i int) {
			a.playAll(a.atIndex().LatestAll(), i) // клик по карточке — вся коллекция с этого места
		}), shelfRows,
			ui.Label(count(data.Count, tr("трек"), tr("трека"), tr("треков"))+tr(" в коллекции")).Style(stSmall),
			// «Играть всё» ставит в очередь всю коллекцию — на карточках полки
			// только первые 20; свежесть берётся на момент щелчка.
			smallButton(tr("Играть всё"), func() { a.playAll(a.atIndex().LatestAll(), 0) })))
	}
	if len(data.Artists) > 0 {
		cards := make([]ui.View, len(data.Artists))
		for i, art := range data.Artists {
			name := art.Name
			cards[i] = a.coverCard(art.Track, name, count(art.Count, tr("трек"), tr("трека"), tr("треков")), func() {
				a.openPage(Page{Kind: PageArtist, ID: name})
			})
		}
		rows = append(rows, a.shelf(tr("Исполнители"), cards, shelfRows))
	}
	if len(data.Moods) > 0 {
		cards := make([]ui.View, len(data.Moods))
		for i, m := range data.Moods {
			mood := moods[m.Index]
			cards[i] = selectCard(iconByName(mood.Icon), tr(mood.Name), count(m.Count, tr("трек"), tr("трека"), tr("треков")), func() {
				a.openPage(Page{Kind: PageMood, ID: mood.Name})
			})
		}
		rows = append(rows, a.shelf(tr("Настроение"), cards, cardHeight))
	}
	if len(data.Channels) > 0 {
		cards := make([]ui.View, len(data.Channels))
		for i, ch := range data.Channels {
			src := ch.Source
			cards[i] = selectCard(a.icons.at, src.Title, count(ch.Count, tr("трек"), tr("трека"), tr("треков")), func() {
				a.openPage(Page{Kind: PageSource, Source: src})
			})
		}
		rows = append(rows, a.shelf(tr("Каналы"), cards, cardHeight))
	}
	return page(rows...)
}

// dayGreeting — приветствие по времени суток: «Доброе утро!» или
// «Доброе утро, Имя!». Без имени — без обращения.
func dayGreeting(name string) string {
	var part string
	switch h := time.Now().Hour(); {
	case h >= 5 && h < 12:
		part = tr("Доброе утро")
	case h >= 12 && h < 17:
		part = tr("Добрый день")
	case h >= 17 && h < 23:
		part = tr("Добрый вечер")
	default:
		part = tr("Доброй ночи")
	}
	if name == "" {
		return part + "!"
	}
	return part + ", " + name + "!"
}

// searchView — строка поиска и результаты. Пока пользователь набирает, запрос
// ищется по индексу; Enter и «Найти» добавляют серверные направления.
func (a *App) searchView() ui.View {
	st := a.results.Get()
	rows := []ui.View{
		ui.HBox(
			liveField(a.icons.search, tr("Песня или исполнитель"), &a.query, a.runSearch, a.searchTyped).MainWeight(1),
			button(tr("Найти"), true, func() { a.runSearch(a.query.Peek()) }),
		).Spacing(12).CrossAlign(layout.CrossStretch),
	}
	switch {
	case st.Query == "":
		rows = append(rows, a.emptyState(a.icons.search, tr("Что ищем?"),
			tr("Начните набирать название или исполнителя — результаты появляются уже во время набора, по всей музыке, которую Граммофон нашёл в «Избранном» и каналах. Ничего добавлять не нужно.")))
	case st.Searching && len(st.Results) == 0:
		rows = append(rows, ui.Label(tr("Ищем «")+st.Query+tr("»…")).Style(stMuted).WrapMode(gui.WrapWordChar))
	case len(st.Results) == 0:
		text := tr("По запросу «") + st.Query + tr("» ничего не нашлось")
		if st.Failed != "" {
			text = st.Failed
		}
		if a.homeData.Get().Count == 0 {
			text += tr(". Музыка ещё собирается — попробуйте через минуту")
		}
		rows = append(rows, a.emptyState(a.icons.search, tr("Ничего не нашли"), text))
	default:
		note := ui.Label(count(len(st.Results), tr("трек"), tr("трека"), tr("треков"))).Style(stSmall)
		if st.Searching {
			note = ui.Label(tr("Показаны первые результаты — ищем дальше…")).Style(stSmall)
		} else if st.Local {
			note = ui.Label(count(len(st.Results), tr("трек"), tr("трека"), tr("треков")) + tr(" в индексе · Enter — ещё и по всему Telegram")).
				Style(stSmall).Tooltip(tr("Enter или «Найти» добавят глобальный поиск Telegram и поиск по тексту постов ваших каналов"))
		}
		rows = append(rows,
			ui.HBox(note, ui.HBox().MainWeight(1), button(tr("Играть всё"), false, func() { a.playAll(st.Results, 0) })).
				Spacing(12).CrossAlign(layout.CrossCenter),
			a.trackList(st.Results),
		)
	}
	return page(rows...)
}

// libraryView — «Любимое», «Недавние», плейлист, канал, исполнитель или
// настроение. Музыка каналов и подборок приходит из индекса.
func (a *App) libraryView() ui.View {
	pg := a.screen.Get().Page
	a.homeData.Get() // страницы каналов и подборок следуют за индексом
	title, hint, tracks, more := tr("Любимое"), "", a.lib.Liked(), false
	// kind — надпись над названием: что открыто. Вместе с названием (32/700)
	// и счётчиком это фирменный замок «подпись — заголовок»: страница читается
	// сверху вниз, а не одним текстом.
	kind := tr("Подборка")
	switch pg.Kind {
	case PageCached:
		// Скачанные треки: они уже в кэше, играются мгновенно и доступны офлайн.
		title, kind, more = tr("Скачанные"), tr("Загрузки"), false
		var size int64
		tracks, size = a.cachedTracks()
		hint = tr(" · ") + humanSize(size)
	case PageRecent:
		title, tracks, kind = tr("Недавние"), a.lib.Recent(), tr("История")
	case PagePlaylist:
		title, kind = tr("Плейлист"), tr("Плейлист")
		if p, ok := a.lib.Playlist(pg.ID); ok {
			title, tracks = p.Name, a.lib.Tracks(p.TrackIDs)
		} else {
			hint = tr("Плейлист удалён")
		}
	case PageSource, PageArtist, PageMood:
		tracks, more = a.indexTracks(pg)
		title = tr(pg.ID) // у настроений идентификатор — русское название, его и переводим
		kind = map[PageKind]string{PageSource: tr("Канал"), PageArtist: tr("Исполнитель"), PageMood: tr("Настроение")}[pg.Kind]
		if pg.Kind == PageSource {
			title = pg.Source.Title
		}
	}
	if more {
		hint = tr(" · собираем дальше")
	}
	if hint == "" || len(tracks) > 0 {
		hint = count(len(tracks), tr("трек"), tr("трека"), tr("треков")) + hint
	}
	// Действия стоят под названием, а не у правого края экрана: так кнопки
	// связаны с заголовком, к которому относятся.
	head := ui.HBox(
		a.pgTile(pg),
		ui.VBox(
			ui.Label(kind).Style(stCaption),
			ui.Label(title).Style(stTitle).WrapMode(gui.WrapWordChar),
			ui.Label(hint).Style(stSmall),
			ui.HBox(
				button(tr("Играть"), true, func() { a.playAll(tracks, 0) }),
				button(tr("Перемешать"), false, func() { a.shuffleAll(tracks) }),
			).Spacing(12).Paddings(geometry.Insets{Top: 12}),
		).Spacing(4).MainWeight(1),
	).Spacing(24).CrossAlign(layout.CrossCenter)

	rows := []ui.View{head}
	switch {
	case len(tracks) > 0:
		rows = append(rows, a.trackList(tracks))
	case pg.Kind == PageCached:
		rows = append(rows, a.emptyState(a.icons.download, tr("Скачанных треков ещё нет"),
			tr("Они появляются, когда вы слушаете музыку, и хранятся, чтобы открываться мгновенно.")))
	case pg.Kind == PageSource:
		rows = append(rows, a.emptyState(a.icons.at, tr("Музыка ещё собирается"),
			tr("Это занимает около минуты. Если канал закрытый, его музыка недоступна.")))
	case pg.Kind == PageArtist || pg.Kind == PageMood:
		rows = append(rows, a.emptyState(a.pgIcon(pg), tr("Пока ничего не нашлось"),
			tr("Подборка собирается из музыки индекса и пополняется по мере выкачки.")))
	default:
		rows = append(rows, a.emptyState(a.icons.note, tr("Здесь пока пусто"),
			tr("Нажмите «⋯» у трека и выберите «В плейлист» или «В избранное».")))
	}
	return page(rows...)
}

// indexTracks — музыка канала, исполнителя или настроения из индекса; more —
// канал ещё выкачивается. Страница собирается при каждом изменении индекса,
// медиатеки и обложек, а обход индекса на десятках тысяч треков стоит десятков
// миллисекунд — поэтому результат помнят, пока индекс не изменится.
func (a *App) indexTracks(pg Page) (tracks []domain.Track, more bool) {
	x := a.atIndex()
	rev := x.Rev()
	if m := a.pageMemo; m.index == x && m.rev == rev && m.page == pg.key() {
		return m.tracks, m.more
	}
	switch pg.Kind {
	case PageSource:
		tracks, more = x.Shelf(pg.Source), x.More(pg.Source)
	case PageArtist:
		tracks = x.ByArtist(pg.ID)
	case PageMood:
		if i := moodIndex(pg.ID); i >= 0 {
			tracks = x.Any(moods[i].Words...)
		}
	}
	// Редакция взята до обхода: если индекс изменился, пока его обходили,
	// следующая сборка увидит иную редакцию и пересчитает музыку.
	a.pageMemo = pageTracks{index: x, rev: rev, page: pg.key(), tracks: tracks, more: more}
	return tracks, more
}

func (a *App) pgIcon(pg Page) *svg.Source {
	switch pg.Kind {
	case PageLiked:
		return a.icons.heart
	case PageRecent:
		return a.icons.clock
	case PageSource:
		return a.icons.at
	case PageArtist:
		return a.icons.mic
	case PageMood:
		if i := moodIndex(pg.ID); i >= 0 {
			return iconByName(moods[i].Icon) // тот же значок, что на карточке настроения
		}
	}
	return a.icons.note
}

// ---- Колонка настроек фиксированной ширины -----------------------------------

// fixedColView — колонка, мерящаяся ровно заданной ширины: подпись с
// подсказкой переносятся внутри неё, а следующее за колонкой управление
// начинается на одной линии во всех строках сетки.
type fixedColView struct {
	ui.ViewBase[fixedColView]
	child ui.View
	width float32
}

// fixedCol отдаёт ребёнку колонку постоянной ширины.
func fixedCol(width float32, child ui.View) *fixedColView {
	v := &fixedColView{child: child, width: width}
	v.Self = v
	return v
}

type fixedColWidget struct {
	gui.WidgetBase
}

func (w *fixedColWidget) SetChild(child gui.Widget) {
	for _, old := range w.Children() {
		if old != child {
			w.RemoveChild(old)
		}
	}
	if child != nil && child.Parent() != w {
		w.WidgetBase.AddChild(w, child)
	}
}

type fixedColLayout struct{ width float32 }

func (l fixedColLayout) Measure(children []layout.Child, c layout.Constraint) layout.Measurement {
	// Ширина колонки ПОСТОЯННА и не зависит от ограничения: свободный замер
	// HBox (Unbounded) обязан видеть ту же ширину, что и финальный расклад —
	// иначе строка раскладывается по естественной ширине подсказки одной
	// строкой, и управления разъезжаются.
	w := min(l.width, max(c.Max.Width, 0))
	if len(children) == 0 {
		return layout.Measured(c.Clamp(geometry.Size{Width: w}))
	}
	// Ребёнок мерится с зажатой шириной: длинные подсказки переносятся здесь.
	m := children[0].Measure(layout.Constraint{
		Min: geometry.Size{Width: w},
		Max: geometry.Size{Width: w, Height: c.Max.Height},
	})
	return layout.Measured(c.Clamp(geometry.Size{Width: w, Height: m.Size.Height}))
}

func (l fixedColLayout) Arrange(children []layout.Child, rect geometry.Rectangle) {
	if len(children) > 0 {
		children[0].Arrange(rect)
	}
}

func (v *fixedColView) Mount(ctx ui.BuildContext) gui.Widget {
	w := &fixedColWidget{}
	w.SetLayoutManager(fixedColLayout{width: v.width})
	ctx.SetState(w)
	return w
}

func (v *fixedColView) Update(ctx ui.BuildContext, _ gui.Widget) {
	ctx.UpdateChild(ctx.State().(*fixedColWidget), v.child)
}

func (*fixedColView) Unmount(ui.BuildContext, gui.Widget) {}

// settingsView — внешний вид, звук, кэш и подключение Telegram.
func (a *App) settingsView() ui.View {
	a.settingsRev.Get() // страница перерисовывается при каждом изменении настроек
	s := a.settings.Get()
	t := a.theme.Peek()
	auth := a.auth.Get()

	// row — строка настроек по сетке: подпись с подсказкой стоит в колонке
	// СТРОГО фиксированной ширины (fixedCol), управление прижато к правому
	// краю карточки распоркой с весом. Веса между колонками годятся плохо:
	// LinearLayout раздаёт лишнее место поверх естественной ширины, и линия
	// управления «плыла» от строки к строке.
	const settingsLabelCol = 340
	row := func(label, hint string, control ui.View) ui.View {
		caption := ui.VBox(ui.Label(label).Style(stBodyBold)).Spacing(2)
		if hint != "" {
			caption = caption.Children(ui.Label(label).Style(stBodyBold), ui.Label(hint).Style(stSmall).WrapMode(gui.WrapWordChar))
		}
		return ui.HBox(fixedCol(settingsLabelCol, caption), ui.HBox().MainWeight(1), control).
			Spacing(20).CrossAlign(layout.CrossCenter)
	}
	card := func(title string, rows ...ui.View) ui.View {
		return ui.VBox(append([]ui.View{eyebrow(title)}, rows...)...).
			Spacing(20).CrossAlign(layout.CrossStretch).Style(stCard).Paddings(in(20))
	}

	themeChips := ui.HBox(
		a.chip(tr("Системная"), s.Theme == settings.ThemeSystem, func() { a.setTheme(settings.ThemeSystem) }),
		a.chip(tr("Светлая"), s.Theme == settings.ThemeLight, func() { a.setTheme(settings.ThemeLight) }),
		a.chip(tr("Тёмная"), s.Theme == settings.ThemeDark, func() { a.setTheme(settings.ThemeDark) }),
	).Spacing(8).CrossAlign(layout.CrossCenter)

	// Названия языков — на самих языках: «Русский» и «English» читаются
	// носителем в любом интерфейсе.
	langChips := ui.HBox(
		a.chip(tr("Системный"), s.Lang == "", func() { a.setLang("") }),
		a.chip("Русский", s.Lang == "ru", func() { a.setLang("ru") }),
		a.chip("English", s.Lang == "en", func() { a.setLang("en") }),
	).Spacing(8).CrossAlign(layout.CrossCenter)

	// Образцы акцента; выбранный обведён кольцом (отступ in(4) — по шкале).
	swatches := make([]ui.View, 0, len(settings.Presets))
	for _, hex := range settings.Presets {
		hex := hex
		var swatch ui.View = plainButton().Style(stSwatchPrefix+hex).Tooltip(hex).Padding(0).
			MinSize(30, 30).MaxSize(30, 30).OnClick(func() { a.setAccent(hex) })
		if strings.EqualFold(s.Accent, hex) {
			swatch = ui.HBox(swatch).Style(stSwatchRing).Paddings(in(4))
		}
		swatches = append(swatches, swatch)
	}
	if !slices.Contains(settings.Presets, s.Accent) {
		swatches = append(swatches, ui.HBox(plainButton().Style(stSwatchPrefix+s.Accent).Padding(0).MinSize(30, 30).MaxSize(30, 30)).
			Style(stSwatchRing).Paddings(in(4)))
	}
	// Управление «Акцент» в общей сетке: ряд свотчей, под ним своё значение
	// и «Применить» — обе строки помещаются в колонку управления.
	accent := ui.VBox(
		ui.HBox(swatches...).Spacing(12).CrossAlign(layout.CrossCenter),
		ui.HBox(
			inputField(a.icons.plus, tr("Свой #RRGGBB"), &a.customHex, dropArg(a.applyCustomAccent)).MinWidth(200),
			button(tr("Применить"), false, a.applyCustomAccent),
		).Spacing(12).CrossAlign(layout.CrossCenter),
	).Spacing(8).CrossAlign(layout.CrossStart)

	volume := ui.HBox(ui.Icon(a.icons.volume).Size(iconSize).Style(stIcon),
		a.slider(func() float64 { return s.Volume }, a.setVolume, t, nil).MinWidth(220).MaxWidth(220).MinHeight(22),
		ui.Label(fmt.Sprintf("%d%%", int(s.Volume*100))).Style(stCaption).MinWidth(44),
	).Spacing(12).CrossAlign(layout.CrossCenter)

	repeatChips := ui.HBox(
		a.chip(tr("Выкл"), s.Repeat == int(player.RepeatOff), func() { a.setRepeat(player.RepeatOff) }),
		a.chip(tr("Все"), s.Repeat == int(player.RepeatAll), func() { a.setRepeat(player.RepeatAll) }),
		a.chip(tr("Один"), s.Repeat == int(player.RepeatOne), func() { a.setRepeat(player.RepeatOne) }),
	).Spacing(8).CrossAlign(layout.CrossCenter)

	var cacheChips []ui.View
	for _, gb := range []int{1, 2, 5, 10} {
		gb := gb
		cacheChips = append(cacheChips, a.chip(fmt.Sprintf(tr("%d ГБ"), gb), s.CacheLimitMB == gb*1024,
			func() { a.settings.Update(func(x *settings.Settings) { x.CacheLimitMB = gb * 1024 }) }))
	}

	dragChips := ui.HBox(
		a.chip(tr("Колесо"), !s.ShelfDrag, func() { a.setShelfDrag(false) }),
		a.chip(tr("Перетаскивание"), s.ShelfDrag, func() { a.setShelfDrag(true) }),
	).Spacing(8).CrossAlign(layout.CrossCenter)
	// Направление важно только в режиме перетаскивания: естественное — лента
	// следует за рукой, как на телефоне; обратное — как полоса прокрутки.
	dirChips := ui.HBox(
		a.chip(tr("Естественное"), !s.ShelfDragInvert, func() { a.setShelfDragInvert(false) }),
		a.chip(tr("Обратное"), s.ShelfDragInvert, func() { a.setShelfDragInvert(true) }),
	).Spacing(8).CrossAlign(layout.CrossCenter)
	// Фон: ровный или живая анимация — метаболлы, клеточная жизнь, портал,
	// плазма, сфера. Порядок чипов — порядок bgStyles; шесть чипов складываются
	// в два ряда по три, чтобы не раздвигать строку и не ломать сетку.
	var bgChipViews []ui.View
	for _, style := range bgStyles {
		style := style
		bgChipViews = append(bgChipViews, a.chip(tr(bgLabel(style)), s.Background == style,
			func() { a.setBackground(style) }))
	}
	bgChips := ui.VBox(
		ui.HBox(bgChipViews[0:3]...).Spacing(8).CrossAlign(layout.CrossCenter),
		ui.HBox(bgChipViews[3:6]...).Spacing(8).CrossAlign(layout.CrossCenter),
	).Spacing(8)

	// В Wayland нажатия доходят до X-сервера, только пока фокус у окна X11-программы.
	keysHint := tr("Сочетание работает, даже когда окно Граммофона не в фокусе.")
	if hotkeys.UnderWayland() {
		keysHint = tr("Срабатывает из любой программы, пока в фокусе окно X11-приложения — сам Граммофон подходит.")
	}
	rows := []ui.View{
		card(tr("Внешний вид"),
			row(tr("Тема"), tr("«Системная» следует настройкам ОС."), themeChips),
			row(tr("Язык интерфейса"), "", langChips),
			row(tr("Горизонтальная прокрутка"), tr("Колесо над полкой листает её вбок — или полки двигаются перетаскиванием, а колесо крутит страницу."), dragChips),
			row(tr("Направление перетаскивания"), tr("Естественное — лента следует за рукой; обратное — как полоса прокрутки."), dirChips),
			row(tr("Фон"), tr("Живая анимация за содержимым окна: дрейфующие капли, клеточная жизнь, вихрь портала, плазма или сфера."), bgChips),
			row(tr("Акцент"), tr("Цвет плиток, прогресса и маркеров."), accent),
		),
		card(tr("Глобальные клавиши"),
			row(tr("Пауза / играть"), "", a.hotkeyRow("play-pause", s.Hotkeys)),
			row(tr("Следующий трек"), "", a.hotkeyRow("next", s.Hotkeys)),
			row(tr("Предыдущий трек"), "", a.hotkeyRow("prev", s.Hotkeys)),
			padded(ui.Label(keysHint).Style(stSmall).
				WrapMode(gui.WrapWordChar).MainWeight(1), geometry.Insets{Top: 4}),
		),
		card(tr("Звук"),
			row(tr("Громкость"), "", volume),
			row(tr("Повтор"), "", repeatChips),
			row(tr("Перемешивание"), tr("Случайный порядок без повторов: пока не прозвучит вся очередь, песня не повторится."), a.chip(tr("Включено"), s.Shuffle, func() { a.setShuffle(!s.Shuffle) })),
			row(tr("Нормализация громкости"), tr("Тихие треки громче, громкие тише: каналы больше не пугают скачками громкости."), a.chip(tr("Включено"), s.Normalize, func() { a.setNormalize(!s.Normalize) })),
			row(tr("Радио"), tr("Когда очередь закончилась, она продолжается похожими треками."), a.chip(tr("Включено"), s.Radio, func() { a.setRadio(!s.Radio) })),
		),
		card(tr("Кэш"),
			row(tr("Скачанные треки"), tr("Сейчас ")+humanSize(a.cache.Size())+tr(". Самые давно не звучавшие удаляются, когда место кончается."),
				button(tr("Очистить"), false, a.clearCache)),
			row(tr("Лимит"), "", ui.HBox(cacheChips...).Spacing(8).CrossAlign(layout.CrossCenter)),
		),
	}
	if auth.Step == AuthDone {
		rows = append(rows, card(tr("Telegram"),
			a.accountRow(),
			row(tr("Трансляция в профиль"), tr("Что играет, попадает во вкладку «музыка» профиля Telegram."),
				a.chip(tr("Включено"), s.Listening, func() { a.setListening(!s.Listening) })),
			row(tr("Ключ приложения"), tr("Сменить его можно на экране входа."), button(tr("Сменить ключ"), false, a.resetAPI)),
		))
	} else {
		rows = append(rows, card(tr("Telegram"),
			row(tr("Аккаунт"), tr("Вход не выполнен: чтобы слушать свою музыку, войдите в Telegram."),
				button(tr("Войти"), true, func() { a.openTab(TabLogin) })),
		))
	}
	// Строка версии; когда на GitHub есть свежий релиз — рядом кнопка.
	version := ui.HBox(ui.Label(brand.AppName+" "+a.opts.Version).Style(stSmall), ui.HBox().MainWeight(1))
	if a.pendingUpdate != "" {
		version = version.Children(button(tr("Открыть страницу релизов"), false, func() {
			if err := a.app.OpenURL(update.Page); err != nil {
				a.showToast(tr("Не удалось открыть браузер: ") + err.Error())
			}
		}))
	}
	rows = append(rows, version)
	return page(rows...)
}

func (a *App) setTheme(theme settings.Theme) {
	a.settings.Update(func(s *settings.Settings) { s.Theme = theme })
}

// setLang меняет язык интерфейса: пусто — как у системы.
func (a *App) setLang(v string) {
	a.settings.Update(func(s *settings.Settings) { s.Lang = v })
}

// setShelfDrag включает перемещение полок перетаскиванием вместо колеса.
func (a *App) setShelfDrag(v bool) {
	a.settings.Update(func(s *settings.Settings) { s.ShelfDrag = v })
}

// setBackground выбирает стиль живого фона; "" — ровный фон.
func (a *App) setBackground(v string) {
	a.settings.Update(func(s *settings.Settings) { s.Background = v })
}

// bgLabel — название стиля фона для чипа настройки.
func bgLabel(style string) string {
	switch style {
	case bgMeta:
		return "Метаболлы"
	case bgLife:
		return "Жизнь"
	case bgPortal:
		return "Портал"
	case bgPlasma:
		return "Плазма"
	case bgSphere:
		return "Сфера"
	}
	return "Статичный"
}

// setShelfDragInvert меняет направление перетаскивания полок.
func (a *App) setShelfDragInvert(v bool) {
	a.settings.Update(func(s *settings.Settings) { s.ShelfDragInvert = v })
}

// setListening включает трансляцию прослушивания во вкладку «музыка» профиля.
func (a *App) setListening(v bool) {
	a.settings.Update(func(s *settings.Settings) { s.Listening = v })
}

// hotkeyRow — строка настройки глобальной комбинации: текущая запись и
// кнопки «Назначить» (открыть окно захвата) и «Сбросить» (убрать привязку).
func (a *App) hotkeyRow(action string, hotkeys map[string]string) ui.View {
	accel := hotkeys[action]
	caption := tr("Не назначено")
	if accel != "" {
		caption = accel
	}
	return ui.HBox(
		button(caption, false, func() { a.promptHotkey(action) }),
		button(tr("Сбросить"), false, func() { a.applyHotkey(action, "") }),
	).Spacing(8).CrossAlign(layout.CrossCenter)
}

// promptHotkey открывает окно захвата: следующее нажатое сочетание клавиш
// становится глобальной комбинацией действия.
func (a *App) promptHotkey(action string) {
	a.hotkeyCapture = action
	a.showDialog(dialog{Kind: "capture"})
}

// applyHotkey сохраняет захваченную комбинацию; менеджер X11 перезахватит её
// по смене настроек. Отказ — если комбинация уже назначена другому действию
// (сработала бы только одна из двух) или уже держится другой программой:
// сообщение, окно захвата остаётся открытым, привязка не меняется.
func (a *App) applyHotkey(action, accel string) bool {
	if accel != "" {
		for other, taken := range a.settings.Get().Hotkeys {
			if other != action && taken == accel {
				a.showToast(tr("Эта комбинация уже назначена другому действию"))
				return false
			}
		}
		if a.hotkeys != nil {
			if err := a.hotkeys.TestGrab(accel); err != nil {
				a.showToast(tr("Комбинация уже занята другой программой"))
				return false
			}
		}
	}
	a.settings.Update(func(s *settings.Settings) {
		if s.Hotkeys == nil {
			s.Hotkeys = map[string]string{}
		}
		if accel == "" {
			delete(s.Hotkeys, action)
			return
		}
		s.Hotkeys[action] = accel
	})
	return true
}

// playerCommand выполняет команду по идентификатору глобальной комбинации.
func (a *App) playerCommand(id string) {
	switch id {
	case "play-pause":
		a.player.Toggle()
	case "next":
		a.player.Next()
	case "prev":
		a.player.Prev()
	}
}

func (a *App) setAccent(hex string) {
	if _, ok := ParseAccent(hex); !ok {
		return
	}
	a.settings.Update(func(s *settings.Settings) { s.Accent = strings.ToUpper(hex) })
}

// applyCustomAccent применяет введённый цвет; ошибка — сообщением.
func (a *App) applyCustomAccent() {
	hex := strings.TrimSpace(a.customHex.Peek())
	if _, ok := ParseAccent(hex); !ok {
		a.showToast(tr("Введите цвет в виде #RRGGBB, например #FF6B4A"))
		return
	}
	a.setAccent(hex)
}

func (a *App) setRepeat(r player.Repeat) {
	a.player.SetRepeat(r)
	a.settings.Update(func(s *settings.Settings) { s.Repeat = int(r) })
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf(tr("%.1f ГБ"), float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf(tr("%d МБ"), n>>20)
	case n >= 1<<10:
		return fmt.Sprintf(tr("%d КБ"), n>>10)
	}
	return fmt.Sprintf(tr("%d Б"), n)
}

// emptyState — значок в кружке, бровка-заголовок и пояснение.
func (a *App) emptyState(icon *svg.Source, title, hint string) ui.View {
	return ui.VBox(
		ui.HBox(ui.Icon(icon).Size(32).Style(stIcon)).Style(stCircle).MainAlign(layout.MainCenter).
			CrossAlign(layout.CrossCenter).MinSize(84, 84).MaxSize(84, 84),
		ui.Label(strings.ToUpper(title)).Style(stH2),
		ui.Label(hint).Style(stMuted).WrapMode(gui.WrapWordChar),
	).Spacing(12).MainAlign(layout.MainCenter).CrossAlign(layout.CrossCenter).Paddings(in(30))
}

// smallButton — второстепенная кнопка рядом с заголовком полки: та же
// контурная, но ниже, чтобы не перевешивать заголовок.
func smallButton(label string, fn func()) ui.View {
	return plainButton().Content(ui.Label(label).Style(stGhostText)).
		Style(stGhost).Paddings(geometry.Insets{Left: 16, Right: 16, Top: 6, Bottom: 6}).MinHeight(34).OnClick(fn)
}

// ---- Вход в Telegram -------------------------------------------------------

// loginView — вход одним линейным сценарием: ключ приложения (пока его нет) →
// QR-код → при необходимости облачный пароль. Телефон и код из сообщения не
// спрашиваются: телефон сам подтверждает вход, сканируя код.
func (a *App) loginView() ui.View {
	st := a.auth.Get()
	primary := func(label string, fn func()) ui.View { return button(label, true, fn) }
	secondary := func(items ...ui.View) ui.View { return ui.HBox(items...).Spacing(8) }

	type step struct {
		caption, title, hint string
		fields               []ui.View
	}
	var s step
	switch st.Step {
	case AuthConnecting:
		s = step{title: tr("Подключаемся к Telegram"), hint: tr("Это займёт несколько секунд")}
	case AuthQR:
		s = step{
			title:  tr("Вход по QR-коду"),
			hint:   tr("Отсканируйте код в приложении Telegram на телефоне"),
			fields: []ui.View{qrView(st), centered(button(tr("Показать код заново"), false, a.startQR))},
		}
	case AuthPassword:
		s = step{
			caption: tr("Почти готово"), title: tr("Облачный пароль"),
			hint: tr("У аккаунта включена двухфакторная защита"),
			fields: []ui.View{
				secretField(&a.password, dropArg(a.enterPassword)),
				secondary(primary(tr("Продолжить"), a.enterPassword)),
			},
		}
	default: // демо-режим: ключа ещё нет — с него и начинаем
		s = step{
			title: tr("Ключ приложения"),
			hint:  tr("Telegram выдаёт каждому приложению личный ключ. Создайте его один раз на my.telegram.org и вставьте два значения — они останутся только на этом компьютере."),
			fields: []ui.View{
				inputField(a.icons.user, tr("api_id — число, например 1234567"), &a.apiID, dropArg(a.saveAPI)),
				inputField(nil, tr("api_hash — строка с той же страницы"), &a.apiHash, dropArg(a.saveAPI)),
				secondary(primary(tr("Продолжить"), a.saveAPI)),
				secondary(
					button(tr("Открыть my.telegram.org"), false, a.openKeyPage),
					button(tr("Позже"), false, func() { a.openTab(TabHome) }),
				),
			},
		}
	}

	text := []ui.View{}
	if s.caption != "" {
		text = append(text, ui.Label(s.caption).Style(stCaption))
	}
	text = append(text, ui.Label(s.title).Style(stTitle).WrapMode(gui.WrapWordChar),
		ui.Label(s.hint).Style(stMuted).WrapMode(gui.WrapWordChar))

	fields := s.fields
	if st.Busy && len(fields) > 0 {
		fields = fields[:1] // ждём ответ — кнопки убираем
		fields = append(fields, ui.Label(tr("Ждём ответа Telegram…")).Style(stSmall))
	}
	if st.Error != "" {
		fields = append(fields, a.errorBox(st.Error))
	}
	// Значок приложения уже есть в шапке окна; в карточке он отнимал бы высоту,
	// которой шагу с QR-кодом не хватает на невысоких экранах.
	card := ui.VBox(append([]ui.View{ui.VBox(text...).Spacing(4).CrossAlign(layout.CrossStretch)}, fields...)...).
		Spacing(16).CrossAlign(layout.CrossStretch).Style(stCard).Paddings(in(20)).MinWidth(460).MaxWidth(460)
	return ui.HBox(ui.HBox().MainWeight(1), card, ui.HBox().MainWeight(1)).
		CrossAlign(layout.CrossCenter).Paddings(in(16))
}

// errorBox — сообщение об ошибке: значок и текст, который переносится по
// словам. Однострочная надпись обрезалась бы краем карточки и становилась
// нечитаемой.
func (a *App) errorBox(text string) ui.View {
	return ui.HBox(
		ui.Icon(a.icons.alert).Size(iconSize).Style(stErrorIcon),
		// MainWeight отдаёт надписи оставшуюся ширину — иначе она не переносится.
		ui.Label(text).Style(stError).WrapMode(gui.WrapWordChar).MainWeight(1),
	).Spacing(12).CrossAlign(layout.CrossStart).Style(stErrorBox).
		Paddings(geometry.Insets{Left: 16, Right: 16, Top: 12, Bottom: 12})
}

// qrSide — сторона карточки кода, пока Telegram его готовит: столько занимает
// самый крупный из кодов входа; настоящая картинка задаёт размер сама.
const qrSide = 246

// qrView — код белой карточкой и три коротких шага, что делать на телефоне.
// Размер берётся у картинки: модуль в ней целое число пикселей, при
// масштабировании код смазывается.
func qrView(st AuthState) ui.View {
	var code ui.View = ui.Label(tr("Готовим код…")).Style(stMuted)
	if st.QR != nil {
		side := float32(st.QR.Bounds().Dx())
		code = ui.Image(covers.RoundCorners(st.QR, 10)).ContentSize(side, side)
	}
	steps := []string{
		tr("Откройте Telegram на телефоне"),
		tr("Настройки → Устройства → Подключить устройство"),
		tr("Наведите камеру на код и подтвердите вход"),
	}
	list := make([]ui.View, len(steps))
	for i, s := range steps {
		num := ui.HBox(ui.Label(fmt.Sprint(i+1)).Style(stStepText)).Style(stStep).
			MainAlign(layout.MainCenter).CrossAlign(layout.CrossCenter).MinSize(20, 20).MaxSize(20, 20)
		list[i] = ui.HBox(num, ui.Label(s).Style(stSmall).WrapMode(gui.WrapWordChar).MainWeight(1)).
			Spacing(12).CrossAlign(layout.CrossStart)
	}
	return ui.VBox(
		ui.HBox(ui.VBox(code).Style(stQR).MainAlign(layout.MainCenter).CrossAlign(layout.CrossCenter).
			MinSize(qrSide, qrSide)).MainAlign(layout.MainCenter),
		ui.VBox(list...).Spacing(4).CrossAlign(layout.CrossStretch),
	).Spacing(16).CrossAlign(layout.CrossStretch)
}

// centered ставит единственный элемент по середине карточки.
func centered(v ui.View) ui.View {
	return ui.HBox(ui.HBox().MainWeight(1), v, ui.HBox().MainWeight(1)).CrossAlign(layout.CrossCenter)
}
