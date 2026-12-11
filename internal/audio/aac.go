package audio

import (
	"io"
	"sync"

	aacm4a "github.com/tphakala/go-m4a/aacm4a"
)

// aacSource — декодер AAC из контейнера M4A: мост aacm4a отдаёт interleaved
// int16 PCM частоты файла и умеет перематывать по таблицам контейнера
// (с обработкой предзагрузочного семплирования кодека). M4A разбирается
// только целиком — таблицы могут лежать в конце файла, поэтому конструктор
// дожидается конца загрузки; пока идёт загрузка, Close читателя прерывает
// ожидание ошибкой, и трек пропускается без вылета.
type aacSource struct {
	r    Reader
	dec  *aacm4a.Decoder
	rate int
	ch   int

	mu  sync.Mutex // Read идёт с потока устройства, а Seek — с потока интерфейса
	buf []byte     // декодер пишет сюда, когда каналы не стерео
}

func newAAC(r Reader) (*aacSource, error) {
	if !isReady(r) {
		<-r.Done() // таблицы M4A могут лежать в конце: ждём весь файл
		if err := r.Err(); err != nil {
			r.Close()
			return nil, err
		}
	}
	dec, info, err := aacm4a.NewSeekableDecoder(r)
	if err != nil {
		r.Close()
		return nil, err
	}
	return &aacSource{r: r, dec: dec, rate: info.SampleRate, ch: info.Channels}, nil
}

func (s *aacSource) Read(p []byte) (int, error) {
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

func (s *aacSource) SeekFrame(frame int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// SeekSample принимает номер access unit: в AAC-LC единица — 1024
	// отсчёта; предзагрузку кодека мост обрабатывает сам.
	unit := min(frame/1024, int64(s.dec.Info().FrameCount-1))
	return s.dec.SeekSample(int(unit))
}

func (s *aacSource) Rate() int { return s.rate }

// Frames — длительность контейнера в отсчётах частоты файла: AAC-LC кадры
// по 1024 отсчёта, но у правки (edit list) точную границу даёт Duration.
func (s *aacSource) Frames() int64 {
	return int64(float64(s.dec.Info().Duration.Seconds()) * float64(s.rate))
}

func (s *aacSource) Close() error { return s.r.Close() }
