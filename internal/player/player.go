// Package player — управление воспроизведением: очередь, перемотка, режимы
// повтора и перемешивания, события для интерфейса. Контроллер не знает,
// откуда берётся звук (Output) и файлы (Fetcher), поэтому проверяется на фейках.
package player

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"gramofon/internal/audio"
	"gramofon/internal/domain"
	"gramofon/internal/loudness"
)

// State — фаза воспроизведения текущего трека.
type State int8

const (
	Stopped State = iota // очередь закончилась или ещё не начиналась
	Loading              // файл трека доставляется и открывается
	Playing
	Paused
)

func (s State) String() string {
	return [...]string{"остановлен", "загружается", "играет", "на паузе"}[s]
}

// Repeat — режим повтора очереди.
type Repeat int8

const (
	RepeatOff Repeat = iota
	RepeatAll
	RepeatOne
)

// Status — неизменяемый снимок состояния; интерфейс получает его событиями.
type Status struct {
	Track    *domain.Track // nil, пока очередь пуста
	State    State
	Progress float64 // доля загрузки, пока State == Loading
	Position time.Duration
	Duration time.Duration
	Queue    []domain.Track
	Index    int
	Repeat   Repeat
	Shuffle  bool
	Volume   float64
	Error    string
}

// Fetcher доставляет файлы треков — из кэша или из Telegram.
type Fetcher interface {
	// Fetch возвращает файл трека — готовый целиком или ещё догружающийся:
	// читатель такого файла не ждёт конца загрузки, игра начинается с первых байт.
	// Файл держат до Release (или Close читателя); отмена ctx равносильна Release,
	// а последний освободивший прерывает ставшую никому не нужной загрузку.
	Fetch(ctx context.Context, t domain.Track, progress func(float64)) (File, error)
}

// File — файл трека от Fetcher: готовый или ещё догружающийся.
type File interface {
	// Open открывает файл для чтения; Close читателя освобождает файл.
	Open() (audio.Reader, error)
	// Done закрывается, когда файл готов целиком; если загрузка сорвалась, Err сообщает почему.
	Done() <-chan struct{}
	Err() error
	// Release отказывается от файла; повторный вызов ничего не делает.
	Release()
}

// End — чем для устройства закончился трек.
type End struct {
	Err     error // ошибка чтения; nil — трек дослушан
	Chained bool  // устройство уже перешло к поставленному треку (SetNext)
}

// Trace, если задан, получает крупные события воспроизведения — так ищут
// неполадки: интерфейс направляет их в stderr при GRAMOFON_TRACE=1.
var Trace func(format string, args ...any)

func trace(format string, args ...any) {
	if Trace != nil {
		Trace(format, args...)
	}
}

// Loudness — измеритель громкости треков для нормализации. Wrap оборачивает
// поток множителем трека, Measure дозамеряет файл, как только он скачан
// целиком; оба вызова безопасны при играющем чтении. Файл — минимальный
// интерфейс пакета loudness: файл кэша плеера отвечает ему структурно.
type Loudness interface {
	Wrap(s audio.Stream, id string) audio.Stream
	Measure(id string, f loudness.File)
}

// Output — звуковое устройство. SetNext ставит трек, который зазвучит без
// паузы, когда текущий кончится; без него устройство играет тишину. Когда
// трек заканчивается — свой или поставленный, — Output вызывает ended.
type Output interface {
	OnEnded(fn func(End))
	SetSource(s audio.Stream)
	SetNext(s audio.Stream)
	Play()
	Pause()
	Playing() bool
	Position() time.Duration
	Seek(pos time.Duration) error
	SetVolume(v float64)
	Close() error
}

// Controller — владелец очереди. Все изменения состояния идут под mu;
// длительные операции (загрузка, открытие файла) выполняются вне замка,
// а их результат применяется, только если запрос не устарел (gen).
type Controller struct {
	fetcher Fetcher
	open    audio.Opener
	output  Output

	mu            sync.Mutex
	status        Status
	gen           uint64                                                       // номер текущего запроса на загрузку
	cancel        context.CancelFunc                                           // отменяет устаревшую загрузку
	pauseWhenRead bool                                                         // пауза нажата во время загрузки
	order         order                                                        // порядок перемешивания, пока оно включено
	loudness      Loudness                                                     // нормализация громкости; nil — без неё
	radio         func(seed domain.Track, queue []domain.Track) []domain.Track // автопродолжение очереди похожими
	next          *prepared                                                    // трек, который зазвучит следующим: готовится заранее
	fileDone      <-chan struct{}                                              // закрыт, когда файл текущего трека готов целиком; nil — готов
	speed         float64                                                      // байт в секунду: с какой скоростью качался последний трек
	listeners     map[int]func(Status)

	events chan Status
	done   chan struct{}
	nextID int
	closed bool
}

// prepared — следующий трек, приготовленный заранее: файл загружен, поток
// открыт и отдан устройству.
type prepared struct {
	id     string // ID трека
	index  int    // его место в очереди на момент приготовления
	file   File   // пока поток не открыт; затем nil
	stream audio.Stream
	cancel context.CancelFunc
}

const (
	tickInterval = 200 * time.Millisecond

	// preloadLead — за столько до конца трека начинает готовиться следующий.
	preloadLead = 5 * time.Second
)

func New(fetch Fetcher, open audio.Opener, output Output) *Controller {
	c := &Controller{
		fetcher: fetch, open: open, output: output,
		status:    Status{Volume: 0.8},
		listeners: map[int]func(Status){},
		events:    make(chan Status, 64),
		done:      make(chan struct{}),
	}
	output.SetVolume(c.status.Volume)
	output.OnEnded(c.ended)
	go c.dispatch()
	go c.tick()
	return c
}

// Play заменяет очередь и начинает воспроизведение с трека index. Та же
// очередь — не замена, а переход к её треку.
func (c *Controller) Play(queue []domain.Track, index int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if index < 0 || index >= len(queue) {
		return
	}
	queue = slices.Clone(queue)
	if c.status.Shuffle && !sameQueue(c.status.Queue, queue) {
		c.order.start(queue, queue[index].ID) // другая очередь — новый раунд
	}
	c.startLocked(queue, index)
}

// PlayNext ставит треки сразу после текущего.
func (c *Controller) PlayNext(tracks []domain.Track) { c.insert(tracks, true) }

// AddToQueue добавляет треки в конец очереди.
func (c *Controller) AddToQueue(tracks []domain.Track) { c.insert(tracks, false) }

func (c *Controller) insert(tracks []domain.Track, afterCurrent bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.insertLocked(tracks, afterCurrent)
}

func (c *Controller) insertLocked(tracks []domain.Track, afterCurrent bool) {
	if len(tracks) == 0 {
		return
	}
	if len(c.status.Queue) == 0 {
		c.startLocked(slices.Clone(tracks), 0)
		return
	}
	s := &c.status
	at := len(s.Queue)
	if afterCurrent {
		at = s.Index + 1
	}
	s.Queue = slices.Insert(slices.Clone(s.Queue), at, tracks...)
	if s.Shuffle {
		c.ensureOrderLocked()
		ids := make([]string, len(tracks))
		for i := range tracks {
			ids[i] = tracks[i].ID
		}
		c.order.enqueue(ids, afterCurrent)
	}
	c.publishLocked()
	c.maybePlanLocked() // следующим мог стать другой трек
}

func (c *Controller) Toggle() {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch c.status.State {
	case Playing:
		c.output.Pause()
		c.status.State = Paused
		c.publishLocked()
	case Paused:
		c.output.Play()
		c.status.State = Playing
		c.publishLocked()
	case Loading:
		c.pauseWhenRead = !c.pauseWhenRead
	case Stopped:
		if len(c.status.Queue) > 0 {
			c.startLocked(c.status.Queue, c.status.Index)
		}
	}
}

// Next включает следующий трек — всегда, даже в конце очереди.
func (c *Controller) Next() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.status.Queue) > 0 {
		c.startLocked(c.status.Queue, c.afterLocked(true))
	}
}

// Prev перематывает текущий трек в начало; в его начале — включает предыдущий.
func (c *Controller) Prev() {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(c.status.Queue)
	if n == 0 {
		return
	}
	// В середине трека Prev — это перемотка в начало; для коротких треков
	// «середина» наступает раньше трёх секунд.
	if c.status.Position >= min(3*time.Second, c.status.Duration/2) {
		if !c.fileReadyLocked() {
			c.startLocked(c.status.Queue, c.status.Index) // перемотки нет, пока файл грузится: трек начинается заново
			return
		}
		c.output.Seek(0)
		c.status.Position = 0
		c.publishLocked()
		return
	}
	i := c.status.Index - 1
	if c.status.Shuffle {
		c.ensureOrderLocked()
		if id, ok := c.order.back(); ok {
			i = slices.IndexFunc(c.status.Queue, func(t domain.Track) bool { return t.ID == id })
		}
	}
	if i < 0 {
		i = n - 1
	}
	c.startLocked(c.status.Queue, i)
}

func (c *Controller) Seek(pos time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pos = min(max(pos, 0), c.status.Duration)
	// Пока файл грузится, устройство может ждать данные — его перемотка ждала бы
	// вместе с ним, а с ней и интерфейс.
	if !c.fileReadyLocked() {
		trace("seek %v: файл ещё не готов", pos)
		return
	}
	if err := c.output.Seek(pos); err != nil {
		trace("seek %v: %v", pos, err)
		return
	}
	c.status.Position = pos
	c.publishLocked()
}

func (c *Controller) SetVolume(v float64) {
	v = min(max(v, 0), 1)
	c.output.SetVolume(v)
	c.update(func(s *Status) { s.Volume = v })
}

// SetLoudness включает нормализацию громкости: потоки треков обёртываются
// множителем, скачанные файлы дозамеряются. Повторный вызов со сменой —
// просто замена измерителя.
func (c *Controller) SetLoudness(l Loudness) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loudness = l
}

// SetRadio ставит поставщика похожих треков: когда очередь проиграна, она
// продолжается тем, что он вернул (nil — очередь останавливается, как раньше).
// Провайдер зовётся под замком плеера: он обязан быть быстрым и не звать
// плеер — только отвечать из памяти.
func (c *Controller) SetRadio(provider func(seed domain.Track, queue []domain.Track) []domain.Track) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.radio = provider
}

func (c *Controller) SetRepeat(r Repeat) {
	c.update(func(s *Status) { s.Repeat = r })
	c.replan()
}

// SetShuffle включает или выключает перемешивание. Включённое начинает
// раунд с текущего трека: за ним — вся очередь по разу, в случайном порядке.
func (c *Controller) SetShuffle(on bool) {
	c.update(func(s *Status) {
		s.Shuffle = on
		c.order = order{}
		if on && len(s.Queue) > 0 {
			c.order.start(s.Queue, s.Queue[s.Index].ID)
		}
	})
	c.replan()
}

func (c *Controller) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

// Subscribe вызывает fn с текущим состоянием и затем при каждом изменении.
// События доставляются по порядку и не под замком контроллера.
func (c *Controller) Subscribe(fn func(Status)) (cancel func()) {
	c.mu.Lock()
	id := c.nextID
	c.nextID++
	c.listeners[id] = fn
	// Первый снимок — через общий канал, чтобы не обогнать следующие события.
	select {
	case c.events <- c.status:
	default:
	}
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.listeners, id)
	}
}

func (c *Controller) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.gen++
	c.cancelLoadLocked()
	c.dropNextLocked()
	close(c.done)
	c.mu.Unlock()
	c.output.Close()
}

// startLocked начинает воспроизведение трека index: мгновенно, если он был
// приготовлен заранее, иначе — с загрузкой; mu удерживается.
func (c *Controller) startLocked(queue []domain.Track, index int) {
	t := queue[index]
	c.cancelLoadLocked()
	s := &c.status
	s.Queue, s.Index = queue, index
	s.Track, s.Duration = &queue[index], queue[index].Duration
	s.Error = ""
	c.pauseWhenRead = false
	if s.Shuffle && !c.order.arrive(t.ID) {
		c.order.start(s.Queue, t.ID)
	}
	if p := c.takeNextLocked(t.ID); p != nil {
		c.output.SetSource(p.stream)
		c.output.Play()
		s.State, s.Progress, s.Position = Playing, 1, 0
		s.Duration = max(p.stream.Len(), 0)
		c.fileDone = nil
		c.publishLocked()
		c.planLocked()
		trace("мгновенно → %s: приготовлен заранее", t.DisplayTitle())
		return
	}
	s.State, s.Progress, s.Position = Loading, 0, 0
	gen := c.gen
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.fileDone = nil
	c.publishLocked()
	go c.load(ctx, gen, t, c.handoffLocked(t.ID))
}

// takeNextLocked забирает приготовленный трек, если готовили именно его и он
// уже готов звучать; mu удерживается.
func (c *Controller) takeNextLocked(id string) *prepared {
	p := c.next
	if p == nil || p.id != id || p.stream == nil {
		return nil
	}
	c.next = nil
	p.cancel()
	return p
}

// handoffLocked снимает приготовление с очереди и, если готовили именно этот
// трек, передаёт его файл загрузке; от чужого избавляется. Поток у переданного
// всегда ещё не открыт: готовый забирает takeNextLocked. mu удерживается.
func (c *Controller) handoffLocked(id string) *prepared {
	p := c.next
	c.next = nil
	if p == nil {
		return nil
	}
	p.cancel()
	if p.id != id {
		c.releaseLocked(p)
		return nil
	}
	trace("файл передан загрузке: %s", p.id)
	return p
}

// dropNextLocked отказывается от приготовленного трека; mu удерживается.
func (c *Controller) dropNextLocked() { c.handoffLocked("") }

// releaseLocked закрывает приготовление, которое больше не нужно. Поток
// сперва забирается у устройства и лишь потом закрывается: оставшийся у
// устройства закрытый поток сыграл бы тишину в конце текущего трека.
// mu удерживается.
func (c *Controller) releaseLocked(p *prepared) {
	if p.file != nil {
		p.file.Release()
		p.file = nil
	}
	if p.stream != nil {
		c.output.SetNext(nil)
		p.stream.Close()
		p.stream = nil
		trace("от приготовления отказались")
	}
}

// load доставляет файл трека — уже переданный приготовлением или новый — и
// открывает его: играем, не дожидаясь конца загрузки. Результат применяется,
// только если за это время не начали другой трек.
func (c *Controller) load(ctx context.Context, gen uint64, t domain.Track, p *prepared) {
	// Парсеры форматов читают недоверенные байты из Telegram; сбой разбора
	// даже в сторонней библиотеке не должен ронять всё приложение — трек
	// просто не звучит, интерфейс показывает «не удалось воспроизвести».
	defer func() {
		if r := recover(); r != nil {
			c.fail(gen, t, fmt.Errorf("повреждённый файл: %v", r))
		}
	}()
	var file File
	if p != nil {
		file = p.file
	}
	if file == nil {
		var err error
		if file, err = c.fetcher.Fetch(ctx, t, func(share float64) {
			c.apply(gen, func(s *Status) { s.Progress = share })
		}); err != nil {
			c.fail(gen, t, err)
			return
		}
	}
	r, err := file.Open()
	file.Release() // дальше файл держит читатель
	if err != nil {
		c.fail(gen, t, err)
		return
	}
	stream, err := c.open(r, t.Duration)
	if err != nil {
		c.fail(gen, t, err) // Open уже закрыл читатель
		return
	}
	if c.loudness != nil {
		stream = c.loudness.Wrap(stream, t.ID)
	}
	if !c.apply(gen, func(s *Status) {
		c.output.SetSource(stream)
		s.Duration = max(stream.Len(), 0)
		s.State = Playing
		if c.pauseWhenRead {
			s.State = Paused
		} else {
			c.output.Play()
		}
		c.fileDone = file.Done()
	}) {
		stream.Close()
		return
	}
	c.measure(gen, file, t)
	if c.loudness != nil && file.Err() == nil {
		go c.loudness.Measure(t.ID, file) // файл дочитан: меряем громкость в фоне
	}
	state := "файл ещё грузится"
	if c.isDone(file.Done()) {
		state = "файл готов"
	}
	trace("играет %s (%s)", t.DisplayTitle(), state)
}

// fail сообщает, что трек не звучит; устаревший запрос молчит.
func (c *Controller) fail(gen uint64, t domain.Track, err error) {
	trace("не удалось воспроизвести: %v", err)
	c.apply(gen, func(s *Status) {
		s.State, s.Error = Stopped, "Не удалось воспроизвести «"+t.DisplayTitle()+"»: "+err.Error()
	})
}

// measure запоминает, с какой скоростью качался трек, — от этого зависит, за
// сколько до конца начинать готовить следующий.
func (c *Controller) measure(gen uint64, file File, t domain.Track) {
	if t.Size <= 0 || c.isDone(file.Done()) {
		return // готовый файл о скорости ничего не скажет
	}
	start := time.Now()
	go func() {
		select {
		case <-file.Done():
		case <-c.done:
			return
		}
		if file.Err() != nil {
			return
		}
		elapsed := max(time.Since(start), 500*time.Millisecond) // почти готовый файл не выдавал бы скорость заоблачную
		c.mu.Lock()
		if gen == c.gen {
			c.speed = float64(t.Size) / elapsed.Seconds()
		}
		c.mu.Unlock()
	}()
}

func (c *Controller) isDone(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// prepare готовит следующий трек: грузит файл, открывает поток и отдаёт его
// устройству — тот сыграет его без паузы, когда текущий кончится. Неудача
// готова молча: когда подойдёт очередь, обычный путь повторит и сообщит.
func (c *Controller) prepare(ctx context.Context, p *prepared, t domain.Track) {
	// Файл просят без ctx: его отменяет только явный отказ от приготовления.
	file, err := c.fetcher.Fetch(context.Background(), t, nil)
	if err != nil {
		return
	}
	c.mu.Lock()
	if c.next != p { // от приготовления уже отказались
		c.mu.Unlock()
		file.Release()
		return
	}
	p.file = file
	c.mu.Unlock()
	select {
	case <-file.Done():
	case <-ctx.Done():
		return // файл у контроллера: он им распорядится
	}

	c.mu.Lock()
	if c.next != p {
		c.mu.Unlock()
		return // файл передали загрузке
	}
	failed := file.Err() != nil
	if failed {
		p.file = nil
	}
	c.mu.Unlock()
	file.Release() // дальше файл держит поток — или никто
	if failed {
		return
	}
	if c.loudness != nil {
		go c.loudness.Measure(p.id, file) // приготовленный трек дозамеряется
	}
	r, err := file.Open()
	if err != nil {
		return
	}
	stream, err := c.open(r, t.Duration)
	if err != nil {
		return // Open уже закрыл читатель
	}
	if c.loudness != nil {
		stream = c.loudness.Wrap(stream, t.ID)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.next != p {
		stream.Close()
		return
	}
	p.stream = stream
	c.output.SetNext(stream)
	trace("следующий готов: %s", t.DisplayTitle())
}

// maybePlanLocked берётся за следующий трек, когда до конца текущего
// осталось недолго; mu удерживается.
func (c *Controller) maybePlanLocked() {
	s := &c.status
	if c.next == nil && !(s.State == Playing && s.Duration-s.Position <= c.leadLocked()) {
		return
	}
	c.planLocked()
}

// leadLocked — за сколько до конца трека готовится следующий: не меньше
// preloadLead, а на медленной связи — с запасом на загрузку. mu удерживается.
func (c *Controller) leadLocked() time.Duration {
	lead := preloadLead
	if i := c.followingLocked(); i >= 0 && c.speed > 0 {
		take := 2 * time.Duration(float64(c.status.Queue[i].Size)/c.speed*float64(time.Second))
		lead = max(lead, take)
	}
	return min(lead, max(c.status.Duration, 0))
}

// planLocked готовит трек, который зазвучит следующим; mu удерживается.
func (c *Controller) planLocked() {
	i := c.followingLocked()
	if i < 0 {
		c.dropNextLocked()
		return
	}
	t := c.status.Queue[i]
	if c.next != nil && c.next.id == t.ID {
		return // уже готовится (или не вышло — тогда и не надо заново)
	}
	c.dropNextLocked()
	ctx, cancel := context.WithCancel(context.Background())
	c.next = &prepared{id: t.ID, index: i, cancel: cancel}
	go c.prepare(ctx, c.next, t)
	trace("готовим следующий: %s", t.DisplayTitle())
}

// replan сверяет приготовление с очередью: та могла измениться.
func (c *Controller) replan() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.maybePlanLocked()
}

// followingLocked — какой трек зазвучит после текущего, когда тот кончится;
// -1 — очередь закончилась. mu удерживается.
func (c *Controller) followingLocked() int { return c.afterLocked(false) }

// afterLocked — какой трек идёт за текущим: по порядку очереди или в порядке
// перемешивания. wrap продолжает и проигранную без повтора очередь (кнопка
// «далее»: сначала, при перемешивании — новый раунд); без wrap для неё -1.
// mu удерживается.
func (c *Controller) afterLocked(wrap bool) int {
	s := &c.status
	n := len(s.Queue)
	if n == 0 || !wrap && s.Repeat == RepeatOne {
		return -1
	}
	if !s.Shuffle {
		if s.Repeat == RepeatOne {
			return -1
		}
		// Подряд идущие записи того же файла (пересланные посты каналов)
		// звучат как один трек: «следующим» должен стать трек с другим
		// звуком, какими бы длинными ни были повторы в очереди.
		cur := s.Queue[s.Index].ID
		limit := n
		if s.Repeat != RepeatAll && !wrap {
			limit = n - 1 - s.Index // без повтора очередь кончается на хвосте
		}
		for k := 1; k <= limit; k++ {
			i := (s.Index + k) % n
			if s.Queue[i].ID != cur {
				return i
			}
		}
		if s.Repeat == RepeatAll || wrap {
			return s.Index // вся очередь — один и тот же файл: повторяется он
		}
		return -1
	}
	c.ensureOrderLocked()
	if c.order.done() {
		if s.Repeat != RepeatAll && !wrap {
			return -1 // раунд проигран: прозвучала вся очередь
		}
		c.order.extend(s.Queue)
	}
	if c.order.done() {
		return s.Index // в очереди одна песня — повторяется она
	}
	return c.indexOfIDLocked(c.order.next())
}

// ensureOrderLocked гарантирует, что порядок перемешивания ведёт текущий
// трек; иначе для него начинается новый раунд. mu удерживается.
func (c *Controller) ensureOrderLocked() {
	s := &c.status
	if cur := s.Queue[s.Index].ID; !c.order.at(cur) {
		c.order.start(s.Queue, cur)
	}
}

// indexOfIDLocked — место трека в очереди. Треки из очереди не пропадают, и
// не найденный означает устаревший порядок: для текущего начинается новый
// раунд. mu удерживается.
func (c *Controller) indexOfIDLocked(id string) int {
	s := &c.status
	find := func(id string) int {
		return slices.IndexFunc(s.Queue, func(t domain.Track) bool { return t.ID == id })
	}
	if i := find(id); i >= 0 {
		return i
	}
	c.order.start(s.Queue, s.Queue[s.Index].ID)
	if c.order.done() {
		return s.Index
	}
	if i := find(c.order.next()); i >= 0 {
		return i
	}
	return s.Index
}

// sameQueue — одна и та же очередь по трекам.
func sameQueue(a, b []domain.Track) bool {
	return slices.EqualFunc(a, b, func(x, y domain.Track) bool { return x.ID == y.ID })
}

// ended вызывается устройством, когда трек дослушан (e.Err — ошибка чтения).
func (c *Controller) ended(e End) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	// Устройство уже перешло к приготовленному треку — остаётся признать его текущим.
	if e.Chained {
		p := c.next
		if p == nil || p.stream == nil {
			return // поставленный трек за это время убрали: устройство спохватится само
		}
		c.next = nil
		p.cancel()
		i := c.indexOfLocked(p)
		if i < 0 {
			p.stream.Close() // трека больше нет в очереди: дальше устройство услышит ошибку
			return
		}
		c.adoptLocked(p, i, e.Err)
		return
	}
	s := &c.status
	if s.Repeat == RepeatOne {
		c.startLocked(s.Queue, s.Index)
		return
	}
	i := c.followingLocked()
	if i < 0 && c.radio != nil && len(s.Queue) > 0 {
		// Очередь проиграна: продолжаем её похожими треками.
		if fresh := c.radio(*s.Track, s.Queue); len(fresh) > 0 {
			c.insertLocked(fresh, false)
			i = c.followingLocked()
		}
	}
	if i < 0 { // очередь (при перемешивании — раунд) проиграна
		if len(s.Queue) == 0 {
			return
		}
		c.cancelLoadLocked()
		c.dropNextLocked()
		c.output.SetSource(nil)
		s.State, s.Position = Stopped, 0
		if e.Err != nil {
			s.Error = "Трек пропущен: " + e.Err.Error()
		}
		c.publishLocked()
		return
	}
	c.startLocked(s.Queue, i)
}

// indexOfLocked — место приготовленного трека в очереди: его могли сдвинуть
// вставленные треки; -1 — трека в очереди нет. mu удерживается.
func (c *Controller) indexOfLocked(p *prepared) int {
	q := c.status.Queue
	if p.index < len(q) && q[p.index].ID == p.id {
		return p.index
	}
	return slices.IndexFunc(q, func(t domain.Track) bool { return t.ID == p.id })
}

// adoptLocked признаёт приготовленный трек текущим — устройство его уже
// играет; mu удерживается.
func (c *Controller) adoptLocked(p *prepared, index int, err error) {
	s := &c.status
	s.Index, s.Track = index, &s.Queue[index]
	if s.Shuffle && !c.order.arrive(p.id) {
		c.order.start(s.Queue, p.id)
	}
	s.Duration, s.Position, s.Progress = max(p.stream.Len(), 0), 0, 1
	s.State = Playing
	if !c.output.Playing() {
		s.State = Paused
	}
	s.Error = ""
	if err != nil {
		s.Error = "Трек пропущен: " + err.Error()
	}
	c.fileDone = nil
	c.publishLocked()
	c.planLocked()
	trace("без паузы → %s", s.Track.DisplayTitle())
}

// fileReadyLocked — файл текущего трека готов целиком: устройство не ждёт
// данных, и перемотка не заставит интерфейс ждать вместе с ним. mu удерживается.
func (c *Controller) fileReadyLocked() bool {
	return c.fileDone == nil || c.isDone(c.fileDone)
}

func (c *Controller) cancelLoadLocked() {
	if c.cancel != nil {
		c.cancel()
	}
	c.gen++
}

// apply выполняет fn над статусом, если запрос gen ещё актуален.
func (c *Controller) apply(gen uint64, fn func(s *Status)) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || gen != c.gen {
		return false
	}
	fn(&c.status)
	c.publishLocked()
	return true
}

func (c *Controller) update(fn func(s *Status)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fn(&c.status)
	c.publishLocked()
}

// publishLocked отправляет снимок состояния диспетчеру; mu удерживается.
func (c *Controller) publishLocked() {
	status := c.status
	select {
	case c.events <- status:
	default: // диспетчер отстал — он и так возьмёт актуальное состояние из Status()
	}
}

// dispatch развозит события подписчикам строго по порядку.
func (c *Controller) dispatch() {
	for status := range c.events {
		c.mu.Lock()
		listeners := make([]func(Status), 0, len(c.listeners))
		for _, fn := range c.listeners {
			listeners = append(listeners, fn)
		}
		c.mu.Unlock()
		for _, fn := range listeners {
			fn(status)
		}
	}
}

// tick обновляет позицию воспроизведения, пока идёт звук, и вовремя
// начинает готовить следующий трек.
func (c *Controller) tick() {
	t := time.NewTicker(tickInterval)
	defer t.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-t.C:
			c.mu.Lock()
			if c.status.State == Playing {
				if pos := c.output.Position(); pos != c.status.Position {
					c.status.Position = pos
					c.publishLocked()
				}
				c.maybePlanLocked()
			}
			c.mu.Unlock()
		}
	}
}
