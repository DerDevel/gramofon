package audio

import (
	"encoding/binary"
	"io"
	"sync"
	"sync/atomic"

	oggvorbis "github.com/jfreymuth/oggvorbis"
)

// vorbisSource — декодер Ogg Vorbis: выдаёт float32. Длину и перемотку
// библиотека берёт из последней страницы файла, поэтому догружающийся файл
// читает подряд декодер без перемотки, а как только файл готов, рядом
// строится умеющий перематываться — играющего он не сменяет, как в mp3Source.
type vorbisSource struct {
	r    Reader
	ch   int
	rate int
	buf  []float32

	mu      sync.Mutex        // всё ниже, кроме frames
	dec     *oggvorbis.Reader // играет, пока не было перемотки
	index   *oggvorbis.Reader // знает длину и перемотку: nil, пока не построен
	seeking bool
	pos     int64 // отсчётов выдано играющим декодером
	ready   *sync.Cond
	failed  bool
	frames  atomic.Int64 // длина в отсчётах; 0, пока нет индекса
}

func newVorbis(r Reader) (*vorbisSource, error) {
	dec, err := oggvorbis.NewReader(firstPass(r))
	if err != nil {
		return nil, err
	}
	s := &vorbisSource{r: r, dec: dec, ch: dec.Channels(), rate: dec.SampleRate()}
	s.ready = sync.NewCond(&s.mu)
	if isReady(r) {
		s.setIndexLocked(dec) // готовый файл библиотека прочитала до конца
	} else {
		go s.buildIndex()
	}
	return s, nil
}

func (s *vorbisSource) Read(p []byte) (int, error) {
	frames := len(p) / 4
	if frames == 0 {
		return 0, nil
	}
	s.buf = grown(s.buf, frames*s.ch)
	s.mu.Lock()
	dec := s.dec
	if s.seeking {
		dec = s.index
	}
	n, err := dec.Read(s.buf)
	s.pos += int64(n / s.ch)
	s.mu.Unlock()
	frames = n / s.ch
	for i, out := 0, 0; i < frames; i, out = i+1, out+4 {
		l := floatPCM(float64(s.buf[i*s.ch]))
		r := l
		if s.ch > 1 {
			r = floatPCM(float64(s.buf[i*s.ch+1]))
		}
		binary.LittleEndian.PutUint16(p[out:], uint16(l))
		binary.LittleEndian.PutUint16(p[out+2:], uint16(r))
	}
	if frames == 0 && err == nil {
		err = io.ErrNoProgress
	}
	return frames * 4, err
}

func (s *vorbisSource) SeekFrame(frame int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.index == nil && !s.failed {
		s.ready.Wait()
	}
	if s.index == nil {
		return errNoIndex
	}
	if err := s.index.SetPosition(frame); err != nil {
		return err
	}
	s.seeking, s.pos = true, frame
	return nil
}

func (s *vorbisSource) Rate() int     { return s.rate }
func (s *vorbisSource) Frames() int64 { return s.frames.Load() }
func (s *vorbisSource) Close() error  { return s.r.Close() }

// buildIndex читает файл до последней страницы, когда он будет готов:
// оттуда берутся длина и перемотка.
func (s *vorbisSource) buildIndex() {
	<-s.r.Done()
	var dec *oggvorbis.Reader
	var err error
	if s.r.Err() == nil {
		dec, err = oggvorbis.NewReader(&atReader{r: s.r})
	} else {
		err = s.r.Err() // загрузка сорвалась: индекса не будет, seek не заработает
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.failed = true
	} else {
		s.setIndexLocked(dec)
	}
	s.ready.Broadcast()
}

// setIndexLocked запоминает декодер с длиной и перемоткой; mu удерживается.
// Length читает весь файл и на битом входе может паниковать в недрах
// oggvorbis: индекс признаётся негодным, а не роняет приложение.
func (s *vorbisSource) setIndexLocked(dec *oggvorbis.Reader) {
	defer func() {
		if recover() != nil {
			s.index, s.failed = nil, true
			s.frames.Store(0)
		}
	}()
	s.index = dec
	s.frames.Store(dec.Length())
}

// grown возвращает срез длины n, переиспользуя память b.
func grown(b []float32, n int) []float32 {
	if cap(b) < n {
		return make([]float32, n)
	}
	return b[:n]
}
