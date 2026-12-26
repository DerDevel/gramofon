package covers

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"gramofon/internal/cache"
	"gramofon/internal/domain"
	"gramofon/internal/tgapi"
)

func TestGenerate(t *testing.T) {
	a := Generate("Кино · Пачка сигарет")
	b := Generate("Кино · Пачка сигарет")
	c := Generate("Мумий Тролль · Владивосток 2000")
	if a.Bounds() != image.Rect(0, 0, Size, Size) {
		t.Errorf("размер %v", a.Bounds())
	}
	if a.At(100, 100) != b.At(100, 100) || a.At(20, 200) != b.At(20, 200) {
		t.Error("один и тот же ключ должен давать одну и ту же обложку")
	}
	if a.At(100, 100) == c.At(100, 100) {
		t.Error("разные ключи должны давать разные обложки")
	}
	if _, _, _, alpha := a.At(7, 7).RGBA(); alpha != 0xffff {
		t.Errorf("пиксель должен быть непрозрачным, alpha=%x", alpha)
	}
}

func TestResize(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 800, 400))
	src.Set(10, 10, color.RGBA{R: 255, A: 255})
	got := resize(src, Size)
	if d := got.Bounds().Size(); d.X != Size || d.Y != Size/2 {
		t.Errorf("размер после масштабирования %v, ожидалось %d×%d", d, Size, Size/2)
	}
}

// Кэш генерируемых обложек держит отдельную картинку для каждого оттенка и
// фигуры: иначе обложка трека зависела бы от того, какой трек открыли раньше.
func TestCoverIDIsUnique(t *testing.T) {
	seen := map[uint32]bool{}
	for figure := range 4 {
		for hue := range 36 {
			id := coverID(uint32(hue) | uint32(figure)<<9)
			if seen[id] {
				t.Fatalf("оттенок %d и фигура %d: номер %d уже занят", hue, figure, id)
			}
			seen[id] = true
		}
	}
	if len(seen) != 36*4 {
		t.Errorf("разных картинок %d, ожидалось %d", len(seen), 36*4)
	}
}

// Скругление меняет только прозрачность: кромка остаётся цвета картинки —
// иначе на светлой карточке проступал тёмный серп (так было у QR-кода).
func TestRoundCorners(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 100, 100))
	draw.Draw(src, src.Bounds(), image.White, image.Point{}, draw.Src)
	got := RoundCorners(src, 20)
	if _, _, _, a := got.At(0, 0).RGBA(); a != 0 {
		t.Errorf("угол должен быть прозрачным: alpha=%x", a)
	}
	for _, p := range [][2]int{{50, 0}, {20, 0}, {50, 50}} {
		if r, g, b, a := got.At(p[0], p[1]).RGBA(); r != 0xffff || g != 0xffff || b != 0xffff || a != 0xffff {
			t.Errorf("пиксель %v вне угла изменился: %x %x %x %x", p, r, g, b, a)
		}
	}
	// Пиксель на кромке — полупрозрачный, но белый.
	if r, g, b, a := got.At(19, 0).RGBA(); a == 0 || a == 0xffff || r != a || g != a || b != a {
		t.Errorf("кромка должна остаться белой и стать полупрозрачной: %x %x %x %x", r, g, b, a)
	}

	// Радиус больше половины стороны превращает квадрат в круг, а не в дыру.
	circle := RoundCorners(src, 1000)
	if _, _, _, a := circle.At(3, 3).RGBA(); a != 0 {
		t.Error("угол круга должен быть прозрачным")
	}
	if _, _, _, a := circle.At(50, 50).RGBA(); a != 0xffff {
		t.Errorf("центр круга должен быть непрозрачным: alpha=%x", a)
	}
	if d := circle.Bounds().Size(); d.X != 100 || d.Y != 100 {
		t.Errorf("размер изменился: %v", d)
	}
}

// Строкам списка достаётся уменьшенная копия обложки — со скруглением,
// заметным при размере 44 px; копия меняется вместе с большой обложкой.
func TestSmallIsRoundedThumb(t *testing.T) {
	c, _ := cache.Open(t.TempDir())
	s := New(func() tgapi.Gateway { return thumbGateway{} }, c, t.TempDir())
	track := domain.Track{ID: "d1", Title: "Волна", Artist: "Кино"}
	if got := s.Small(track); got != nil {
		t.Fatal("без Get обложки быть не должно")
	}
	s.Get(track, nil)
	before := s.Small(track)
	if d := before.Bounds().Size(); d.X != ThumbSide || d.Y != ThumbSide {
		t.Fatalf("размер уменьшенной обложки %v, ожидался %d×%d", d, ThumbSide, ThumbSide)
	}

	deadline := time.Now().Add(3 * time.Second)
	for s.Small(track) == before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	got := s.Small(track)
	if got == before {
		t.Fatal("для настоящей обложки уменьшенная копия строится заново")
	}
	if _, _, _, a := got.At(0, 0).RGBA(); a != 0 {
		t.Errorf("угол уменьшенной обложки должен быть прозрачным: alpha=%x", a)
	}
	if _, _, _, a := got.At(ThumbSide/2, 0).RGBA(); a != 0xffff {
		t.Errorf("середина верхнего края должна остаться непрозрачной: alpha=%x", a)
	}
	if again := s.Small(track); again != got {
		t.Error("уменьшенная копия должна строиться один раз")
	}
}

// slowGateway — миниатюры с задержкой; журнал показывает, чьи обложки
// запрашивались, в каком порядке и сколько запросов летело одновременно.
type slowGateway struct {
	tgapi.Gateway
	gate  chan struct{} // если не nil, запросы ждут его закрытия
	delay time.Duration

	mu       sync.Mutex
	started  []string // чьи обложки запрошены, по порядку
	finished []string
	active   int
	peak     int // максимум запросов в полёте
}

func (g *slowGateway) Thumb(_ context.Context, t domain.Track) ([]byte, error) {
	g.mu.Lock()
	g.started = append(g.started, t.ID)
	g.active++
	g.peak = max(g.peak, g.active)
	g.mu.Unlock()
	if g.gate != nil {
		<-g.gate
	}
	time.Sleep(g.delay)
	g.mu.Lock()
	g.active--
	g.finished = append(g.finished, t.ID)
	g.mu.Unlock()
	return nil, errors.New("обложки нет")
}

func (g *slowGateway) stats() (started, finished []string, peak int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.started), slices.Clone(g.finished), g.peak
}

// wantTracks — n треков «t0», «t1», …
func wantTracks(n int, from int) []domain.Track {
	tracks := make([]domain.Track, n)
	for i := range tracks {
		tracks[i] = domain.Track{ID: "t" + strconv.Itoa(from+i), Title: "Трек " + strconv.Itoa(from+i)}
	}
	return tracks
}

// askAll запрашивает обложки всех треков.
func askAll(s *Service, tracks []domain.Track) {
	for _, t := range tracks {
		s.Get(t, nil)
	}
}

// waitFinished ждёт, пока шлюз не ответит на n запросов.
func waitFinished(t *testing.T, g *slowGateway, n int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, finished, _ := g.stats(); len(finished) >= n {
			return
		}
		if time.Now().After(deadline) {
			_, finished, _ := g.stats()
			t.Fatalf("не дождались обложек: ответлено %d из %d", len(finished), n)
		}
	}
}

// Обложки забираются по loaders за раз — сотни параллельных запросов Telegram
// встречают FLOOD_WAIT. Перестроенная страница спрашивает то же самое: трек
// всё равно запрашивается один раз — неудавшиеся обложки не ретраятся
// безусловно, чтобы не устроить шторм запросов.
func TestLoadsAreBounded(t *testing.T) {
	g := &slowGateway{delay: 20 * time.Millisecond}
	c, _ := cache.Open(t.TempDir())
	s := New(func() tgapi.Gateway { return g }, c, t.TempDir())
	tracks := wantTracks(12, 0)
	askAll(s, tracks)
	askAll(s, tracks) // страница перестроена, пока обложки в пути
	waitFinished(t, g, len(tracks))
	time.Sleep(30 * time.Millisecond) // устаревшие записи очереди разобраны без запросов
	started, finished, peak := g.stats()
	if peak > loaders {
		t.Errorf("в полёте одновременно %d запросов, ожидалось не больше %d", peak, loaders)
	}
	if peak < 2 {
		t.Errorf("обложки не запрашивались параллельно: максимум %d", peak)
	}
	if want := ids(tracks); !sameSet(started, want) || !sameSet(finished, want) {
		t.Errorf("запрошено %v, ответлено %v, ожидался каждый трек по одному разу: %v", started, finished, want)
	}
}

func TestLatestRequestsFirst(t *testing.T) {
	g := &slowGateway{gate: make(chan struct{}), delay: 5 * time.Millisecond}
	c, _ := cache.Open(t.TempDir())
	s := New(func() tgapi.Gateway { return g }, c, t.TempDir())
	first, second := wantTracks(12, 0), wantTracks(12, 100)
	askAll(s, first)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, _, peak := g.stats(); peak == loaders {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("работники не взяли запросы")
		}
	}
	time.Sleep(2 * askGap) // пауза делит залпы
	askAll(s, second)
	close(g.gate)
	waitFinished(t, g, len(first)+len(second))
	started, _, _ := g.stats()
	for _, id := range started[:loaders] {
		if !slices.Contains(ids(first), id) {
			t.Fatalf("первыми взяты %v, ожидались строки прежней страницы", started[:loaders])
		}
	}
	served := 0
	for _, id := range started[loaders : loaders+len(second)] {
		if slices.Contains(ids(second), id) {
			served++
		}
	}
	if served < len(second)-(loaders-1) {
		t.Errorf("сразу после трёх в полёте запрошено %d строк новой страницы из %d: %v",
			served, len(second), started)
	}
}

// Очередь обслуживает последний залп первым, внутри залпа — в порядке строк.
func TestQueueServesLatestBatchFirst(t *testing.T) {
	var q coverQueue
	now := time.Unix(1_700_000_000, 0)
	for _, tr := range wantTracks(4, 0) {
		q.ask(tr, now)
		now = now.Add(time.Millisecond) // залп: запросы идут подряд
	}
	now = now.Add(2 * askGap)
	for _, tr := range wantTracks(3, 100) {
		q.ask(tr, now)
		now = now.Add(time.Millisecond)
	}
	var got []string
	for {
		req, ok := q.pop()
		if !ok {
			break
		}
		got = append(got, req.track.ID)
	}
	if want := []string{"t100", "t101", "t102", "t0", "t1", "t2", "t3"}; !slices.Equal(got, want) {
		t.Errorf("порядок очереди %v, ожидался %v", got, want)
	}
	if q.len() != 0 {
		t.Errorf("после опустошения в очереди %d записей", q.len())
	}
}

// ids — ключи треков в порядке списка.
func ids(tracks []domain.Track) []string {
	out := make([]string, len(tracks))
	for i, t := range tracks {
		out[i] = t.ID
	}
	return out
}

// sameSet — одинаковые ли наборы без учёта порядка.
func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// thumbGateway отдаёт белую миниатюру с задержкой — как настоящая сеть.
type thumbGateway struct{ tgapi.Gateway }

func (thumbGateway) Thumb(context.Context, domain.Track) ([]byte, error) {
	time.Sleep(80 * time.Millisecond)
	img := image.NewRGBA(image.Rect(0, 0, 300, 300))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	var buf bytes.Buffer
	png.Encode(&buf, img) //nolint:errcheck
	return buf.Bytes(), nil
}

func (thumbGateway) Fetch(context.Context, domain.Track, io.WriterAt) error {
	return nil
}

func TestGetUpgradesToRealCover(t *testing.T) {
	c, _ := cache.Open(t.TempDir())
	s := New(func() tgapi.Gateway { return thumbGateway{} }, c, t.TempDir())
	track := domain.Track{ID: "d1", Title: "Волна", Artist: "Кино"}

	var mu sync.Mutex
	ready := 0
	first := s.Get(track, func() { mu.Lock(); ready++; mu.Unlock() })
	second := s.Get(track, func() { mu.Lock(); ready++; mu.Unlock() })
	if first != second {
		t.Error("пока настоящая обложка не готова, оба запроса должны получать одну генерируемую")
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if s.Get(track, nil) != first {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := s.Get(track, nil); got == first {
		t.Fatal("настоящая обложка должна заменить генерируемую")
	}
	// Уведомления приходят из горутин и могут отстать от смены обложки —
	// на загруженной машине особенно; ждём их, а не проверяем мгновенно.
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		ready := ready
		mu.Unlock()
		if ready == 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if ready != 2 {
		t.Errorf("уведомлений %d, ожидалось 2 (по числу ждущих)", ready)
	}
}
