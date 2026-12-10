package audio

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
)

// wavSource — чтение WAV без сторонних библиотек: формат простой, а
// собственный разбор даёт точную перемотку и поддерживает 8/16/24/32 бита,
// float32/float64 и mono→stereo. Если каналов больше двух, берутся первые два.
type wavSource struct {
	f     Reader
	rate  int
	bits  int
	float bool
	ch    int
	block int   // байт на кадр (все каналы)
	start int64 // смещение данных data
	size  int64 // байт данных
	pos   int64 // позиция внутри data
	raw   []byte
}

func newWAV(f Reader) (*wavSource, error) {
	head := make([]byte, 12)
	if _, err := io.ReadFull(f, head); err != nil || !hasPrefix(head, "RIFF") || !hasPrefix(head[8:], "WAVE") {
		return nil, errors.New("wav: не WAV-файл")
	}
	s := &wavSource{f: f, raw: make([]byte, 16384)}
	for off := int64(12); s.block == 0 || s.size == 0; {
		var hdr [8]byte
		if _, err := f.ReadAt(hdr[:], off); err != nil {
			return nil, errors.New("wav: не найдены блоки fmt и data")
		}
		size := int64(binary.LittleEndian.Uint32(hdr[4:]))
		switch string(hdr[:4]) {
		case "fmt ":
			if err := s.readFormat(size, off+8); err != nil {
				return nil, err
			}
		case "data":
			s.start, s.size = off+8, size
		}
		off += 8 + size + size%2 // блоки выровнены по два байта
	}
	if _, err := f.Seek(s.start, io.SeekStart); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *wavSource) readFormat(size, off int64) error {
	b := make([]byte, min(size, 40))
	if _, err := s.f.ReadAt(b, off); err != nil || len(b) < 16 {
		return errors.New("wav: повреждён блок fmt")
	}
	format := binary.LittleEndian.Uint16(b)
	if format == 0xFFFE && len(b) >= 26 { // WAVE_FORMAT_EXTENSIBLE: формат — в SubFormat GUID
		format = binary.LittleEndian.Uint16(b[24:])
	}
	switch {
	case format != 1 && format != 3, binary.LittleEndian.Uint16(b[14:])%8 != 0:
		return errors.New("wav: неподдерживаемый формат")
	}
	s.float = format == 3
	s.ch = int(binary.LittleEndian.Uint16(b[2:]))
	s.rate = int(binary.LittleEndian.Uint32(b[4:]))
	s.bits = int(binary.LittleEndian.Uint16(b[14:]))
	s.block = s.ch * s.bits / 8
	if s.ch < 1 || s.rate < 1 || s.block < 1 {
		return errors.New("wav: неподдерживаемые параметры")
	}
	return nil
}

func (s *wavSource) Read(p []byte) (int, error) {
	frames := int(min((s.size-s.pos)/int64(s.block), int64(len(p)/4)))
	if frames == 0 {
		return 0, io.EOF
	}
	if cap(s.raw) < frames*s.block {
		s.raw = make([]byte, frames*s.block)
	}
	raw := s.raw[:frames*s.block]
	if _, err := io.ReadFull(s.f, raw); err != nil {
		return 0, err
	}
	s.pos += int64(len(raw))
	for i, out := 0, 0; i < len(raw); i, out = i+s.block, out+4 {
		l := s.sample(raw[i:])
		r := l
		if s.ch > 1 {
			r = s.sample(raw[i+s.bits/8:])
		}
		binary.LittleEndian.PutUint16(p[out:], uint16(l))
		binary.LittleEndian.PutUint16(p[out+2:], uint16(r))
	}
	return len(raw) / s.block * 4, nil
}

// sample читает один отсчёт канала и приводит его к int16.
func (s *wavSource) sample(b []byte) int16 {
	switch {
	case s.float && s.bits == 32:
		return floatPCM(float64(math.Float32frombits(binary.LittleEndian.Uint32(b))))
	case s.float && s.bits == 64:
		return floatPCM(math.Float64frombits(binary.LittleEndian.Uint64(b)))
	case s.bits == 8: // без знака
		return int16(int16(b[0])-128) << 8
	case s.bits == 16:
		return int16(binary.LittleEndian.Uint16(b))
	case s.bits == 24:
		v := int32(b[0]) | int32(b[1])<<8 | int32(b[2])<<16
		return int16(v << 8 >> 16) // сначала знак в старший бит, затем арифметический сдвиг
	default: // 32 бита со знаком
		return int16(int32(binary.LittleEndian.Uint32(b)) >> 16)
	}
}

func floatPCM(v float64) int16 {
	switch {
	case v >= 1:
		return 32767
	case v <= -1:
		return -32768
	}
	return int16(math.Round(v * 32767))
}

func (s *wavSource) SeekFrame(frame int64) error {
	pos := min(frame*int64(s.block), max(s.size-int64(s.block), 0))
	if _, err := s.f.Seek(s.start+pos, io.SeekStart); err != nil {
		return err
	}
	s.pos = pos
	return nil
}

func (s *wavSource) Rate() int     { return s.rate }
func (s *wavSource) Frames() int64 { return s.size / int64(s.block) }
func (s *wavSource) Close() error  { return s.f.Close() }
