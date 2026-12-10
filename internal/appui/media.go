package appui

import (
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gramofon/internal/desktop"
	"gramofon/internal/domain"
	"gramofon/internal/player"
	"gramofon/internal/settings"
)

// mediaSource адаптирует плеер к системному медиа-виджету. Команды приходят
// из потока D-Bus, поэтому здесь только потокобезопасные вызовы; настройки
// сохраняются так же, как при нажатиях в окне.
type mediaSource struct{ app *App }

func (m mediaSource) Status() player.Status { return m.app.player.Status() }

func (m mediaSource) Subscribe(fn func(player.Status)) func() { return m.app.player.Subscribe(fn) }

func (m mediaSource) Toggle()                   { m.app.player.Toggle() }
func (m mediaSource) Next()                     { m.app.player.Next() }
func (m mediaSource) Prev()                     { m.app.player.Prev() }
func (m mediaSource) Seek(d time.Duration)      { m.app.player.Seek(d) }
func (m mediaSource) Art(t domain.Track) string { return m.app.artFor(t) }

func (m mediaSource) SetRepeat(r player.Repeat) {
	m.app.player.SetRepeat(r)
	m.app.settings.Update(func(s *settings.Settings) { s.Repeat = int(r) })
}

func (m mediaSource) SetShuffle(on bool) {
	m.app.player.SetShuffle(on)
	m.app.settings.Update(func(s *settings.Settings) { s.Shuffle = on })
}

func (m mediaSource) SetVolume(v float64) {
	m.app.player.SetVolume(v)
	m.app.settings.Update(func(s *settings.Settings) { s.Volume = v })
}

// artFor — файл обложки трека для медиа-виджета (mpris:artUrl). Пока
// настоящая обложка не найдена, возвращает пустую строку: отдавать виджету
// заглушку нельзя — среда кеширует картинку по пути и не заметит, когда
// настоящая обложка дозагрузится. Сигнатура совпадает с ожиданиями
// desktop.ServeMedia.
func (a *App) artFor(t domain.Track) string {
	if !a.covers.Loaded(t) {
		return ""
	}
	a.refreshMediaArt(t)
	a.artMu.Lock()
	defer a.artMu.Unlock()
	if path := a.artFiles[t.ID]; path != "" {
		return fileURL(path)
	}
	return ""
}

// refreshMediaArt подменяет файл обложки играющего трека на настоящий, когда
// тот загрузился, и переиздаёт метаданные. Среда кеширует картинку по пути,
// поэтому записывать настоящее содержимое в прежнее имя файла бесполезно —
// нужен новый путь и PropertiesChanged.
func (a *App) refreshMediaArt(t domain.Track) {
	// Пишем файл только когда настоящая обложка найдена: заглушка в новом
	// файле не имеет смысла, а защититься от повторной записи нужно.
	if !a.covers.Loaded(t) {
		return
	}
	a.artMu.Lock()
	if path, ok := a.artFiles[t.ID]; ok && strings.HasSuffix(path, "-real.png") {
		a.artMu.Unlock()
		return // настоящая уже подставлена
	}
	a.artMu.Unlock()
	img := a.covers.Get(t, nil)
	if img == nil {
		return
	}
	path := filepath.Join(a.artDir, t.ID+"-real.png")
	if err := writePNG(path, img); err != nil {
		return
	}
	a.artMu.Lock()
	a.artFiles[t.ID] = path
	media := a.media
	a.artMu.Unlock()
	if media != nil {
		media.Refresh()
	}
}

// writePNG пишет атомарно: виджет не должен увидеть недописанный файл.
func writePNG(path string, img image.Image) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".art-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	err = png.Encode(tmp, img)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}

func fileURL(path string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
}

// Компилятор проверит, что адаптер даёт виджету всё, что тому нужно.
var _ desktop.MediaSource = mediaSource{}
