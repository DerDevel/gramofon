package appui

import (
	"image/color"
	"math"
	"strings"

	"github.com/golang-gui/goui/core/geometry"
	"github.com/golang-gui/goui/style"
	"github.com/golang-gui/goui/theme/modern"
)

// Theme — палитра DESIGN.md для одной пары (тёмная/светлая, акцент):
// светлая — плоская белая «бумага» с hairline-линиями, тёмная — почти чёрный
// canvas «network» со светлым текстом.
type Theme struct {
	Dark       bool
	Accent     color.NRGBA // подпись: плитки, бровки, маркеры; кнопки не красит
	OnAccent   color.NRGBA // текст на чёрной пилюле: фон окна (полярность)
	BG         color.NRGBA // фон окна
	Panel      color.NRGBA // карточки — тот же лист, отделяются hairline-рамкой
	Panel2     color.NRGBA // вторичные поверхности: поля, панель плеера
	Hover      color.NRGBA
	Press      color.NRGBA
	Text       color.NRGBA // чернила: заголовки и чёрные пилюли
	Charcoal   color.NRGBA // graphite: тело текста и нейтральные сообщения
	Muted      color.NRGBA // slate: второстепенный текст, бровки
	Soft       color.NRGBA // soft: заливка карточек-сообщений
	Line       color.NRGBA // hairline: линии списков и карточек
	AccentSoft color.NRGBA // пастельный оттенок акцента
	Live       color.NRGBA // «прямо сейчас»: играющий трек — единственный красный
}

// Нейтральные тона — из DESIGN.md: светлая — газетный лист (charcoal #333333
// для тела текста), тёмная — corporate network; акцент и красный «прямо
// сейчас» в них зашиты.
var lightPalette = Theme{
	BG: rgb(0xFFFFFF), Panel: rgb(0xFFFFFF), Panel2: rgb(0xF0F0F0),
	Hover: rgb(0xEAEAEA), Press: rgb(0xDEDEDE), Text: rgb(0x000000), Charcoal: rgb(0x333333), Muted: rgb(0x595959), Soft: rgb(0xF0F0F0), Line: rgb(0xD8D8D8),
	Live: rgb(0xC31833),
}

var darkPalette = Theme{
	BG: rgb(0x181818), Panel: rgb(0x181818), Panel2: rgb(0x202020),
	Hover: rgb(0x282828), Press: rgb(0x323232), Text: rgb(0xECECEC), Charcoal: rgb(0xDDDDDD), Muted: rgb(0x9C9C9C), Soft: rgb(0x282828), Line: rgb(0x363636),
	Live: rgb(0xE85D6E),
}

var (
	defaultLightAccent = rgb(0xFA9000) // Jazeera Orange
	defaultDarkAccent  = rgb(0xFFA000) // amber — активный цвет на тёмном
)

// ParseAccent понимает «#RRGGBB» и «RRGGBB»; ok=false — строка не цвет.
func ParseAccent(s string) (c color.NRGBA, ok bool) {
	s = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s), "#"))
	if len(s) != 6 {
		return c, false
	}
	var v uint32
	for i := 0; i < 6; i++ {
		d := strings.IndexByte("0123456789abcdef", s[i])
		if d < 0 {
			return c, false
		}
		v = v<<4 | uint32(d)
	}
	return rgb(v), true
}

// BuildTheme собирает палитру: нейтральные тона — светлые или тёмные,
// акцент — любой валидный; производные оттенки вычисляются из акцента.
func BuildTheme(dark bool, accentHex string) Theme {
	t := lightPalette
	t.Accent = defaultLightAccent
	if dark {
		t, t.Accent = darkPalette, defaultDarkAccent
	}
	if c, ok := ParseAccent(accentHex); ok {
		t.Accent = c
	}
	t.Dark = dark
	// Кнопки — чёрные пилюли из чернил: текст на них — цвет фона окна
	// (в тёмной теме полярность переворачивается: белая пилюля, тёмный текст).
	t.OnAccent = t.BG
	if dark {
		t.AccentSoft = mix(t.Accent, t.BG, 0.80)
	} else {
		t.AccentSoft = mix(t.Accent, rgb(0xFFFFFF), 0.76)
	}
	return t
}

func rgb(hex uint32) color.NRGBA {
	return color.NRGBA{R: uint8(hex >> 16), G: uint8(hex >> 8), B: uint8(hex), A: 255}
}

func withAlpha(c color.NRGBA, a uint8) color.NRGBA { c.A = a; return c }

// mix blends two opaque colors in sRGB: t=0 — a, t=1 — b.
func mix(a, b color.NRGBA, t float64) color.NRGBA {
	f := func(x, y uint8) uint8 { return uint8(float64(x)*(1-t) + float64(y)*t + .5) }
	return color.NRGBA{R: f(a.R, b.R), G: f(a.G, b.G), B: f(a.B, b.B), A: 255}
}

// luminance — относительная яркость по WCAG.
func luminance(c color.NRGBA) float64 {
	f := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*f(c.R) + 0.7152*f(c.G) + 0.0722*f(c.B)
}

// Contrast — контраст по WCAG (1…21).
func Contrast(a, b color.NRGBA) float64 {
	la, lb := luminance(a), luminance(b)
	return (math.Max(la, lb) + 0.05) / (math.Min(la, lb) + 0.05)
}

// Имена стилей приложения. Базовые виджеты стилизует modern.Rules;
// здесь — только то, что относится к языку DESIGN.md.
const (
	stGreeting = "tp-greeting" // заголовок экрана
	stTitle    = "tp-title"    // заголовок раздела
	stH2       = "tp-h2"       // бровка: разреженная заглавная подпись раздела
	stCaption  = "tp-caption"  // надпись над заголовком: «Шаг 2», «Почти готово»
	stBody     = "tp-body"
	stBodyBold = "tp-body-bold"
	stMuted    = "tp-muted"
	stSmall    = "tp-small"
	stBrand    = "tp-brand"
	stLogo     = "tp-logo"
	stOnAccent = "tp-on-accent" // текст на чёрной пилюле
	stError    = "tp-error"

	stCard   = "tp-card"
	stBanner = "tp-banner" // компактная плашка-сообщение: заливка soft без рамки

	stShelfCard = "tp-shelf-card" // карточка трека на полке
	stCardTitle = "tp-card-title"
	stCardText  = "tp-card-text"

	stSelectCard  = "tp-select-card" // карточка выбора: настроение или канал
	stSelectTitle = "tp-select-title"
	stPageTile    = "tp-page-tile" // «обложка» страницы списка — блок подписи
	stCircle      = "tp-circle"    // кружок со значком в пустом состоянии

	stErrorBox  = "tp-error-box" // сообщение об ошибке
	stErrorIcon = "tp-error-icon"

	stQR       = "tp-qr" // белая карточка QR-кода
	stStep     = "tp-step"
	stStepText = "tp-step-text"

	stAvatar     = "tp-avatar" // кружок-заглушка, пока нет фотографии
	stAvatarIcon = "tp-avatar-icon"

	stChip       = "tp-chip"
	stChipOn     = "tp-chip-on"
	stChipText   = "tp-chip-text"
	stChipOnText = "tp-chip-on-text"

	stInput      = "tp-input" // «пилюля» вокруг поля ввода; само поле — базовый text-input
	stButton     = "tp-button"
	stGhost      = "tp-ghost"
	stGhostText  = "tp-ghost-text"
	stDanger     = "tp-danger"
	stDangerText = "tp-danger-text"

	stIconButton = "tp-icon-button"
	stPlay       = "tp-play"
	stPillIcon   = "tp-pill-icon" // значок на чёрной пилюле
	stHeader     = "tp-header"
	stIcon       = "tp-icon"
	stIconAccent = "tp-icon-accent"
	stIconOn     = "tp-icon-on" // значок во включённом состоянии: перемешивание, повтор
	stIconLiked  = "tp-icon-liked"
	stIconLive   = "tp-icon-live" // красный «прямо сейчас»

	stRow        = "tp-row"
	stRowCurrent = "tp-row-current"
	stLiveDot    = "tp-live-dot"   // красная точка у играющего трека
	stTabMarker  = "tp-tab-marker" // невидимый слот маркера вкладки
	stAccentBar  = "tp-accent-bar" // оранжевая плашка бровки
	stPlayer     = "tp-player"
	stDialog     = "tp-dialog" // модальная панель — единственная с тенью

	stRailItem       = "tp-rail-item"
	stRailItemOn     = "tp-rail-item-on" // активный пункт колонки: мягкая заливка
	stRailText       = "tp-rail-text"
	stRailTextActive = "tp-rail-text-active"
	stRailIconOn     = "tp-rail-icon-on" // значок активного пункта колонки
	stRailLabel      = "tp-rail-label"

	stMenuItem  = "tp-menu-item" // строка всплывающего меню
	stMenuTitle = "tp-menu-title"
	stMenuText  = "tp-menu-text" // название пункта меню: выбор, а не заголовок, — обычный вес
	stMenuHint  = "tp-menu-hint" // пояснение к пункту и подпись под заголовком панели
	stMenuRule  = "tp-menu-rule" // волосок между частями меню

	stRowTitle = "list-row-title" // название в строке списка (штатный стиль строки)
	stRowHint  = "tp-row-hint"    // подпись в одну строку: исполнитель, @имя

	stTabs          = "tp-tabs"
	stTab           = "tp-tab"
	stTabActive     = "tp-tab-active"
	stTabText       = "tp-tab-text"
	stTabTextActive = "tp-tab-text-active"

	stSwatchPrefix = "tp-swatch-"
	stSwatchRing   = "tp-swatch-ring"

	stToast     = "tp-toast"
	stToastText = "tp-toast-text"
)

// Радиусы скругления DESIGN.md — шкала целиком: изображения и карточки почти
// прямые (media-thumb, rounded.md 10), органы управления — капсулы
// (rounded.lg 18, поле — rounded.xl 22, значки — круг), мелкие метки — 2–4.
// Один и тот же радиус используется для кольца фокуса, чтобы оно повторяло
// форму.
var radii = map[string]float32{
	stIconButton: 20, stChip: 18, stChipOn: 18, stTab: 10, stInput: 22,
	stButton: 18, stPlay: 25, stGhost: 18, stDanger: 18, stCard: 10, stRow: 6, stRailItem: 6, stRailItemOn: 6, stPlayer: 0,
		stShelfCard: 10, stSelectCard: 10, stPageTile: 10, stCircle: 64, stErrorBox: 4, stQR: 10, stStep: 10, stAvatar: 64,
		stBanner: 10,
	stMenuItem: 4, stLiveDot: 4, stAccentBar: 2,
}

// iconSize — размер всех служебных значков: управления, строк, колонки,
// меню. Акцентные и декоративные метки (плитка страницы, иллюстрация пустого
// состояния) — отдельные случаи, остальные рисуются ровно одним размером.
const iconSize = 20

// dialogShadow — единственная тень системы: выпадающее меню панели
// (0 6px 12px rgba(0,0,0,.175)); всё остальное держится на hairline-линиях.
func dialogShadow() style.Shadow {
	return style.Shadow{Color: withAlpha(rgb(0x000000), 45), Offset: geometry.Point{Y: 6}, BlurRadius: 12}
}

// styleRules — база modern плюс переопределения DESIGN.md. Зависит от темы,
// поэтому пересобирается при каждой смене темы или акцента. swatches —
// акценты, для которых нужны стили образцов цвета. glass — под живой фон:
// крупные поверхности становятся полупрозрачными («жидкое стекло»), капли
// метаболлов просвечивают сквозь них.
func styleRules(t Theme, family string, swatches []string, glass bool) []style.Rule {
	// Заголовки — плотные, вес 700; бровки — разреженные заглавные 300;
	// тело — спокойные 400. Иерархию несёт вес, а не цвет.
	text := func(name string, c color.NRGBA, size float32, weight style.FontWeight) style.Rule {
		return style.Name(name).ForegroundColor(c).FontFamily(family).FontSize(size).FontWeight(weight)
	}
	// Кольцо фокуса: прозрачное, пока фокус не с клавиатуры; оранжевый маркер.
	focus := func(name string) []style.Rule {
		return []style.Rule{
			style.Name(name).Part("focus").BackgroundColor(color.Transparent).BorderWidth(0).Radius(radii[name]),
			style.Name(name).Part("focus").State(style.FocusVisible).BorderColor(t.Accent).BorderWidth(2),
		}
	}
	// Наведение и нажатие лишь чуть тонизуют поверхность: плоский лист.
	hover := func(name string, base color.NRGBA) []style.Rule {
		return []style.Rule{
			style.Name(name).State(style.Hovered).BackgroundColor(mix(base, t.Text, .06)).BorderWidth(0),
			style.Name(name).State(style.Pressed).BackgroundColor(mix(base, t.Text, .12)).BorderWidth(0),
		}
	}
	// Чёрная пилюля при наведении подкрашивается акцентом: hover намекает
	// маркером, не перекрашивая кнопку.
	pillHover := func(name string) []style.Rule {
		return []style.Rule{
			style.Name(name).State(style.Hovered).BackgroundColor(mix(t.Text, t.Accent, .18)).BorderWidth(0),
			style.Name(name).State(style.Pressed).BackgroundColor(mix(t.Text, t.Accent, .32)).BorderWidth(0),
		}
	}
	dialog := dialogShadow()

	// Наведение на строки и карточки. В стекле (под живым фоном) подсветка —
	// полупрозрачная заливка с примесью акцента, у карточек ещё и кромка;
	// на статичном фоне — прежний плоский тон. Правила для играющего ряда
	// (stRowCurrent) стоят после и перекрывают эти: красный зарезервирован.
	hoverFill, pressFill := t.Hover, t.Press
	var hoverEdge color.Color = color.Transparent
	cardHoverBorder := float32(0)
	if glass {
		hoverFill = withAlpha(mix(t.Panel, t.Accent, 0.07), 140)
		pressFill = withAlpha(mix(t.Panel, t.Accent, 0.12), 170)
		hoverEdge = withAlpha(mix(t.Line, t.Accent, 0.35), 150)
		cardHoverBorder = 1
	}

	rules := modern.Rules(modern.Options{Dark: t.Dark, AccentColor: t.Accent, FontFamily: family, FontSize: 14})
	for name := range radii {
		rules = append(rules, focus(name)...)
	}

	rules = append(rules,
		style.Name("window").BackgroundColor(t.BG),
		style.Name("header-bar").BackgroundColor(color.Transparent).BorderWidth(0),
		text("label", t.Text, 14, 400),
		// Строки списков — most-popular-row: заголовок headline-sm, подпись body-sm.
		text("list-row-title", t.Text, 16, 700),
		text("list-row-subtitle", t.Muted, 14, 400),
		style.Name("scroll-view").Part("trough").BackgroundColor(color.Transparent),
		// Ползунок прокрутки — тихая деталь: волосок у края, чуть темнее под
		// курсором. Крупная «линейка» разбивала бы плоский лист.
		style.Name("scroll-view").Part("thumb").BackgroundColor(t.Line).Radius(2),
		style.Name("scroll-view").Part("thumb").State(style.Hovered).BackgroundColor(t.Muted).Radius(2),

		// Иерархия DESIGN.md: 700 — заголовки, 300 — разреженные заглавные
		// бровки, 400 — тело, 900 — только мелкие срочные метки.
		text(stGreeting, t.Text, 40, 700),
		text(stTitle, t.Text, 32, 700),
		text(stH2, t.Muted, 24, 300),
		text(stCaption, t.Muted, 12, 400),
		text(stCardTitle, t.Text, cardTitleSize, 700),
		text(stCardText, t.Muted, 12, 400),
		text(stSelectTitle, t.Text, selectTitleSize, 700),
		text(stStepText, t.OnAccent, 12, 900),
		text(stBody, t.Text, 16, 400),
		// Апп-токен поверх таблицы DESIGN.md: кегль body, вес headline —
		// вес несёт иерархию (принцип канона); подписи строк настроек.
		text(stBodyBold, t.Text, 16, 700),
		text(stMuted, t.Muted, 16, 400),
		text(stSmall, t.Muted, 14, 400),
		text(stBrand, t.Text, 18, 700),
		text(stLogo, t.OnAccent, 14, 400),
		text(stOnAccent, t.OnAccent, 16, 400),
		// Пилюли (чипы, ghost-кнопки) — кегль button 16/400: выбранный чип
		// подчёркивается заливкой, а не весом.
		text(stChipText, t.Text, 16, 400),
		text(stChipOnText, t.OnAccent, 16, 400),
		text(stGhostText, t.Text, 16, 400),
		text(stToastText, t.BG, 14, 400),
		text(stRailText, t.Muted, railTextSize, 400),
		text(stRailTextActive, t.Text, railTextSize, 700),
		text(stRailLabel, t.Muted, 14, 900),
		text(stMenuTitle, t.Text, 18, 700),
		// Ступени меню: заголовок панели — 18/700, раздел — бровка с оранжевым
		// маркером, пункт — 16/400, пояснение — 12/400; вес и кегль отделяют
		// заголовки от выбора, выбор — от подписей.
		text(stMenuText, t.Text, 16, 400),
		text(stMenuHint, t.Muted, 12, 400),
		text(stRowHint, t.Muted, 12, 400),
		style.Name(stMenuRule).BackgroundColor(t.Line).BorderWidth(0),
		text(stTabText, t.Muted, 14, 400),
		text(stTabTextActive, t.Text, 14, 700),

		// Плоский лист: карточка отделяется от бумаги только hairline-рамкой.
		style.Name(stCard).BackgroundColor(t.Panel).BorderColor(t.Line).BorderWidth(1).Radius(radii[stCard]),
		// Плашка-сообщение — newsletter-card из DESIGN.md: заливка soft, без рамки.
		style.Name(stBanner).BackgroundColor(t.Soft).BorderWidth(0).Radius(radii[stBanner]),
		style.Name(stDialog).BackgroundColor(t.Panel).BorderColor(color.Transparent).BorderWidth(0).Radius(radii[stCard]).Shadow(dialog),
		style.Name(stRow).BackgroundColor(color.Transparent).BorderWidth(0).Radius(radii[stRow]),
		style.Name(stRow).State(style.Hovered).BackgroundColor(hoverFill).BorderWidth(0),
		style.Name(stRow).State(style.Pressed).BackgroundColor(pressFill).BorderWidth(0),
		// Играющий трек — «прямо сейчас»: единственный красный в системе.
		style.Name(stRowCurrent).BackgroundColor(withAlpha(t.Live, 22)).BorderWidth(0).Radius(radii[stRow]),
		style.Name(stRowCurrent).State(style.Hovered).BackgroundColor(withAlpha(t.Live, 34)).BorderWidth(0),
		style.Name(stRowCurrent).State(style.Pressed).BackgroundColor(withAlpha(t.Live, 46)).BorderWidth(0),
		// Панель плеера — плоская лента во всю ширину, как nav-bar и footer.
		style.Name(stPlayer).BackgroundColor(t.Panel2).BorderColor(color.Transparent).BorderWidth(0).Radius(radii[stPlayer]),

		style.Name(stShelfCard).BackgroundColor(color.Transparent).BorderWidth(0).Radius(radii[stShelfCard]),
		style.Name(stShelfCard).State(style.Hovered).BackgroundColor(hoverFill).BorderColor(hoverEdge).BorderWidth(cardHoverBorder),
		style.Name(stShelfCard).State(style.Pressed).BackgroundColor(pressFill).BorderColor(hoverEdge).BorderWidth(cardHoverBorder),
		// Карточка выбора — media-thumb: почти прямые углы, hairline-рамка.
		style.Name(stSelectCard).BackgroundColor(t.Panel).BorderColor(t.Line).BorderWidth(1),
		style.Name(stSelectCard).State(style.Hovered).BackgroundColor(hoverFill).BorderColor(hoverEdge).BorderWidth(cardHoverBorder),
		style.Name(stSelectCard).State(style.Pressed).BackgroundColor(pressFill).BorderColor(hoverEdge).BorderWidth(cardHoverBorder),
		// Плитка страницы — блок подписи: сплошной акцент, как logo-block.
		style.Name(stPageTile).BackgroundColor(t.Accent).BorderWidth(0).Radius(radii[stPageTile]),
		style.Name(stCircle).BackgroundColor(t.Panel2).BorderWidth(0).Radius(radii[stCircle]),
		// Номер шага — мини-пилюля (button-pill-mini): чернильный кружок с цифрой.
		style.Name(stStep).BackgroundColor(t.Text).BorderWidth(0).Radius(radii[stStep]),
		style.Name(stQR).BackgroundColor(rgb(0xFFFFFF)).BorderColor(t.Line).BorderWidth(1).Radius(radii[stQR]),
		style.Name(stAvatar).BackgroundColor(t.AccentSoft).BorderWidth(0).Radius(radii[stAvatar]),

		style.Name(stChip).BackgroundColor(color.Transparent).BorderColor(t.Line).BorderWidth(1).Radius(radii[stChip]),
		// Активный чип — та же чёрная пилюля, что и кнопки.
		style.Name(stChipOn).BackgroundColor(t.Text).BorderWidth(0).Radius(radii[stChipOn]),
		// Поле ввода — капсула с рамкой slate (text-input из DESIGN.md).
		style.Name(stInput).BackgroundColor(t.Panel2).BorderColor(t.Muted).BorderWidth(1).Radius(radii[stInput]),
		style.Name(stInput).State(style.Focused).BorderColor(t.Accent).BorderWidth(2),
		// Само поле прозрачно — рамку рисует «пилюля». Базовый стиль text-input
		// остаётся у виджета, поэтому его части (курсор, плейсхолдер, выделение)
		// тоже получают цвета темы.
		style.Name("text-input").ForegroundColor(t.Text).BackgroundColor(color.Transparent).BorderColor(color.Transparent).BorderWidth(0).Radius(0),
		style.Name("text-input").Part("placeholder").ForegroundColor(t.Muted),
		style.Name("text-input").Part("caret").ForegroundColor(t.Text),
		style.Name("text-input").Part("selection").BackgroundColor(mix(t.Panel2, t.Accent, .45)),

		style.Name(stButton).BackgroundColor(t.Text).BorderWidth(0).Radius(radii[stButton]),
		style.Name(stPlay).BackgroundColor(t.Text).BorderWidth(0).Radius(radii[stPlay]),
		style.Name(stHeader).BackgroundColor(color.Transparent).BorderWidth(0),
		style.Name(stGhost).BackgroundColor(color.Transparent).BorderColor(t.Line).BorderWidth(1).Radius(radii[stGhost]),
		style.Name(stGhost).State(style.Hovered).BackgroundColor(t.Panel2).BorderColor(t.Line),
		style.Name(stGhost).State(style.Pressed).BackgroundColor(t.Hover).BorderColor(t.Line),
		style.Name(stIconButton).BackgroundColor(color.Transparent).BorderWidth(0).Radius(radii[stIconButton]),
		style.Name(stIconButton).State(style.Hovered).BackgroundColor(t.Hover).BorderWidth(0),
		style.Name(stIconButton).State(style.Pressed).BackgroundColor(t.Press).BorderWidth(0),

		style.Name(stRailItem).BackgroundColor(color.Transparent).BorderWidth(0).Radius(radii[stRailItem]),
		style.Name(stRailItem).State(style.Hovered).BackgroundColor(t.Hover).BorderWidth(0),
		style.Name(stRailItem).State(style.Pressed).BackgroundColor(t.Press).BorderWidth(0),
		// Открытый раздел колонки — мягкая заливка поверхности: список читается
		// как меню, где выбранная строка «нажата».
		style.Name(stRailItemOn).BackgroundColor(t.Panel2).BorderWidth(0).Radius(radii[stRailItemOn]),
		style.Name(stRailItemOn).State(style.Hovered).BackgroundColor(t.Hover).BorderWidth(0),
		style.Name(stRailItemOn).State(style.Pressed).BackgroundColor(t.Press).BorderWidth(0),
		style.Name(stMenuItem).BackgroundColor(color.Transparent).BorderWidth(0).Radius(radii[stMenuItem]),
		style.Name(stMenuItem).State(style.Hovered).BackgroundColor(t.Hover).BorderWidth(0),
		style.Name(stMenuItem).State(style.Pressed).BackgroundColor(t.Press).BorderWidth(0),
		// Навигация — плоская белая полоса со ссылками: активная вкладка
		// выделяется весом и оранжевой плашкой-маркером, без «таблетки».
		style.Name(stTabs).BackgroundColor(color.Transparent).BorderWidth(0),
		style.Name(stTab).BackgroundColor(color.Transparent).BorderWidth(0).Radius(radii[stTab]),
		style.Name(stTab).State(style.Hovered).BackgroundColor(t.Hover).BorderWidth(0),
		style.Name(stTabActive).BackgroundColor(color.Transparent).BorderWidth(0).Radius(radii[stTab]),
		style.Name(stAccentBar).BackgroundColor(t.Accent).BorderWidth(0).Radius(radii[stAccentBar]),
		style.Name(stTabMarker).BackgroundColor(color.Transparent).BorderWidth(0).Radius(2),
		style.Name(stToast).BackgroundColor(t.Text).BorderWidth(0).Radius(20),
		style.Name(stSwatchRing).BackgroundColor(t.Text).BorderWidth(0).Radius(18),
	)
	rules = append(rules, hover(stChipOn, t.Text)...)
	rules = append(rules, pillHover(stButton)...)
	rules = append(rules, pillHover(stPlay)...)

	rules = append(rules,
		// Ошибка — не «прямо сейчас»: красный в каноне принадлежит только
		// живому эфиру, поэтому сообщение об ошибке нейтрально-угольное.
		text(stError, t.Charcoal, 14, 400),
		style.Name(stErrorBox).BackgroundColor(t.Soft).BorderWidth(0).Radius(radii[stErrorBox]),
		style.Name(stErrorIcon).ForegroundColor(t.Charcoal),
		text(stDangerText, t.Charcoal, 14, 900),
		style.Name(stIcon).ForegroundColor(t.Muted),
		style.Name(stIconAccent).ForegroundColor(t.Text),
		// Включённое состояние — маркер акцента: как сердечко «Любимого».
		style.Name(stIconOn).ForegroundColor(t.Accent),
		style.Name(stIconLive).ForegroundColor(t.Live),
		style.Name(stPillIcon).ForegroundColor(t.OnAccent),
		style.Name(stRailIconOn).ForegroundColor(t.Accent), // активный пункт колонки — оранжевый маркер
		// Избранное — состояние, и его маркер акцентный: красный зарезервирован.
		style.Name(stIconLiked).ForegroundColor(t.Accent),
		style.Name(stAvatarIcon).ForegroundColor(t.Accent),
	)
	for _, hex := range swatches {
		if c, ok := ParseAccent(hex); ok {
			rules = append(rules, style.Name(stSwatchPrefix+strings.ToUpper(hex)).BackgroundColor(c).BorderWidth(0).Radius(10))
		}
	}
	if glass {
		// «Жидкое стекло» под живой фон: содержимое мерцает сквозь крупные
		// поверхности, кромка слегка подсвечена акцентом. Мелкие и текстовые
		// элементы (чипы, кнопки, тост) остаются плотными — читаемость прежде
		// эффекта; QR-карточка белая и плотная: код снимается камерой.
		edge := withAlpha(mix(t.Line, t.Accent, 0.35), 165)
		rules = append(rules,
			style.Name(stCard).BackgroundColor(withAlpha(t.Panel, 198)).BorderColor(edge).BorderWidth(1).Radius(radii[stCard]),
			style.Name(stPlayer).BackgroundColor(withAlpha(t.Panel2, 185)).BorderWidth(0).Radius(radii[stPlayer]),
			style.Name(stDialog).BackgroundColor(withAlpha(t.Panel, 214)).BorderColor(withAlpha(mix(t.Line, t.Accent, 0.3), 175)).BorderWidth(1).Radius(radii[stCard]).Shadow(dialog),
			style.Name(stInput).BackgroundColor(withAlpha(t.Panel2, 182)).BorderColor(withAlpha(mix(t.Muted, t.Accent, 0.35), 160)).BorderWidth(1).Radius(radii[stInput]),
			style.Name(stErrorBox).BackgroundColor(withAlpha(t.Soft, 200)).BorderWidth(0).Radius(radii[stErrorBox]),
			style.Name(stBanner).BackgroundColor(withAlpha(t.Soft, 200)).BorderWidth(0).Radius(radii[stBanner]),
		)
	}
	return rules
}
