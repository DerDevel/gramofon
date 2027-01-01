package appui

import (
	"fmt"
	"strings"
	"time"

	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/icon/svg"
	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/ui"
	wui "github.com/golang-gui/goui/widgets/ui"

	"gramofon/internal/brand"
	"gramofon/internal/domain"
	"gramofon/internal/player"
	"gramofon/internal/settings"
)

// root — фон окна, оболочка и всё, что лежит поверх неё. MainWeight(1)
// отдаёт ей всю высоту окна: иначе Overlay без собственного размера схлопнется.
// Из состояний читает только тему: остальное — в своих сборках (shellView,
// dialogLayer, toastLayer), и изменение одного не перестраивает соседей.
func (a *App) root() ui.View {
	t := a.theme.Get()
	// Фон ровный: мягкий градиент на большой площади в 8-битном цвете
	// распадается на заметные полосы.
	return ui.Overlay(
		canvas(func(p gui.Painter, size geometry.Size) {
			p.FillRect(geometry.Rectangle{Size: size}, brush(t.BG))
		}),
		// Живой фон выбранного стиля, если включён в настройках: стоит
		// в дереве всегда, при ровном фоне ничего не рисует.
		ui.OverlayItem(ui.Build(func() ui.View { return a.background(t) })).Fill(true),
		ui.OverlayItem(ui.Build(a.shellView)).Fill(true),
		ui.OverlayItem(ui.Build(a.dialogLayer)).Fill(true),
		ui.OverlayItem(ui.Build(a.toastLayer)).OnPosition(toastPosition),
	).MainWeight(1)
}

// shellView — оболочка окна: шапка, колонка, страница и панель плеера. Каждая
// из них — своя сборка со своими зависимостями. Родительская сборка выполняет
// и детские (ui.Build), поэтому всё, что меняется часто, живёт только в
// детской: панель плеера читает состояние плеера, приходящее до пяти раз в
// секунду. Пока его читал корень, окно собиралось целиком, со всеми строками
// открытого списка, на каждый такой сигнал — оттого длинная подборка
// замирала при воспроизведении.
func (a *App) shellView() ui.View {
	t := a.theme.Get()
	if a.screen.Get().Tab == TabLogin {
		return ui.VBox(ui.Build(func() ui.View { return a.header(t) }),
			ui.VBox(ui.Build(a.loginView)).MainWeight(1).CrossAlign(layout.CrossStretch)).
			CrossAlign(layout.CrossStretch)
	}
	main := ui.HBox(
		ui.Build(func() ui.View { return a.rail(t) }),
		// Идентификатор зависит от экрана: у каждого экрана свой экземпляр
		// прокрутки — новый открывается с начала, а вернувшийся застают на месте.
		ui.ScrollView(ui.Build(a.screenView)).ID(pageScrollID+a.pageKey()).
			Direction(ui.ScrollVertical).MainWeight(1).
			VScrollBarOptions(ui.ScrollBarOptions{Thickness: 8, ThumbThickness: 4}),
	).Spacing(0).CrossAlign(layout.CrossStretch).MainWeight(1)
	return ui.VBox(
		ui.Build(func() ui.View { return a.header(t) }),
		main,
		ui.Build(a.playerBarView),
	).CrossAlign(layout.CrossStretch)
}

// playerBarView — панель плеера: отдельная сборка ради состояния плеера.
func (a *App) playerBarView() ui.View { return a.playerBar(a.theme.Get()) }

// pageScrollID — идентификатор прокрутки экрана; дописывается ключ страницы.
const pageScrollID = "page-scroll:"

// pageScroll — прокрутка открытой страницы; nil, если та ещё не собрана.
func (a *App) pageScroll() *gui.ScrollView {
	sv, _ := a.app.FindWidget("main", pageScrollID+a.pageKey()).(*gui.ScrollView)
	return sv
}

func (a *App) pageKey() string {
	s := a.screen.Peek()
	return fmt.Sprintf("%d/%d/%s/%s", s.Tab, s.Page.Kind, s.Page.Source.Key(), s.Page.ID)
}

// padded — отступы вокруг вида (у Label и Icon своих модификаторов нет).
func padded(v ui.View, ins geometry.Insets) *ui.BoxView { return ui.HBox(v).Paddings(ins) }

// header — логотип-блок, вкладки, тема и настройки; заодно область
// перетаскивания окна. Вкладки — ссылки nav-bar: активная выделяется весом
// и оранжевой плашкой-маркером, без «таблетки».
func (a *App) header(t Theme) ui.View {
	screen := a.screen.Get()
	tab := func(id Tab, label string) ui.View {
		// Слот маркера постоянный, подсвечивается только цвет: иначе активная
		// вкладка выше остальных, и высота шапки прыгает между страницами.
		marker, textStyle := stTabMarker, stTabText
		if screen.Tab == id {
			marker, textStyle = stAccentBar, stTabTextActive
		}
		content := ui.VBox(
			ui.Label(label).Style(textStyle),
			ui.HBox().Style(marker).MinSize(26, 3).MaxSize(26, 3),
		).MainAlign(layout.MainCenter).Spacing(4)
		return plainButton().Content(content).Style(stTab).
			Paddings(geometry.Insets{Left: 16, Right: 16, Top: 8, Bottom: 8}).OnClick(func() { a.openTab(id) })
	}
	themeIcon := a.icons.sun
	if t.Dark {
		themeIcon = a.icons.moon
	}
	// Индикатор выкачки — значок справа, у кнопок темы и настроек: локап
	// бровки в миниатюре без подписи. Дети строки неизменны, значок только
	// прячется: условные дети ломают согласование дерева и теряют логотип.
	brand := ui.HBox(
		ui.Image(a.logo).ContentSize(34, 34),
		ui.Label(brand.AppName).Style(stBrand),
	).Spacing(12).CrossAlign(layout.CrossCenter)
	return ui.HeaderBar(ui.HBox(
		brand,
		ui.HBox(tab(TabHome, tr("Главная")), tab(TabSearch, tr("Поиск")), tab(TabLibrary, tr("Медиатека"))).
			Spacing(4).MainAlign(layout.MainCenter).CrossAlign(layout.CrossCenter).Style(stTabs).Paddings(in(4)),
		ui.HBox().MainWeight(1),
		ui.HBox(ui.Icon(a.icons.download).Size(iconSize).Style(stIconAccent)).
			Tooltip(tr("Обновляем библиотеку — подборки пополняются")).
			Visible(a.indexBusy.Peek()),
		a.iconButton(themeIcon, iconSize, 40, stIconAccent, tr("Тема: системная → светлая → тёмная"), a.cycleTheme),
		a.iconButton(a.icons.settings, iconSize, 40, stIconAccent, tr("Настройки"), func() { a.openTab(TabSettings) }),
	).Spacing(16).CrossAlign(layout.CrossCenter).Paddings(geometry.Insets{Left: 16, Right: 16, Top: 8, Bottom: 8})).
		Style(stHeader).Padding(0)
}

func (a *App) cycleTheme() {
	var next settings.Theme
	switch a.settings.Get().Theme {
	case settings.ThemeSystem:
		next = settings.ThemeLight
	case settings.ThemeLight:
		next = settings.ThemeDark
	default:
		next = settings.ThemeSystem
	}
	a.settings.Update(func(s *settings.Settings) { s.Theme = next })
}

// rail — левая колонка: подборки, плейлисты и каналы пользователя; аккаунт
// всегда внизу, остальное прокручивается. Значки всех пунктов стоят на одной
// линии, названия — тоже: колонка читается как список, а разделы в ней
// открывают заголовки-бровки с оранжевым маркером. Активный пункт — чернильный
// текст и акцентный значок-маркер.
func (a *App) rail(t Theme) ui.View {
	screen := a.screen.Get()
	item := func(icon *svg.Source, label string, active bool, fn func()) ui.View {
		return a.railRow(ui.Icon(icon).Size(iconSize).Style(railInk(active)), label, active, fn)
	}
	// thumbItem — пункт с обложкой вместо значка: у плейлиста с треками
	// своя картинка, как в лучших плеерах; пустой держит значок.
	thumbItem := func(thumb *domain.Track, label string, active bool, fn func()) ui.View {
		if thumb == nil {
			return item(a.icons.note, label, active, fn)
		}
		return a.railRow(a.cover(*thumb, 24), label, active, fn)
	}
	on := func(pg Page) bool {
		return screen.Tab == TabLibrary && screen.Page.Kind == pg.Kind && screen.Page.ID == pg.ID &&
			screen.Page.Source.Key() == pg.Source.Key()
	}
	heading := func(title, tip string, fn func()) ui.View {
		return ui.HBox(sectionMark(title), ui.HBox().MainWeight(1),
			a.iconButton(a.icons.plus, iconSize, 32, stIcon, tip, fn)).
			Spacing(8).CrossAlign(layout.CrossCenter).Paddings(geometry.Insets{Left: 1, Top: 16, Bottom: 4})
	}
	rows := []ui.View{
		padded(sectionMark(tr("ПОДБОРКИ")), geometry.Insets{Left: 1, Bottom: 6}),
		item(a.icons.heart, tr("Любимое"), on(Page{Kind: PageLiked}), func() { a.openPage(Page{Kind: PageLiked}) }),
		item(a.icons.clock, tr("Недавние"), on(Page{Kind: PageRecent}), func() { a.openPage(Page{Kind: PageRecent}) }),
		item(a.icons.download, tr("Скачанные"), on(Page{Kind: PageCached}), func() { a.openPage(Page{Kind: PageCached}) }),
		heading(tr("ПЛЕЙЛИСТЫ"), tr("Новый плейлист"), a.promptPlaylist),
	}
	playlists := a.libData.Get().Playlists
	if len(playlists) == 0 {
		rows = append(rows, padded(ui.Label(tr("Пока нет плейлистов")).Style(stMenuHint), geometry.Insets{Left: 12}))
	}
	for _, p := range playlists {
		var first *domain.Track
		if tracks := a.lib.Tracks(p.TrackIDs); len(tracks) > 0 {
			first = &tracks[0]
		}
		rows = append(rows, thumbItem(first, p.Name, on(Page{Kind: PagePlaylist, ID: p.ID}),
			func() { a.openPage(Page{Kind: PagePlaylist, ID: p.ID}) }))
	}
	rows = append(rows, heading(tr("КАНАЛЫ"), tr("Добавить канал"), a.pickSources))
	for _, s := range a.libData.Get().Sources {
		pg := Page{Kind: PageSource, Source: s}
		rows = append(rows, item(a.icons.at, s.Title, on(pg), func() { a.openPage(pg) }))
	}
	return ui.VBox(
		ui.ScrollView(ui.VBox(rows...).Spacing(2).CrossAlign(layout.CrossStretch)).Direction(ui.ScrollVertical).
			MainWeight(1).VScrollBarOptions(ui.ScrollBarOptions{Policy: ui.ScrollBarHidden}),
		a.accountItem(),
	).Spacing(8).CrossAlign(layout.CrossStretch).
		Paddings(geometry.Insets{Left: 12, Right: 12, Top: 8, Bottom: 8}).MinWidth(240).MaxWidth(240)
}

// railRow — строка колонки: ведущий элемент (значок или обложка 24), название
// бегущей строкой; открытый раздел — заливка, акцентный значок и чернильный
// текст. Название — бегущая строка: длинное не переносится на вторую строку,
// а уезжает влево, пока курсор над пунктом.
func (a *App) railRow(lead ui.View, label string, active bool, fn func()) ui.View {
	text := a.marquee(line(label, railText(active))).ofRow().MainWeight(1)
	style := stRailItem
	if active {
		style = stRailItemOn
	}
	return rowButton().Content(ui.HBox(lead, text).
		Spacing(12).CrossAlign(layout.CrossCenter)).Style(style).OnHover(text.setHover).
		FocusOnPointer(false).Paddings(geometry.Insets{Left: 12, Right: 12, Top: 8, Bottom: 8}).OnClick(fn)
}

// railInk — стиль ведущего значка: у открытого раздела акцентный маркер.
func railInk(active bool) string {
	if active {
		return stRailIconOn
	}
	return stIcon
}

// railText — стиль названия: открытый раздел читается чернильным жирным.
func railText(active bool) string {
	if active {
		return stRailTextActive
	}
	return stRailText
}

// accountItem — аватар и имя внизу колонки, а без входа — кнопка входа.
// Читает состояние аккаунта и аватара: иначе колонка, собранная в первом кадре,
// не узнавала бы о входе и до первой смены экрана показывала кнопку входа.
func (a *App) accountItem() ui.View {
	auth := a.auth.Get()
	a.avatarRev.Get()
	if auth.Step != AuthDone {
		// Пилюля обнимает содержимое: в колонке фиксированной ширины
		// растянутая на всю ширину кнопка выглядела строкой списка, а длинная
		// подпись не помещалась и срезалась краем. Контекст — колонка
		// «Граммофона», поэтому достаточно короткого «Войти».
		return centered(plainButton().Content(ui.HBox(
			ui.Icon(a.icons.user).Size(iconSize).Style(stPillIcon), ui.Label(tr("Войти")).Style(stChipOnText)).
			Spacing(10).CrossAlign(layout.CrossCenter)).
			Style(stButton).Paddings(geometry.Insets{Left: 16, Right: 16, Top: 8, Bottom: 8}).
			OnClick(func() { a.openTab(TabLogin) }))
	}
	name := auth.Name
	if name == "" {
		name = tr("Аккаунт Telegram")
	}
	text := a.marquee(line(name, stRailText)).ofRow().MainWeight(1)
	return rowButton().Content(ui.HBox(a.avatarPicture(34), text).Spacing(12).CrossAlign(layout.CrossCenter)).
		Style(stRailItem).OnHover(text.setHover).
		FocusOnPointer(false).Paddings(geometry.Insets{Left: 12, Right: 12, Top: 8, Bottom: 8}).
		OnClick(func() { a.openTab(TabSettings) })
}

// sectionMark — заголовок раздела в колонке и в меню: фирменный замок бровки
// (оранжевый маркер и разреженная заглавная подпись), компактнее, чем на
// главной, — там бровка открывает экран, здесь делит список. Маркер стоит в
// поле слева, подпись — на одной линии со значками пунктов.
func sectionMark(title string) ui.View {
	return ui.HBox(
		ui.HBox().Style(stAccentBar).MinSize(3, 14).MaxSize(3, 14),
		ui.Label(strings.ToUpper(title)).Style(stRailLabel),
	).Spacing(8).CrossAlign(layout.CrossCenter)
}

// avatarPicture — круглая фотография профиля; пока её нет или она не
// загрузилась — значок в кружке цвета акцента.
func (a *App) avatarPicture(size float32) ui.View {
	if a.avatar != nil {
		return ui.Image(a.avatar).ContentSize(size, size)
	}
	return ui.HBox(ui.Icon(a.icons.user).Size(size/2).Style(stAvatarIcon)).Style(stAvatar).
		MainAlign(layout.MainCenter).CrossAlign(layout.CrossCenter).MinSize(size, size)
}

// accountRow — кто вошёл: аватар, имя и выход.
func (a *App) accountRow() ui.View {
	a.avatarRev.Get()
	name := a.auth.Peek().Name
	if name == "" {
		name = tr("Аккаунт Telegram")
	}
	return ui.HBox(
		a.avatarPicture(56),
		ui.VBox(ui.Label(name).Style(stBodyBold),
			ui.Label(tr("Сессия хранится только на этом компьютере")).Style(stSmall).WrapMode(gui.WrapWordChar)).
			Spacing(2).MainWeight(1),
		button(tr("Выйти"), false, a.logout),
	).Spacing(16).CrossAlign(layout.CrossCenter)
}

// playerBar — панель плеера внизу: плоская лента во всю ширину окна (nav-bar
// и footer из DESIGN.md), под ней страница. Трек, управление, позиция.
func (a *App) playerBar(t Theme) ui.View {
	s := a.status.Get()
	track := s.Track
	enabled := track != nil

	var left ui.View = ui.HBox(ui.Icon(a.icons.note).Size(iconSize).Style(stIcon), ui.Label(tr("Ничего не играет")).Style(stMuted)).
		Spacing(12).CrossAlign(layout.CrossCenter).MinWidth(300).MaxWidth(300)
	a.libData.Get() // сердце текущего трека зависит от «Любимого»
	if track != nil {
		heart, heartStyle := a.icons.heart, stIcon
		if a.lib.IsLiked(track.ID) {
			heart, heartStyle = a.icons.heartFilled, stIconLiked
		}
		// Название и исполнитель — по одной строке, и текстовый блок —
		// весовой: он забирает остаток блока, а кнопки-фиксированные (обложка,
		// сердце) остаются на месте при любой длине названия.
		left = ui.HBox(
			a.cover(*track, 52),
			ui.VBox(
				a.marquee(line(track.DisplayTitle(), stBodyBold)),
				a.marquee(line(track.DisplayArtist(), stMenuHint)),
			).Spacing(2).MainWeight(1),
			a.iconButton(heart, iconSize, 36, heartStyle, tr("В избранное"), func() { a.lib.ToggleLike(*track) }),
		).Spacing(12).CrossAlign(layout.CrossCenter).MinWidth(300).MaxWidth(300)
	}

	playIcon, playLabel := a.icons.play, tr("Играть")
	if s.State == player.Playing {
		playIcon, playLabel = a.icons.pause, tr("Пауза")
	}
	// Пустой плеер — не мёртвый: «Играть» запускает недавние треки (или
	// «Любимое»), как в настоящих плеерах. Соседние кнопки требуют трек.
	start := func() { a.player.Toggle() }
	startEnabled := enabled
	if track == nil && (len(a.lib.Recent()) > 0 || len(a.lib.Liked()) > 0) {
		playLabel = tr("Играть недавнее")
		start = func() { a.playRecentFallback() }
		startEnabled = true
	}
	// Транспорт-хаб — сердце панели: соседние режимы (перемешивание, повтор)
	// стоят рядом с кнопками перехода, как в лучших плеерах, и читаются
	// одним взглядом. Включённое состояние — акцентный маркер.
	repeatIcon, repeatInk := a.icons.repeat, stIcon
	if s.Repeat == player.RepeatOne {
		repeatIcon = a.icons.repeatOne
	}
	if s.Repeat != player.RepeatOff {
		repeatInk = stIconOn
	}
	shuffleInk := stIcon
	if s.Shuffle {
		shuffleInk = stIconOn
	}
	controls := ui.HBox(
		a.iconButton(a.icons.shuffle, iconSize, 40, shuffleInk, tr("Перемешать"), func() { a.setShuffle(!s.Shuffle) }),
		a.iconButton(a.icons.previous, iconSize, 44, stIcon, tr("Предыдущий трек"), a.player.Prev).Enabled(enabled),
		plainButton().Content(ui.Icon(playIcon).Size(iconSize).Style(stPillIcon)).Style(stPlay).Tooltip(playLabel).Padding(0).
			MinSize(50, 50).MaxSize(50, 50).OnClick(start).Enabled(startEnabled),
		a.iconButton(a.icons.next, iconSize, 44, stIcon, tr("Следующий трек"), a.player.Next).Enabled(enabled),
		a.iconButton(repeatIcon, iconSize, 40, repeatInk, tr("Повтор"), a.cycleRepeat),
	).Spacing(16).MainAlign(layout.MainCenter).CrossAlign(layout.CrossCenter)

	// Пока трек грузится, полоса показывает прогресс загрузки и не реагирует.
	// Пока играет — идёт плавно: перерисовывается каждый кадр и сама доводит
	// время между событиями плеера.
	playing := func() bool { return a.status.Peek().State == player.Playing }
	fraction := func() float64 {
		if s.Duration <= 0 {
			return 0
		}
		return float64(a.playhead()) / float64(s.Duration)
	}
	commit := func(f float64) { a.player.Seek(time.Duration(f * float64(s.Duration))) }
	if s.State == player.Loading {
		fraction, commit, playing = func() float64 { return s.Progress }, func(float64) {}, nil
	}
	// Плавающий индикатор: пока курсор над полосой (или полоса тащится),
	// над ним чернильная пилюля показывает, на какое время попадёт перемотка.
	seekTime := func(f float64) string {
		if s.Duration <= 0 {
			return ""
		}
		return formatDuration(time.Duration(f * float64(s.Duration)))
	}
	seek := ui.HBox(
		ui.Label(formatDuration(a.playhead())).Style(stCaption).MinWidth(42),
		a.slider(fraction, commit, t, playing, seekTime).MainWeight(1).MinHeight(22).Enabled(enabled && s.State != player.Loading),
		ui.Label(formatDuration(s.Duration)).Style(stCaption).MinWidth(42),
	).Spacing(12).CrossAlign(layout.CrossCenter)

	// Центр — хаб с весом: он занимает ровно свою зону между боковыми.
	// Предел ширины и обёртка с центрированием здесь нельзя: перевесивший
	// долю блок налезает на правую зону, и её невидимый бокс съедает клики
	// и наведение у правого края полосы, а недобравший — не растягивает
	// полосу позиции.
	hub := ui.VBox(controls, seek).Spacing(2).CrossAlign(layout.CrossStretch).MainWeight(1)
	right := ui.HBox(
		a.iconButton(a.icons.queue, iconSize, 40, stIcon, tr("Очередь воспроизведения"), a.openQueue),
		ui.Icon(a.icons.volume).Size(iconSize).Style(stIcon),
		a.slider(func() float64 { return s.Volume }, a.setVolume, t, nil).MinWidth(110).MaxWidth(110).MinHeight(22),
	).Spacing(8).CrossAlign(layout.CrossCenter).MainAlign(layout.MainEnd).
		MinWidth(300).MaxWidth(300)

	// Лента на всю ширину окна и постоянной высоты: её размер задаёт только
	// содержимое (управление 50 + полоса 22 + поля 12), поэтому на всех
	// экранах она одна и та же. Никакого веса внутри оболочки — иначе панель
	// делила бы окно со страницей пополам. Боковые зоны одинаковой ширины —
	// хаб стоит ровно по центру окна.
	return ui.HBox(left, hub, right).
		Spacing(16).CrossAlign(layout.CrossCenter).Paddings(geometry.Insets{Left: 16, Right: 16, Top: 12, Bottom: 12}).
		Style(stPlayer)
}

func (a *App) setShuffle(on bool) {
	a.player.SetShuffle(on)
	a.settings.Update(func(s *settings.Settings) { s.Shuffle = on })
}

func (a *App) setNormalize(on bool) {
	a.settings.Update(func(s *settings.Settings) { s.Normalize = on })
}

func (a *App) setRadio(on bool) {
	a.settings.Update(func(s *settings.Settings) { s.Radio = on })
}

func (a *App) setVolume(v float64) {
	a.player.SetVolume(v)
	a.settings.Update(func(s *settings.Settings) { s.Volume = v })
}

func (a *App) cycleRepeat() {
	next := []player.Repeat{player.RepeatAll, player.RepeatOne, player.RepeatOff}[a.status.Peek().Repeat]
	a.player.SetRepeat(next)
	a.settings.Update(func(s *settings.Settings) { s.Repeat = int(next) })
}

// toastLayer — короткое сообщение внизу по центру. Появление и исчезновение
// — подъём снизу и спуск на toastTravel: прозрачность текста GOUI не анимирует.
func (a *App) toastLayer() ui.View {
	text, p := a.toast.Get(), a.toastAnim.Get()
	if text == "" {
		return ui.HBox().Visible(false)
	}
	// Длинное сообщение переносится, а не уходит за край окна.
	toast := ui.HBox(ui.Label(text).Style(stToastText).WrapMode(gui.WrapWordChar).MainWeight(1)).Style(stToast).
		Paddings(geometry.Insets{Left: 16, Right: 16, Top: 12, Bottom: 12}).MaxWidth(560)
	// Слой привязан верхним краем, поэтому нижний отступ сдвигает сообщение
	// вверх. Отступ растёт вместе с анимацией: сообщение въезжает снизу.
	return ui.VBox(toast).Paddings(geometry.Insets{Bottom: float32(p * toastTravel)}).
		CrossAlign(layout.CrossCenter)
}

// toastTravel — путь уведомления при появлении и исчезновении.
const toastTravel = 16

// toastPosition приклеивает уведомление к низу над панелью плеера; toastTravel
// компенсирует отступ в покое, чтобы место уведомления не зависело от анимации.
func toastPosition(available, size geometry.Size, pos *geometry.Point) {
	pos.X = (available.Width - size.Width) / 2
	pos.Y = available.Height - size.Height - 110 + toastTravel
}

// dialogLayer — затемнение и панель действий по центру окна. При появлении
// вуаль темнеет, панель поднимается на место.
func (a *App) dialogLayer() ui.View {
	d, p := a.dialog.Get(), a.dialogAnim.Get()
	if d.Kind == "" {
		return ui.HBox().Visible(false)
	}
	// В тёмной теме вуаль темнее: лёгкое затемнение на почти чёрном фоне не видно.
	strength := 0.3
	if a.theme.Peek().Dark {
		strength = 0.66
	}
	// Ширина панели: очередь шире остальных в 2,5 раза — строки с обложкой,
	// сердечком и меню помещаются в одну линию; каталог каналов — шире меню:
	// названия каналов и подписчики читаются в одну строку.
	wMin, wMax := float32(380), float32(420)
	if d.Kind == "queue" {
		wMin, wMax = 950, 1050
	}
	if d.Kind == "catalog" {
		wMin, wMax = dialogCatalogWidth-20, dialogCatalogWidth
	}
	// Содержимое — колонка, где последняя строка (лента) уступает, когда панели
	// не хватает высоты: панель центрируется и ни при каком окне не уходит за
	// его края. Вес нужен только для уступки: на свободное место колонка не
	// растёт, panelView меряет детей по содержимому.
	inner := ui.VBox(dialogPanel(8, a.dialogContent(d)...).MainWeight(1)).Paddings(in(20))
	// Включённый живой фон — панель стеклянная: размытый кадр фона сэмплируется
	// внутри неё, на тех же позициях окна. Ровный фон — плотная панель
	// с тенью, как раньше.
	veil := func() float64 { return p * strength }
	var panel ui.View
	if a.bgStyle() != "" {
		panel = a.glassPanel(a.theme.Peek(), inner, veil).MinWidth(wMin).MaxWidth(wMax)
	} else {
		panel = ui.VBox(inner).Style(stDialog).MinWidth(wMin).MaxWidth(wMax)
	}
	// Панель лежит в рамке с полями до краёв окна и верхним отступом. Рамка
	// центрирована, и когда отступ тает, панель поднимается на половину
	// dialogTravel.
	box := ui.VBox(panel).Paddings(geometry.Insets{
		Top: float32((1-p)*dialogTravel) + dialogMargin, Bottom: dialogMargin, Left: dialogMargin, Right: dialogMargin,
	})
	return ui.Overlay(
		scrim(veil, a.closeDialog),
		ui.OverlayItem(box).OnPosition(func(available, size geometry.Size, pos *geometry.Point) {
			pos.X = (available.Width - size.Width) / 2
			pos.Y = (available.Height - size.Height) / 2
		}),
	)
}

// dialogTravel — начальный отступ рамки панели; видимый подъём — половина.
const dialogTravel = 28

// dialogMargin — поля между панелью диалога и краями окна.
const dialogMargin = 24

// dialogCatalogWidth — ширина панели каталога каналов: названия каналов и
// подписчики читаются в одну строку.
const dialogCatalogWidth = 560

// dialogScroll — лента меню: сворачивается до содержимого, пока оно короткое,
// и не растёт выше limit (0 — предела нет; окно само уступает место через
// dialogPanel).
func dialogScroll(content ui.View, limit float32) *ui.ScrollViewView {
	if limit > 0 {
		return ui.ScrollView(content).Direction(ui.ScrollVertical).MaxHeight(limit).
			VScrollBarOptions(ui.ScrollBarOptions{Thickness: 8, ThumbThickness: 4})
	}
	return ui.ScrollView(content).Direction(ui.ScrollVertical).
		VScrollBarOptions(ui.ScrollBarOptions{Thickness: 8, ThumbThickness: 4})
}

// dialogRows — содержимое меню, которое может не поместиться в окно: колонка
// строк в ленте.
func dialogRows(rows []ui.View) ui.View {
	return dialogScroll(ui.VBox(rows...).Spacing(8).CrossAlign(layout.CrossStretch), 0)
}

// dialogContent — всплывающие меню. Ступени во всех одни: заголовок панели
// (18/700), разделы — бровка с оранжевым маркером, пункты — значок и название
// обычным весом с мелким пояснением. Заголовки и поля отступают на ту же
// линию, что и значки; между частями меню — волосок. Названия и пояснения — по
// одной строке: длинные уезжают влево под курсором (см. marquee).
func (a *App) dialogContent(d dialog) []ui.View {
	action, heading := a.menuRow, a.menuHeading
	switch d.Kind {
	case "capture":
		// Окно захвата: следующее сочетание клавиш становится глобальной
		// комбинацией действия, открытого из настроек. Действие хранится в
		// приложении, а не в диалоге: у окна своя роль («capture»).
		zone := a.captureZone(a.hotkeyCapture)
		return []ui.View{
			ui.VBox(
				ui.Label(tr("Нажмите сочетание клавиш…")).Style(stBodyBold).WrapMode(gui.WrapWordChar),
				zone,
				padded(ui.Label(tr("Esc — отмена")).Style(stMenuHint), geometry.Insets{Left: 12, Bottom: 6}),
			).Spacing(10).Paddings(geometry.Insets{Left: 12, Right: 12, Top: 8, Bottom: 8}),
		}
	case "menu":
		track := *d.Track
		likeLabel, likeIcon, likeHint := tr("В избранное"), a.icons.heart, tr("Добавится в раздел «Любимое»")
		if a.lib.IsLiked(track.ID) {
			likeLabel, likeIcon, likeHint = tr("Убрать из любимого"), a.icons.heartFilled, tr("Пропадёт из раздела «Любимое»")
		}
		one := []domain.Track{track}
		// У каждой строки есть пояснение: «Играть», «Играть дальше» и «В конец
		// очереди» различаются с первого взгляда. При перемешивании порядок
		// очереди случайный — пояснения это учитывают.
		queueHint := tr("После всех треков в очереди")
		if a.status.Peek().Shuffle {
			queueHint = tr("В случайном порядке среди ещё не прозвучавших")
		}
		// О треке — заголовок, отделяется от действий волоском; дальше
		// действия группами: очередь, радио, «сохранить и отправить». Всё
		// меню — в ленте: в низком окне панель не должна уходить за его края.
		return []ui.View{dialogRows([]ui.View{
			ui.VBox(a.trackText(track)).Paddings(geometry.Insets{Left: 12, Right: 12, Top: 4, Bottom: 8}),
			menuRule(),
			action(a.icons.play, tr("Играть"), tr("Заменит очередь этим треком"), func() { a.closeDialog(); a.playAll(one, 0) }),
			action(a.icons.playNext, tr("Играть дальше"), tr("Сразу после текущего трека"), func() { a.closeDialog(); a.player.PlayNext(one) }),
			action(a.icons.note, tr("В конец очереди"), queueHint, func() { a.closeDialog(); a.player.AddToQueue(one) }),
			menuRule(),
			action(a.icons.radio, tr("Играть похожие"), tr("Радио: тот же исполнитель и канал"), func() { a.closeDialog(); a.playSimilar(track) }),
			menuRule(),
			action(a.icons.send, tr("Переслать себе"), tr("Трек прилетит в «Избранное» Telegram"), func() { a.closeDialog(); a.forwardTrack(track) }),
			action(likeIcon, likeLabel, likeHint, func() { a.closeDialog(); a.lib.ToggleLike(track) }),
			action(a.icons.playlistAdd, tr("В плейлист…"), tr("В один из ваших списков"), func() { a.showDialog(dialog{Kind: "playlists", Track: d.Track}) }),
		})}
	case "queue":
		a.queueRev.Get() // окно строк расширяется прокруткой
		a.libData.Get()  // сердечки строк следуют за «Любимым»
		if len(a.queueTracks) == 0 {
			return []ui.View{heading(tr("Очередь пуста"))}
		}
		list := []ui.View{}
		for i := a.queueFrom; i < min(a.queueTo, len(a.queueTracks)); i++ {
			i, t := i, a.queueTracks[i]
			current := i == a.queueIndex
			heart, heartStyle := a.icons.heart, stIcon
			if a.lib.IsLiked(t.ID) {
				heart, heartStyle = a.icons.heartFilled, stIconLiked
			}
			tail := []ui.View{}
			if current {
				tail = append(tail, ui.HBox().Style(stLiveDot).MinSize(8, 8).MaxSize(8, 8))
			}
			tail = append(tail,
				ui.Label(formatDuration(t.Duration)).Style(stCaption).MinWidth(42),
				a.iconButton(heart, iconSize, 36, heartStyle, tr("В избранное"), func() { a.lib.ToggleLike(t) }),
				a.iconButton(a.icons.more, iconSize, 36, stIcon, tr("Ещё"), func() { a.openTrackMenu(t) }),
			)
			list = append(list, rowMenu(wui.ListRow("").
				Prefix(stretch(ui.HBox(a.cover(t, 44), a.trackText(t)).Spacing(12).CrossAlign(layout.CrossCenter))).
				Suffix(ui.HBox(tail...).Spacing(2).CrossAlign(layout.CrossCenter)).
				Activatable(true).OnActivate(func() { a.closeDialog(); a.playQueueAt(i) }).FocusOnPointer(false).
				Spacing(12).Style(rowStyle(current)).MinHeight(48).
				Paddings(geometry.Insets{Left: 12, Right: 12, Top: 4, Bottom: 4}),
				func() { a.openTrackMenu(t) }))
		}
		// Лента с пределом высоты: длинная очередь не вытягивает панель на всё
		// окно. Идентификатор нужен наблюдателю краёв (watchQueue). Пояснение
		// об окне строк стоит под заголовком: лента всегда последняя — ей
		// колонка панели уступает место.
		queueNote := count(len(a.queueTracks), tr("трек"), tr("трека"), tr("треков"))
		if a.queueFrom > 0 || a.queueTo < len(a.queueTracks) {
			queueNote += fmt.Sprintf(tr(" · строки %d–%d — при прокрутке подгрузятся соседние"), a.queueFrom+1, a.queueTo)
		}
		rows := []ui.View{
			heading(tr("Очередь воспроизведения")),
			padded(ui.Label(queueNote).Style(stMenuHint), geometry.Insets{Left: 12, Top: 0, Bottom: 8}),
			ui.ScrollView(ui.VBox(list...).Spacing(2).CrossAlign(layout.CrossStretch)).ID(queueScrollID).
				Direction(ui.ScrollVertical).MaxHeight(430).
				VScrollBarOptions(ui.ScrollBarOptions{Thickness: 8, ThumbThickness: 4}),
		}
		return rows
	case "playlists":
		one := []domain.Track{*d.Track}
		rows := []ui.View{
			heading(tr("Добавить в плейлист")),
			action(a.icons.heart, tr("Любимое"), "", func() { a.closeDialog(); a.lib.AddToPlaylist(domain.LikedID, one) }),
		}
		for _, p := range a.libData.Get().Playlists {
			rows = append(rows, action(a.icons.note, p.Name, "", func() { a.closeDialog(); a.lib.AddToPlaylist(p.ID, one) }))
		}
		rows = append(rows, action(a.icons.plus, tr("Новый плейлист…"), "", a.promptPlaylist))
		return []ui.View{dialogRows(rows)}
	case "new-playlist":
		create := func() { a.createPlaylist(); a.closeDialog() }
		return []ui.View{
			heading(tr("Новый плейлист")),
			inputField(a.icons.note, tr("Название"), &a.newList, func(string) { create() }),
			// Растяжка слева прижимает кнопку вправо, к краю поля: в столбце с
			// растяжкой одиночная кнопка заняла бы всю ширину.
			ui.HBox(ui.HBox().MainWeight(1), button(tr("Создать"), true, create)),
		}
	case "sources":
		// Шапка закреплена, диалоги аккаунта под ней прокручиваются: их у
		// аккаунта бывает больше сотни.
		head := []ui.View{
			heading(tr("Добавить каналы")),
			padded(ui.Label(tr("Музыка канала попадает в поиск и на главную.")).Style(stMenuHint).
				WrapMode(gui.WrapWordChar).MainWeight(1), geometry.Insets{Left: 12, Right: 12, Bottom: 4}),
			ui.HBox(
				inputField(a.icons.at, tr("@username канала"), &a.sourceQuery, dropArg(a.addSourceByName)).MainWeight(1),
				button(tr("Добавить"), false, a.addSourceByName),
			).Spacing(8).CrossAlign(layout.CrossStretch),
		}
		a.sourcesRev.Get()
		added := a.addedSources()
		// Каталог с сайтов-подборок — отдельный диалог: публичные музыкальные
		// каналы, которых нет в диалогах аккаунта. Строка собирается отдельно:
		// каталог грузится порциями, и список диалогов не должен перестраиваться
		// под каждую порцию.
		head = append(head, ui.Build(a.catalogEntry))
		list := []ui.View{}
		if len(a.sources) > 0 {
			list = append(list, padded(sectionMark(tr("Ваши диалоги")), geometry.Insets{Left: 1, Top: 8, Bottom: 4}))
		}
		if len(a.sources) == 0 {
			list = append(list, padded(ui.Label(tr("Загружаем диалоги…")).Style(stMenuHint), geometry.Insets{Left: 12, Top: 8}))
		}
		for _, s := range a.sources {
			icon, hint := a.icons.plus, ""
			if added[s.Key()] {
				icon, hint = a.icons.check, tr("уже добавлен")
			}
			list = append(list, action(icon, s.Title, hint, func() { a.addSource(s) }))
		}
		return append(head, dialogScroll(ui.VBox(list...).Spacing(2).CrossAlign(layout.CrossStretch), 0))
	case "catalog":
		return a.catalogViews()
	}
	return []ui.View{action(a.icons.close, tr("Закрыть"), "", a.closeDialog)}
}

// menuRow — пункт всплывающего меню: кнопка во всю ширину панели (штатная
// кнопка центрирует содержимое, и значки строк выстраивались лесенкой), в ней
// значок и текст из одной или двух строк. Название — обычным весом: это выбор,
// а не заголовок; пояснение — мелкое и приглушённое. Длинные названия не
// переносятся и не режутся многоточием, а уезжают влево под курсором.
func (a *App) menuRow(icon *svg.Source, label, hint string, fn func()) ui.View {
	// Пустое пояснение — тоже строка: число строк в окне бегущего текста
	// постоянно, иначе при появлении пояснения дерево рассыпается.
	text := a.marquee(line(label, stMenuText), line(hint, stMenuHint)).ofRow().MainWeight(1)
	// Строка с пояснением и без — 60 и 48 px: строка текста 16-го кегля
	// занимает 30, пояснение — 23.
	pad := float32(9)
	if hint != "" {
		pad = 5
	}
	return rowButton().Content(ui.HBox(ui.Icon(icon).Size(iconSize).Style(stIcon), text).
		Spacing(16).CrossAlign(layout.CrossCenter)).Style(stMenuItem).Tooltip(label).
		OnHover(text.setHover).FocusOnPointer(false).MinHeight(48).
		Paddings(geometry.Insets{Left: 12, Right: 12, Top: pad, Bottom: pad}).OnClick(fn)
}

// menuHeading — заголовок панели меню; отступает на ту же линию, что и значки.
func (a *App) menuHeading(text string) ui.View {
	return padded(ui.Label(text).Style(stMenuTitle), geometry.Insets{Left: 12, Top: 6, Bottom: 2})
}

// menuRule — волосок между частями меню: заголовком и действиями, группами
// действий.
func menuRule() ui.View { return ui.HBox().Style(stMenuRule).MinHeight(1).MaxHeight(1) }

// catalogEntry — строка входа в каталог для диалога «Добавить каналы»: пока
// каталог пуст и не грузится, строки нет.
func (a *App) catalogEntry() ui.View {
	a.catRev.Get() // счётчик каналов и «догружаем» следуют за порциями загрузки
	loaded := len(a.catChannels)
	if loaded == 0 && !a.catLoading.Load() {
		return ui.HBox().Visible(false)
	}
	word := count(loaded, tr("канал"), tr("канала"), tr("каналов"))
	switch {
	case loaded > 0 && a.catLoading.Load():
		return a.menuRow(a.icons.compass, tr("Каталог каналов"), word+tr(" · догружаем"), a.openCatalog)
	case loaded > 0:
		return a.menuRow(a.icons.compass, tr("Каталог каналов"), word+tr(" · tlgrm.ru и tgreef.com"), a.openCatalog)
	}
	return a.menuRow(a.icons.compass, tr("Каталог каналов"), tr("Загружаем…"), a.openCatalog)
}

// catalogViews — каталог музыкальных каналов: поиск и лента строк. Клик по
// строке добавляет канал в источники; добавленные остаются в списке галочкой
// и не активны. Строк около двухсот — лента собирается окном и дорастает
// прокруткой (см. watchCatalog).
func (a *App) catalogViews() []ui.View {
	a.catQuery.Get() // список следует за текстом поиска
	a.catRev.Get()   // окно строк расширяется прокруткой
	a.libData.Get()  // галочки следуют за добавленными источниками
	rows := a.catalogRows()
	added := a.addedSources()
	list := []ui.View{}
	for i, ch := range rows {
		if i >= a.catShown {
			break
		}
		hint := "@" + ch.Username
		if ch.Subscribers > 0 {
			hint += " · " + count(ch.Subscribers, tr("подписчик"), tr("подписчика"), tr("подписчиков"))
		}
		icon, active := a.icons.plus, true
		if added[strings.ToLower(ch.Username)] {
			// Добавленному подписчики ни к чему: строка и так говорит о главном.
			icon, active, hint = a.icons.check, false, "@"+ch.Username+" · "+tr("уже добавлен")
		}
		list = append(list, wui.ListRow("").
			Prefix(stretch(ui.HBox(ui.Icon(icon).Size(iconSize).Style(stIcon),
				a.marquee(line(ch.Title, stRowTitle), line(hint, stRowHint)).MainWeight(1)).
				Spacing(16).CrossAlign(layout.CrossCenter))).
			Activatable(active).OnActivate(func() { a.addCatalogChannel(ch) }).FocusOnPointer(false).
			Spacing(16).Style(stMenuItem).MinHeight(48).
			Paddings(geometry.Insets{Left: 12, Right: 12, Top: 4, Bottom: 4}))
	}
	switch {
	case len(a.catChannels) == 0 && a.catLoading.Load():
		list = append(list, padded(ui.Label(tr("Загружаем каталог каналов…")).Style(stSmall), geometry.Insets{Left: 12, Top: 8}))
	case len(a.catChannels) == 0:
		list = append(list, padded(ui.Label(tr("Каталог каналов сейчас недоступен. Он соберётся при следующем запуске.")).
			Style(stSmall).WrapMode(gui.WrapWordChar), geometry.Insets{Left: 12, Top: 8, Right: 12}))
	case len(rows) == 0:
		list = append(list, padded(ui.Label(tr("По запросу «")+a.catQuery.Peek()+tr("» в каталоге ничего нет")).
			Style(stSmall).WrapMode(gui.WrapWordChar), geometry.Insets{Left: 12, Top: 8, Right: 12}))
	}
	// Кнопка «назад» стоит в одной строке с заголовком и попадает на линию
	// значков строк; заголовок — на линию названий.
	return []ui.View{
		ui.HBox(
			a.iconButton(a.icons.back, iconSize, 32, stIcon, tr("Назад"), a.closeDialog),
			a.menuHeading(tr("Каталог музыкальных каналов")),
		).Spacing(6).CrossAlign(layout.CrossCenter),
		padded(ui.Label(tr("Публичные каналы tlgrm.ru и tgreef.com — по числу подписчиков. Нажмите на строку, чтобы добавить канал в поиск.")).
			Style(stMenuHint).WrapMode(gui.WrapWordChar).MainWeight(1), geometry.Insets{Left: 50, Right: 12, Bottom: 4}),
		ui.HBox(inputField(a.icons.search, tr("Название, @имя или жанр"), &a.catQuery, nil).MainWeight(1)).
			CrossAlign(layout.CrossStretch).Paddings(geometry.Insets{Left: 12, Right: 12}),
		dialogScroll(ui.VBox(list...).Spacing(2).CrossAlign(layout.CrossStretch), 440).ID(catalogScrollID),
	}
}

func (a *App) promptPlaylist() { a.showDialog(dialog{Kind: "new-playlist"}) }
