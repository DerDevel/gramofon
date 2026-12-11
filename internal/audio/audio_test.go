package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"path/filepath"
	"testing"
	"time"
)

// Аудиофайлы в testdata — двухсекундный тон 440 Гц амплитудой 0,6
// в разных форматах (сгенерированы ffmpeg).

// openTest открывает готовый файл из testdata.
func openTest(path string) (Stream, error) {
	r, err := OpenFile(path)
	if err != nil {
		return nil, err
	}
	return Open(r, 0)
}

func decode(t *testing.T, s Stream) []byte {
	t.Helper()
	data, err := io.ReadAll(s)
	if err != nil {
		t.Fatalf("чтение потока: %v", err)
	}
	return data
}

// middle вырезает середину сигнала: у кодеров есть задержка и затухание
// на краях, а там переходы через ноль считают шум, а не тон.
func middle(pcm []byte) []byte {
	edge := BytesPerSec / 5
	if len(pcm) < 2*edge {
		return pcm
	}
	return pcm[edge : len(pcm)-edge]
}

// toneStats считает RMS и частоту по переходам через ноль левого канала.
func toneStats(pcm []byte) (rms, hz float64) {
	var sum float64
	cross, prev, n := 0, int16(0), 0
	for i := 0; i+4 <= len(pcm); i += 4 {
		v := int16(binary.LittleEndian.Uint16(pcm[i:]))
		if (v > 0) != (prev > 0) {
			cross++
		}
		prev = v
		sum += float64(v) * float64(v)
		n++
	}
	return math.Sqrt(sum / float64(max(n, 1))), float64(cross) / 2 / (float64(n) / SampleRate)
}

// checkTone проверяет, что в сигнале — тон 440 Гц исходной громкости.
func checkTone(t *testing.T, what string, pcm []byte) {
	t.Helper()
	rms, hz := toneStats(middle(pcm))
	if math.Abs(hz-440) > 2 {
		t.Errorf("%s: частота %.1f Гц, ожидалось 440", what, hz)
	}
	if want := 0.6 * 32767 / math.Sqrt(2); rms < want*0.9 || rms > want*1.05 {
		t.Errorf("%s: RMS %.0f, ожидалось около %.0f", what, rms, want)
	}
}

func TestDecode(t *testing.T) {
	files := []string{
		"tone-cbr-44k.mp3", "tone-vbr-44k.mp3", "tone-cbr-48k.mp3",
		"tone-16-44k.flac", "tone-24-96k.flac",
		"tone-mono-44k.wav", "tone-24-48k.wav", "tone-f32mono-22k.wav", "tone-44k.wav",
		"tone-44k.ogg", "tone-48k.opus", "tone-mono-48k.opus", "tone-opus-48k.ogg", "tone-44k.m4a",
	}
	for _, name := range files {
		t.Run(name, func(t *testing.T) {
			s, err := openTest(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			data := decode(t, s)
			if d := time.Duration(len(data)) * time.Second / BytesPerSec; d < 1900*time.Millisecond || d > 2100*time.Millisecond {
				t.Errorf("длительность по данным %v, ожидалось около 2 с", d)
			}
			if d := s.Len(); d < 1900*time.Millisecond || d > 2100*time.Millisecond {
				t.Errorf("Len() = %v, ожидалось около 2 с", d)
			}
			checkTone(t, "декодирование", data)
		})
	}
}

func TestUnsupported(t *testing.T) {
	for _, name := range []string{"random.bin"} {
		s, err := openTest(filepath.Join("testdata", name))
		if s != nil {
			s.Close()
		}
		if !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: got %v, want ErrUnsupported", name, err)
		}
	}
	if _, err := openTest(filepath.Join("testdata", "нет-такого.mp3")); err == nil {
		t.Error("отсутствующий файл должен давать ошибку")
	}
}

func TestSeek(t *testing.T) {
	for _, name := range []string{
		"tone-cbr-44k.mp3", "tone-vbr-44k.mp3", "tone-cbr-48k.mp3",
		"tone-16-44k.flac", "tone-24-96k.flac",
		"tone-mono-44k.wav", "tone-24-48k.wav", "tone-44k.ogg", "tone-44k.wav",
		"tone-48k.opus", "tone-opus-48k.ogg", "tone-44k.m4a",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("testdata", name)
			s, err := openTest(path)
			if err != nil {
				t.Fatal(err)
			}
			full := decode(t, s)
			s.Close()

			s, _ = openTest(path)
			defer s.Close()
			if err := s.Seek(time.Second); err != nil {
				t.Fatal(err)
			}
			got := decode(t, s)
			if d := time.Duration(len(got)) * time.Second / BytesPerSec; d < 900*time.Millisecond || d > 1100*time.Millisecond {
				t.Errorf("после перемотки на 1 с осталось %v звука", d)
			}
			checkTone(t, "после перемотки", got)
			// В форматах без потерь и без ресемплинга звук после перемотки
			// побайтово совпадает с тем же местом полного декодирования.
			if exact := filepath.Ext(name); s.(*pcm).rs == nil && (exact == ".flac" || exact == ".wav") {
				n := len(got) / 4096 * 4096
				if d := maxDiff(got[:n], full[BytesPerSec:BytesPerSec+n]); d != 0 {
					t.Errorf("после перемотки звук отличается от оригинала (макс. %d)", d)
				}
			}
		})
	}
}

func maxDiff(a, b []byte) int {
	d := 0
	for i := range b {
		d = max(d, max(int(a[i])-int(b[i]), int(b[i])-int(a[i])))
	}
	return d
}

func TestSmallReads(t *testing.T) {
	s, err := openTest(filepath.Join("testdata", "tone-44k.wav"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var got []byte
	buf := make([]byte, 1001) // не кратно кадру
	for {
		n, err := s.Read(buf)
		got = append(got, buf[:n]...)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	checkTone(t, "чтение короткими порциями", got)
}

func TestResampler(t *testing.T) {
	// resample кодирует тон в int16 LE стерео и прогоняет через ресемплер.
	resample := func(inRate, outRate, toneHz, seconds int) []byte {
		var out bytes.Buffer
		r := newResampler(inRate, outRate, &out)
		frame := make([]byte, 4)
		for i := 0; i < inRate*seconds; i++ {
			v := uint16(int16(0.6 * 32767 * math.Sin(2*math.Pi*float64(toneHz)*float64(i)/float64(inRate))))
			binary.LittleEndian.PutUint16(frame[0:], v)
			binary.LittleEndian.PutUint16(frame[2:], v)
			if err := r.write(frame); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.flush(); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}

	t.Run("44.1→48", func(t *testing.T) {
		got := resample(44100, SampleRate, 1000, 2)
		if n := len(got) / 4; n < 96000-100 || n > 96000+100 {
			t.Errorf("%d выходных кадров, ожидалось 96000", n)
		}
		rms, hz := toneStats(middle(got))
		if math.Abs(hz-1000) > 2 || math.Abs(rms/toneRMS-1) > 0.02 {
			t.Errorf("RMS %v (%.1f%%), частота %.1f Гц", rms, rms/toneRMS*100, hz)
		}
	})
	t.Run("22.05→48", func(t *testing.T) {
		rms, hz := toneStats(middle(resample(22050, SampleRate, 1000, 2)))
		if math.Abs(hz-1000) > 2 || math.Abs(rms/toneRMS-1) > 0.02 {
			t.Errorf("RMS %v, частота %.1f Гц", rms, hz)
		}
	})
	t.Run("96→48", func(t *testing.T) {
		rms, hz := toneStats(middle(resample(96000, SampleRate, 10000, 1)))
		if math.Abs(hz-10000) > 30 || math.Abs(rms/toneRMS-1) > 0.02 {
			t.Errorf("10 кГц: RMS %v, частота %.1f Гц", rms, hz)
		}
		// 30 кГц выше Найквиста выходной частоты: должен быть подавлен, а не отражён.
		if rms, _ := toneStats(middle(resample(96000, SampleRate, 30000, 1))); rms > toneRMS*0.02 {
			t.Errorf("30 кГц должен быть подавлен, RMS %v (%.1f%%)", rms, rms/toneRMS*100)
		}
	})
}

var toneRMS = 0.6 * 32767 / math.Sqrt(2) // RMS синуса амплитудой 0.6

func TestWAVFloatPCM(t *testing.T) {
	for v, want := range map[float64]int16{0: 0, 1: 32767, -1: -32768, 0.5: 16384, 2: 32767, -1.5: -32768} {
		if got := floatPCM(v); got != want {
			t.Errorf("floatPCM(%v) = %d, want %d", v, got, want)
		}
	}
}
