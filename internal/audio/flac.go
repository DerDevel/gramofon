package audio

import (
	"encoding/binary"
	"errors"

	"github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
)

// flacSource — декодер FLAC: кадры читаются подряд, длительность и
// перемотка — по блоку StreamInfo.
type flacSource struct {
	f     Reader
	s     *flac.Stream
	frame *frame.Frame
	i     int   // позиция внутри текущего кадра
	skip  int64 // отсчётов пропустить после перемотки
	shift int   // приведение к 16 битам: >0 — сдвиг вправо, <0 — влево
	rate  int
}

func newFLAC(f Reader) (*flacSource, error) {
	s, err := flac.NewSeek(f)
	if err != nil {
		return nil, err
	}
	return &flacSource{f: f, s: s, rate: int(s.Info.SampleRate), shift: int(s.Info.BitsPerSample) - 16}, nil
}

func (s *flacSource) Read(p []byte) (int, error) {
	n := 0
	for n+4 <= len(p) {
		if s.frame == nil || s.i >= len(s.frame.Subframes[0].Samples) {
			f, err := s.s.ParseNext()
			if err != nil {
				return n, err
			}
			s.frame, s.i = f, 0
			// Перемотка попадает в начало кадра, а не в запрошенный отсчёт.
			skip := min(s.skip, int64(len(f.Subframes[0].Samples)))
			s.i, s.skip = int(skip), s.skip-skip
			continue
		}
		ch := len(s.frame.Subframes)
		for ; n+4 <= len(p) && s.i < len(s.frame.Subframes[0].Samples); n, s.i = n+4, s.i+1 {
			for c := 0; c < Channels; c++ {
				v := s.frame.Subframes[min(c, ch-1)].Samples[s.i]
				if s.shift > 0 {
					v >>= uint(s.shift)
				} else {
					v <<= uint(-s.shift)
				}
				binary.LittleEndian.PutUint16(p[n+c*2:], uint16(int16(v)))
			}
		}
	}
	return n, nil
}

func (s *flacSource) SeekFrame(frame int64) error {
	if s.s.Info.NSamples == 0 {
		return errors.New("flac: перемотка недоступна")
	}
	at, err := s.s.Seek(uint64(min(frame, int64(s.s.Info.NSamples-1))))
	if err != nil {
		return err
	}
	s.frame, s.skip = nil, frame-int64(at)
	return nil
}

func (s *flacSource) Rate() int     { return s.rate }
func (s *flacSource) Frames() int64 { return int64(s.s.Info.NSamples) }
func (s *flacSource) Close() error  { return s.f.Close() }
