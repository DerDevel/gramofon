package player

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gramofon/internal/audio"
	"gramofon/internal/domain"
)

const fixture = "../audio/testdata/tone-44k.wav"

// fakeOutput запоминает команды, умеет «досвушать» трек одним вызовом и,
// как настоящее устройство, переходит к поставленному следующему без паузы.
type fakeOutput struct {
	mu      sync.Mutex
	src     audio.Stream
	next    audio.Stream
	ended   func(End)
	playing bool
	pos     time.Duration
	sources int
}

func (f *fakeOutput) OnEnded(fn func(End)) { f.ended = fn }
func (f *fakeOutput) SetSource(s audio.Stream) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// Как настоящее устройство: поставленный трек снимается — кроме того,
	// который сам становится текущим.
	if f.next != nil && f.next != s {
		f.next.Close()
	}
	f.next = nil
	f.src, f.pos, f.sources = s, 0, f.sources+1
	if s == nil {
		f.playing = false // как настоящее устройство: без трека оно молчит
	}
}
func (f *fakeOutput) SetNext(s audio.Stream) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next = s
}
func (f *fakeOutput) Play()         { f.mu.Lock(); f.playing = true; f.mu.Unlock() }
func (f *fakeOutput) Pause()        { f.mu.Lock(); f.playing = false; f.mu.Unlock() }
func (f *fakeOutput) Playing() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.playing }
func (f *fakeOutput) Position() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pos
}
func (f *fakeOutput) Seek(p time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.src == nil {
		return errNoTrack
	}
	f.pos = p
	return nil
}
func (f *fakeOutput) SetVolume(float64) {}
func (f *fakeOutput) Close() error      { return nil }

// queued — устройство уже получило следующий трек.
func (f *fakeOutput) queued() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.next != nil
}

// alive — играющий поток читается: устройство не застряло на закрытом.
func (f *fakeOutput) alive() error {
	f.mu.Lock()
	src := f.src
	f.mu.Unlock()
	if src == nil {
		return errors.New("устройство молчит: текущего трека нет")
	}
	_, err := src.Read(make([]byte, 4096))
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// finish имитирует конец трека: устройство дочитало поток, переходит к
// поставленному и сообщило об этом; закрывать на этом пути нечего.
func (f *fakeOutput) finish(err error) {
	f.mu.Lock()
	src := f.src
	chained := f.next != nil // решается в момент конца трека — как у настоящего устройства
	if chained {
		f.src, f.next, f.pos, f.sources = f.next, nil, 0, f.sources+1
	} else {
		f.src, f.playing = nil, false
	}
	f.mu.Unlock()
	if src != nil {
		io.Copy(io.Discard, src) //nolint:errcheck
	}
	if chained {
		if probe := f.alive(); probe != nil {
			err = probe // устройство перешло к потоку, который не читается
		}
	}
	f.ended(End{Err: err, Chained: chained})
}

// request — один запрос файла: id трека и приготовление ли это.
type request struct {
	id       string
	prefetch bool
}

// fakeFetcher отдаёт fixture; умеет задерживаться, не заканчивать загрузку и
// ошибаться по id трека; запоминает, что просили и от чего отказались.
// failOnce ошибает только первую загрузку трека: сеть моргнула и вернулась.
type fakeFetcher struct {
	mu       sync.Mutex
	fetches  []request
	released []string
	delay    map[string]time.Duration
	hold     map[string]bool
	fail     map[string]error
	failOnce map[string]error
	onceDone map[string]bool
}

// failFirst — ошибка первой загрузки id или nil, если её не было.
func (f *fakeFetcher) failFirst(id string) (error, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failOnce[id] != nil && !f.onceDone[id] {
		if f.onceDone == nil {
			f.onceDone = map[string]bool{}
		}
		f.onceDone[id] = true
		return f.failOnce[id], true
	}
	return nil, false
}

func (f *fakeFetcher) Fetch(_ context.Context, t domain.Track, progress func(float64)) (File, error) {
	f.mu.Lock()
	f.fetches = append(f.fetches, request{t.ID, progress == nil})
	f.mu.Unlock()
	file := &fakeFile{path: fixture, done: make(chan struct{}), fetcher: f, id: t.ID}
	if !f.hold[t.ID] {
		go func() {
			time.Sleep(f.delay[t.ID])
			if err, hit := f.failFirst(t.ID); hit {
				file.failWith(err)
				return
			}
			file.failWith(f.fail[t.ID])
		}()
	}
	return file, nil
}

func (f *fakeFetcher) asked() []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.fetches)
}

func (f *fakeFetcher) count(id string) int {
	n := 0
	for _, r := range f.asked() {
		if r.id == id {
			n++
		}
	}
	return n
}

func (f *fakeFetcher) wasReleased(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.released, id)
}

func (f *fakeFetcher) noteReleased(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.released = append(f.released, id)
}

// await ждёт, пока трек попросят, и говорит, приготовлением ли.
func (f *fakeFetcher) await(t *testing.T, id string) request {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if i := slices.IndexFunc(f.asked(), func(r request) bool { return r.id == id }); i >= 0 {
			return f.asked()[i]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("трек %s так и не попросили: %+v", id, f.asked())
	return request{}
}

// awaitPrefetch ждёт первый запрос на приготовление и говорит, какой трек готовят.
func (f *fakeFetcher) awaitPrefetch(t *testing.T) request {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if i := slices.IndexFunc(f.asked(), func(r request) bool { return r.prefetch }); i >= 0 {
			return f.asked()[i]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("ничего не начали готовить заранее: %+v", f.asked())
	return request{}
}

func (f *fakeFetcher) awaitReleased(t *testing.T, id string) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if f.wasReleased(id) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Errorf("от файла %s так и не отказались", id)
}

// fakeFile — файл трека: fixture; load идёт delay, а с hold не кончается.
type fakeFile struct {
	path     string
	done     chan struct{}
	fetcher  *fakeFetcher
	id       string
	mu       sync.Mutex
	err      error
	released bool
}

func (f *fakeFile) failWith(err error) {
	f.mu.Lock()
	f.err = err
	f.mu.Unlock()
	close(f.done)
}

// Open: файл, которому суждено не удаться, открывается уже с ошибкой — как
// в настоящем кэше, где сорвавшаяся загрузка заканчивает чтение.
func (f *fakeFile) Open() (audio.Reader, error) {
	if _, doomed := f.fetcher.fail[f.id]; doomed {
		<-f.done
		if err := f.Err(); err != nil {
			return nil, err
		}
	}
	r, err := audio.OpenFile(f.path)
	if err != nil {
		return nil, err
	}
	return &fakeReader{Reader: r, file: f}, nil
}

func (f *fakeFile) Done() <-chan struct{} { return f.done }

func (f *fakeFile) Err() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}

func (f *fakeFile) Release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.released {
		f.released = true
		f.fetcher.noteReleased(f.id)
	}
}

// fakeReader — читатель fixture, который догружается, пока файл не готов.
type fakeReader struct {
	audio.Reader
	file *fakeFile
}

func (r *fakeReader) Done() <-chan struct{} { return r.file.done }
func (r *fakeReader) Err() error            { return r.file.Err() }

// longStream — поток, который дольше своих данных: так в тестах есть где
// отмерять пять секунд до конца трека.
type longStream struct {
	audio.Stream
	length time.Duration
}

func (s longStream) Len() time.Duration { return s.length }

func tracks(n int) []domain.Track {
	q := make([]domain.Track, n)
	for i := range q {
		q[i] = domain.Track{ID: "d" + string(rune('1'+i)), DocID: int64(i + 1), Title: "Трек " + string(rune('1'+i)), Duration: 2 * time.Second}
	}
	return q
}

// waitState ждёт состояние контроллера: загрузка идёт в отдельной горутине.
func waitState(t *testing.T, c *Controller, want State) Status {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if s := c.Status(); s.State == want {
			return s
		}
		time.Sleep(5 * time.Millisecond)
	}
	s := c.Status()
	t.Fatalf("состояние %v, ожидалось %v (ошибка: %s)", s.State, want, s.Error)
	return s
}

func newPlayer(t *testing.T, fetch Fetcher) (*Controller, *fakeOutput) {
	t.Helper()
	return newPlayerLong(t, fetch, 0)
}

// newPlayerLong создаёт плеер, треки которого длятся length.
func newPlayerLong(t *testing.T, fetch Fetcher, length time.Duration) (*Controller, *fakeOutput) {
	t.Helper()
	out := &fakeOutput{}
	open := audio.Opener(audio.Open)
	if length > 0 {
		open = func(r audio.Reader, hint time.Duration) (audio.Stream, error) {
			s, err := audio.Open(r, hint)
			if err != nil {
				return nil, err
			}
			return longStream{s, length}, nil
		}
	}
	c := New(fetch, open, out)
	t.Cleanup(c.Close)
	return c, out
}

// waitQueued ждёт, пока устройство получит приготовленный трек.
func waitQueued(t *testing.T, out *fakeOutput) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if out.queued() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("устройство так и не получило следующий трек")
}

func TestPlayAndAdvance(t *testing.T) {
	c, out := newPlayer(t, &fakeFetcher{})
	c.Play(tracks(3), 1)
	s := waitState(t, c, Playing)
	if s.Track == nil || s.Track.ID != "d2" || s.Index != 1 {
		t.Fatalf("играет %+v (индекс %d), ожидался d2", s.Track, s.Index)
	}
	if s.Duration != 2*time.Second {
		t.Errorf("Duration %v: должна браться из файла", s.Duration)
	}
	if !out.Playing() {
		t.Error("устройство должно играть")
	}

	out.finish(nil)
	if s := waitState(t, c, Playing); s.Index != 2 {
		t.Errorf("после конца трека индекс %d, ожидался 2", s.Index)
	}
	out.finish(nil) // последний трек, без повтора
	s = waitState(t, c, Stopped)
	if s.Index != 2 || s.Position != 0 {
		t.Errorf("в конце очереди индекс %d, позиция %v", s.Index, s.Position)
	}
	if out.Playing() {
		t.Error("в конце очереди устройство должно остановиться")
	}
	c.Toggle() // play снова — с того же трека
	if s := waitState(t, c, Playing); s.Index != 2 {
		t.Errorf("после запуска индекс %d, ожидался 2", s.Index)
	}
}

// TestPreloadAheadOfTime: следующий трек начинают готовить за пять секунд
// до конца — не раньше и не позже, — и тогда смена трека идёт без загрузки.
func TestPreloadAheadOfTime(t *testing.T) {
	fetch := &fakeFetcher{}
	c, out := newPlayerLong(t, fetch, time.Minute)
	var mu sync.Mutex
	var states []State
	cancel := c.Subscribe(func(s Status) {
		mu.Lock()
		defer mu.Unlock()
		states = append(states, s.State)
	})
	defer cancel()

	c.Play(tracks(4), 0)
	waitState(t, c, Playing)
	time.Sleep(450 * time.Millisecond) // больше двух тактов
	if got := fetch.asked(); len(got) != 1 {
		t.Fatalf("далеко от конца следующий трек не должны трогать, а попросили %+v", got)
	}

	c.Seek(time.Minute - 6*time.Second)
	time.Sleep(450 * time.Millisecond)
	if got := fetch.asked(); len(got) != 1 {
		t.Fatalf("за 6 секунд до конца рано готовить следующий, а попросили %+v", got)
	}

	c.Seek(time.Minute - 4*time.Second)
	if r := fetch.await(t, "d2"); !r.prefetch {
		t.Error("следующий трек должны готовить заранее, а не для воспроизведения")
	}
	waitQueued(t, out)

	out.finish(nil)
	s := c.Status() // устройство переходит к приготовленному треку сразу
	if s.State != Playing || s.Index != 1 || s.Track == nil || s.Track.ID != "d2" {
		t.Fatalf("после конца трека %+v, ожидался сразу играющий d2", s)
	}
	if n := fetch.count("d2"); n != 1 {
		t.Errorf("приготовленный трек запросили %d раз: заново качать его не нужно", n)
	}
	mu.Lock()
	loading := 0
	for _, st := range states {
		if st == Loading {
			loading++
		}
	}
	mu.Unlock()
	if loading != 1 {
		t.Errorf("состояния %v: загрузка должна быть только у первого трека", states)
	}
}

// TestNextTakesPrepared: следующий по кнопке — тот, что приготовлен, и без загрузки.
func TestNextTakesPrepared(t *testing.T) {
	fetch := &fakeFetcher{}
	c, out := newPlayer(t, fetch) // трек короткий: следующий готовится сразу
	c.Play(tracks(3), 0)
	waitState(t, c, Playing)
	fetch.await(t, "d2")
	waitQueued(t, out)

	c.Next()
	if s := c.Status(); s.State != Playing || s.Index != 1 {
		t.Errorf("после Next %+v: приготовленный трек должен зазвучать сразу", s)
	}
	if err := out.alive(); err != nil {
		t.Fatalf("приготовленный трек, выбранный вручную, не читается устройством: %v", err)
	}
	if n := fetch.count("d2"); n != 1 {
		t.Errorf("приготовленный трек запросили %d раз", n)
	}
	fetch.await(t, "d3") // за ним готовится уже следующий
	waitQueued(t, out)
	out.finish(nil)
	if s := waitState(t, c, Playing); s.Index != 2 || s.Error != "" {
		t.Errorf("за выбранным вручную треком очередь должна идти дальше без ошибок: %+v", s)
	}
}

// TestDroppedPreparedLeavesDevice: от приготовленного трека отказались —
// устройство больше не должно считать его следующим, иначе в конце текущего
// оно наткнулось бы на закрытый поток и замолчало.
func TestDroppedPreparedLeavesDevice(t *testing.T) {
	fetch := &fakeFetcher{}
	c, out := newPlayer(t, fetch)
	c.Play(tracks(3), 0)
	waitState(t, c, Playing)
	fetch.await(t, "d2")
	waitQueued(t, out)

	c.SetRepeat(RepeatOne) // следующего не будет: приготовления снимаются
	for deadline := time.Now().Add(3 * time.Second); out.queued(); {
		if time.Now().After(deadline) {
			t.Fatal("устройство всё ещё считает отменённый трек следующим")
		}
		time.Sleep(5 * time.Millisecond)
	}
	out.finish(nil)
	if s := waitState(t, c, Playing); s.Index != 0 || s.Error != "" {
		t.Fatalf("RepeatOne: %+v", s)
	}
	if n := fetch.count("d1"); n != 2 {
		t.Errorf("трек должны были запустить заново, а запросили его %d раз", n)
	}
}

// TestHandoffKeepsDownload: трек выбрали, пока его ещё готовят, — загрузка
// продолжается, а не начинается заново.
func TestHandoffKeepsDownload(t *testing.T) {
	fetch := &fakeFetcher{delay: map[string]time.Duration{"d2": 600 * time.Millisecond}}
	c, _ := newPlayer(t, fetch)
	c.Play(tracks(3), 0)
	waitState(t, c, Playing)
	fetch.await(t, "d2")
	time.Sleep(150 * time.Millisecond) // приготовление уже держит файл, но тот ещё грузится
	c.Next()
	if s := waitState(t, c, Playing); s.Track.ID != "d2" {
		t.Errorf("играет %s, ожидался d2", s.Track.ID)
	}
	if n := fetch.count("d2"); n != 1 {
		t.Errorf("трек запросили %d раз: приготовление и воспроизведение должны делить одну загрузку", n)
	}
}

// TestPreloadFollowsQueue: очередь изменили — готовится уже другой трек,
// а от прежнего отказались.
func TestPreloadFollowsQueue(t *testing.T) {
	fetch := &fakeFetcher{}
	c, out := newPlayer(t, fetch)
	q := tracks(4)
	c.Play(q, 0)
	waitState(t, c, Playing)
	fetch.await(t, "d2")

	c.PlayNext([]domain.Track{q[3]})
	fetch.await(t, "d4")
	fetch.awaitReleased(t, "d2")
	waitQueued(t, out)
	out.finish(nil)
	if s := c.Status(); s.State != Playing || s.Index != 1 || s.Track.ID != "d4" {
		t.Errorf("после конца трека %+v, ожидался сразу играющий d4 на месте 1", s)
	}
}

func TestPreloadReleasedOnNewQueue(t *testing.T) {
	fetch := &fakeFetcher{}
	c, _ := newPlayer(t, fetch)
	c.Play(tracks(3), 0)
	waitState(t, c, Playing)
	fetch.await(t, "d2")

	c.Play(tracks(3), 2) // пользователь выбрал другой трек
	waitState(t, c, Playing)
	fetch.awaitReleased(t, "d2")
	if s := c.Status(); s.Track.ID != "d3" {
		t.Errorf("играет %s, ожидался d3", s.Track.ID)
	}
}

func TestPreloadShuffle(t *testing.T) {
	fetch := &fakeFetcher{}
	c, out := newPlayer(t, fetch)
	c.SetShuffle(true)
	c.Play(tracks(6), 0)
	waitState(t, c, Playing)
	id := fetch.awaitPrefetch(t).id // какой трек готовят заранее
	if id == "d1" {
		t.Fatal("при перемешивании приготовили текущий трек")
	}
	waitQueued(t, out)

	out.finish(nil)
	if s := c.Status(); s.State != Playing || s.Track.ID != id {
		t.Errorf("зазвучал %s, а приготовили %s", s.Track.ID, id)
	}
}

func TestRepeatModes(t *testing.T) {
	c, out := newPlayer(t, &fakeFetcher{})
	c.Play(tracks(2), 1)
	waitState(t, c, Playing)

	c.SetRepeat(RepeatOne)
	out.finish(nil)
	if s := waitState(t, c, Playing); s.Index != 1 {
		t.Errorf("RepeatOne: индекс %d, ожидался 1", s.Index)
	}

	c.SetRepeat(RepeatAll)
	waitQueued(t, out)
	out.finish(nil)
	if s := waitState(t, c, Playing); s.Index != 0 {
		t.Errorf("RepeatAll: индекс %d, ожидался 0", s.Index)
	}
}

func TestShuffle(t *testing.T) {
	c, out := newPlayer(t, &fakeFetcher{})
	c.SetShuffle(true)
	c.Play(tracks(3), 0)
	waitState(t, c, Playing)
	out.finish(nil)
	if s := waitState(t, c, Playing); s.Index == 0 {
		t.Error("при перемешивании следующий трек должен быть другим")
	}
	out.finish(nil)
	waitState(t, c, Playing)
	out.finish(nil) // три трека прозвучали — очередь закончилась
	waitState(t, c, Stopped)
}

func TestToggleSeekVolume(t *testing.T) {
	c, out := newPlayer(t, &fakeFetcher{})
	c.Play(tracks(1), 0)
	waitState(t, c, Playing)

	c.Toggle()
	if s := waitState(t, c, Paused); out.Playing() {
		t.Errorf("после паузы устройство не должно играть: %+v", s)
	}
	c.Toggle()
	waitState(t, c, Playing)

	c.Seek(1500 * time.Millisecond)
	if s := c.Status(); s.Position != 1500*time.Millisecond {
		t.Errorf("позиция %v после перемотки на 1,5 с", s.Position)
	}
	c.Seek(99 * time.Second)
	if s := c.Status(); s.Position != 2*time.Second {
		t.Errorf("позиция %v: перемотка за конец должна упереться в длительность", s.Position)
	}

	c.SetVolume(1.5)
	if v := c.Status().Volume; v != 1 {
		t.Errorf("громкость %v, ожидалась 1", v)
	}
}

// TestSeekWhileLoading: файл ещё грузится — перемотка не действует, но и не
// ждёт: чтение устройства может стоять на границе готового.
func TestSeekWhileLoading(t *testing.T) {
	fetch := &fakeFetcher{hold: map[string]bool{"d1": true}}
	c, _ := newPlayer(t, fetch)
	c.Play(tracks(2), 0)
	waitState(t, c, Playing) // играет, хотя файл не готов

	done := make(chan struct{})
	go func() {
		c.Seek(time.Second)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("перемотка, пока файл грузится, заблокировала интерфейс")
	}
	if s := c.Status(); s.Position != 0 || s.State != Playing {
		t.Errorf("перемотка при незагруженном файле ничего не должна менять: %+v", s)
	}
}

func TestNextPrev(t *testing.T) {
	c, _ := newPlayer(t, &fakeFetcher{})
	c.Play(tracks(3), 0)
	waitState(t, c, Playing)

	c.Next()
	if s := waitState(t, c, Playing); s.Index != 1 {
		t.Errorf("Next: индекс %d", s.Index)
	}
	c.Next()
	c.Next()
	if s := waitState(t, c, Playing); s.Index != 0 {
		t.Errorf("Next в конце очереди должен переходить к первому, индекс %d", s.Index)
	}

	c.Seek(2 * time.Second)
	c.Prev()
	if s := c.Status(); s.Index != 0 || s.Position != 0 {
		t.Errorf("Prev в середине трека должен перематывать в начало: индекс %d, позиция %v", s.Index, s.Position)
	}
	c.Prev()
	if s := waitState(t, c, Playing); s.Index != 2 {
		t.Errorf("Prev в начале трека включает предыдущий: индекс %d", s.Index)
	}
}

func TestQueueEditing(t *testing.T) {
	c, _ := newPlayer(t, &fakeFetcher{})
	q := tracks(3)
	c.Play(q, 1)
	waitState(t, c, Playing)

	c.PlayNext(tracks(2)[:1]) // d1 сразу после текущего
	if s := c.Status(); s.Index != 1 || s.Queue[2].ID != "d1" || len(s.Queue) != 4 {
		t.Errorf("очередь после PlayNext: индекс %d, %+v", s.Index, ids(s.Queue))
	}
	c.AddToQueue(tracks(2)[1:2])
	if s := c.Status(); s.Queue[len(s.Queue)-1].ID != "d2" {
		t.Errorf("AddToQueue должен добавлять в конец: %+v", ids(s.Queue))
	}
	if q[2].ID != "d3" || len(q) != 3 {
		t.Error("исходный срез очереди не должен изменяться")
	}
}

func ids(q []domain.Track) []string {
	out := make([]string, len(q))
	for i, t := range q {
		out[i] = t.ID
	}
	return out
}

func TestFetchError(t *testing.T) {
	c, _ := newPlayer(t, &fakeFetcher{fail: map[string]error{"d1": errors.New("файл удалён")}})
	c.Play(tracks(2), 0)
	s := waitState(t, c, Stopped)
	if !strings.Contains(s.Error, "Не удалось воспроизвести") || !strings.Contains(s.Error, "файл удалён") {
		t.Errorf("текст ошибки %q", s.Error)
	}
	c.Next() // ошибочный трек не блокирует очередь
	if s := waitState(t, c, Playing); s.Index != 1 || s.Error != "" {
		t.Errorf("после ошибки: индекс %d, ошибка %q", s.Index, s.Error)
	}
}

// TestTrackEndAfterPrepareFailure: сеть моргнула при приготовлении
// следующего — в конце трека его начинают загружать заново и играет он, а не
// текущий; повторных загрузок — по одной на попытку.
func TestTrackEndAfterPrepareFailure(t *testing.T) {
	fetch := &fakeFetcher{
		failOnce: map[string]error{"d2": errors.New("сеть недоступна")},
		delay:    map[string]time.Duration{"d2": 60 * time.Millisecond},
	}
	c, out := newPlayer(t, fetch)
	c.Play(tracks(2), 0)
	waitState(t, c, Playing)
	fetch.await(t, "d2") // приготовление началось и сорвалось
	time.Sleep(300 * time.Millisecond)
	if out.queued() {
		t.Fatal("несостоявшееся приготовление не должно попадать на устройство")
	}
	if n := fetch.count("d2"); n != 1 {
		t.Fatalf("сорвавшееся приготовление запросили %d раз, хочу 1", n)
	}

	out.finish(nil) // конец трека: поставленного следующего не было
	s := waitState(t, c, Playing)
	if s.Track == nil || s.Track.ID != "d2" || s.Index != 1 {
		t.Fatalf("в конце трека играет %+v (индекс %d), ожидался следующий d2", s.Track, s.Index)
	}
	if n := fetch.count("d2"); n != 2 {
		t.Errorf("после конца трека d2 должны загрузить ещё раз: запросов %d", n)
	}
	if !out.Playing() {
		t.Error("следующий трек должен играть")
	}
}

// TestTrackEndWhenNetworkDown: сеть не вернулась — следующий трек не звучит,
// плеер останавливается с ошибкой, и текущий трек сам по себе не повторяется;
// повторный запуск (Play) пробует опять следующий.
func TestTrackEndWhenNetworkDown(t *testing.T) {
	fetch := &fakeFetcher{fail: map[string]error{"d2": errors.New("сеть недоступна")}}
	c, out := newPlayer(t, fetch)
	c.Play(tracks(2), 0)
	waitState(t, c, Playing)
	fetch.await(t, "d2")
	time.Sleep(300 * time.Millisecond)

	out.finish(nil)
	s := waitState(t, c, Stopped)
	if !strings.Contains(s.Error, "сеть недоступна") {
		t.Errorf("ошибка %q, хочу про сеть", s.Error)
	}
	// Текущим назван не прозвучавший трек: интерфейс показывает, что именно
	// не удалось воспроизвести.
	if s.Track == nil || s.Track.ID != "d2" {
		t.Errorf("текущим остался %+v, хочу d2 (имя несостоявшегося)", s.Track)
	}
	c.Toggle() // Play после остановки: пробует следующий
	if s := waitState(t, c, Stopped); s.Track == nil || s.Track.ID != "d2" {
		t.Fatalf("после Play играет/грузится %+v, хочу d2", s.Track)
	}
}

// TestSkipConsecutiveDuplicates: пересланные посты канала попадают в очередь
// одним и тем же файлом подряд — автопереход перескакивает их, и «следующим»
// звучит трек с другим звуком.
func TestSkipConsecutiveDuplicates(t *testing.T) {
	q := tracks(3)                                  // d1, d2, d3
	queue := []domain.Track{q[0], q[0], q[1], q[0]} // d1, d1, d2, d1
	c, out := newPlayer(t, &fakeFetcher{})
	c.Play(queue, 0)
	waitState(t, c, Playing)

	// К концу d1 приготовлена d2: дубликат-сосед перескочен. Приготовление
	// подхватывает тикер — ждём его.
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		if out.queued() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !out.queued() {
		t.Fatal("приготовлен должен быть не дубликат, а следующий трек")
	}
	out.finish(nil)
	if s := waitState(t, c, Playing); s.Track == nil || s.Track.ID != "d2" {
		t.Fatalf("после d1 играет %+v, хочу d2", s.Track)
	}
	// d2 кончился: следующая запись d1 — другой файл, звучит как обычный трек.
	out.finish(nil)
	if s := waitState(t, c, Playing); s.Track == nil || s.Track.ID != "d1" {
		t.Fatalf("после d2 играет %+v, хочу d1", s.Track)
	}
	// Это последняя запись: без повтора очередь кончается, дублей впереди нет.
	out.finish(nil)
	if s := waitState(t, c, Stopped); s.Track == nil || s.Track.ID != "d1" {
		t.Fatalf("в конце очереди играет %+v, хочу d1", s.Track)
	}
}

// TestSkipDuplicatesWrapsOnRepeatAll: с повтором всей очереди автопереход
// через хвост из дублей текущего находит первую запись с другим звуком.
func TestSkipDuplicatesWrapsOnRepeatAll(t *testing.T) {
	q := tracks(3)
	queue := []domain.Track{q[0], q[1], q[0], q[0]} // d1, d2, d1, d1
	c, out := newPlayer(t, &fakeFetcher{})
	c.Play(queue, 1) // играет d2
	waitState(t, c, Playing)
	c.SetRepeat(RepeatAll)
	c.Next() // следующая запись d1 — другой файл, звучит
	if s := waitState(t, c, Playing); s.Track == nil || s.Track.ID != "d1" {
		t.Fatalf("после d2 играет %+v, хочу d1", s.Track)
	}
	// d1 кончился: дальше две записи d1 (тот же файл) и только за ними d2 —
	// автопереход перематывает дубли через край очереди.
	out.finish(nil)
	if s := waitState(t, c, Playing); s.Track == nil || s.Track.ID != "d2" {
		t.Fatalf("после дублей играет %+v, хочу d2", s.Track)
	}
}

// TestPreloadFailureIsQuietAndNotRetried: приготовление, которое не удалось,
// не повторяют до бесконечности, а на очереди ошибка звучит как обычно.
func TestPreloadFailureIsQuietAndNotRetried(t *testing.T) {
	fetch := &fakeFetcher{fail: map[string]error{"d2": errors.New("файл удалён")}, delay: map[string]time.Duration{"d2": 100 * time.Millisecond}}
	c, out := newPlayer(t, fetch)
	c.Play(tracks(3), 0)
	waitState(t, c, Playing)
	fetch.await(t, "d2")
	time.Sleep(700 * time.Millisecond) // приготовление успело не удаться
	if n := fetch.count("d2"); n != 1 {
		t.Errorf("неудачное приготовление не должны повторять, а запросили %d раз", n)
	}
	if s := c.Status(); s.Error != "" {
		t.Errorf("неудача приготовления не должна показываться, пока трек не на очереди: %q", s.Error)
	}
	if out.queued() {
		t.Error("неудавшееся приготовление не должно попадать на устройство")
	}

	out.finish(nil)
	s := waitState(t, c, Stopped)
	if !strings.Contains(s.Error, "файл удалён") {
		t.Errorf("на очереди ошибка должна звучать как обычно: %q", s.Error)
	}
	if n := fetch.count("d2"); n != 2 {
		t.Errorf("на очереди трек должны попробовать ещё раз: запросов %d", n)
	}
}

func TestSupersededLoad(t *testing.T) {
	c, out := newPlayer(t, &fakeFetcher{delay: map[string]time.Duration{"d1": 300 * time.Millisecond}})
	q := tracks(2)
	c.Play(q, 0)
	c.Play(q, 1) // сразу передумали
	s := waitState(t, c, Playing)
	if s.Track.ID != "d2" {
		t.Fatalf("играет %s, ожидался d2", s.Track.ID)
	}
	time.Sleep(450 * time.Millisecond) // поздний результат d1 должен быть отброшен
	s = c.Status()
	if s.Track.ID != "d2" || s.State != Playing {
		t.Errorf("устаревшая загрузка перебила трек: %+v", s)
	}
	if n := out.sources; n != 1 {
		t.Errorf("устройство получило %d источников, ожидался 1", n)
	}
}

func TestPauseWhileLoading(t *testing.T) {
	c, out := newPlayer(t, &fakeFetcher{delay: map[string]time.Duration{"d1": 200 * time.Millisecond}})
	c.Play(tracks(1), 0)
	c.Toggle() // пауза во время загрузки
	if s := waitState(t, c, Paused); out.Playing() {
		t.Errorf("пауза во время загрузки должна остановить устройство: %+v", s)
	}
	c.Toggle()
	waitState(t, c, Playing)
}

func TestSubscribe(t *testing.T) {
	c, _ := newPlayer(t, &fakeFetcher{})
	var mu sync.Mutex
	var got []State
	cancel := c.Subscribe(func(s Status) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, s.State)
	})
	defer cancel()

	c.Play(tracks(1), 0)
	waitState(t, c, Playing)
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(got) < 3 || got[0] != Stopped || got[len(got)-1] != Playing || !slices.Contains(got, Loading) {
		t.Errorf("события %v: ожидался порядок Stopped → Loading → Playing", got)
	}
}

func TestInsertStartsPlayback(t *testing.T) {
	c, _ := newPlayer(t, &fakeFetcher{})
	c.AddToQueue(tracks(2)) // очередь была пуста — первый трек сразу играет
	if s := waitState(t, c, Playing); s.Index != 0 || len(s.Queue) != 2 {
		t.Errorf("индекс %d, очередь %+v", s.Index, ids(s.Queue))
	}
}
