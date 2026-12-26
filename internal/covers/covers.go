// Package covers — обложки треков. Настоящая берётся из тегов скачанного
// файла или из миниатюры Telegram; пока её нет (или её нет вовсе) показывается
// генерируемая — мгновенная и всегда одинаковая для данного трека.
package covers

import (
	"bytes"
	"container/heap"
	"context"
	"hash/fnv"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/dhowden/tag"
	xdraw "golang.org/x/image/draw"

	"gramofon/internal/cache"
	"gramofon/internal/domain"
	"gramofon/internal/tgapi"
)

// Size — сторона обложки в пикселях: хватает для карточки и очереди.
const Size = 256

// ThumbSide — сторона уменьшенной обложки и радиус её углов. Уменьшенная
// копия служит строкам списка и панели плеера: на обложке 44 px радиус большой
// картинки — едва заметные три пикселя.
const (
	ThumbSide, thumbRadius = 96, 8
)

type Service struct {
	// gateway возвращает текущий шлюз: он может смениться, когда пользователь
	// подключает настоящий Telegram вместо демо.
	gateway func() tgapi.Gateway
	cache   *cache.Cache
	dir     string // найденные обложки на диск: страницы перестройки не дёргают Telegram

	mu       sync.Mutex
	images   map[string]image.Image // по ключу трека
	small    map[string]smallCover  // уменьшенные копии больших обложек
	loaded   map[string]bool        // настоящая обложка уже искалась
	attempts map[string]int         // сколько раз настоящую обложку не удалось найти
	waiters  map[string][]func()    // кого уведомить, когда появится
	saves    int                    // сколько обложек записано: по нему разреженно чистится диск

	queue   coverQueue        // чего ждать от Telegram — последние запросы первыми
	latest  map[string]uint64 // номер последнего запроса трека: устаревшие записи очереди отбрасываются
	pending map[string]bool   // чьи обложки в пути: повторный запрос того же трека не нужен
	wake    *sync.Cond        // будит работников, когда в очереди появляется работа
}

// smallCover — уменьшенная копия конкретной большой обложки: когда та
// заменяется настоящей, копия строится заново.
type smallCover struct {
	src, img image.Image
}

// Обложки приходят из Telegram по одной на трек. Длинный список запрашивает
// их сотни сразу, и без предела выходило столько же параллельных запросов:
// Telegram отвечал FLOOD_WAIT — заодно и на загрузку самого трека, — а окно
// перестраивалось под каждый пришедший ответ.
const (
	loaders      = 3                      // сколько обложек забирается одновременно
	askGap       = 100 * time.Millisecond // пауза между залпами запросов: страница собирается одним залпом
	thumbTimeout = 20 * time.Second       // на одну обложку: зависший запрос не должен держать работника
)

// coverKeep — сколько найденных обложек держать на диске: рабочий набор
// недавних экранов. Переполнивший запас чистится по старшинству.
const coverKeep = 1024

func New(gateway func() tgapi.Gateway, c *cache.Cache, dir string) *Service {
	if dir != "" {
		_ = os.MkdirAll(dir, 0o755)
	}
	s := &Service{gateway: gateway, cache: c, dir: dir, images: map[string]image.Image{}, small: map[string]smallCover{},
		loaded: map[string]bool{}, waiters: map[string][]func(){}, latest: map[string]uint64{}, pending: map[string]bool{}}
	s.wake = sync.NewCond(&s.mu)
	for range loaders {
		go s.work()
	}
	return s
}

// Has вернула бы, что файл уже лежит целиком — см. cache.Has. Loaded
// сообщает, найдена ли настоящая обложка трека (иначе Get отдаёт заглушку).
func (s *Service) Loaded(t domain.Track) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loaded[t.ID]
}

// Get сразу возвращает обложку (генерируемую, если настоящая ещё не готова)
// и просит настоящую; когда она появится, вызывается ready.
func (s *Service) Get(t domain.Track, ready func()) image.Image {
	s.mu.Lock()
	defer s.mu.Unlock()
	img, ok := s.images[t.ID]
	if !ok {
		img = Generate(t.DisplayArtist() + " · " + t.DisplayTitle())
		s.images[t.ID] = img
	}
	// Неудачная попытка тоже помечается «искали»: без этого каждая
	// перестройка страницы запрашивала обложку заново и заваливала Telegram
	// FLOOD_WAIT. Ещё одну попытку разрешает RetryAfterFile после докачки
	// файла (в его тегах бывает встроенная обложка).
	if !s.loaded[t.ID] {
		s.waiters[t.ID] = append(s.waiters[t.ID], ready)
		req := s.queue.ask(t, time.Now())
		s.latest[t.ID] = req.seq
		s.wake.Signal()
	}
	return img
}

// RetryAfterFile разрешает новую попытку поиска обложки трека: вызывается,
// когда файл трека докачан — в его тегах бывает встроенная обложка.
func (s *Service) RetryAfterFile(t domain.Track) {
	s.mu.Lock()
	delete(s.loaded, t.ID)
	s.mu.Unlock()
}

// work раздаёт запросы: не больше loaders за раз.
func (s *Service) work() {
	for {
		s.mu.Lock()
		for s.queue.len() == 0 {
			s.wake.Wait()
		}
		req, _ := s.queue.pop()
		wanted := s.wanted(req)
		if wanted {
			s.pending[req.track.ID] = true
		}
		s.mu.Unlock()
		if wanted {
			s.load(req.track)
		}
	}
}

// wanted сообщает, что запись очереди ещё актуальна: трек не запросили заново
// (перестроенная страница запрашивает то же самое — тогда годится более
// поздняя запись), его обложку ещё не нашли и не несут. Вызывается под mu.
func (s *Service) wanted(req coverRequest) bool {
	id := req.track.ID
	return s.latest[id] == req.seq && !s.loaded[id] && !s.pending[id]
}

// coverRequest — трек в очереди и место запроса в порядке обслуживания.
type coverRequest struct {
	track      domain.Track
	batch, seq uint64
}

// coverQueue — запросы к Telegram. Очередь строится по залпам: строки
// страницы запрашиваются по порядку сверху вниз и почти одновременно, поэтому
// залп узнаётся по паузе перед ним, а внутри залпа сохраняется порядок строк.
// Более поздний залп обслуживается раньше: открыв другую страницу, её видимые
// строки не должны ждать хвоста очереди прежней.
type coverQueue struct {
	heap  requestHeap
	batch uint64    // номер текущего залпа
	seq   uint64    // сквозной номер запроса
	asked time.Time // когда пришёл прошлый запрос
}

// ask ставит трек в очередь и возвращает присвоенный ему запрос.
func (q *coverQueue) ask(t domain.Track, now time.Time) coverRequest {
	if now.Sub(q.asked) > askGap {
		q.batch++
	}
	q.asked, q.seq = now, q.seq+1
	req := coverRequest{track: t, batch: q.batch, seq: q.seq}
	heap.Push(&q.heap, req)
	return req
}

// pop берёт следующий запрос.
func (q *coverQueue) pop() (coverRequest, bool) {
	if q.heap.Len() == 0 {
		return coverRequest{}, false
	}
	return heap.Pop(&q.heap).(coverRequest), true
}

func (q *coverQueue) len() int { return q.heap.Len() }

// requestHeap — куча запросов; наверху — самый поздний залп, в нём — первый запрос.
type requestHeap []coverRequest

func (q requestHeap) Len() int { return len(q) }
func (q requestHeap) Less(i, j int) bool {
	if q[i].batch != q[j].batch {
		return q[i].batch > q[j].batch
	}
	return q[i].seq < q[j].seq
}
func (q requestHeap) Swap(i, j int) { q[i], q[j] = q[j], q[i] }

func (q *requestHeap) Push(v any) { *q = append(*q, v.(coverRequest)) }

func (q *requestHeap) Pop() any {
	old := *q
	last := len(old) - 1
	req := old[last]
	old[last] = coverRequest{}
	*q = old[:last]
	return req
}

// Small возвращает уменьшенную копию текущей обложки трека — для строк списка
// и панели плеера. Get должен быть вызван раньше: по нему появляется обложка.
func (s *Service) Small(t domain.Track) image.Image {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := s.images[t.ID]
	if src == nil {
		return nil
	}
	if c := s.small[t.ID]; c.src == src {
		return c.img
	}
	img := RoundCorners(resize(src, ThumbSide), thumbRadius)
	s.small[t.ID] = smallCover{src: src, img: img}
	return img
}

// load ищет настоящую обложку — в файле из кэша, затем в миниатюре Telegram.
func (s *Service) load(t domain.Track) {
	// Картинка приходит из недоверенного источника; сбой разбора не должен
	// убивать загрузчика обложек — трек остаётся с генерируемой обложкой,
	// а попытка помечается «искали», чтобы не повторяться бесконечно.
	defer func() {
		if r := recover(); r != nil {
			s.mu.Lock()
			s.loaded[t.ID] = true
			delete(s.pending, t.ID)
			delete(s.waiters, t.ID)
			s.mu.Unlock()
			_ = r
		}
	}()
	img := s.fromDisk(t)
	if img == nil {
		img = s.fromFile(t)
	}
	if img == nil {
		ctx, cancel := context.WithTimeout(context.Background(), thumbTimeout)
		img = s.fromThumb(ctx, t)
		cancel()
	}
	s.mu.Lock()
	waiters := s.waiters[t.ID]
	delete(s.waiters, t.ID)
	delete(s.pending, t.ID)
	// Помечаем «искали» и при неудаче: иначе каждая перестройка страницы
	// запрашивала обложку заново и заваливала Telegram FLOOD_WAIT. Ещё одну
	// попытку разрешает RetryAfterFile — после докачки файла с тегами.
	s.loaded[t.ID] = true
	if img != nil {
		s.images[t.ID] = img
	}
	s.mu.Unlock()
	if img != nil {
		s.save(t, img)
		for _, fn := range waiters {
			if fn != nil {
				fn()
			}
		}
	}
}

// fromDisk — обложка, уже найденная раньше и сохранённая рядом с профилем.
func (s *Service) fromDisk(t domain.Track) image.Image {
	if s.dir == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(s.dir, t.ID+".png"))
	if err != nil {
		return nil
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return src // на диске уже готовая обложка со скруглением
}

// save складывает найденную обложку на диск — через временный файл, чтобы
// сбоев не было видно на экране; раз в немало записей запас чистится.
func (s *Service) save(t domain.Track, img image.Image) {
	s.mu.Lock()
	s.saves++
	trim := s.saves%64 == 0
	dir := s.dir
	s.mu.Unlock()
	if dir == "" {
		return
	}
	tmp := filepath.Join(dir, t.ID+".png.new")
	f, err := os.Create(tmp)
	if err != nil {
		return
	}
	err = png.Encode(f, img)
	f.Close()
	if err != nil {
		os.Remove(tmp)
		return
	}
	if err := os.Rename(tmp, filepath.Join(dir, t.ID+".png")); err != nil {
		os.Remove(tmp)
		return
	}
	if trim {
		s.trim(dir)
	}
}

// trim оставляет на диске последние coverKeep обложек, старые удаляет.
func (s *Service) trim(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type file struct {
		name string
		mod  time.Time
	}
	var files []file
	for _, e := range entries {
		if info, err := e.Info(); err == nil && filepath.Ext(e.Name()) == ".png" {
			files = append(files, file{e.Name(), info.ModTime()})
		}
	}
	if len(files) <= coverKeep {
		return
	}
	slices.SortFunc(files, func(a, b file) int { return a.mod.Compare(b.mod) })
	for _, f := range files[:len(files)-coverKeep] {
		os.Remove(filepath.Join(dir, f.name)) //nolint:errcheck // уберётся в следующий раз
	}
}

func (s *Service) fromFile(t domain.Track) image.Image {
	if !s.cache.Has(t) {
		return nil
	}
	f, err := os.Open(s.cache.Path(t)) //nolint:gosec // путь строит кэш
	if err != nil {
		return nil
	}
	defer f.Close()
	m, err := tag.ReadFrom(f)
	if err != nil {
		return nil
	}
	pic := m.Picture()
	if pic == nil {
		return nil
	}
	return decode(pic.Data)
}

func (s *Service) fromThumb(ctx context.Context, t domain.Track) image.Image {
	data, err := s.gateway().Thumb(ctx, t)
	if err != nil {
		return nil
	}
	return decode(data)
}

func decode(data []byte) image.Image {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return RoundCorners(resize(src, Size), cornerRadius)
}

// cornerRadius — радиус углов обложки в пикселях (для стороны Size):
// media-thumb из DESIGN.md — rounded.md, 10.
const cornerRadius = 10

// RoundCorners делает у изображения прозрачные скруглённые углы: так
// картинка ложится на любой фон без маски в виджете — GOUI умеет обрезать
// только по прямоугольнику. Применяется к обложкам и к QR-коду входа.
func RoundCorners(src image.Image, radius float64) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	r := min(radius, float64(min(w, h))/2)
	if r < 1 {
		return dst
	}
	// Край сглаживается по покрытию пикселя кругом: alpha = r − расстояние + 0.5.
	// Меняется только прозрачность: NRGBA хранит цвет «как есть», и умножение
	// цвета на покрытие затемняло бы кромку (у белого QR-кода она была видна).
	corner := func(x, y int) float64 {
		cx := math.Min(math.Max(float64(x)+0.5, r), float64(w)-r)
		cy := math.Min(math.Max(float64(y)+0.5, r), float64(h)-r)
		return min(max(r-math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)+0.5, 0), 1)
	}
	for _, c := range [][4]int{{0, 0, int(r), int(r)}, {w - int(r), 0, w, int(r)}, {0, h - int(r), int(r), h}, {w - int(r), h - int(r), w, h}} {
		for y := c[1]; y < c[3]; y++ {
			for x := c[0]; x < c[2]; x++ {
				if cover := corner(x, y); cover < 1 {
					pixel := dst.NRGBAAt(x, y)
					pixel.A = uint8(float64(pixel.A)*cover + .5)
					dst.SetNRGBA(x, y, pixel)
				}
			}
		}
	}
	return dst
}

// resize вписывает картинку в квадрат size×size (обложки обычно квадратные).
func resize(src image.Image, size int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > h {
		h = h * size / w
		w = size
	} else {
		w = w * size / h
		h = size
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, xdraw.Src, nil)
	return dst
}

// generated — готовые генерируемые обложки по ключу «оттенок × фигура».
// Рисуется картинка пару миллисекунд, а карточек на главной больше сотни:
// своя картинка на каждую означала бы подвисание первого кадра.
var (
	generatedMu sync.Mutex
	generated   = map[uint32]image.Image{}
)

// Generate рисует обложку по ключу: один и тот же трек всегда получает одну
// и ту же картинку, разные — разные. Тон и композиция берутся из хеша ключа;
// оттенок округлён до десяти градусов, чтобы разных картинок было немного и
// они повторно использовались.
func Generate(key string) image.Image {
	h := fnv.New32a()
	h.Write([]byte(key))
	return cachedCover(h.Sum32())
}

// coverID — номер картинки в кэше: оттенок занимает биты 0–5, фигура — биты
// 6–7. Сочетаниям нужно по номеру каждому: в других битах разные оттенок и
// фигура давали один номер и делили картинку — та зависела от того, какой
// трек открыли раньше.
func coverID(n uint32) uint32 { return n%36 | n>>3&192 }

// cachedCover возвращает обложку по хешу ключа — готовую или только что нарисованную.
func cachedCover(n uint32) image.Image {
	id := coverID(n)
	generatedMu.Lock()
	defer generatedMu.Unlock()
	if img, ok := generated[id]; ok {
		return img
	}
	img := paintCover(float64(n%36)*10, n>>9&3)
	generated[id] = img
	return img
}

// paintCover — генерируемая обложка: градиент заданного тона и одна из
// четырёх фигур поверх.
func paintCover(base float64, figure uint32) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, Size, Size))

	// Фон — диагональный градиент между двумя оттенками тона.
	c1, c2 := tone(base, 0.55, 0.90), tone(base+25, 0.45, 0.62)
	for y := range Size {
		for x := range Size {
			img.SetRGBA(x, y, mix(c1, c2, float64(x+y)/(2*Size-2)))
		}
	}
	ink := tone(base+180, 0.55, 0.38)
	// Фигура поверх — одна из четырёх, тоже по хешу.
	switch figure {
	case 0: // крупный круг
		disc(img, ink, 0.62, 0.40, 0.30)
		disc(img, tone(base+40, 0.7, 0.55), 0.36, 0.66, 0.12)
	case 1: // три пересекающихся круга
		disc(img, tone(base+190, 0.6, 0.40), 0.36, 0.40, 0.22)
		disc(img, tone(base+40, 0.65, 0.50, 0.85), 0.62, 0.46, 0.22)
		disc(img, mix(ink, c1, 0.15), 0.50, 0.66, 0.20)
	case 2: // диагональные полосы
		for y := range Size {
			for x := range Size {
				if (x+y)%64 < 26 {
					img.SetRGBA(x, y, mixAt(img, x, y, ink, 0.9))
				}
			}
		}
		disc(img, c1, 0.30, 0.30, 0.16)
	default: // концентрические кольца — звуковые волны
		for y := range Size {
			for x := range Size {
				d := math.Hypot(float64(x-Size/2), float64(y-Size*7/10))
				if int(d)%44 < 20 && d > 18 {
					img.SetRGBA(x, y, mixAt(img, x, y, ink, 0.85))
				}
			}
		}
		disc(img, ink, 0.5, 0.7, 0.05)
	}
	return RoundCorners(img, cornerRadius)
}

// disc закрашивает круг с центром (cx, cy) в долях стороны и радиусом r,
// смешивая цвет с фоном (alpha) и сглаживая край.
func disc(img *image.RGBA, c color.RGBA, cx, cy, r float64) {
	x0, y0, rad := cx*Size, cy*Size, r*Size
	for y := int(y0 - rad - 1); y <= int(y0+rad+1); y++ {
		for x := int(x0 - rad - 1); x <= int(x0+rad+1); x++ {
			if x < 0 || y < 0 || x >= Size || y >= Size {
				continue
			}
			cover := min(max(rad-math.Hypot(float64(x)-x0, float64(y)-y0)+0.5, 0), 1)
			if cover > 0 {
				img.SetRGBA(x, y, mix(img.RGBAAt(x, y), c, cover*alphaOf(c)))
			}
		}
	}
}

func alphaOf(c color.RGBA) float64 { return float64(c.A) / 255 }

func mixAt(img *image.RGBA, x, y int, c color.RGBA, k float64) color.RGBA {
	return mix(img.RGBAAt(x, y), c, k)
}

// mix смешивает непрозрачные цвета: k=0 — a, k=1 — b.
func mix(a, b color.RGBA, k float64) color.RGBA {
	return color.RGBA{
		R: uint8(float64(a.R)*(1-k) + float64(b.R)*k),
		G: uint8(float64(a.G)*(1-k) + float64(b.G)*k),
		B: uint8(float64(a.B)*(1-k) + float64(b.B)*k),
		A: 255,
	}
}

// tone переводит HSL в RGB.
func tone(hue, sat, light float64, alpha ...float64) color.RGBA {
	a := 1.0
	if len(alpha) > 0 {
		a = alpha[0]
	}
	c := (1 - math.Abs(2*light-1)) * sat
	hp := math.Mod(math.Mod(hue, 360)+360, 360) / 60
	x := c * (1 - math.Abs(math.Mod(hp, 2)-1))
	var r, g, b float64
	switch {
	case hp < 1:
		r, g, b = c, x, 0
	case hp < 2:
		r, g, b = x, c, 0
	case hp < 3:
		r, g, b = 0, c, x
	case hp < 4:
		r, g, b = 0, x, c
	case hp < 5:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	m := light - c/2
	return color.RGBA{R: uint8((r + m) * 255), G: uint8((g + m) * 255), B: uint8((b + m) * 255), A: uint8(a * 255)}
}
