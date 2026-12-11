// Package audio — декодирование звука на чистом Go, без cgo и внешних
// программ: MP3, FLAC, WAV и Ogg Vorbis. На выходе всегда один формат —
// PCM16 LE, 48 кГц, стерео: звуковое устройство принимает на весь процесс
// единственный такой формат, поэтому потоки с другой частотой
// ресемплируются (см. resample.go).
//
// Файл трека может догружаться, пока он играет: Reader отдаёт то, что уже
// есть, и ждёт остального на границе готового.
package audio

import (
	"errors"
	"io"
	"os"
	"sync"
	"time"
)

// Выходной формат движка.
const (
	SampleRate = 48000
	Channels   = 2
	// BytesPerSec — размер одной секунды звука в выходном формате.
	BytesPerSec = SampleRate * Channels * 2
)

var (
	// ErrUnsupported — формат не читается встроенными декодерами
	// (например, M4A/AAC или Ogg Opus).
	ErrUnsupported = errors.New("формат не поддерживается: встроенные декодеры читают MP3, FLAC, WAV и Ogg Vorbis")
	// ErrLoading — файл ещё загружается, и перемотка подождёт: чтение может
	// стоять на границе готового, а устройство ждёт его окончания.
	ErrLoading = errors.New("трек ещё загружается")

	errNegativeSeek = errors.New("отрицательная позиция")
	errNoIndex      = errors.New("индекс файла не построен")
)

// Stream — несжатый звук в выходном формате.
type Stream interface {
	io.Reader
	// Seek перематывает поток. Для MP3 позиция приближённая.
	Seek(pos time.Duration) error
	// Len — длительность потока.
	Len() time.Duration
	Close() error
}

// Reader — байты файла трека. Для готового файла это обычный файл (OpenFile).
// Догружающийся файл читается так же, но за границей готового чтение
// блокируется, пока данные не подойдут: декодер играет то, что уже есть,
// и не ждёт конца загрузки.
type Reader interface {
	io.ReadSeeker
	io.ReaderAt
	// Size — окончательный размер файла, если он известен, иначе сколько готово.
	Size() int64
	// Done закрывается, когда файл готов целиком; если загрузка сорвалась,
	// чтение вернёт причину, а её же сообщает Err.
	Done() <-chan struct{}
	Err() error
	Close() error
}

// Opener открывает поток из файла трека. Отдельный тип, чтобы подменить его в тестах плеера.
type Opener func(r Reader, hint time.Duration) (Stream, error)

// source — декодер в своём собственном формате: int16 LE, ровно два канала.
// Frames и Rate вызываются и пока идёт чтение, поэтому менять их нельзя.
type source interface {
	io.Reader
	SeekFrame(frame int64) error
	// Frames — всего кадров; 0, если длительность ещё не известна.
	Frames() int64
	Rate() int
	Close() error
}

// OpenFile открывает готовый файл как Reader.
func OpenFile(path string) (Reader, error) {
	f, err := os.Open(path) //nolint:gosec // путь строит кэш плеера
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	return &fileReader{File: f, size: info.Size(), done: finished}, nil
}

// finished — уже закрытый канал: для готового файла Done выполнено с самого начала.
var finished = func() <-chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}()

// fileReader — готовый файл: чтение и перемотка как у os.File.
type fileReader struct {
	*os.File
	size int64
	done <-chan struct{}
	once sync.Once
	err  error
}

func (f *fileReader) Size() int64           { return f.size }
func (f *fileReader) Done() <-chan struct{} { return f.done }
func (f *fileReader) Err() error            { return nil }
func (f *fileReader) Close() error {
	f.once.Do(func() { f.err = f.File.Close() })
	return f.err
}

// Open подбирает декодер по содержимому файла (а не по расширению) и
// приводит поток к выходному формату. hint — длительность из метаданных
// Telegram на случай, когда формат не сообщает её сам или сообщает позже:
// у догружающегося MP3 точная длина появляется, когда файл готов.
// При ошибке Open закрывает r.
func Open(r Reader, hint time.Duration) (Stream, error) {
	head := make([]byte, 64)
	n, _ := io.ReadFull(r, head)
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		r.Close()
		return nil, err
	}
	src, err := openByMagic(head[:n], r)
	if err != nil {
		r.Close()
		return nil, err
	}
	return newPCM(src, r, hint), nil
}

func openByMagic(head []byte, r Reader) (source, error) {
	switch {
	case hasPrefix(head, "ID3"), len(head) > 1 && head[0] == 0xFF && head[1]&0xE0 == 0xE0:
		return newMP3(r)
	case hasPrefix(head, "fLaC"):
		return newFLAC(r)
	case len(head) >= 12 && hasPrefix(head, "RIFF") && hasPrefix(head[8:], "WAVE"):
		return newWAV(r)
	case hasPrefix(head, "OggS") && contains(head, "\x01vorbis"):
		return newVorbis(r)
	case hasPrefix(head, "OggS") && contains(head, "OpusHead"):
		return newOpus(r)
	case len(head) >= 12 && hasPrefix(head[4:], "ftyp"): // M4A: MP4-контейнер
		return newAAC(r)
	default:
		return nil, ErrUnsupported
	}
}

func hasPrefix(b []byte, s string) bool { return len(b) >= len(s) && string(b[:len(s)]) == s }

func contains(b []byte, s string) bool {
	for i := 0; i+len(s) <= len(b); i++ {
		if string(b[i:i+len(s)]) == s {
			return true
		}
	}
	return false
}

// isReady — файл уже готов целиком.
func isReady(r Reader) bool {
	select {
	case <-r.Done():
		return true
	default:
		return false
	}
}

// firstPass — что читать декодеру при открытии. Готовый файл отдаётся как есть,
// и декодер сразу индексирует его; догружающийся — только подряд, без
// перемотки: иначе декодер до первого звука прочитал бы файл до конца.
func firstPass(r Reader) io.Reader {
	if isReady(r) {
		return r
	}
	return struct{ io.Reader }{r}
}

// atReader читает файл через ReadAt со своей позицией: так индекс строится,
// пока играющий декодер читает тот же файл.
type atReader struct {
	r   Reader
	off int64
}

func (a *atReader) Read(p []byte) (int, error) {
	n, err := a.r.ReadAt(p, a.off)
	a.off += int64(n)
	return n, err
}

func (a *atReader) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		off += a.off
	case io.SeekEnd:
		off += a.r.Size()
	default:
		return 0, os.ErrInvalid
	}
	if off < 0 {
		return 0, errNegativeSeek
	}
	a.off = off
	return off, nil
}

// grownBytes дорастает байтовый буфер до нужной ёмкости (степень двойки —
// чтобы рост не случался на каждом чтении).
func grownBytes(b []byte, n int) []byte {
	if cap(b) >= n {
		return b[:n]
	}
	size := 1024
	for size < n {
		size *= 2
	}
	return make([]byte, n, size)
}

// pcm приводит поток декодера к выходному формату: 48 кГц, стерео.
type pcm struct {
	src     source
	r       Reader
	hint    time.Duration
	mu      sync.Mutex // Read идёт с потока устройства, а Seek — с потока интерфейса
	frame   int64      // позиция в кадрах источника
	rs      *resampler
	scratch []byte // сюда читает декодер
	buf     []byte // отсюда читает потребитель
	start   int    // начало непрочитанного в buf
	eof     bool
}

func newPCM(src source, r Reader, hint time.Duration) *pcm {
	p := &pcm{src: src, r: r, hint: hint, scratch: make([]byte, 16384)}
	if src.Rate() != SampleRate {
		p.rs = newResampler(src.Rate(), SampleRate, p)
	}
	return p
}

// Write получает ресемплированные байты от resampler.
func (p *pcm) Write(b []byte) (int, error) {
	p.buf = append(p.buf, b...)
	return len(b), nil
}

func (p *pcm) Read(out []byte) (n int, err error) {
	// recover объявлен до Lock, чтобы сработать после разблокировки: сбой
	// парсера на недоверенных байтах отдаёт конец трека вместо вылета
	// приложения (паника в любой горутине убивает процесс целиком).
	defer func() {
		if r := recover(); r != nil {
			n, err = 0, io.EOF
		}
	}()
	if len(out) == 0 {
		return 0, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for !p.eof && len(p.buf)-p.start < len(out) {
		n, err := p.src.Read(p.scratch)
		if n > 0 {
			p.frame += int64(n) / (Channels * 2)
			if p.rs != nil {
				if err := p.rs.write(p.scratch[:n]); err != nil {
					return 0, err
				}
			} else {
				p.buf = append(p.buf, p.scratch[:n]...)
			}
		}
		switch err {
		case nil:
		case io.EOF:
			p.eof = true
			if p.rs != nil {
				p.rs.flush()
			}
		default:
			return 0, err
		}
	}
	n = copy(out, p.buf[p.start:])
	p.start += n
	// Убираем уже проигранное, чтобы буфер не рос вместе с треком.
	if p.start > 0 && (p.start == len(p.buf) || p.start >= 1<<16) {
		p.buf = append(p.buf[:0], p.buf[p.start:]...)
		p.start = 0
	}
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

func (p *pcm) Seek(pos time.Duration) (err error) {
	if !isReady(p.r) {
		return ErrLoading // чтение может ждать данные, и не под замком его не перемотать
	}
	// Перемотка тоже разбирает недоверенные байты: сбой парсера — отказ
	// перемотки, а не вылет.
	defer func() {
		if r := recover(); r != nil {
			err = errNoIndex
		}
	}()
	p.mu.Lock()
	defer p.mu.Unlock()
	frame := int64(float64(pos) * float64(p.src.Rate()) / float64(time.Second))
	if err := p.src.SeekFrame(frame); err != nil {
		return err
	}
	p.frame = frame
	p.buf, p.start, p.eof = p.buf[:0], 0, false
	if p.rs != nil {
		p.rs.reset(frame)
	}
	return nil
}

func (p *pcm) Len() time.Duration {
	if frames := p.src.Frames(); frames > 0 {
		return time.Duration(float64(frames) / float64(p.src.Rate()) * float64(time.Second))
	}
	return p.hint
}

// Close не берёт замок: чтение догружающегося файла может ждать данные
// сколько угодно, а закрыть его нужно сразу — чтение от этого прервётся.
func (p *pcm) Close() error { return p.src.Close() }
