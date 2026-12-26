// Package appui — интерфейс плеера в стиле «Волна»: светлая карточная
// композиция с крупной типографикой и сменным акцентом. App — презентатор:
// держит состояние экрана (ui.State) и превращает действия пользователя
// в вызовы служб; тяжёлое выполняется в горутинах, результат попадает
// в интерфейс через post.
package appui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/style"
	"github.com/golang-gui/goui/ui"

	"gramofon/internal/audio"
	"gramofon/internal/brand"
	"gramofon/internal/cache"
	"gramofon/internal/channelcat"
	"gramofon/internal/covers"
	"gramofon/internal/desktop"
	"gramofon/internal/domain"
	"gramofon/internal/hotkeys"
	"gramofon/internal/library"
	"gramofon/internal/loudness"
	"gramofon/internal/player"
	"gramofon/internal/search"
	"gramofon/internal/settings"
	"gramofon/internal/tgapi"
	"gramofon/internal/update"
)

// Options — что нужно для запуска интерфейса.
type Options struct {
	Dir     string // каталог данных: настройки, медиатека, сессия, кэш
	Version string
	// Connect создаёт настоящий шлюз Telegram по сохранённым настройкам.
	// nil-шлюз без ошибки включает демо-режим.
	Connect func(ctx context.Context, s settings.Settings) (tgapi.Gateway, error)
}

// Tab — вкладка оболочки.
type Tab int8

const (
	TabHome Tab = iota
	TabSearch
	TabLibrary
	TabSettings
	TabLogin
)

// PageKind — какой список показан в медиатеке.
type PageKind int8

const (
	PageLiked PageKind = iota
	PageRecent
	PagePlaylist
	PageSource // канал или диалог
	PageArtist
	PageMood
)

// Page — открытый список медиатеки.
type Page struct {
	Kind   PageKind
	ID     string        // плейлист, исполнитель или настроение
	Source domain.Source // канал-источник
}

// key — страница одним значением: по нему запоминаются её музыка и число
// открытых строк.
func (p Page) key() string { return fmt.Sprintf("%d/%s/%s", p.Kind, p.ID, p.Source.Key()) }

// pageTracks — музыка открытой страницы из индекса и пока она верна: индекс
// меняется каждые пару секунд выкачки, а страница собирается чаще — и обход
// индекса на десятках тысяч треков стоил бы десятков миллисекунд каждую сборку.
type pageTracks struct {
	index  *search.Index
	rev    int // редакция индекса до обхода: изменился во время — результат не запоминается надолго
	page   string
	tracks []domain.Track
	more   bool // из канала ещё выкачивается
}

// Screen — что открыто.
type Screen struct {
	Tab  Tab
	Page Page
}

// SearchState — состояние экрана поиска.
type SearchState struct {
	Query     string
	Searching bool
	Done      bool // поиск завершён
	Results   []domain.Track
	Failed    string
	Local     bool // найдено одним индексом — поиск во время набора; Enter добавит серверные направления
}

// AuthStep — шаги входа в Telegram.
type AuthStep int8

const (
	AuthConnecting AuthStep = iota // устанавливаем соединение
	AuthPhone
	AuthCode
	AuthQR // ждём, пока код отсканируют телефоном
	AuthPassword
	AuthDone
	AuthDemo // демо-режим: ключа приложения нет, вход начинается с него
)

// AuthState — вход в Telegram.
type AuthState struct {
	Step  AuthStep
	Name  string // вошедший пользователь
	Phone string
	Code  tgapi.CodeInfo
	QR    image.Image // код для входа по QR, пока Telegram его готовит — nil
	Busy  bool
	Error string
}

// dialog — панель, открытая поверх экрана: меню трека или выбор плейлиста.
type dialog struct {
	Kind  string // "" — закрыто, "menu", "playlists", "sources"
	Track *domain.Track
}

// App — презентатор: состояние экрана и действия над службами.
type App struct {
	opts     Options
	icons    *icons
	logo     image.Image // значок приложения для шапки и экрана входа
	lib      *library.Library
	settings *settings.Store
	cache    *cache.Cache
	covers   *covers.Service
	player   *player.Controller

	gwMu   sync.RWMutex
	gw     tgapi.Gateway
	search *search.Service
	index  *search.Index // музыка каталога и источников, выкачанная в фоне

	indexCtx     context.Context // живёт, пока не сменится шлюз
	indexCancel  context.CancelFunc
	indexRunning bool   // выкачка уже запущена
	recentTrack  string // последний трек, попавший в «Недавние»

	app  ui.App
	post func(fn func())

	theme    ui.State[Theme]
	screen   ui.State[Screen]
	status   ui.State[player.Status]
	results  ui.State[SearchState]
	libData  ui.State[library.Data]
	auth     ui.State[AuthState]
	homeData ui.State[homeIndex] // исполнители, настроения и каналы из индекса
	toast    ui.State[string]
	coverRev ui.State[int]
	current  ui.State[string]    // ключ трека, который грузится или играет: по нему подсвечена строка списка
	shown    ui.State[shownRows] // сколько строк списка открыто на странице
	dialog   ui.State[dialog]

	pageMemo      pageTracks      // музыка открытой страницы; только в потоке интерфейса
	coversPending atomic.Bool     // об обложках уже напомнили — повторное напоминание ждёт таймер
	closed        atomic.Bool     // окно закрыто: отложенные напоминания больше не нужны
	radioOn       atomic.Bool     // очередь продолжается похожими треками (настройка «Радио»)
	catLoading    atomic.Bool     // каталог каналов с сайтов-подборок уже загружается
	loud          *loudness.Store // множители громкости треков
	cat           *channelcat.Catalog
	catChannels   []channelcat.Channel // каналы из каталогов; пишется только в потоке интерфейса
	catQuery      ui.State[string]     // поиск по каталогу в диалоге
	catRev        ui.State[int]        // ревизия каталога: вчерашний кэш, порции загрузки, расширение окна строк
	catShown      int                  // сколько строк каталога собрано в диалоге
	stopCatalog   func()               // останавливает наблюдателя прокрутки каталога

	pendingUpdate string           // номер свежего релиза, если он новее текущей версии; читает только поток интерфейса
	indexBusy     ui.State[bool]   // библиотека пополняется выкачкой: значок в шапке справа
	listenWatch   *ui.Timer        // раз в 30 секунд докладывает серверу время прослушивания
	hotkeys       *hotkeys.Manager // X11-захват глобальных комбинаций; nil — X-дисплей недоступен
	hotkeyCapture string           // действие, чью комбинацию ждёт окно захвата; "" — окно закрыто

	moreWatch  *ui.Timer // следит за прокруткой страницы со скрытыми строками; nil — следить не за чем
	hidden     int       // сколько строк списка скрыто на странице hiddenPage
	hiddenPage string

	marqueeActive map[*marqueeState]struct{} // бегущие строки под курсором
	marqueeTimer  *ui.Timer                  // ведёт их, пока такие есть

	avatar     image.Image // фотография профиля; nil — показывается значок
	avatarRev  ui.State[int]
	dialogAnim ui.State[float64]
	toastAnim  ui.State[float64]

	// Поля ввода: значение живёт в состоянии и читается при отправке.
	query, sourceQuery, customHex                  ui.State[string]
	apiID, apiHash, phone, code, password, newList ui.State[string]

	sources    []domain.Source // диалоги пользователя для диалога «источники»
	sourcesRev ui.State[int]
	// settingsRev — ревизия настроек для страницы настроек: она читает
	// settings.Store напрямую, и без неё клик применял настройку, но не
	// менял активное состояние чипов и образцов на экране.
	settingsRev ui.State[int]

	// Снимок очереди для диалога очереди: строка диалога не должна зависеть
	// от статуса плеера (тот обновается пять раз в секунду и заставлял бы
	// панель пересобираться под каждый тик). Ревизия поднимается при
	// расширении показанного окна.
	queueTracks []domain.Track
	queueIndex  int
	queueFrom   int
	queueTo     int
	queueRev    ui.State[int]
	stopQueue   func()
	// menuBack — панель, из которой открыли меню трека (очередь): закрытие
	// меню возвращает в неё.
	menuBack *dialog

	searchCancel   context.CancelFunc
	searchSeq      int                // номер последнего изменения в поле поиска: им отменяется запоздалый поиск по индексу
	qrCancel       context.CancelFunc // прекращает ожидание сканирования QR-кода
	lastSettings   settings.Settings
	statusAt       time.Time      // когда пришло последнее событие плеера: от него полоса ведёт плавное время
	started        bool           // subscribe и connect уже запущены
	snapStarted    bool           // сценарий снимков уже запланирован
	guarded        gui.Widget     // корень, к которому уже подключён focusGuard
	guardDirty     bool           // окно пересобрано — подключить сторож заново
	sysScheme      desktop.Scheme // тема, которую предпочла система (только в потоке интерфейса)
	stopWatch      func()         // прекращает слежение за системной темой
	stopDialogAnim func()
	stopToast      func()

	media    *desktop.Media    // системный медиа-виджет (MPRIS); nil, если шины нет
	artDir   string            // файлы обложек для виджета
	artMu    sync.Mutex        // artFiles читается из потока D-Bus и потока обложек
	artFiles map[string]string // id трека → путь файла обложки
}

// playhead — позиция воспроизведения с учётом времени, прошедшего после
// последнего события плеера (они приходят раз в 200 мс): так полоса идёт
// плавно, а не скачками.
func (a *App) playhead() time.Duration {
	s := a.status.Peek()
	pos := s.Position
	if s.State == player.Playing {
		pos += time.Since(a.statusAt)
	}
	return min(pos, s.Duration)
}

// fileFetcher — адаптер к интерфейсу плеера: файлы треков идут через кэш.
type fileFetcher struct{ app *App }

func (f fileFetcher) Fetch(ctx context.Context, t domain.Track, progress func(float64)) (player.File, error) {
	gw := f.app.gateway()
	file, err := f.app.cache.Get(ctx, t, func(ctx context.Context, dst io.WriterAt) error {
		return gw.Fetch(ctx, t, dst)
	}, progress)
	if err == nil {
		// Файл с тегами докачан: разрешить поиск встроенной обложки.
		f.app.covers.RetryAfterFile(t)
	}
	return file, err
}

// Run собирает службы, подключает интерфейс и блокируется до закрытия окна.
func Run(opts Options) error {
	icons, err := loadIcons()
	if err != nil {
		return err
	}
	lib, err := library.Open(filepath.Join(opts.Dir, "library.json"))
	if err != nil {
		return err
	}
	set, err := settings.Load(filepath.Join(opts.Dir, "settings.json"))
	if err != nil {
		return err
	}
	files, err := cache.Open(filepath.Join(opts.Dir, "cache"))
	if err != nil {
		return err
	}
	output, err := player.NewOTO()
	if err != nil {
		return fmt.Errorf("звуковое устройство: %w", err)
	}
	a := &App{
		opts: opts, icons: icons, logo: brand.Icon(160), lib: lib, settings: set, cache: files,
		theme:        ui.MakeState(BuildTheme(false, set.Get().Accent)),
		screen:       ui.MakeState(Screen{Tab: TabHome}),
		libData:      ui.MakeState(lib.Data()),
		auth:         ui.MakeState(AuthState{Step: AuthConnecting}),
		dialogAnim:   ui.MakeState(1.0),
		toastAnim:    ui.MakeState(1.0),
		lastSettings: set.Get(),
	}
	for _, s := range []*ui.State[string]{&a.query, &a.sourceQuery, &a.catQuery, &a.customHex, &a.apiID, &a.apiHash, &a.phone, &a.code, &a.password, &a.newList} {
		*s = ui.MakeState("")
	}
	a.sourcesRev = ui.MakeState(0)
	a.settingsRev = ui.MakeState(0)
	a.catRev = ui.MakeState(0)
	a.catShown = catWindow
	a.queueRev = ui.MakeState(0)
	a.homeData, a.avatarRev = ui.MakeState(homeIndex{}), ui.MakeState(0)
	a.current = ui.MakeState("")
	a.shown = ui.MakeState(shownRows{Count: listStep})
	// Шлюз и индекс существуют с первого кадра, а не после подключения: окно
	// собирается раньше, чем connect закончится, и первый же кадр спрашивает
	// обложку у шлюза или полку у индекса. До подключения это демо-шлюз с
	// пустым индексом; connect заменит их настоящими.
	a.gw = tgapi.NewDemo()
	a.index = search.NewIndex(a.gw, filepath.Join(opts.Dir, "index"))
	a.search = search.New(a.gw, a.index)
	a.covers = covers.New(a.gateway, files, filepath.Join(files.Dir(), "covers"))
	a.player = player.New(fileFetcher{a}, audio.Open, output)
	defer a.player.Close()
	// Нормализация громкости: множители живут рядом с настройками и копятся
	// по мере прослушивания; включённость — из настроек (applySettings).
	loud := loudness.New(filepath.Join(opts.Dir, "loudness.json"))
	a.player.SetLoudness(loud)
	a.loud = loud
	a.cat = channelcat.Open(filepath.Join(opts.Dir, "channel-catalog.json"))
	// Радио: когда очередь проиграна, она продолжается похожими треками из
	// индекса — только память, никакой сети, поэтому можно из плеера.
	a.player.SetRadio(a.similarTracks)
	// Системные комбинации клавиш: своё X-соединение с XGrabKey; нажатия
	// приходят из любой программы. Дисплея нет (запуск под чистым Wayland) —
	// управление остаётся в окне и через медиа-клавиши.
	if m, err := hotkeys.New(func(action string) { a.post(func() { a.playerCommand(action) }) }); err == nil {
		a.hotkeys = m
		defer m.Close()
	} else {
		fmt.Fprintln(os.Stderr, "глобальные комбинации недоступны:", err)
	}
	a.applySettings(set.Get()) // сохранённые громкость, повтор и перемешивание — с первого кадра; подписка ниже приносит только изменения

	// Системный медиа-виджет — не критичная часть: без шины сеанса просто
	// обходимся без него.
	a.artDir, a.artFiles = filepath.Join(files.Dir(), "art"), map[string]string{}
	_ = os.MkdirAll(a.artDir, 0o755)
	media, err := desktop.ServeMedia(mediaSource{a}, func() { a.post(func() { a.player.Close(); a.app.Quit() }) })
	if err != nil {
		fmt.Fprintln(os.Stderr, "системный медиа-виджет недоступен:", err)
	} else {
		a.media = media
		defer media.Close()
	}
	a.cache.SetLimit(cacheLimit(set.Get())) // дальше кэш подгоняется под предел сам, после каждой загрузки
	if err := a.cache.Trim(cacheLimit(set.Get())); err != nil {
		fmt.Fprintln(os.Stderr, "не удалось освободить кэш:", err)
	}
	err = ui.Run(brand.AppID, a.build)
	a.closed.Store(true)
	if a.stopWatch != nil {
		a.stopWatch()
	}
	if a.hotkeys != nil {
		a.hotkeys.Close()
	}
	lib.Flush() // последние изменения медиатеки — на диск
	return err
}

func (a *App) gateway() tgapi.Gateway {
	a.gwMu.RLock()
	defer a.gwMu.RUnlock()
	return a.gw
}

func (a *App) searcher() *search.Service {
	a.gwMu.RLock()
	defer a.gwMu.RUnlock()
	return a.search
}

// atIndex — индекс музыки; создан в Run, поэтому никогда не nil.
func (a *App) atIndex() *search.Index {
	a.gwMu.RLock()
	defer a.gwMu.RUnlock()
	return a.index
}

// setGateway подменяет шлюз (демо → Telegram и обратно) вместе с индексом
// музыки и службой поиска. Выкачка индекса запускается после входа (startIndex).
func (a *App) setGateway(gw tgapi.Gateway) {
	a.gwMu.Lock()
	old := a.gw
	if a.indexCancel != nil {
		a.indexCancel()
	}
	a.gw, a.indexRunning = gw, false
	a.indexCtx, a.indexCancel = context.WithCancel(context.Background())
	a.index = search.NewIndex(gw, filepath.Join(a.opts.Dir, "index"))
	a.index.Load()
	a.index.Subscribe(a.indexChanged)
	a.search = search.New(gw, a.index)
	a.gwMu.Unlock()
	if old != nil {
		old.Close()
	}
	a.post(func() { // аватар и подборки принадлежали прежнему аккаунту
		a.avatar = nil
		a.avatarRev.Set(a.avatarRev.Peek() + 1)
		a.homeData.Set(homeIndex{})
		a.indexBusy.Set(false)
	})
}

// indexChanged приходит после каждого изменения индекса — всегда в своём
// потоке. Главная пересчитывает подборки, готовый поиск пополняется новыми
// находками; обход индекса в потоке интерфейса был бы слишком долгим.
func (a *App) indexChanged() {
	index := a.atIndex()
	data := summarize(index)
	busy := index.Fetching()
	a.post(func() {
		if a.atIndex() != index {
			return // шлюз сменился, данные устарели
		}
		a.homeData.Set(data)
		a.indexBusy.Set(busy) // точка в шапке: библиотека пополняется
		a.reindexSearch()
	})
}

// startIndex запускает фоновую выкачку индекса музыки. Сперва «Избранное» и
// источники пользователя — они нужнее; каталог публичных музыкальных каналов,
// который приложение подбирает само, присоединяется, когда готов.
func (a *App) startIndex() {
	a.gwMu.Lock()
	if a.indexRunning || a.indexCancel == nil {
		a.gwMu.Unlock()
		return
	}
	a.indexRunning = true
	ctx, index := a.indexCtx, a.index
	a.gwMu.Unlock()
	go index.Run(ctx)
	index.SetSources(append([]domain.Source{savedSource}, a.lib.Sources()...))
	// Индекс мог прочитаться с диска уже готовым — и не измениться, пока не
	// придут новые посты. Главная должна узнать его сразу, а не с первого изменения.
	go a.indexChanged()
	go func() {
		cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		catalog, err := a.gateway().Catalog(cctx, a.lib.Sources())
		if err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "каталог музыкальных каналов недоступен:", err)
		}
		if ctx.Err() == nil {
			index.SetSources(catalog)
			go a.indexChanged()
		}
	}()
}

// resetIndex останавливает выкачку и стирает индекс. Индекс хранится, только
// пока выполнен вход: в нём музыка «Избранного» и личных диалогов аккаунта.
// Дождаться Run обязательно: его последний запрос сохранил бы полку уже после
// очистки.
func (a *App) resetIndex() {
	a.gwMu.Lock()
	index, cancel := a.index, a.indexCancel
	if cancel != nil {
		cancel()
	}
	a.indexRunning = false
	a.indexCtx, a.indexCancel = context.WithCancel(context.Background())
	a.gwMu.Unlock()
	index.Stop()
	index.Clear()
}

// addSource запоминает канал и ставит его в очередь индекса первым — раз
// пользователь только что попросил, его музыка нужна скорее прочей.
func (a *App) addSource(src domain.Source) {
	a.lib.AddSource(src)
	a.atIndex().SetSources([]domain.Source{src})
	go a.indexChanged()
}

// removeSource убирает канал из медиатеки и из индекса.
func (a *App) removeSource(src domain.Source) {
	a.lib.RemoveSource(src)
	a.atIndex().Drop(src)
}

// loadAvatar приносит фотографию профиля и делает её круглой; без фотографии
// остаётся значок.
func (a *App) loadAvatar() {
	gw := a.gateway()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		data, err := gw.Avatar(ctx)
		if err != nil {
			return
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return
		}
		avatar := circleCrop(img, 128)
		a.post(func() {
			if a.gateway() == gw {
				a.avatar = avatar
				a.avatarRev.Set(a.avatarRev.Peek() + 1)
			}
		})
	}()
}

func cacheLimit(s settings.Settings) int64 {
	return int64(max(s.CacheLimitMB, 256)) << 20
}

// shellID — корень содержимого окна: по нему фокус-страж и снимки находят
// оболочку.
const shellID = "shell"

// windowSize — размер окна по умолчанию. GRAMOFON_WINDOW в виде «1240x1600»
// заменяет его: так на снимках виден экран целиком, а не его первый экран.
func windowSize() (width, height float32) {
	width, height = 1240, 820
	var w, h int
	if _, err := fmt.Sscanf(os.Getenv("GRAMOFON_WINDOW"), "%dx%d", &w, &h); err == nil && w >= 980 && h >= 660 {
		width, height = float32(w), float32(h)
	}
	return width, height
}

// build — корневая сборка. Вызывается заново при смене системных настроек
// и по RequestUpdate (смена темы или акцента): палитра и таблица стилей
// пересчитываются здесь целиком.
func (a *App) build(app ui.App) ui.RootView {
	a.app, a.post = app, app.Post
	if !a.started {
		a.started = true
		a.subscribe()
		go a.connect()
	}
	s := a.settings.Get()
	a.lastSettings = s
	lang = uiLang(s.Lang) // строки интерфейса читают его при сборке кадра
	theme := BuildTheme(a.isDark(app, s), s.Accent)
	a.theme.Set(theme)

	width, height := windowSize()
	window := ui.Window("main").Title(brand.AppName).Chrome(ui.WindowChromeIntegrated).
		Size(width, height).MinSize(980, 660).Center(true).
		Shortcuts(
			ui.Shortcut(ui.KeySpace).OnActivate(a.player.Toggle),
			ui.Shortcut(ui.KeyArrowRight).Modifiers(ui.ModControl).OnActivate(a.player.Next),
			ui.Shortcut(ui.KeyArrowLeft).Modifiers(ui.ModControl).OnActivate(a.player.Prev),
			// Esc закрывает открытое меню; когда его нет, клавиша ничего не делает.
			ui.Shortcut(ui.KeyEscape).OnActivate(func() {
				if a.dialog.Peek().Kind != "" {
					a.closeDialog()
				}
			}),
		).
		OnAfterPaint(func(gui.Painter, geometry.Rectangle) {
			if !a.snapStarted {
				a.snapStarted = true
				a.startSnapshots()
			}
			if a.guardDirty {
				a.guardDirty = false
				a.attachFocusGuard()
			}
		}).
		OnDestroy(func() { a.player.Close(); app.Quit() }).
		Content(ui.VBox(ui.Build(a.root)).ID(shellID).CrossAlign(layout.CrossStretch))
	a.guardDirty = true
	swatches := append([]string{s.Accent}, settings.Presets...)
	return ui.Root().StyleSheet(style.Sheet(styleRules(theme, fontFamily(app.Settings().FontFamily()), swatches)...)).Windows(window)
}

// isDark решает, тёмная ли сейчас тема. При «системной» сначала смотрим на
// портал рабочего стола (GNOME с тёмным оформлением не меняет имя GTK-темы,
// поэтому собственное определение GOUI промахивается) и только без его ответа
// доверяем GOUI.
func (a *App) isDark(app ui.App, s settings.Settings) bool {
	switch s.Theme {
	case settings.ThemeDark:
		return true
	case settings.ThemeLight:
		return false
	}
	switch a.sysScheme {
	case desktop.PreferDark:
		return true
	case desktop.PreferLight:
		return false
	}
	return app.Settings().ColorScheme() == gui.ColorSchemeDark
}

// subscribe связывает службы с состоянием экрана; все записи — через post.
func (a *App) subscribe() {
	trace := os.Getenv("GRAMOFON_TRACE") != "" // служебная трассировка переходов плеера
	started := time.Now()
	stamp := func() string { return fmt.Sprintf("%8d мс ", time.Since(started).Milliseconds()) }
	if trace {
		player.Trace = func(format string, args ...any) { fmt.Fprintf(os.Stderr, stamp()+"плеер: "+format+"\n", args...) }
	}
	a.player.Subscribe(func(s player.Status) {
		a.post(func() {
			prev := a.status.Peek()
			// «Недавние» пополняются, когда трек действительно зазвучал. Сверяемся
			// с последним добавленным, а не с предыдущим событием: событие
			// «загружается» уже приносит новый трек, и к «играет» он тот же.
			if s.Track != nil && s.State == player.Playing && s.Track.ID != a.recentTrack {
				a.recentTrack = s.Track.ID
				a.lib.AddRecent(*s.Track)
				// Трансляция прослушивания: трек попадает во вкладку «музыка»
				// профиля, серверу докладывают начало прослушивания. Сбой —
				// не важно, это витрина, а не функция. Шлюз может быть ещё
				// не подключён (плеер играет и из локальной библиотеки) —
				// тогда трансляция просто пропускается.
				if a.settings.Get().Listening {
					tr := *s.Track
					if trace {
						player.Trace("профиль: трансляция «%s»", tr.DisplayTitle())
					}
					go func() {
						gw := a.gateway()
						if gw == nil {
							return
						}
						ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
						defer cancel()
						_ = gw.SaveMusic(ctx, tr)
						_ = gw.ReportListen(ctx, tr, 0)
					}()
				}
			}
			// Список следит не за плеером, а за играющим треком: на каждый его
			// сигнал он перестраивался бы впустую.
			if id := playingID(s); a.current.Peek() != id {
				a.current.Set(id)
			}
			if trace && (prev.State != s.State || prev.Track != nil && s.Track != nil && prev.Track.ID != s.Track.ID || prev.Track == nil && s.Track != nil) {
				name := ""
				if s.Track != nil {
					name = s.Track.DisplayTitle()
				}
				line := fmt.Sprintf("%sплеер: %v → %v (%s)", stamp(), prev.State, s.State, name)
				if s.Error != "" {
					line += " [" + s.Error + "]"
				}
				fmt.Fprintln(os.Stderr, line)
			}
			a.statusAt = time.Now()
			a.status.Set(s)
		})
	})
	a.lib.Subscribe(func() { a.post(func() { a.libData.Set(a.lib.Data()) }) })
	a.settings.Subscribe(func(s settings.Settings) {
		a.post(func() {
			a.applySettings(s)
			a.settingsRev.Set(a.settingsRev.Peek() + 1) // страница настроек перечитывает состояние
		})
	})

	// Системная тема меняется на лету — окно пересобирается, не дожидаясь перезапуска.
	a.stopWatch = desktop.WatchTheme(func(scheme desktop.Scheme) {
		a.post(func() {
			if a.sysScheme == scheme {
				return
			}
			a.sysScheme = scheme
			if a.settings.Get().Theme == settings.ThemeSystem {
				a.app.RequestUpdate()
			}
		})
	})

	// Свежий релиз на GitHub: одна проверка при старте, ошибки сети молча.
	go func() {
		latest, ok := update.Check(context.Background(), brand.Version)
		if !ok {
			return
		}
		a.post(func() {
			a.pendingUpdate = latest
			a.showToast(tr("Доступна новая версия Граммофона: ") + latest + tr(" — открыть страницу релизов можно в настройках"))
			a.settingsRev.Set(a.settingsRev.Peek() + 1)
		})
	}()

	// Трансляция прослушивания: каждые 30 секунд серверу докладывается
	// накопленное время играющего трека — так в профиле видно «слушает».
	a.listenWatch = a.app.TickFunc(30*time.Second, func() {
		s := a.status.Peek()
		if s.State != player.Playing || s.Track == nil || !a.settings.Get().Listening {
			return
		}
		gw := a.gateway()
		if gw == nil {
			return // шлюз ещё не подключился
		}
		tr := *s.Track
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_ = gw.ReportListen(ctx, tr, 30)
		}()
	})
}

// playingID — ключ трека, который грузится или играет; "" — ничего.
func playingID(s player.Status) string {
	if s.Track == nil {
		return ""
	}
	return s.Track.ID
}

// applySettings переносит настройки в плеер; смена внешнего вида или языка
// требует пересборки корня — таблица стилей зависит от темы, строки от языка.
func (a *App) applySettings(s settings.Settings) {
	a.player.SetVolume(s.Volume)
	a.player.SetRepeat(player.Repeat(s.Repeat))
	a.player.SetShuffle(s.Shuffle)
	a.cache.SetLimit(cacheLimit(s))
	a.applyHotkeyBindings(s.Hotkeys)
	// Радио-поставщик постоянен, включённость читается из настроек на каждый
	// вызов — смена галочки действует на лету.
	a.radioOn.Store(s.Radio)
	if a.loud != nil { // в тестах App собирают без громкости
		a.loud.SetEnabled(s.Normalize)
	}
	if s.Theme != a.lastSettings.Theme || s.Accent != a.lastSettings.Accent || s.Lang != a.lastSettings.Lang {
		a.app.RequestUpdate()
	}
}

// similarTracks — поставщик радио: похожие на играющий трек по индексу.
// Вызывается плеером из конца очереди; сеть не трогает, только память.
func (a *App) similarTracks(seed domain.Track, queue []domain.Track) []domain.Track {
	if !a.radioOn.Load() || a.index.Count() == 0 {
		return nil
	}
	inQueue := make(map[string]bool, len(queue))
	for _, t := range queue {
		inQueue[t.ID] = true
	}
	return a.search.Similar(seed, func(id string) bool { return inQueue[id] }, 40)
}

// applyHotkeyBindings приводит захваты менеджера X11 к настройкам; смена
// настроек перезахватывает комбинации. Вызов безвреден и на не-X11 системах:
// менеджер nil — Apply не зовётся.
func (a *App) applyHotkeyBindings(bindings map[string]string) {
	if a.hotkeys == nil {
		return
	}
	list := make([]hotkeys.Binding, 0, len(bindings))
	for action, accel := range bindings {
		list = append(list, hotkeys.Binding{Action: action, Accel: accel})
	}
	go a.hotkeys.Apply(list) // X-обмен в своей горутине: захваты не блокируют интерфейс
}

// ---- Подключение и вход ---------------------------------------------------

// connect создаёт шлюз по настройкам и выясняет, выполнен ли вход.
func (a *App) connect() {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	s := a.settings.Get()
	gw, err := a.opts.Connect(ctx, s)
	demo := gw == nil && err == nil
	if gw == nil {
		gw = tgapi.NewDemo()
	}
	a.setGateway(gw)

	state := AuthState{Step: AuthDemo}
	// В демо и без входа индекс стирается: в нём музыка «Избранного» и личных
	// диалогов аккаунта, которому она теперь не принадлежит.
	switch {
	case err != nil:
		// С сохранённым ключом не вышло (например, он неверный): остаёмся в демо,
		// а экран входа покажет ошибку на шаге ключа.
		state.Error = err.Error()
	case !demo:
		name, err := gw.Self(ctx)
		switch {
		case errors.Is(err, tgapi.ErrNotAuthorized) || ctxExpired(err):
			state.Step = AuthPhone
			a.resetIndex()
		case err != nil:
			state.Step, state.Error = AuthPhone, err.Error()
		default:
			state.Step, state.Name = AuthDone, name
			a.loadAvatar()
		}
	default:
		a.resetIndex()
	}
	a.post(func() { a.auth.Set(state) })
	if err == nil && (state.Step == AuthDone || demo) {
		a.startIndex()
		return
	}
	// Нужно войти (или ключ не подошёл) — показываем сценарий входа.
	a.post(func() { a.screen.Set(Screen{Tab: TabLogin}) })
}

// ctxExpired отличает «слишком долго» от «нет входа»: gotd возвращает
// контекстную ошибку, когда соединение не установилось.
func ctxExpired(err error) bool { return err != nil && errors.Is(err, context.DeadlineExceeded) }

func (a *App) setAuth(step AuthStep, edit func(*AuthState)) {
	st := a.auth.Peek()
	st.Step, st.Error, st.Busy = step, "", false
	if edit != nil {
		edit(&st)
	}
	a.auth.Set(st)
}

// authTimeout ограничивает запросы входа: иначе кнопка осталась бы навсегда
// заблокированной, если Telegram не отвечает.
const authTimeout = 30 * time.Second

// sendCode запрашивает код Telegram; кнопка блокируется до ответа.
func (a *App) sendCode() {
	a.stopQR()
	phone := strings.TrimSpace(a.phone.Peek())
	if phone == "" {
		a.setAuth(AuthPhone, func(s *AuthState) { s.Error = tr("Введите номер телефона") })
		return
	}
	a.setAuth(AuthPhone, func(s *AuthState) { s.Busy = true; s.Phone = phone })
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), authTimeout)
		defer cancel()
		info, err := a.gateway().SendCode(ctx, phone)
		a.post(func() {
			if err != nil {
				a.setAuth(AuthPhone, func(s *AuthState) { s.Error = tr("Не удалось отправить код: ") + err.Error() })
				return
			}
			a.setAuth(AuthCode, func(s *AuthState) { s.Code = info })
		})
	}()
}

func (a *App) signIn() {
	st := a.auth.Peek()
	code := strings.TrimSpace(a.code.Peek())
	if code == "" {
		a.setAuth(AuthCode, func(s *AuthState) { s.Error = tr("Введите код") })
		return
	}
	a.setAuth(AuthCode, func(s *AuthState) { s.Busy = true })
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), authTimeout)
		defer cancel()
		err := a.gateway().SignIn(ctx, st.Phone, code, st.Code.Hash)
		a.post(func() {
			switch {
			case errors.Is(err, tgapi.ErrPasswordNeeded):
				a.setAuth(AuthPassword, nil)
			case err != nil:
				a.setAuth(AuthCode, func(s *AuthState) { s.Error = err.Error() })
			default:
				a.authorized()
			}
		})
	}()
}

// startQR входит по QR-коду: телефон сканирует его и подтверждает вход, код
// из сообщения не нужен. Ожидание длится, пока пользователь не уйдёт назад.
func (a *App) startQR() {
	a.stopQR()
	ctx, cancel := context.WithCancel(context.Background())
	a.qrCancel = cancel
	a.setAuth(AuthQR, func(s *AuthState) { s.QR = nil; s.Busy = true })
	gw := a.gateway()
	go func() {
		err := gw.LoginQR(ctx, func(img image.Image) error {
			a.post(func() {
				st := a.auth.Peek()
				if st.Step != AuthQR {
					return // пользователь уже ушёл с шага
				}
				st.QR, st.Busy = img, false
				a.auth.Set(st)
			})
			return nil
		})
		a.post(func() {
			if a.gateway() != gw {
				return // шлюз пересоздали, ответ устарел
			}
			switch {
			case errors.Is(err, tgapi.ErrPasswordNeeded):
				a.setAuth(AuthPassword, nil)
			case errors.Is(err, context.Canceled):
			case err != nil:
				a.setAuth(AuthPhone, func(s *AuthState) { s.Error = tr("Вход по QR-коду не удался: ") + err.Error() })
			default:
				a.authorized()
			}
		})
	}()
}

// stopQR прекращает ожидание сканирования, если оно идёт.
func (a *App) stopQR() {
	if a.qrCancel != nil {
		a.qrCancel()
		a.qrCancel = nil
	}
}

// resendCode просит код ещё раз, пока прежний не устарел: Telegram отправит
// его следующим каналом — если сообщение не дошло, обычно звонком.
func (a *App) resendCode() {
	st := a.auth.Peek()
	a.setAuth(AuthCode, func(s *AuthState) { s.Busy = true })
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), authTimeout)
		defer cancel()
		info, err := a.gateway().ResendCode(ctx, st.Phone, st.Code.Hash)
		a.post(func() {
			a.code.Set("") // прежний ввод относится к старому коду
			if err != nil {
				a.setAuth(AuthCode, func(s *AuthState) {
					s.Error = tr("Не удалось прислать код ещё раз: ") + err.Error()
				})
				return
			}
			a.setAuth(AuthCode, func(s *AuthState) { s.Code = info })
		})
	}()
}

func (a *App) enterPassword() {
	if a.password.Peek() == "" {
		a.setAuth(AuthPassword, func(s *AuthState) { s.Error = tr("Введите облачный пароль") })
		return
	}
	a.setAuth(AuthPassword, func(s *AuthState) { s.Busy = true })
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), authTimeout)
		defer cancel()
		err := a.gateway().Password(ctx, a.password.Peek())
		a.post(func() {
			if err != nil {
				a.setAuth(AuthPassword, func(s *AuthState) { s.Error = err.Error() })
				return
			}
			a.authorized()
		})
	}()
}

func (a *App) authorized() {
	name, _ := a.gateway().Self(context.Background())
	a.password.Set("")
	a.setAuth(AuthDone, func(s *AuthState) { s.Name = name })
	a.screen.Set(Screen{Tab: TabHome})
	a.loadAvatar()
	a.startIndex()
}

// logout выходит из аккаунта: индекс его музыки стирается, а не хранится
// до следующего входа.
func (a *App) logout() {
	go func() {
		a.gateway().LogOut(context.Background())
		a.resetIndex()
		a.post(func() {
			a.setAuth(AuthPhone, func(s *AuthState) { s.Name = "" })
			a.screen.Set(Screen{Tab: TabLogin})
		})
	}()
}

// reconnect пересоздаёт шлюз — после сохранения или сброса ключа приложения.
func (a *App) reconnect() {
	a.post(func() { a.auth.Set(AuthState{Step: AuthConnecting}) })
	go a.connect()
}

// saveAPI запоминает ключ приложения с первого шага входа; ошибка в формате
// показывается тут же, на карточке.
func (a *App) saveAPI() {
	id, err := strconv.Atoi(strings.TrimSpace(a.apiID.Peek()))
	hash := strings.TrimSpace(a.apiHash.Peek())
	if err != nil || id <= 0 || hash == "" {
		a.setAuth(AuthDemo, func(s *AuthState) {
			s.Error = tr("api_id — число, api_hash — строка. Оба значения — на my.telegram.org")
		})
		return
	}
	a.settings.Update(func(s *settings.Settings) { s.APIID, s.APIHash = id, hash })
	a.reconnect()
}

// resetAPI забывает ключ приложения и возвращает к первому шагу входа.
func (a *App) resetAPI() {
	a.settings.Update(func(s *settings.Settings) { s.APIID, s.APIHash = 0, "" })
	a.apiID.Set("")
	a.apiHash.Set("")
	a.reconnect() // без ключа connect остаётся в демо
	a.openTab(TabLogin)
}

// openKeyPage открывает страницу, где Telegram выдаёт ключи приложения.
func (a *App) openKeyPage() {
	if err := a.app.OpenURL("https://my.telegram.org/apps"); err != nil {
		a.showToast(tr("Не удалось открыть браузер: ") + err.Error())
	}
}

// ---- Поиск и источники ----------------------------------------------------

// openTab открывает вкладку оболочки.
func (a *App) openTab(tab Tab) {
	a.screen.Set(Screen{Tab: tab})
	if tab == TabSearch {
		// Индекс мог подрасти, пока вкладка была закрыта.
		a.reindexSearch()
	}
}

func (a *App) openPage(p Page) { a.screen.Set(Screen{Tab: TabLibrary, Page: p}) }

// reindexSearch пополняет готовый результат поиска находками индекса, которые
// появились после поиска: пока индекс выкачивается, по тому же запросу находятся
// всё новые треки. Сервер тревожить не нужно — его ответы уже в результате.
// Обход индекса — вне потока интерфейса и только для последнего запроса.
func (a *App) reindexSearch() {
	st := a.results.Peek()
	if st.Query == "" || st.Searching || !st.Done {
		return
	}
	index, q, prev := a.atIndex(), st.Query, st.Results
	go func() {
		tracks := a.searcher().Refresh(q, prev)
		if len(tracks) == 0 || len(tracks) == len(prev) {
			return
		}
		a.post(func() {
			st := a.results.Peek()
			if a.atIndex() != index || st.Query != q || st.Searching {
				return // результат уже чужой
			}
			st.Results, st.Failed = tracks, ""
			a.results.Set(st)
		})
	}()
}

// runSearch ищет по всему Telegram; результаты приходят по мере готовности.
func (a *App) runSearch(q string) {
	q = strings.TrimSpace(q)
	if q == "" {
		return
	}
	a.searchSeq++ // запоздалый поиск по индексу не должен затереть этот результат
	a.query.Set(q)
	a.screen.Set(Screen{Tab: TabSearch})
	if a.searchCancel != nil {
		a.searchCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.searchCancel = cancel
	a.results.Set(SearchState{Query: q, Searching: true})
	sources := append([]domain.Source{{Kind: domain.SourceSaved}}, a.lib.Sources()...)
	go func() {
		tracks, err := a.searcher().Search(ctx, q, sources, func(partial []domain.Track) {
			a.post(func() {
				if st := a.results.Peek(); st.Query == q {
					st.Results = partial
					a.results.Set(st)
				}
			})
		})
		a.post(func() {
			st := a.results.Peek()
			if st.Query != q {
				return
			}
			st.Searching, st.Done = false, true
			if err != nil {
				st.Failed = "Поиск не удался: " + err.Error()
			} else {
				st.Results = tracks
			}
			a.results.Set(st)
		})
	}()
}

// typePause — пауза в наборе, после которой запрос ищется по индексу.
const typePause = 300 * time.Millisecond

// searchTyped — текст в поле поиска изменился. После паузы в наборе запрос
// ищется по индексу: тот отвечает мгновенно, и результаты видны ещё до
// Enter. Серверные направления поиска остаются на Enter — их нельзя тревожить
// на каждую букву.
func (a *App) searchTyped(text string) {
	a.searchSeq++
	seq := a.searchSeq
	a.app.TimeoutFunc(typePause, func() {
		if seq == a.searchSeq {
			a.searchIndex(text, seq)
		}
	})
}

// searchIndex показывает находки индекса по запросу. Сам поиск — вне потока
// интерфейса: на большом индексе это десятки миллисекунд. Полный поиск того
// же запроса не затирается, пустой запрос очищает экран.
func (a *App) searchIndex(text string, seq int) {
	q := strings.TrimSpace(text)
	st := a.results.Peek()
	if q == "" {
		if st.Query != "" {
			a.results.Set(SearchState{})
		}
		return
	}
	if st.Query == q && !st.Local {
		return // по этому запросу уже ищут или уже нашли по всему Telegram
	}
	if a.searchCancel != nil {
		a.searchCancel() // полный поиск прежнего запроса устарел
		a.searchCancel = nil
	}
	index := a.atIndex()
	go func() {
		tracks := index.SearchLocal(q)
		a.post(func() {
			if seq == a.searchSeq && a.atIndex() == index {
				a.results.Set(SearchState{Query: q, Results: tracks, Done: true, Local: true})
			}
		})
	}()
}

// addSourceByName добавляет публичный канал по имени пользователя.
func (a *App) addSourceByName() {
	username := strings.TrimSpace(a.sourceQuery.Peek())
	if username == "" {
		return
	}
	go func() {
		src, err := a.gateway().Resolve(context.Background(), username)
		a.post(func() {
			if err != nil {
				a.showToast(tr("Не удалось найти @") + strings.TrimPrefix(username, "@") + ": " + err.Error())
				return
			}
			a.addSource(src)
			a.sourceQuery.Set("")
			a.showToast(tr("Канал «") + src.Title + tr("» добавлен в поиск"))
		})
	}()
}

// pickSources открывает диалог с диалогами пользователя — оттуда каналы
// добавляются в источники одним нажатием. Попутно запускает загрузку
// каталога с сайтов-подборок, если та ещё не была в этом запуске.
func (a *App) pickSources() {
	a.showDialog(dialog{Kind: "sources"})
	a.loadCatalog()
	go func() {
		sources, err := a.gateway().Dialogs(context.Background())
		a.post(func() {
			if err != nil {
				a.closeDialog()
				a.showToast(tr("Не удалось получить диалоги: ") + err.Error())
				return
			}
			a.sources = sources
			a.sourcesRev.Set(a.sourcesRev.Peek() + 1)
		})
	}()
}

// loadCatalog подтягивает каталог каналов с сайтов-подборок — один раз за
// запуск. Свежий кэш приходит сразу, иначе список скачивается порциями, и
// каналами можно пользоваться, пока догружаются остальные.
func (a *App) loadCatalog() {
	if !a.catLoading.CompareAndSwap(false, true) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		channels, _, err := a.cat.Channels(ctx, func(partial []channelcat.Channel) {
			a.post(func() { a.setCatalog(partial) })
		})
		a.post(func() {
			a.catLoading.Store(false)
			a.setCatalog(channels)
			switch {
			case err == nil:
			case len(a.catChannels) == 0:
				a.showToast(tr("Каталог каналов недоступен: ") + err.Error())
			default:
				a.showToast(tr("Каталог каналов загрузился не полностью — при следующем запуске попробуем снова"))
			}
		})
	}()
}

// setCatalog принимает новый срез каталога: порцию загрузки или итог.
func (a *App) setCatalog(channels []channelcat.Channel) {
	if len(channels) == 0 {
		return
	}
	a.catChannels = channels
	a.catRev.Set(a.catRev.Peek() + 1)
}

// catalogRows — каналы каталога, подходящие под запрос поиска; только в
// потоке интерфейса.
func (a *App) catalogRows() []channelcat.Channel {
	query := a.catQuery.Peek()
	if strings.TrimSpace(query) == "" {
		return a.catChannels
	}
	var rows []channelcat.Channel
	for _, ch := range a.catChannels {
		if ch.Matches(query) {
			rows = append(rows, ch)
		}
	}
	return rows
}

// addedSources — ключи и имена пользователей каналов, уже стоящих в источниках.
func (a *App) addedSources() map[string]bool {
	added := map[string]bool{}
	for _, s := range a.libData.Get().Sources {
		added[s.Key()] = true
		if s.Username != "" {
			added[strings.ToLower(s.Username)] = true
		}
	}
	return added
}

// openCatalog открывает каталог музыкальных каналов: поиск по названию, имени
// и рубрикам, клик по строке добавляет канал в источники. Закрытие возвращает
// к списку диалогов.
func (a *App) openCatalog() {
	a.catQuery.Set("")
	a.catShown = catWindow
	if a.dialog.Peek().Kind == "sources" {
		back := a.dialog.Peek()
		a.menuBack = &back
	}
	a.showDialog(dialog{Kind: "catalog"})
	a.watchCatalog()
}

// catalogScrollID — идентификатор ленты каталога в диалоге.
const catalogScrollID = "catalog-scroll"

// catWindow — сколько строк каталога собирается за раз: каналов около двухсот,
// и окно растёт прокруткой, чтобы диалог открывался сразу.
const catWindow = 60

// watchCatalog — пока открыт каталог, добавляет строки у нижнего края
// прокрутки. У GOUI нет событий прокрутки, поэтому край проверяется по
// таймеру — как и в очереди (watchQueue).
func (a *App) watchCatalog() {
	if a.stopCatalog != nil {
		return
	}
	var timer *ui.Timer
	timer = a.app.TickFunc(250*time.Millisecond, func() {
		if a.dialog.Peek().Kind != "catalog" {
			timer.Stop()
			a.stopCatalog = nil
			return
		}
		sv, ok := a.app.FindWidget("main", catalogScrollID).(*gui.ScrollView)
		if !ok {
			return
		}
		view := sv.ScrollGeometry().Viewport
		child := sv.Child().Rect()
		if a.catShown < len(a.catalogRows()) && float64(child.Height-view.Height-sv.ScrollY()) < 160 {
			a.catShown += catWindow
			a.catRev.Set(a.catRev.Peek() + 1)
		}
	})
	a.stopCatalog = func() { timer.Stop() }
}

// addCatalogChannel добавляет канал из каталога: имя пользователя решается
// через Telegram в фоне, источник встаёт в очередь индекса первым.
func (a *App) addCatalogChannel(ch channelcat.Channel) {
	gw := a.gateway()
	if gw == nil {
		a.showToast(tr("Нужен вход в Telegram"))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		src, err := gw.Resolve(ctx, ch.Username)
		a.post(func() {
			if err != nil {
				a.showToast(tr("Не удалось найти @") + ch.Username + ": " + err.Error())
				return
			}
			a.addSource(src)
			a.showToast(tr("Канал «") + src.Title + tr("» добавлен в поиск"))
		})
	}()
}

// ---- Воспроизведение и медиатека ------------------------------------------

// playAll ставит список в очередь и включает трек index. Метаданные треков
// остаются в очереди плеера: в медиатеку попадает только то, что пользователь
// добавил сам, — записывать туда весь список (в подборке тысячи треков)
// означало писать мегабайты при каждом выборе.
func (a *App) playAll(tracks []domain.Track, index int) {
	if index < 0 || index >= len(tracks) {
		return
	}
	a.player.Play(tracks, index)
}

// playRecentFallback — запуск из кнопки плеера, когда своей очереди ещё нет:
// сначала «Слушали недавно», затем «Любимое».
func (a *App) playRecentFallback() {
	if tracks := a.lib.Recent(); len(tracks) > 0 {
		a.playAll(tracks, 0)
		return
	}
	if tracks := a.lib.Liked(); len(tracks) > 0 {
		a.playAll(tracks, 0)
	}
}

// playQueueAt — переход к треку очереди по номеру. Щелчок по играющему треку
// перематывает его в начало.
func (a *App) playQueueAt(i int) {
	s := a.status.Peek()
	if i < 0 || i >= len(s.Queue) {
		return
	}
	if i == s.Index {
		a.player.Seek(0)
		return
	}
	a.player.Play(s.Queue, i)
}

// queueScrollID — идентификатор ленты очереди в диалоге.
const queueScrollID = "queue-scroll"

// queueRowPitch — примерная высота строки очереди (MinHeight 48 + шаг 2):
// служит для возврата прокрутки после добавления строк сверху.
const queueRowPitch = 50

// openQueue — открывает диалог очереди: снимок очереди и окно строк вокруг
// играющего трека, дальше окно расширяется прокруткой (см. watchQueue).
func (a *App) openQueue() {
	st := a.player.Status()
	a.queueTracks = slices.Clone(st.Queue)
	a.queueIndex = st.Index
	a.queueFrom = max(0, st.Index-30)
	a.queueTo = min(len(a.queueTracks), a.queueFrom+120)
	a.queueRev.Set(a.queueRev.Peek() + 1)
	a.showDialog(dialog{Kind: "queue"})
	a.watchQueue()
	// Первый кадр: прокрутить ленту так, чтобы играющий трек был виден.
	// Задержка даёт диалогу собраться, а сама прокрутка — только в потоке
	// интерфейса: раскладка с измерениями pango не переносит соседних
	// потоков, и однажды такое соседство кончилось порчей C-кучи (SIGABRT).
	time.AfterFunc(80*time.Millisecond, func() {
		a.post(func() {
			if sv, ok := a.app.FindWidget("main", queueScrollID).(*gui.ScrollView); ok {
				offset := float32(queueIndexOffset(a.queueIndex, a.queueFrom)) - 140
				sv.SetScrollY(max(offset, 0))
			}
		})
	})
}

// queueIndexOffset — позиция играющего трека в показанном окне строк.
func queueIndexOffset(index, from int) int {
	return max(index-from, 0) * queueRowPitch
}

// watchQueue — пока открыт диалог очереди, дозагружает строки у краёв
// прокрутки: по 120 строк вверх и вниз, пока очередь не кончится. У GOUI
// нет событий прокрутки, поэтому края проверяются по таймеру — как и
// автоподгрузка основных списков (watchMore).
func (a *App) watchQueue() {
	if a.stopQueue != nil {
		return
	}
	var timer *ui.Timer
	timer = a.app.TickFunc(250*time.Millisecond, func() {
		if a.dialog.Peek().Kind != "queue" {
			timer.Stop()
			a.stopQueue = nil
			return
		}
		sv, ok := a.app.FindWidget("main", queueScrollID).(*gui.ScrollView)
		if !ok {
			return
		}
		view := sv.ScrollGeometry().Viewport
		child := sv.Child().Rect()
		rendered := a.queueTo - a.queueFrom
		avg := float64(queueRowPitch)
		if rendered > 0 {
			avg = float64(child.Height) / float64(rendered)
		}
		switch {
		case a.queueFrom > 0 && float64(sv.ScrollY()) < 120:
			// У верхнего края показанного окна: добавить строки сверху и
			// вернуть прокрутку, чтобы содержимое не прыгнуло. Прокрутка —
			// только в потоке интерфейса, как и первое позиционирование.
			added := min(120, a.queueFrom)
			a.queueFrom -= added
			a.queueRev.Set(a.queueRev.Peek() + 1)
			time.AfterFunc(80*time.Millisecond, func() {
				a.post(func() {
					if q, ok := a.app.FindWidget("main", queueScrollID).(*gui.ScrollView); ok {
						q.SetScrollY(q.ScrollY() + float32(added)*float32(avg))
					}
				})
			})
		case a.queueTo < len(a.queueTracks) && float64(child.Height-view.Height-sv.ScrollY()) < 120:
			// У нижнего края: добавить строки снизу; текущая прокрутка не
			// меняется — строки добавляются ниже.
			a.queueTo = min(a.queueTo+120, len(a.queueTracks))
			a.queueRev.Set(a.queueRev.Peek() + 1)
		}
	})
	a.stopQueue = func() { timer.Stop() }
}

func (a *App) openTrackMenu(t domain.Track) {
	// Меню, вызванное из очереди, помнит её: закрытие меню вернёт список.
	if a.dialog.Peek().Kind == "queue" {
		back := a.dialog.Peek()
		a.menuBack = &back
	}
	if os.Getenv("GRAMOFON_TRACE") != "" { // служебная трассировка
		fmt.Fprintln(os.Stderr, "диалог: меню трека")
	}
	a.showDialog(dialog{Kind: "menu", Track: &t})
}

func (a *App) shuffleAll(tracks []domain.Track) {
	if len(tracks) == 0 {
		return
	}
	a.player.SetShuffle(true)
	a.settings.Update(func(s *settings.Settings) { s.Shuffle = true })
	a.playAll(tracks, 0)
}

// playSimilar запускает «радио» от трека: он сам и похожие из индекса —
// те же исполнители и канал. Очередь продолжится похожими сама, если
// включено радио.
func (a *App) playSimilar(seed domain.Track) {
	tracks := a.search.Similar(seed, func(string) bool { return false }, 50)
	if len(tracks) == 0 {
		a.showToast(tr("Похожих не нашлось — библиотека ещё собирается"))
		return
	}
	a.shuffleAll(append([]domain.Track{seed}, tracks...))
}

// forwardTrack пересылает трек в «Избранные сообщения» — сеть в фоне,
// результат тостом.
func (a *App) forwardTrack(t domain.Track) {
	gw := a.gateway()
	if gw == nil {
		a.showToast(tr("Нужен вход в Telegram"))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		err := gw.Forward(ctx, t)
		a.post(func() {
			switch {
			case err != nil:
				a.showToast(tr("Не удалось переслать: ") + err.Error())
			default:
				a.showToast(tr("Трек прилетел в «Избранное»"))
			}
		})
	}()
}

func (a *App) createPlaylist() {
	name := strings.TrimSpace(a.newList.Peek())
	if name == "" {
		return
	}
	a.lib.CreatePlaylist(name)
	a.newList.Set("")
}

func (a *App) clearCache() {
	keep := ""
	if s := a.status.Peek(); s.Track != nil {
		keep = a.cache.Path(*s.Track) // играющий файл не трогаем
	}
	if err := a.cache.Clear(keep); err != nil {
		a.showToast(tr("Не удалось очистить кэш: ") + err.Error())
	} else {
		a.showToast(tr("Кэш очищен"))
	}
}
