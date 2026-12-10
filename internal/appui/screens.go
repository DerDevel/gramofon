package appui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/icon/svg"
	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/ui"

	"gramofon/internal/brand"
	"gramofon/internal/covers"
	"gramofon/internal/domain"
	"gramofon/internal/player"
	"gramofon/internal/settings"
	"gramofon/internal/tgapi"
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

	greeting := "Привет!"
	if name := strings.Fields(auth.Name); auth.Step == AuthDone && len(name) > 0 && !strings.HasPrefix(name[0], "@") {
		greeting = "Привет, " + name[0] + "!" // у аккаунта без имени — только @имя, к нему не обращаются
	}
	rows := []ui.View{ui.Label(greeting).Style(stGreeting)}
	if auth.Step != AuthDone {
		rows = append(rows, ui.HBox(
			// MainWeight отдаёт надписи оставшуюся ширину — иначе она не переносится.
			ui.Label("Без входа в Telegram доступна только демо-музыка").Style(stMuted).WrapMode(gui.WrapWordChar).MainWeight(1),
			button("Войти", true, func() { a.openTab(TabLogin) }),
		).Spacing(16).CrossAlign(layout.CrossCenter).Style(stCard).Paddings(in(20)))
	}

	x := a.atIndex()
	a.libData.Get() // «Слушали недавно» и «Любимое» — из медиатеки
	recent, liked, saved := a.lib.Recent(), a.lib.Liked(), x.Shelf(savedSource)
	if len(recent)+len(liked)+len(saved)+data.Count == 0 {
		rows = append(rows, a.emptyState(a.icons.note, "Собираем музыку",
			"Граммофон приносит музыку из «Избранного» и публичных каналов — обычно это занимает около минуты. Подборки появятся сами."))
		return page(rows...)
	}
	if len(recent) > 0 {
		rows = append(rows, a.shelf("Слушали недавно", a.trackCards(recent, 20), shelfRows,
			smallButton("Открыть", func() { a.openPage(Page{Kind: PageRecent}) })))
	}
	if len(liked) > 0 {
		rows = append(rows, a.shelf("Любимое", a.trackCards(liked, 20), shelfRows,
			smallButton("Открыть", func() { a.openPage(Page{Kind: PageLiked}) })))
	}
	if len(saved) > 0 {
		rows = append(rows, a.shelf("Из избранного в Telegram", a.trackCards(saved, 20), shelfRows,
			smallButton("Открыть", func() { a.openPage(Page{Kind: PageSource, Source: savedSource}) })))
	}
	if latest := x.Latest(20); len(latest) > 0 {
		rows = append(rows, a.shelf("Новинки", a.trackCards(latest, 20), shelfRows,
			ui.Label(count(data.Count, "трек", "трека", "треков")+" в коллекции").Style(stSmall),
			smallButton("Играть всё", func() { a.playAll(latest, 0) })))
	}
	if len(data.Artists) > 0 {
		cards := make([]ui.View, len(data.Artists))
		for i, art := range data.Artists {
			name := art.Name
			cards[i] = a.coverCard(art.Track, name, count(art.Count, "трек", "трека", "треков"), func() {
				a.openPage(Page{Kind: PageArtist, ID: name})
			})
		}
		rows = append(rows, a.shelf("Исполнители", cards, shelfRows))
	}
	if len(data.Moods) > 0 {
		cards := make([]ui.View, len(data.Moods))
		for i, m := range data.Moods {
			mood := moods[m.Index]
			cards[i] = selectCard(iconByName(mood.Icon), mood.Name, count(m.Count, "трек", "трека", "треков"), func() {
				a.openPage(Page{Kind: PageMood, ID: mood.Name})
			})
		}
		rows = append(rows, a.shelf("Настроение", cards, cardHeight))
	}
	if len(data.Channels) > 0 {
		cards := make([]ui.View, len(data.Channels))
		for i, ch := range data.Channels {
			src := ch.Source
			cards[i] = selectCard(a.icons.at, src.Title, count(ch.Count, "трек", "трека", "треков"), func() {
				a.openPage(Page{Kind: PageSource, Source: src})
			})
		}
		rows = append(rows, a.shelf("Каналы", cards, cardHeight))
	}
	return page(rows...)
}

// searchView — строка поиска и результаты. Пока пользователь набирает, запрос
// ищется по индексу; Enter и «Найти» добавляют серверные направления.
func (a *App) searchView() ui.View {
	st := a.results.Get()
	rows := []ui.View{
		ui.HBox(
			liveField(a.icons.search, "Песня или исполнитель", &a.query, a.runSearch, a.searchTyped).MainWeight(1),
			button("Найти", true, func() { a.runSearch(a.query.Peek()) }),
		).Spacing(12).CrossAlign(layout.CrossStretch),
	}
	switch {
	case st.Query == "":
		rows = append(rows, a.emptyState(a.icons.search, "Что ищем?",
			"Начните набирать название или исполнителя — результаты появляются уже во время набора, по всей музыке, которую Граммофон нашёл в «Избранном» и каналах. Ничего добавлять не нужно."))
	case st.Searching && len(st.Results) == 0:
		rows = append(rows, ui.Label("Ищем «"+st.Query+"»…").Style(stMuted).WrapMode(gui.WrapWordChar))
	case len(st.Results) == 0:
		text := "По запросу «" + st.Query + "» ничего не нашлось"
		if st.Failed != "" {
			text = st.Failed
		}
		if a.homeData.Get().Count == 0 {
			text += ". Музыка ещё собирается — попробуйте через минуту"
		}
		rows = append(rows, a.emptyState(a.icons.search, "Ничего не нашли", text))
	default:
		note := ui.Label(count(len(st.Results), "трек", "трека", "треков")).Style(stSmall)
		if st.Searching {
			note = ui.Label("Показаны первые результаты — ищем дальше…").Style(stSmall)
		} else if st.Local {
			note = ui.Label(count(len(st.Results), "трек", "трека", "треков") + " в индексе · Enter — ещё и по всему Telegram").
				Style(stSmall).Tooltip("Enter или «Найти» добавят глобальный поиск Telegram и поиск по тексту постов ваших каналов")
		}
		rows = append(rows,
			ui.HBox(note, ui.HBox().MainWeight(1), button("Играть всё", false, func() { a.playAll(st.Results, 0) })).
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
	title, hint, tracks, more := "Любимое", "", a.lib.Liked(), false
	switch pg.Kind {
	case PageRecent:
		title, tracks = "Недавние", a.lib.Recent()
	case PagePlaylist:
		title = "Плейлист"
		if p, ok := a.lib.Playlist(pg.ID); ok {
			title, tracks = p.Name, a.lib.Tracks(p.TrackIDs)
		} else {
			hint = "Плейлист удалён"
		}
	case PageSource, PageArtist, PageMood:
		tracks, more = a.indexTracks(pg)
		title = pg.ID
		if pg.Kind == PageSource {
			title = pg.Source.Title
		}
	}
	if more {
		hint = " · собираем дальше"
	}
	if hint == "" || len(tracks) > 0 {
		hint = count(len(tracks), "трек", "трека", "треков") + hint
	}
	// Действия стоят под названием, а не у правого края экрана: так кнопки
	// связаны с заголовком, к которому относятся.
	head := ui.HBox(
		a.pgTile(pg),
		ui.VBox(
			ui.Label(title).Style(stTitle).WrapMode(gui.WrapWordChar),
			ui.Label(hint).Style(stMuted).WrapMode(gui.WrapWordChar),
			ui.HBox(
				button("Играть", true, func() { a.playAll(tracks, 0) }),
				button("Перемешать", false, func() { a.shuffleAll(tracks) }),
			).Spacing(12).Paddings(geometry.Insets{Top: 12}),
		).Spacing(4).MainWeight(1),
	).Spacing(24).CrossAlign(layout.CrossCenter)

	rows := []ui.View{head}
	switch {
	case len(tracks) > 0:
		rows = append(rows, a.trackList(tracks))
	case pg.Kind == PageSource:
		rows = append(rows, a.emptyState(a.icons.at, "Музыка ещё собирается",
			"Это занимает около минуты. Если канал закрытый, его музыка недоступна."))
	case pg.Kind == PageArtist || pg.Kind == PageMood:
		rows = append(rows, a.emptyState(a.pgIcon(pg), "Пока ничего не нашлось",
			"Подборка собирается из музыки индекса и пополняется по мере выкачки."))
	default:
		rows = append(rows, a.emptyState(a.icons.note, "Здесь пока пусто",
			"Нажмите «⋯» у трека и выберите «В плейлист» или «В избранное»."))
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

// settingsView — внешний вид, звук, кэш и подключение Telegram.
func (a *App) settingsView() ui.View {
	a.settingsRev.Get() // страница перерисовывается при каждом изменении настроек
	s := a.settings.Get()
	t := a.theme.Peek()
	auth := a.auth.Get()

	row := func(label, hint string, control ui.View) ui.View {
		caption := ui.VBox(ui.Label(label).Style(stBodyBold)).Spacing(2).MainWeight(1)
		if hint != "" {
			caption = caption.Children(ui.Label(label).Style(stBodyBold), ui.Label(hint).Style(stSmall).WrapMode(gui.WrapWordChar))
		}
		return ui.HBox(caption, control).Spacing(20).CrossAlign(layout.CrossCenter)
	}
	card := func(title string, rows ...ui.View) ui.View {
		return ui.VBox(append([]ui.View{eyebrow(title)}, rows...)...).
			Spacing(20).CrossAlign(layout.CrossStretch).Style(stCard).Paddings(in(20))
	}

	themeChips := ui.HBox(
		a.chip("Системная", s.Theme == settings.ThemeSystem, func() { a.setTheme(settings.ThemeSystem) }),
		a.chip("Светлая", s.Theme == settings.ThemeLight, func() { a.setTheme(settings.ThemeLight) }),
		a.chip("Тёмная", s.Theme == settings.ThemeDark, func() { a.setTheme(settings.ThemeDark) }),
	).Spacing(8).CrossAlign(layout.CrossCenter)

	// Образцы акцента; выбранный обведён кольцом.
	swatches := make([]ui.View, 0, len(settings.Presets)+3)
	for _, hex := range settings.Presets {
		hex := hex
		var swatch ui.View = plainButton().Style(stSwatchPrefix+hex).Tooltip(hex).Padding(0).
			MinSize(30, 30).MaxSize(30, 30).OnClick(func() { a.setAccent(hex) })
		if strings.EqualFold(s.Accent, hex) {
			swatch = ui.HBox(swatch).Style(stSwatchRing).Paddings(in(3))
		}
		swatches = append(swatches, swatch)
	}
	if !slices.Contains(settings.Presets, s.Accent) {
		swatches = append(swatches, ui.HBox(plainButton().Style(stSwatchPrefix+s.Accent).Padding(0).MinSize(30, 30).MaxSize(30, 30)).
			Style(stSwatchRing).Paddings(in(3)))
	}
	swatches = append(swatches, ui.HBox().MainWeight(1),
		inputField(a.icons.plus, "Свой #RRGGBB", &a.customHex, dropArg(a.applyCustomAccent)).MinWidth(200),
		button("Применить", false, a.applyCustomAccent),
	)
	// Образцы выносятся на отдельную строку: рядом с пояснением они отнимали
	// у него ширину, и пояснение сворачивалось в узкий столбик.
	accent := ui.VBox(
		ui.Label("Акцент").Style(stBodyBold),
		ui.Label("Цвет плиток, прогресса и маркеров.").Style(stSmall).WrapMode(gui.WrapWordChar),
		ui.HBox(swatches...).Spacing(12).CrossAlign(layout.CrossCenter),
	).Spacing(8).CrossAlign(layout.CrossStretch)

	volume := ui.HBox(ui.Icon(a.icons.volume).Size(iconSize).Style(stIcon),
		a.slider(func() float64 { return s.Volume }, a.setVolume, t, nil).MinWidth(220).MaxWidth(220).MinHeight(22),
		ui.Label(fmt.Sprintf("%d%%", int(s.Volume*100))).Style(stCaption).MinWidth(44),
	).Spacing(12).CrossAlign(layout.CrossCenter)

	repeatChips := ui.HBox(
		a.chip("Выкл", s.Repeat == int(player.RepeatOff), func() { a.setRepeat(player.RepeatOff) }),
		a.chip("Все", s.Repeat == int(player.RepeatAll), func() { a.setRepeat(player.RepeatAll) }),
		a.chip("Один", s.Repeat == int(player.RepeatOne), func() { a.setRepeat(player.RepeatOne) }),
	).Spacing(8).CrossAlign(layout.CrossCenter)

	var cacheChips []ui.View
	for _, gb := range []int{1, 2, 5, 10} {
		gb := gb
		cacheChips = append(cacheChips, a.chip(fmt.Sprintf("%d ГБ", gb), s.CacheLimitMB == gb*1024,
			func() { a.settings.Update(func(x *settings.Settings) { x.CacheLimitMB = gb * 1024 }) }))
	}

	rows := []ui.View{
		card("Внешний вид",
			row("Тема", "«Системная» следует настройкам ОС.", themeChips),
			accent,
		),
		card("Звук",
			row("Громкость", "", volume),
			row("Повтор", "", repeatChips),
			row("Перемешивание", "Следующий трек выбирается случайно.", a.chip("Включено", s.Shuffle, func() { a.setShuffle(!s.Shuffle) })),
		),
		card("Кэш",
			row("Скачанные треки", "Сейчас "+humanSize(a.cache.Size())+". Самые давно не звучавшие удаляются, когда место кончается.",
				button("Очистить", false, a.clearCache)),
			row("Лимит", "", ui.HBox(cacheChips...).Spacing(8)),
		),
	}
	if auth.Step == AuthDone {
		rows = append(rows, card("Telegram",
			a.accountRow(),
			row("Ключ приложения", "Сменить его можно на экране входа.", button("Сменить ключ", false, a.resetAPI)),
		))
	} else {
		rows = append(rows, card("Telegram",
			row("Аккаунт", "Вход не выполнен: чтобы слушать свою музыку, войдите в Telegram.",
				button("Войти", true, func() { a.openTab(TabLogin) })),
		))
	}
	rows = append(rows, ui.Label(brand.AppName+" "+a.opts.Version).Style(stSmall))
	return page(rows...)
}

func (a *App) setTheme(theme settings.Theme) {
	a.settings.Update(func(s *settings.Settings) { s.Theme = theme })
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
		a.showToast("Введите цвет в виде #RRGGBB, например #FF6B4A")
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
		return fmt.Sprintf("%.1f ГБ", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%d МБ", n>>20)
	case n >= 1<<10:
		return fmt.Sprintf("%d КБ", n>>10)
	}
	return fmt.Sprintf("%d Б", n)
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

// codeHint объясняет, куда смотреть: канал доставки выбирает Telegram.
func codeHint(phone string, info tgapi.CodeInfo) string {
	switch info.Via {
	case tgapi.CodeApp:
		return "Код отправлен сообщением от Telegram в вашем приложении — чат «Telegram» в списке чатов"
	case tgapi.CodeSMS:
		return "Код отправлен по SMS на " + phone
	case tgapi.CodeCall:
		return "Сейчас позвонят на " + phone + " и продиктуют код"
	case tgapi.CodeFlashCall:
		return "На " + phone + " поступит звонок: примите его, код — последние цифры номера"
	case tgapi.CodeMissedCall:
		return fmt.Sprintf("Вам позвонят с номера, начинающегося на %s, и сбросят. Код — %s этого номера",
			info.Detail, count(info.Length, "последняя цифра", "последние цифры", "последних цифр"))
	case tgapi.CodeFragment:
		return "Код для анонимного номера приходит в Fragment"
	case tgapi.CodeEmail:
		return "Код отправлен на почту " + info.Detail
	case tgapi.CodeEmailSetup:
		return "Telegram просит сначала задать почту для входа — сделайте это в официальном приложении"
	}
	return "Код отправлен на " + phone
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
	var code ui.View = ui.Label("Готовим код…").Style(stMuted)
	if st.QR != nil {
		side := float32(st.QR.Bounds().Dx())
		code = ui.Image(covers.RoundCorners(st.QR, 10)).ContentSize(side, side)
	}
	steps := []string{
		"Откройте Telegram на телефоне",
		"Настройки → Устройства → Подключить устройство",
		"Наведите камеру на код и подтвердите вход",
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

// loginView — вход одним линейным сценарием: ключ приложения → номер → код →
// при необходимости облачный пароль. Ключ спрашивается, только пока его нет
// (демо-режим). Каждый шаг — одна карточка с одним основным действием; вместо
// кода из сообщения можно войти по QR-коду.
func (a *App) loginView() ui.View {
	st := a.auth.Get()
	primary := func(label string, fn func()) ui.View { return button(label, true, fn) }
	secondary := func(items ...ui.View) ui.View { return ui.HBox(items...).Spacing(8) }
	back := func(to AuthStep) ui.View {
		return button("Назад", false, func() { a.stopQR(); a.setAuth(to, nil) })
	}

	// Когда ключа ещё нет, сценарий начинается с него — нумерация сдвигается.
	phoneNo, codeNo := 1, 2
	if a.settings.Get().APIID == 0 {
		phoneNo, codeNo = 2, 3
	}

	type step struct {
		caption, title, hint string
		fields               []ui.View
	}
	var s step
	switch st.Step {
	case AuthConnecting:
		s = step{title: "Подключаемся к Telegram", hint: "Это займёт несколько секунд"}
	case AuthCode:
		s = step{
			caption: fmt.Sprintf("Шаг %d", codeNo), title: "Код из Telegram",
			hint: codeHint(st.Phone, st.Code),
			fields: []ui.View{
				inputField(a.icons.check, "12345", &a.code, dropArg(a.signIn)),
				secondary(primary("Войти", a.signIn), back(AuthPhone)),
			},
		}
		// Повтор возможен, только если сервер назвал запасной канал — обычно звонок.
		if st.Code.Resend {
			s.fields = append(s.fields, secondary(button("Прислать код ещё раз", false, a.resendCode)))
		}
	case AuthQR:
		s = step{
			caption: fmt.Sprintf("Шаг %d", phoneNo), title: "Вход по QR-коду",
			hint:   "Отсканируйте код в приложении Telegram на телефоне",
			fields: []ui.View{qrView(st), centered(back(AuthPhone))},
		}
	case AuthPassword:
		backTo := AuthCode // после QR-кода шага с кодом не было
		if st.Code.Hash == "" {
			backTo = AuthPhone
		}
		s = step{
			caption: "Почти готово", title: "Облачный пароль",
			hint: "У аккаунта включена двухфакторная защита",
			fields: []ui.View{
				secretField(&a.password, dropArg(a.enterPassword)),
				secondary(primary("Продолжить", a.enterPassword), back(backTo)),
			},
		}
	case AuthPhone:
		s = step{
			caption: fmt.Sprintf("Шаг %d", phoneNo), title: "Номер телефона",
			hint: "В международном формате: +7 900 123-45-67",
			fields: []ui.View{
				inputField(a.icons.user, "+7 900 123-45-67", &a.phone, dropArg(a.sendCode)),
				secondary(primary("Отправить код", a.sendCode),
					// Надёжнее кода: телефон сам подтверждает вход, сообщение искать не нужно.
					button("Или по QR-коду", false, a.startQR)),
			},
		}
	default: // демо-режим: ключа ещё нет — с него и начинаем
		s = step{
			caption: "Шаг 1", title: "Ключ приложения",
			hint: "Telegram выдаёт каждому приложению личный ключ. Создайте его один раз на my.telegram.org и вставьте два значения — они останутся только на этом компьютере.",
			fields: []ui.View{
				inputField(a.icons.user, "api_id — число, например 1234567", &a.apiID, dropArg(a.saveAPI)),
				inputField(nil, "api_hash — строка с той же страницы", &a.apiHash, dropArg(a.saveAPI)),
				secondary(primary("Продолжить", a.saveAPI)),
				secondary(
					button("Открыть my.telegram.org", false, a.openKeyPage),
					button("Позже", false, func() { a.openTab(TabHome) }),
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
		fields = append(fields, ui.Label("Ждём ответа Telegram…").Style(stSmall))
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
