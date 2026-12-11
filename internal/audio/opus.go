package audio

import (
	"io"
	"sync"

	oggopus "github.com/tphakala/go-opus/oggopus"
)

// opusSource — декодер Ogg Opus: oggopus выдаёт ровно выходной формат
// движка (int16, 48 кГц), поэтому без ресемплирования; моно и многоканальность
// раскладываются в стерео. Длину и перемотку до семпла контейнер даёт сам,
// когда источник умеет Seek, — у догружающегося файла длина появится после
// докачки, до тех пор длительность подсказывают метаданные Telegram.
type opusSource struct {
	r   Reader
	dec *oggopus.Decoder
	ch  int

	mu  sync.Mutex // Read идёт с потока устройства, а Seek — с потока интерфейса
	buf []byte     // декодер пишет сюда, когда каналы не стерео
}

func newOpus(r Reader) (*opusSource, error) {
	d, err := oggopus.NewDecoder(firstPass(r))
	if err != nil {
		r.Close()
		return nil, err
	}
	return &opusSource{r: r, dec: d, ch: d.Info().Channels}, nil
}

func (s *opusSource) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ch == Channels { // стерео — декодер пишет прямо в выход
		return s.dec.Read(p)
	}
	// Моно и многоканальность: берём первые два канала или раскладываем моно.
	frames := len(p) / 4
	if frames == 0 {
		return 0, io.EOF
	}
	in := s.ch
	if in < 1 {
		in = 1
	}
	s.buf = grownBytes(s.buf, frames*in*2)
	n, err := s.dec.Read(s.buf)
	if n == 0 {
		return 0, err
	}
	frames = n / (in * 2)
	for i, out := 0, 0; i < frames; i, out = i+1, out+4 {
		l := s.buf[i*in*2 : i*in*2+2]
		var r []byte
		if s.ch > 1 {
			r = s.buf[i*in*2+2 : i*in*2+4]
		} else {
			r = l
		}
		p[out], p[out+1] = l[0], l[1]
		p[out+2], p[out+3] = r[0], r[1]
	}
	return frames * 4, err
}

func (s *opusSource) SeekFrame(frame int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.dec.SeekToSample(frame)
	return err
}

func (s *opusSource) Rate() int { return SampleRate }

func (s *opusSource) Frames() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.dec.Length()
	if err != nil {
		return 0 // догружается или без конца: длительность подскажут метаданные
	}
	return n
}

func (s *opusSource) Close() error { return s.r.Close() }
