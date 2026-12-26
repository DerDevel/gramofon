package covers

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"sync"
	"testing"
	"time"

	"gramofon/internal/cache"
	"gramofon/internal/domain"
	"gramofon/internal/tgapi"
)

// flakyThumbGateway — сначала отвечает «обложки нет», после flip — настоящей
// миниатюрой: сцена «миниатюры не было, файл докачался — в тегах нашлась
// обложка», ради которой сделан RetryAfterFile.
type flakyThumbGateway struct {
	tgapi.Gateway
	mu   sync.Mutex
	fail bool
}

func (g *flakyThumbGateway) Thumb(_ context.Context, _ domain.Track) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.fail {
		return nil, errors.New("обложки нет")
	}
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	img.SetRGBA(32, 32, color.RGBA{R: 0xC0, G: 0x20, B: 0x20, A: 0xFF})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (g *flakyThumbGateway) flip() {
	g.mu.Lock()
	g.fail = false
	g.mu.Unlock()
}

// У трека без миниатюры обложка не ищется повторно без причины: иначе каждая
// перестройка страницы запрашивала её заново и заваливала Telegram. Но после
// RetryAfterFile — например, когда докачался файл с тегами — попытка даётся.
func TestRetryAfterFileAllowsSecondAttempt(t *testing.T) {
	c, _ := cache.Open(t.TempDir())
	gw := &flakyThumbGateway{fail: true}
	s := New(func() tgapi.Gateway { return gw }, c, t.TempDir())
	track := domain.Track{ID: "d9", Title: "Песня", Artist: "Группа"}

	before := s.Get(track, nil) // неудачная попытка: заглушка
	time.Sleep(60 * time.Millisecond)
	// Помечена «искали» (иначе каждая перестройка запрашивала бы заново):
	// Get продолжает отдавать заглушку и не запускает поиски.
	if got := s.Get(track, nil); got != before {
		t.Fatal("после неудачи Get должен отдавать ту же заглушку без запросов")
	}

	gw.flip() // файл докачался, миниатюра появилась
	s.RetryAfterFile(track)

	var real image.Image
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.Get(track, nil) // интерфейс перезапрашивает при перестройке
		if got := s.Get(track, nil); got != before {
			real = got
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if real == nil {
		t.Fatal("после RetryAfterFile обложка не нашлась")
	}
}
