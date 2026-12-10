package player

import (
	"errors"
	"io"
	"sync"
	"time"

	"github.com/ebitengine/oto/v3"

	"gramofon/internal/audio"
	"gramofon/internal/brand"
)

// OTO выводит звук через библиотеку oto — без cgo, на всех платформах.
//
// Устройство читает один бесконечный поток (sequence): когда трек
// заканчивается, поток сразу переходит к поставленному следующему (SetNext)
// или отдаёт тишину, пока контроллер не подставит трек. Так плеер oto не
// останавливается и его не приходится пересоздавать (после конца потока oto
// больше не читает источник).
type OTO struct {
	player *oto.Player
	seq    sequence

	mu      sync.Mutex
	playing bool
}

func NewOTO() (*OTO, error) {
	ctx, ready, err := oto.NewContext(&oto.NewContextOptions{
		SampleRate:      audio.SampleRate,
		ChannelCount:    audio.Channels,
		Format:          oto.FormatSignedInt16LE,
		ApplicationName: brand.AppName, // так плеер назван в микшере системы
	})
	if err != nil {
		return nil, err
	}
	<-ready
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	o := &OTO{}
	o.player = ctx.NewPlayer(&o.seq)
	return o, nil
}

func (o *OTO) OnEnded(fn func(End)) { o.seq.ended = fn }

// SetSource подставляет трек вместо играющего. Буфер устройства очищается
// через Seek: остаток прошлого трека не должен звучать перед новым.
// Поток, стоявший следующим (SetNext), становится текущим и продолжает играть.
func (o *OTO) SetSource(s audio.Stream) {
	old, queued := o.seq.swap(s)
	if old != nil {
		old.Close()
	}
	if queued != nil {
		queued.Close()
	}
	if s == nil {
		o.Pause()
		return
	}
	o.player.Seek(0, io.SeekStart) //nolint:errcheck // ошибка невозможна: sequence умеет Seek
	if o.Playing() {
		o.player.Play()
	}
}

// SetNext ставит трек, который устройство сыграет без паузы, когда текущий
// кончится, — без сброса буфера, так что и хвост текущего не обрезается.
func (o *OTO) SetNext(s audio.Stream) {
	if old := o.seq.setNext(s); old != nil {
		old.Close()
	}
}

func (o *OTO) Play() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.playing = true
	o.player.Play()
}

func (o *OTO) Pause() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.playing = false
	o.player.Pause()
}

func (o *OTO) Playing() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.playing
}

// Position — что уже прозвучало: прочитано потоком минус то, что ещё в буфере устройства.
func (o *OTO) Position() time.Duration {
	pos := o.seq.position() - int64(o.player.BufferedSize())
	return max(time.Duration(pos)*time.Second/audio.BytesPerSec, 0)
}

func (o *OTO) Seek(pos time.Duration) error {
	_, err := o.player.Seek(int64(pos)*audio.BytesPerSec/int64(time.Second), io.SeekStart)
	if err == nil && o.Playing() {
		o.player.Play()
	}
	return err
}

func (o *OTO) SetVolume(v float64) { o.player.SetVolume(v) }

func (o *OTO) Close() error {
	old, queued := o.seq.swap(nil)
	if old != nil {
		old.Close()
	}
	if queued != nil {
		queued.Close()
	}
	return o.player.Close()
}

var errNoTrack = errors.New("нет активного трека")

// sequence — io.ReadSeeker для oto: звук текущего трека, за ним — без паузы —
// поставленный (SetNext); между треками, если следующего не поставили, —
// тишина.
//
// Чтение трека идёт без замка: догружающийся трек может ждать данные
// сколько угодно, а подменить трек (SetSource) нужно сразу. Устаревший
// результат такого чтения отбрасывается по gen.
type sequence struct {
	mu    sync.Mutex
	cur   audio.Stream
	next  audio.Stream
	pos   int64  // байт прочитано из cur
	gen   uint64 // меняется вместе с cur
	ended func(End)
}

func (s *sequence) Read(p []byte) (int, error) {
	for {
		s.mu.Lock()
		cur, gen := s.cur, s.gen
		s.mu.Unlock()
		if cur == nil {
			clear(p)
			return len(p), nil
		}
		n, err := cur.Read(p)
		s.mu.Lock()
		if gen != s.gen {
			s.mu.Unlock()
			continue // трек сменили, пока читалось: прочитанное не нужно
		}
		if err == nil {
			s.pos += int64(n)
			s.mu.Unlock()
			return n, nil
		}
		// Трек закончился (или не читается): дальше — следующий, если его поставили.
		// Решение принимается здесь же: контроллер узнает его вместе с концом трека.
		chained := s.next != nil
		if chained {
			s.cur, s.next, s.pos, s.gen = s.next, nil, 0, s.gen+1
		} else {
			s.cur, s.pos = nil, 0
		}
		ended := s.ended
		s.mu.Unlock()
		cur.Close()
		if ended != nil {
			go ended(End{Err: endReason(err), Chained: chained})
		}
		// io.EOF наружу не отдаём: oto остановил бы плеер навсегда.
		return n, nil
	}
}

// endReason превращает io.EOF в nil: конец трека — не ошибка.
func endReason(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func (s *sequence) Seek(off int64, _ int) (int64, error) {
	s.mu.Lock()
	cur := s.cur
	s.mu.Unlock()
	if cur == nil {
		return s.position(), errNoTrack
	}
	if err := cur.Seek(time.Duration(off) * time.Second / audio.BytesPerSec); err != nil {
		return s.position(), err
	}
	s.mu.Lock()
	s.pos = off
	s.mu.Unlock()
	return off, nil
}

// swap подставляет трек вместо играющего и убирает поставленный; возвращает
// обоих — их закрывает вызвавший, уже без замка. Поставленный трек, который
// сам становится текущим, закрытым не возвращается: его и ставим.
func (s *sequence) swap(cur audio.Stream) (old, queued audio.Stream) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, queued, s.cur, s.next, s.pos, s.gen = s.cur, s.next, cur, nil, 0, s.gen+1
	if queued == cur {
		queued = nil
	}
	return old, queued
}

// setNext заменяет поставленный трек; прежний возвращает закрыть.
func (s *sequence) setNext(cur audio.Stream) (old audio.Stream) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, s.next = s.next, cur
	return old
}

func (s *sequence) position() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pos
}
