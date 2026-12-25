//go:build gramofon_dev

package appui

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"time"

	"github.com/golang-gui/goui/gui"

	"gramofon/internal/settings"
	"gramofon/internal/tgapi"
)

// Служебный режим снимков: только в сборке с тегом gramofon_dev. Если задан
// GRAMOFON_SNAPSHOT_DIR, приложение проходит сценарий «главная → поиск →
// воспроизведение → медиатека → настройки → тёмная тема», сохраняет PNG
// каждого экрана и завершается. Так вёрстку можно проверить без участия
// человека. Для экранов, которые зависят от настоящего аккаунта, есть
// периодические снимки (startCapture).

// startCapture снимает окно каждые несколько секунд: GRAMOFON_CAPTURE_DIR —
// каталог, GRAMOFON_CAPTURE_EVERY — период (по умолчанию 5s). В отличие от
// сценария работает и с настоящим Telegram: экраном управляют вручную или
// через протокол автоматизации, а снимки копятся в каталоге.
func (a *App) startCapture() {
	root, ok := snapshotRoot(os.Getenv("GRAMOFON_CAPTURE_DIR"))
	if !ok {
		return
	}
	const count = 60 // хватает на пять минут при периоде по умолчанию
	every := 5 * time.Second
	if d, err := time.ParseDuration(os.Getenv("GRAMOFON_CAPTURE_EVERY")); err == nil && d > 0 {
		every = d
	}
	for i := range count {
		a.app.TimeoutFunc(time.Duration(i+1)*every, func() { a.snapshot(root, fmt.Sprintf("cap-%03d", i)) }) // нулевая задержка запрещена
	}
}

type snapshotStep struct {
	name string
	do   func()
}

// startSnapshots планирует сценарий снимков после первого кадра окна.
func (a *App) startSnapshots() {
	a.startCapture()
	a.startRecording()
	root, ok := snapshotRoot(os.Getenv("GRAMOFON_SNAPSHOT_DIR"))
	if !ok {
		return
	}
	demo, ok := a.gateway().(*tgapi.Demo)
	if !ok {
		return
	}
	tracks := demo.Tracks()
	channels, _ := demo.Dialogs(context.Background())
	steps := []snapshotStep{
		{"00-system-theme", func() {}}, // до принудительной светлой: тема «системная»
		{"01-home", func() {
			a.setTheme(settings.ThemeLight)
			a.auth.Set(AuthState{Step: AuthDone, Name: "Алексей"}) // как после входа: имя в приветствии и колонке
			for _, i := range []int{0, 3, 5} {
				a.lib.AddRecent(tracks[i])
			}
			a.lib.CreatePlaylist("В дорогу")
			a.lib.CreatePlaylist("Вечер")
		}},
		{"02-search", func() { a.runSearch("волна") }},
		{"03-playing", func() { a.openTab(TabHome); a.playAll(tracks, 0) }},
		{"03b-home-rest", func() { a.scrollPage(100000) }}, // нижние полки: исполнители, настроения, каналы
		{"04-liked", func() { a.lib.ToggleLike(tracks[1]); a.lib.ToggleLike(tracks[4]); a.openPage(Page{Kind: PageLiked}) }},
		{"05-artist", func() { a.openPage(Page{Kind: PageArtist, ID: "Месяц Сентябрь"}) }},
		{"06-mood", func() { a.openPage(Page{Kind: PageMood, ID: "В дороге"}) }},
		{"07-channel", func() { a.openPage(Page{Kind: PageSource, Source: channels[2]}) }},
		{"08-settings", func() { a.openTab(TabSettings) }},
		{"09-dark-search", func() { a.setTheme(settings.ThemeDark); a.openTab(TabSearch) }},
		{"10-dark-settings", func() { a.setAccent("#34C77B"); a.openTab(TabSettings) }},
		{"11-dark-home", func() { a.openTab(TabHome) }},
		{"12-dark-mood", func() { a.openPage(Page{Kind: PageArtist, ID: "Полярные Огни"}) }},
		{"13-menu", func() { a.openTab(TabHome); a.openTrackMenu(tracks[1]) }},
		{"13b-sources", func() { a.closeDialog(); a.pickSources() }},
		{"13c-playlists", func() { a.showDialog(dialog{Kind: "playlists", Track: &tracks[1]}) }},
		{"13d-new-playlist", func() { a.promptPlaylist() }},
		{"14-toast", func() {
			a.closeDialog()
			a.showToast("Не удалось найти @example_channel: канал с таким именем не найден — проверьте написание")
		}},
		{"15-login", func() { a.openTab(TabLogin); a.auth.Set(AuthState{Step: AuthDemo}) }},
		{"16-login-phone", func() {
			a.auth.Set(AuthState{Step: AuthPhone, Phone: "+7 900 123-45-67"})
		}},
		{"17-login-code", func() {
			a.auth.Set(AuthState{Step: AuthCode, Phone: "+7 900 123-45-67",
				Code:  tgapi.CodeInfo{Hash: "x", Via: tgapi.CodeApp, Length: 5, Resend: true},
				Error: "Код неверен или устарел: проверьте его в сообщении от Telegram — в чате «Telegram» в списке чатов — и попробуйте ещё раз"})
		}},
		{"18-login-qr", func() { a.startQR() }}, // демо показывает код, как настоящий
		{"19-login-password", func() {
			a.stopQR()
			a.auth.Set(AuthState{Step: AuthPassword, Phone: "+7 900 123-45-67", Error: "Облачный пароль неверен"})
		}},
	}
	const settle, pause = 900 * time.Millisecond, 500 * time.Millisecond
	for i, s := range steps {
		at := time.Duration(i) * (settle + pause)
		a.app.TimeoutFunc(at+pause, s.do)
		a.app.TimeoutFunc(at+pause+settle, func() { a.snapshot(root, s.name) })
	}
	a.app.TimeoutFunc(time.Duration(len(steps))*(settle+pause)+settle, a.app.Quit)
}

// recordEvery — пауза между кадрами записи: пока она не вышла, интерфейс
// работает как обычно.
const recordEvery = 33 * time.Millisecond

// startRecording — непрерывная запись кадров для демо-видео: GRAMOFON_VIDEO_DIR
// — каталог. Пока в нём лежит файл rec, окно снимается кадр за кадром
// (frame-00000.png…), а frames.txt хранит длительность каждого кадра — по
// нему видео собирается с настоящим временем, даже если интерфейс не успевал
// снять 30 кадров в секунду. Файл shot снимает один кадр shot-NNNNN.png и
// удаляется — так получают отдельные снимки нужного экрана.
func (a *App) startRecording() {
	root, ok := snapshotRoot(os.Getenv("GRAMOFON_VIDEO_DIR"))
	if !ok {
		return
	}
	index, err := root.OpenFile("frames.txt", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	var (
		frame int
		last  time.Time
		tick  func()
	)
	tick = func() {
		started := time.Now()
		switch {
		case exists(root, "shot"):
			frame++
			if a.snapshotImage(root, fmt.Sprintf("shot-%05d", frame), 0, png.DefaultCompression) {
				_ = root.Remove("shot") // снято — сигнал снят
			}
		case exists(root, "rec"):
			frame++
			if a.snapshotImage(root, fmt.Sprintf("frame-%05d", frame), 1, png.BestSpeed) {
				// Длительность кадра — время до снимка следующего; первому даётся пауза записи.
				d := recordEvery
				if !last.IsZero() {
					d = started.Sub(last)
				}
				fmt.Fprintf(index, "file 'frame-%05d.png'\nduration %.4f\n", frame, d.Seconds()) //nolint:errcheck
			}
			last = started
		default:
			last = time.Time{} // запись не идёт: время не накапливается
		}
		a.app.TimeoutFunc(max(recordEvery-time.Since(started), time.Millisecond), tick)
	}
	a.app.TimeoutFunc(time.Millisecond, tick)
}

// exists — есть ли файл в каталоге снимков.
func exists(root *os.Root, name string) bool {
	_, err := root.Stat(name)
	return err == nil
}

// snapshotRoot открывает каталог снимков для записи через os.Root. Запись
// через Root возможна только внутрь каталога — файл не окажется снаружи,
// каким бы ни был путь из окружения; каталог должен существовать заранее.
func snapshotRoot(dir string) (*os.Root, bool) {
	if dir == "" {
		return nil, false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, false
	}
	return root, true
}

// scrollPage прокручивает экран на высоту y — иначе на снимках виден только
// первый экран длинной страницы.
func (a *App) scrollPage(y float32) {
	if sv, ok := a.app.FindWidget("main", pageScrollID+a.pageKey()).(*gui.ScrollView); ok {
		sv.SetScrollY(y)
	}
}

// snapshot рендерит оболочку окна в PNG; вызывается в потоке интерфейса.
func (a *App) snapshot(root *os.Root, name string) {
	a.snapshotImage(root, name, 0, png.DefaultCompression)
}

// snapshotImage — тот же снимок в масштабе scale (0 — физический экран) и
// с заданным сжатием; true, когда файл записан. Пишет через os.Root, поэтому
// файл не может оказаться вне каталога снимков; имя — из безопасного набора
// (латиница, цифры, дефис), его дают сценарные константы, а не окружение.
func (a *App) snapshotImage(root *os.Root, name string, scale float32, level png.CompressionLevel) bool {
	if !safeSnapshotName(name) {
		return false
	}
	w := a.app.FindWidget("main", shellID)
	if w == nil {
		return false
	}
	img, err := gui.RenderWidget(w, scale)
	if err != nil {
		return false
	}
	f, err := root.Create(name + ".png")
	if err != nil {
		return false
	}
	defer f.Close()
	return (&png.Encoder{CompressionLevel: level}).Encode(f, img) == nil
}

// safeSnapshotName — имя снимка из безопасного набора: латиница, цифры,
// дефис и подчёркивание. Имена сценарию дают внутренние константы.
func safeSnapshotName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}
