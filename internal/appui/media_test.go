package appui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"gramofon/internal/cache"
	"gramofon/internal/covers"
	"gramofon/internal/domain"
	"gramofon/internal/tgapi"
)

// thumbGateway — шлюз с миниатюрой: отвечает настоящим PNG, чтобы проверить
// путь обновления обложки в системном медиа-виджете. Остальные методы
// сервису обложек не нужны.
type thumbGateway struct {
	tgapi.Gateway
}

func (thumbGateway) Thumb(context.Context, domain.Track) ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 0xC0, G: 0x20, B: 0x20, A: 0xFF}) // сплошной красный
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Пока обложка не загрузилась, виджету отдаётся генерируемая заглушка; когда
// настоящая приходит, refreshMediaArt обязан подменить файл и вернуть новый
// путь — иначе системный виджет так и показывает заглушку.
func TestArtUpgradedSwitchesWidgetArt(t *testing.T) {
	dir := t.TempDir()
	gw := &thumbGateway{}
	c, err := cache.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &App{
		covers:   covers.New(func() tgapi.Gateway { return gw }, c, t.TempDir()),
		artDir:   dir,
		artFiles: map[string]string{},
	}
	track := domain.Track{
		ID:       domain.NewTrackID(77),
		DocID:    77,
		Title:    "Обложка",
		Artist:   "Исполнитель",
		Duration: 90 * time.Second,
		Thumb:    "m", // у трека есть миниатюра в Telegram
	}

	// До загрузки настоящей обложки artUrl не выдаётся вовсе: среда кеширует
	// картинку по пути, и заглушка по тому же пути не обновилась бы потом.
	if url1 := a.artFor(track); url1 != "" {
		t.Errorf("до загрузки обложки artFor вернул %q, ожидалась пустая строка", url1)
	}

	// Настоящая обложка загружается фоном (интерфейс запрашивает её при
	// каждой перестройке); обновление файла подставляет новый путь и
	// переключает метаданные виджета на него.
	deadline := time.Now().Add(5 * time.Second)
	path := func() string {
		a.artMu.Lock()
		defer a.artMu.Unlock()
		return a.artFiles[track.ID]
	}
	for time.Now().Before(deadline) {
		a.covers.Get(track, nil) // как перестроенная страница: просит обложку заново
		a.refreshMediaArt(track)
		if strings.HasSuffix(path(), "-real.png") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.HasSuffix(path(), "-real.png") {
		t.Fatalf("обложка не обновилась: %s", path())
	}
	if url := a.artFor(track); url != "file://"+path() {
		t.Errorf("artFor вернул %q, ожидался обновлённый файл", url)
	}
	if _, err := os.Stat(path()); err != nil {
		t.Fatalf("файл настоящей обложки: %v", err)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("чтение %s: %v", path, err)
	}
	return data
}
