package audio

import (
	"io"
	"sync"
	"sync/atomic"

	mp3 "github.com/hajimehoshi/go-mp3"
)

// mp3Source — декодер MPEG audio. go-mp3 выдаёт 16 бит, стерео.
//
// Точную длину (даже для VBR) и перемотку декодеру даёт индекс кадров,
// который строится чтением всего файла. Поэтому пока файл догружается,
// играет декодер без индекса — читает подряд то, что уже есть, — а индекс
// строится в стороне, как только файл готов. Играющий декодер он не меняет:
// у перемотки нет полного битового резервуара, и после неё первые кадры
// звучали бы чуть иначе. Индекс нужен только длине и самой перемотке —
// переключиться на него можно лишь вместе с ней. До тех пор длительность —
// по подсказке из метаданных, а перемотка недоступна.
type mp3Source struct {
	r    Reader
	rate int // частота первого кадра; не меняется

	mu      sync.Mutex   // всё ниже, кроме frames
	d       *mp3.Decoder // играет, пока не было перемотки
	index   *mp3.Decoder // знает кадры файла: nil, пока не построен
	seeking bool         // после перемотки играет index
	pos     int64        // байт несжатого звука выдано играющим декодером
	ready   *sync.Cond   // index построен (или не вышло — тогда failed)
	failed  bool
	frames  atomic.Int64 // длина в кадрах; 0, пока нет индекса
}

func newMP3(r Reader) (*mp3Source, error) {
	d, err := mp3.NewDecoder(firstPass(r))
	if err != nil {
		return nil, err
	}
	s := &mp3Source{r: r, d: d, rate: d.SampleRate()}
	s.ready = sync.NewCond(&s.mu)
	if isReady(r) {
		s.setIndexLocked(d) // готовый файл декодер индексирует при открытии
	} else {
		go s.buildIndex()
	}
	return s, nil
}

func (s *mp3Source) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.d
	if s.seeking {
		d = s.index
	}
	n, err := d.Read(p)
	s.pos += int64(n)
	return n, err
}

func (s *mp3Source) SeekFrame(frame int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.index == nil && !s.failed {
		s.ready.Wait() // файл готов, индекс достраивается — это мгновение
	}
	if s.index == nil {
		return errNoIndex
	}
	pos := frame * Channels * 2
	if _, err := s.index.Seek(pos, io.SeekStart); err != nil {
		return err
	}
	s.seeking, s.pos = true, pos
	return nil
}

func (s *mp3Source) Rate() int { return s.rate }

func (s *mp3Source) Frames() int64 { return s.frames.Load() }

func (s *mp3Source) Close() error { return s.r.Close() }

// buildIndex строит индекс кадров, когда файл будет готов.
func (s *mp3Source) buildIndex() {
	<-s.r.Done()
	var d *mp3.Decoder
	var err error
	if s.r.Err() == nil {
		d, err = mp3.NewDecoder(&atReader{r: s.r})
	} else {
		err = s.r.Err() // загрузка сорвалась: индекса не будет, seek не заработает
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.failed = true
	} else {
		s.setIndexLocked(d)
	}
	s.ready.Broadcast()
}

// setIndexLocked запоминает готовый индекс; mu удерживается. Length разбирает
// файл и на битом входе паникует в недрах go-mp3: индекс признаётся негодным
// (без перемотки), а не роняет приложение.
func (s *mp3Source) setIndexLocked(d *mp3.Decoder) {
	defer func() {
		if recover() != nil {
			s.index, s.failed = nil, true
			s.frames.Store(0)
		}
	}()
	s.index = d
	s.frames.Store(d.Length() / (Channels * 2))
}
